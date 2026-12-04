package runtimeapp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const restorePolicyIngress = `"endpointSelector":{},"ingress":[],"ingressDeny":[{"fromEntities":["ingress","world"]}]`
const restoreDenyPortal = `{"matchLabels":{"k8s:io.kubernetes.pod.namespace":"business-site"}}`
const restoreDenyIdentity = `{"matchLabels":{"k8s:io.kubernetes.pod.namespace":"customer-identity"}}`
const restorePolicyFixture = `{"egressDeny":[{"toEndpoints":[` + restoreDenyPortal + `,` + restoreDenyIdentity + `]}],` + restorePolicyIngress + `}`

func TestCustomerRestoreHoldRequiresTheSameIsolatedPair(t *testing.T) {
	const namespace = "portal-recovery-1234"
	const namespacePath = "/api/v1/namespaces/" + namespace
	const policyPath = "/apis/cilium.io/v2/namespaces/" + namespace + "/ciliumnetworkpolicies/restore-isolation"
	const clusters = "/apis/postgresql.cnpg.io/v1/namespaces/" + namespace + "/clusters/"
	const portalPath, identityPath = clusters + "portal-restore", clusters + "identity-restore"
	const portalService, identityService = namespacePath + "/services/portal-restore-rw", namespacePath + "/services/accounts-restore"
	digest := sha256.Sum256([]byte(restorePolicyFixture))
	binding := customerRestoreBinding{
		Run: "1234", NamespaceUID: "10000000-0000-4000-8000-000000000001", PolicySHA256: hex.EncodeToString(digest[:]),
		Policy:          customerRestoreObject{UID: "10000000-0000-4000-8000-000000000002", Generation: 1},
		Portal:          customerRestoreObject{UID: "10000000-0000-4000-8000-000000000003", Generation: 2},
		Identity:        customerRestoreObject{UID: "10000000-0000-4000-8000-000000000004", Generation: 3},
		PortalService:   customerRestoreService{UID: "10000000-0000-4000-8000-000000000005", ResourceVersion: "15"},
		IdentityService: customerRestoreService{UID: "10000000-0000-4000-8000-000000000006", ResourceVersion: "16"},
	}
	const ready = `,"status":{"conditions":[{"type":"Ready","status":"True"}]}`
	const portalSelector = `{"cnpg.io/cluster":"portal-restore","cnpg.io/instanceRole":"primary"}`
	const identitySelector = `{"app.kubernetes.io/component":"customer-identity","platform.devantler.tech/restore-proof-run":"1234"}`
	for _, trial := range []struct{ name, path, old, replacement string }{
		{name: "unchanged hold"},
		{"replaced namespace", namespacePath, binding.NamespaceUID, "10000000-0000-4000-8000-000000000009"},
		{"foreign hold", policyPath, `:"1234"`, `:"9876"`},
		{"modified isolation", policyPath, `,"world"`, ""},
		{"modified generation", policyPath, `"generation":1`, `"generation":2`},
		{"replaced portal database", portalPath, binding.Portal.UID, binding.Identity.UID},
		{"replaced identity database", identityPath, binding.Identity.UID, binding.Portal.UID},
		{"identity database not ready", identityPath, `"True"`, `"False"`},
		{"policy is being deleted", policyPath, `"metadata":{`, `"metadata":{"deletionTimestamp":"2026-12-01T10:00:00Z",`},
		{"missing portal database", portalPath, "", ""},
		{"replaced portal service", portalService, binding.PortalService.UID, binding.IdentityService.UID},
		{"unbound portal service owner", portalService, binding.Portal.UID, binding.Identity.UID},
		{"identity route changed", identityService, `"resourceVersion":"16"`, `"resourceVersion":"17"`},
		{"foreign identity route", identityService, `"customer-identity"`, `"other-identity"`},
		{"external identity service", identityService, `"ClusterIP"`, `"ExternalName"`},
	} {
		t.Run(trial.name, func(t *testing.T) {
			responses := map[string]string{
				namespacePath:   restoreFixtureObject("v1", "Namespace", "", namespace, binding.NamespaceUID, 0, ""),
				policyPath:      restoreFixtureObject("cilium.io/v2", "CiliumNetworkPolicy", namespace, "restore-isolation", binding.Policy.UID, 1, `,"spec":`+restorePolicyFixture),
				portalPath:      restoreFixtureObject("postgresql.cnpg.io/v1", "Cluster", namespace, "portal-restore", binding.Portal.UID, 2, ready),
				identityPath:    restoreFixtureObject("postgresql.cnpg.io/v1", "Cluster", namespace, "identity-restore", binding.Identity.UID, 3, ready),
				portalService:   restoreFixtureService(namespace, "portal-restore-rw", binding.PortalService, portalSelector, 5432, binding.Portal.UID),
				identityService: restoreFixtureService(namespace, "accounts-restore", binding.IdentityService, identitySelector, 443, ""),
			}
			if trial.path != "" && trial.old == "" {
				delete(responses, trial.path)
			} else if trial.path != "" {
				responses[trial.path] = strings.Replace(responses[trial.path], trial.old, trial.replacement, 1)
			}
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture-restore-reader" || r.URL.RawQuery != "" {
					t.Error("restore hold observation used an unexpected request")
					http.Error(w, "refused", http.StatusForbidden)
					return
				}
				body, ok := responses[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_, _ = fmt.Fprint(w, body)
			}))
			t.Cleanup(relay.Close)
			hold := customerRestoreHold{binding: binding, base: relay.URL, token: "fixture-restore-reader", client: relay.Client()}
			if got := hold.active(t.Context()); got != (trial.path == "") {
				t.Fatalf("restore hold active = %t", got)
			}
		})
	}
}

func restoreFixtureObject(api, kind, namespace, name, uid string, generation int, extra string) string {
	return fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"metadata":{"namespace":%q,"name":%q,"uid":%q,"generation":%d,"labels":{"platform.devantler.tech/restore-proof-run":"1234"}}%s}`,
		api, kind, namespace, name, uid, generation, extra)
}

func restoreFixtureService(namespace, name string, service customerRestoreService, selector string, port int, owner string) string {
	spec := fmt.Sprintf(`,"spec":{"type":"ClusterIP","clusterIP":"10.0.0.10","selector":%s,"ports":[{"port":%d,"protocol":"TCP"}]}`, selector, port)
	metadata := fmt.Sprintf(`"metadata":{"resourceVersion":%q,`, service.ResourceVersion)
	if owner != "" {
		metadata += fmt.Sprintf(`"ownerReferences":[{"apiVersion":"postgresql.cnpg.io/v1","kind":"Cluster","name":"portal-restore","uid":%q,"controller":true}],`, owner)
	}
	return strings.Replace(restoreFixtureObject("v1", "Service", namespace, name, service.UID, 0, spec), `"metadata":{`, metadata, 1)
}

func TestCustomerRestorePolicyRequiresIsolationFromBothProductionServices(t *testing.T) {
	for _, trial := range []struct {
		name string
		spec string
	}{
		{"missing egress deny", `{` + restorePolicyIngress + `}`},
		{"portal only", `{"egressDeny":[{"toEndpoints":[` + restoreDenyPortal + `]}],` + restorePolicyIngress + `}`},
		{"identity only", `{"egressDeny":[{"toEndpoints":[` + restoreDenyIdentity + `]}],` + restorePolicyIngress + `}`},
		{"single identity pod", strings.Replace(restorePolicyFixture, `:"customer-identity"}`, `:"customer-identity","k8s:app":"one-pod"}`, 1)},
		{"one port only", strings.Replace(restorePolicyFixture, `]}],`+restorePolicyIngress, `],"toPorts":[{"ports":[{"port":"443","protocol":"TCP"}]}]}],`+restorePolicyIngress, 1)},
	} {
		t.Run(trial.name, func(t *testing.T) {
			digest := sha256.Sum256([]byte(trial.spec))
			if isolatesCustomerRestore([]byte(trial.spec), hex.EncodeToString(digest[:])) {
				t.Fatal("insufficient production isolation was accepted")
			}
		})
	}
}
