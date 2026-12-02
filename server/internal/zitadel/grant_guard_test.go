package zitadel

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const guardFixtureKey = "fictional-signed-grant-guard-test-key"

func TestGrantGuardBindsSignatureInstanceAndRequest(t *testing.T) {
	reads := 0
	reader := directoryFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		w.WriteHeader(http.StatusBadGateway)
	})
	guard, err := NewGrantGuard(reader, "fixture-instance", guardFixtureKey)
	if err != nil {
		t.Fatal(err)
	}
	const method = "/zitadel.management.v1.ManagementService/AddOrgMember"
	const target = `{"userId":"fixture-customer"}`
	now := time.Now().Truncate(time.Second)
	body := grantPayload("fixture-instance", "fixture-operator", method, target)
	sign := func(payload string) string { return signGrantPayload(now, payload) }
	otherInstance := grantPayload("other-instance", "fixture-operator", method, target)
	badMethod := grantPayload("fixture-instance", "fixture-operator", "/unknown.Service/Change", target)
	for _, tc := range []struct {
		name, request, signature string
		status                   int
	}{
		{"missing signature", body, "", http.StatusUnauthorized},
		{"wrong payload", body, sign(body + " "), http.StatusUnauthorized},
		{"duplicate timestamp", body, sign(body) + ",t=" + strconv.FormatInt(now.Unix(), 10), http.StatusUnauthorized},
		{"stale", body, signGrantPayload(now.Add(-time.Minute), body), http.StatusUnauthorized},
		{"future", body, signGrantPayload(now.Add(time.Minute), body), http.StatusUnauthorized},
		{"other instance", otherInstance, sign(otherInstance), http.StatusForbidden},
		{"unknown method", badMethod, sign(badMethod), http.StatusForbidden},
		{"response callback", body[:len(body)-1] + `,"response":{}}`, sign(body[:len(body)-1] + `,"response":{}}`), http.StatusForbidden},
		{"invalid body", `[]`, sign(`[]`), http.StatusForbidden},
		{"oversized body", strings.Repeat(" ", 65<<10), "", http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := callGrantGuard(guard, tc.request, tc.signature); got != tc.status {
				t.Fatalf("guard returned %d, want %d", got, tc.status)
			}
		})
	}
	if reads != 0 {
		t.Fatalf("unverified callbacks used the provider reader %d times", reads)
	}
}

func TestGrantGuardVerifiesRecipientBeforeAssignment(t *testing.T) {
	const customer = `{"userId":"fixture-customer"}`
	const operator = `{"userId":"fixture-operator"}`
	const machine = `{"userId":"fixture-machine"}`
	for _, tc := range []struct {
		name, method, actor, request string
		status                       int
	}{
		{"new organization member", "/zitadel.management.v1.ManagementService/AddOrgMember", "", customer, 403},
		{"updated organization member", "/zitadel.management.v1.ManagementService/UpdateOrgMember", "", customer, 403},
		{"new project grant member", "/zitadel.management.v1.ManagementService/AddProjectGrantMember", "", customer, 403},
		{"updated project grant member", "/zitadel.management.v1.ManagementService/UpdateProjectGrantMember", "", customer, 403},
		{"new instance member", "/zitadel.admin.v1.AdminService/AddIAMMember", "", customer, 403},
		{"updated instance member", "/zitadel.admin.v1.AdminService/UpdateIAMMember", "", customer, 403},
		{"new project member", "/zitadel.management.v1.ManagementService/AddProjectMember", "", customer, 403},
		{"updated project member", "/zitadel.management.v1.ManagementService/UpdateProjectMember", "", customer, 403},
		{"new user grant", "/zitadel.management.v1.ManagementService/AddUserGrant", "", customer, 403},
		{"updated legacy grant", "/zitadel.management.v1.ManagementService/UpdateUserGrant", "", `{"grantId":"customer-authorization","userId":"fixture-customer"}`, 403},
		{"legacy grant activation", "/zitadel.management.v1.ManagementService/ReactivateUserGrant", "", `{"grantId":"customer-authorization","userId":"fixture-customer"}`, 403},
		{"new stable administrator", "/zitadel.internal_permission.v2.InternalPermissionService/CreateAdministrator", "", customer, 403},
		{"updated stable administrator", "/zitadel.internal_permission.v2.InternalPermissionService/UpdateAdministrator", "", customer, 403},
		{"new beta administrator", "/zitadel.internal_permission.v2beta.InternalPermissionService/CreateAdministrator", "", customer, 403},
		{"updated beta administrator", "/zitadel.internal_permission.v2beta.InternalPermissionService/UpdateAdministrator", "", customer, 403},
		{"new stable authorization", "/zitadel.authorization.v2.AuthorizationService/CreateAuthorization", "", customer, 403},
		{"new beta authorization", "/zitadel.authorization.v2beta.AuthorizationService/CreateAuthorization", "", customer, 403},
		{"stable authorization update", "/zitadel.authorization.v2.AuthorizationService/UpdateAuthorization", "", `{"id":"customer-authorization"}`, 403},
		{"beta authorization update", "/zitadel.authorization.v2beta.AuthorizationService/UpdateAuthorization", "", `{"id":"customer-authorization"}`, 403},
		{"stable authorization activation", "/zitadel.authorization.v2.AuthorizationService/ActivateAuthorization", "", `{"id":"customer-authorization"}`, 403},
		{"beta authorization activation", "/zitadel.authorization.v2beta.AuthorizationService/ActivateAuthorization", "", `{"id":"customer-authorization"}`, 403},
		{"legacy organization creator", "/zitadel.management.v1.ManagementService/AddOrg", "fixture-customer", `{}`, 403},
		{"legacy organization operator", "/zitadel.management.v1.ManagementService/AddOrg", "fixture-operator", `{}`, 204},
		{"existing stable organization admins", "/zitadel.org.v2.OrganizationService/AddOrganization", "", `{"admins":[` + operator + `,` + customer + `]}`, 403},
		{"existing beta organization admins", "/zitadel.org.v2beta.OrganizationService/CreateOrganization", "", `{"admins":[` + customer + `]}`, 403},
		{"new organization admin", "/zitadel.org.v2.OrganizationService/AddOrganization", "", `{"admins":[{"human":{}}]}`, 204},
		{"empty organization admin list", "/zitadel.org.v2.OrganizationService/AddOrganization", "", `{}`, 204},
		{"unknown organization admin type", "/zitadel.org.v2.OrganizationService/AddOrganization", "", `{"admins":[{}]}`, 403},
		{"bulk registry import", "/zitadel.admin.v1.AdminService/ImportData", "fixture-operator", `{}`, 403},
		{"unrelated human", "/zitadel.management.v1.ManagementService/AddOrgMember", "", operator, 204},
		{"customer machine provisioning", "/zitadel.management.v1.ManagementService/AddOrgMember", "", machine, 204},
		{"unrelated existing authorization", "/zitadel.authorization.v2.AuthorizationService/UpdateAuthorization", "", `{"id":"operator-authorization"}`, 204},
		{"legacy authorization mismatch", "/zitadel.management.v1.ManagementService/UpdateUserGrant", "", `{"grantId":"operator-authorization","userId":"fixture-customer"}`, 403},
		{"incomplete authorization read", "/zitadel.authorization.v2.AuthorizationService/UpdateAuthorization", "", `{"id":"incomplete-authorization"}`, 403},
		{"unknown recipient", "/zitadel.management.v1.ManagementService/AddOrgMember", "", `{"userId":"unknown"}`, 403},
		{"provider bound a different recipient", "/zitadel.management.v1.ManagementService/AddOrgMember", "", `{"userId":"mismatch"}`, 403},
		{"ambiguous account type", "/zitadel.management.v1.ManagementService/AddOrgMember", "", `{"userId":"ambiguous"}`, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard, err := NewGrantGuard(directoryFixture(t, grantGuardProviderFixture(t)), "fixture-instance", guardFixtureKey)
			if err != nil {
				t.Fatal(err)
			}
			actor := tc.actor
			if actor == "" {
				actor = "fixture-operator"
			}
			body := grantPayload("fixture-instance", actor, tc.method, tc.request)
			if got := callGrantGuard(guard, body, signGrantPayload(time.Now(), body)); got != tc.status {
				t.Fatalf("guard returned %d, want %d", got, tc.status)
			}
		})
	}
}

func grantGuardProviderFixture(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/zitadel.authorization.v2.AuthorizationService/ListAuthorizations" {
			serveGrantGuardAuthorization(t, w, r)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("guard attempted an unexpected provider method %s", r.Method)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v2/users/fixture-customer":
			_, _ = fmt.Fprint(w, `{"user":{"userId":"fixture-customer","details":{"resourceOwner":"customers"},"human":{}}}`)
		case "/v2/users/fixture-operator", "/v2/users/mismatch":
			_, _ = fmt.Fprint(w, `{"user":{"userId":"fixture-operator","details":{"resourceOwner":"operators"},"human":{}}}`)
		case "/v2/users/fixture-machine":
			_, _ = fmt.Fprint(w, `{"user":{"userId":"fixture-machine","details":{"resourceOwner":"customers"},"machine":{}}}`)
		case "/v2/users/ambiguous":
			_, _ = fmt.Fprint(w, `{"user":{"userId":"ambiguous","details":{"resourceOwner":"customers"},"human":{},"machine":{}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func serveGrantGuardAuthorization(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var q struct {
		Pagination struct{ Limit string } `json:"pagination"`
		Filters    []struct {
			AuthorizationIDs struct{ IDs []string } `json:"authorizationIds"`
		} `json:"filters"`
	}
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.Pagination.Limit != "2" || len(q.Filters) != 1 || len(q.Filters[0].AuthorizationIDs.IDs) != 1 {
		t.Error("authorization read did not bound and filter the exact identifier")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id := q.Filters[0].AuthorizationIDs.IDs[0]
	switch id {
	case "customer-authorization":
		_, _ = fmt.Fprint(w, `{"pagination":{"totalResult":"1"},"authorizations":[{"id":"customer-authorization","user":{"id":"fixture-customer"}}]}`)
	case "operator-authorization", "incomplete-authorization":
		total := "1"
		if id == "incomplete-authorization" {
			total = "2"
		}
		_, _ = fmt.Fprintf(w, `{"pagination":{"totalResult":%q},"authorizations":[{"id":%q,"user":{"id":"fixture-operator"}}]}`, total, id)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func grantPayload(instance, actor, method, request string) string {
	return fmt.Sprintf(`{"instanceID":%q,"userID":%q,"fullMethod":%q,"request":%s}`, instance, actor, method, request)
}

func signGrantPayload(ts time.Time, payload string) string {
	stamp := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(guardFixtureKey))
	_, _ = fmt.Fprintf(mac, "%s.%s", stamp, payload)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func callGrantGuard(guard http.Handler, body, signature string) int {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Zitadel-Signature", signature)
	w := httptest.NewRecorder()
	guard.ServeHTTP(w, r)
	return w.Code
}
