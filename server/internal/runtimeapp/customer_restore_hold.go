package runtimeapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"time"
)

const (
	customerRestoreRunLabel    = "platform.devantler.tech/restore-proof-run"
	customerRestorePolicyName  = "restore-isolation"
	customerRestorePortalDB    = "portal-restore"
	customerRestoreIdentityDB  = "identity-restore"
	customerRestoreAccounts    = "accounts-restore"
	customerRestoreCNPGVersion = "postgresql.cnpg.io/v1"
)

var (
	customerRestoreRun = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	customerRestoreUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
	customerRestoreSHA = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type customerRestoreObject struct {
	UID        string `json:"uid"`
	Generation int64  `json:"generation"`
}

type customerRestoreService struct {
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
}

type customerRestoreBinding struct {
	Run             string                 `json:"run"`
	NamespaceUID    string                 `json:"namespaceUid"`
	PolicySHA256    string                 `json:"policySha256"`
	Policy          customerRestoreObject  `json:"policy"`
	Portal          customerRestoreObject  `json:"portal"`
	Identity        customerRestoreObject  `json:"identity"`
	PortalService   customerRestoreService `json:"portalService"`
	IdentityService customerRestoreService `json:"identityService"`
}

func (b customerRestoreBinding) namespace() string { return "portal-recovery-" + b.Run }

func (b customerRestoreBinding) valid() bool {
	if !customerRestoreRun.MatchString(b.Run) || !customerRestoreSHA.MatchString(b.PolicySHA256) {
		return false
	}
	uidSet := map[string]bool{}
	for _, uid := range []string{b.NamespaceUID, b.Policy.UID, b.Portal.UID, b.Identity.UID, b.PortalService.UID, b.IdentityService.UID} {
		if !customerRestoreUID.MatchString(uid) || uidSet[uid] {
			return false
		}
		uidSet[uid] = true
	}
	return b.Policy.Generation > 0 && b.Portal.Generation > 0 && b.Identity.Generation > 0 &&
		validRemovalCredential(b.PortalService.ResourceVersion) && validRemovalCredential(b.IdentityService.ResourceVersion)
}

type customerRestoreHold struct {
	binding customerRestoreBinding
	client  *http.Client
	base    string
	token   string
}

type observedRestoreResource struct {
	Version  string `json:"apiVersion"`
	Kind     string `json:"kind"`
	Metadata struct {
		customerRestoreObject
		Name            string            `json:"name"`
		Namespace       string            `json:"namespace"`
		ResourceVersion string            `json:"resourceVersion"`
		DeletedAt       *string           `json:"deletionTimestamp"`
		Labels          map[string]string `json:"labels"`
		Owners          []struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
			Name       string `json:"name"`
			UID        string `json:"uid"`
			Controller bool   `json:"controller"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec   json.RawMessage `json:"spec"`
	Status struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

// active re-reads the exact run-owned resources before each recovery checkpoint.
// A different incarnation or isolation policy requires a new protected run.
func (h customerRestoreHold) active(ctx context.Context) bool {
	if h.client == nil || !h.binding.valid() || ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ns := h.binding.namespace()
	_, ok := h.observe(ctx, "/api/v1/namespaces/"+ns, "v1", "Namespace", "", ns, customerRestoreObject{UID: h.binding.NamespaceUID})
	if !ok {
		return false
	}
	for _, database := range []struct {
		name string
		id   customerRestoreObject
	}{{customerRestorePortalDB, h.binding.Portal}, {customerRestoreIdentityDB, h.binding.Identity}} {
		cluster, ok := h.observe(ctx, "/apis/"+customerRestoreCNPGVersion+"/namespaces/"+ns+"/clusters/"+database.name,
			customerRestoreCNPGVersion, "Cluster", ns, database.name, database.id)
		if !ok || !cluster.ready() {
			return false
		}
	}
	if !h.routesToRestoredServices(ctx, ns) {
		return false
	}
	policy, ok := h.observe(ctx, "/apis/cilium.io/v2/namespaces/"+ns+"/ciliumnetworkpolicies/"+customerRestorePolicyName,
		"cilium.io/v2", "CiliumNetworkPolicy", ns, customerRestorePolicyName, h.binding.Policy)
	return ok && isolatesCustomerRestore(policy.Spec, h.binding.PolicySHA256) && ctx.Err() == nil
}

func (h customerRestoreHold) routesToRestoredServices(ctx context.Context, namespace string) bool {
	portalName := customerRestorePortalDB + "-rw"
	portalSelector := map[string]string{"cnpg.io/cluster": customerRestorePortalDB, "cnpg.io/instanceRole": "primary"}
	identitySelector := map[string]string{"app.kubernetes.io/component": "customer-identity", customerRestoreRunLabel: h.binding.Run}
	for _, item := range []struct {
		name     string
		service  customerRestoreService
		port     int
		selector map[string]string
	}{{portalName, h.binding.PortalService, 5432, portalSelector}, {customerRestoreAccounts, h.binding.IdentityService, 443, identitySelector}} {
		path := "/api/v1/namespaces/" + namespace + "/services/" + item.name
		service, ok := h.observe(ctx, path, "v1", "Service", namespace, item.name, customerRestoreObject{UID: item.service.UID})
		if !ok || service.Metadata.ResourceVersion != item.service.ResourceVersion || !service.routesTo(item.port, item.selector) {
			return false
		}
		if item.name == portalName && !service.controlledByPortal(h.binding.Portal.UID) {
			return false
		}
	}
	return true
}

func (r observedRestoreResource) routesTo(port int, selector map[string]string) bool {
	var s struct {
		Type      string            `json:"type"`
		ClusterIP string            `json:"clusterIP"`
		Selector  map[string]string `json:"selector"`
		Ports     []struct {
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
		} `json:"ports"`
	}
	return json.Unmarshal(r.Spec, &s) == nil && s.Type == "ClusterIP" && net.ParseIP(s.ClusterIP) != nil &&
		maps.Equal(s.Selector, selector) && len(s.Ports) == 1 && s.Ports[0].Port == port && s.Ports[0].Protocol == "TCP"
}

func (r observedRestoreResource) controlledByPortal(uid string) bool {
	for _, owner := range r.Metadata.Owners {
		if owner.Controller {
			return owner.UID == uid && owner.Name == customerRestorePortalDB && owner.Kind == "Cluster" && owner.APIVersion == customerRestoreCNPGVersion
		}
	}
	return false
}

func (h customerRestoreHold) observe(ctx context.Context, path, version, kind, namespace, name string, expected customerRestoreObject) (observedRestoreResource, bool) {
	var resource observedRestoreResource
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.base+path, nil)
	if err != nil {
		return resource, false
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	res, err := h.client.Do(req)
	if err != nil {
		return resource, false
	}
	defer func() { _ = res.Body.Close() }()
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || res.StatusCode != http.StatusOK || json.Unmarshal(body, &resource) != nil {
		return resource, false
	}
	m := resource.Metadata
	return resource, resource.Version == version && resource.Kind == kind && m.Namespace == namespace && m.Name == name &&
		m.UID == expected.UID && (expected.Generation == 0 || m.Generation == expected.Generation) &&
		m.DeletedAt == nil && m.Labels[customerRestoreRunLabel] == h.binding.Run
}

func (r observedRestoreResource) ready() bool {
	for _, condition := range r.Status.Conditions {
		if condition.Type == "Ready" {
			return condition.Status == "True"
		}
	}
	return false
}

func isolatesCustomerRestore(spec json.RawMessage, expectedHash string) bool {
	var raw map[string]any
	decoder := json.NewDecoder(bytes.NewReader(spec))
	decoder.UseNumber()
	if decoder.Decode(&raw) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return false
	}
	canonical, err := json.Marshal(raw)
	digest := sha256.Sum256(canonical)
	if err != nil || hex.EncodeToString(digest[:]) != expectedHash {
		return false
	}
	var hold struct {
		EndpointSelector map[string]json.RawMessage   `json:"endpointSelector"`
		IngressDeny      []map[string]json.RawMessage `json:"ingressDeny"`
		EgressDeny       []map[string]json.RawMessage `json:"egressDeny"`
	}
	if json.Unmarshal(canonical, &hold) != nil || hold.EndpointSelector == nil || len(hold.EndpointSelector) != 0 {
		return false
	}
	for _, rule := range hold.IngressDeny {
		var entities []string
		if len(rule) == 1 && json.Unmarshal(rule["fromEntities"], &entities) == nil &&
			slices.Contains(entities, "ingress") && slices.Contains(entities, "world") {
			return deniesProductionCustomerServices(hold.EgressDeny)
		}
	}
	return false
}

func deniesProductionCustomerServices(rules []map[string]json.RawMessage) bool {
	denied := map[string]bool{}
	for _, rule := range rules {
		var endpoints []map[string]json.RawMessage
		if len(rule) != 1 || json.Unmarshal(rule["toEndpoints"], &endpoints) != nil {
			continue
		}
		for _, endpoint := range endpoints {
			var labels map[string]string
			if len(endpoint) == 1 && json.Unmarshal(endpoint["matchLabels"], &labels) == nil && len(labels) == 1 {
				denied[labels["k8s:io.kubernetes.pod.namespace"]] = true
			}
		}
	}
	return denied["business-site"] && denied["customer-identity"]
}
