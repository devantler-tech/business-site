package zitadel

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestGuardRequiresProviderIDsForNewCustomerAccounts(t *testing.T) {
	const stable = "/zitadel.user.v2.UserService/"
	const beta = "/zitadel.user.v2beta.UserService/"
	const schema = "/zitadel.resources.user.v3alpha.ZITADELUsers/CreateUser"
	const legacyMachine = "/zitadel.management.v1.ManagementService/AddMachineUser"
	reader := directoryFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("account creation unexpectedly required a provider lookup")
		w.WriteHeader(http.StatusBadGateway)
	})
	guard, err := NewGrantGuard(reader, "fixture-instance", guardFixtureKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, org, request string
		status                     int
	}{
		{"stable invitation", stable + "AddHumanUser", "customers", `{"username":"fixture-customer"}`, 204},
		{"stable explicit ID", stable + "AddHumanUser", "customers", `{"userId":"chosen-account","organization":{"orgId":"other"}}`, 403},
		{"beta explicit ID", beta + "AddHumanUser", "customers", `{"userId":"chosen-account"}`, 403},
		{"unrelated legacy operator", stable + "AddHumanUser", "operators", `{"userId":"fixture-operator"}`, 204},
		{"unbound legacy organization", stable + "AddHumanUser", "", `{"userId":"chosen-account"}`, 403},
		{"generated user ID", stable + "CreateUser", "operators", `{"organizationId":"customers","human":{}}`, 204},
		{"generated service account ID", stable + "CreateUser", "customers", `{"organizationId":"customers","machine":{}}`, 204},
		{"explicit customer service account ID", stable + "CreateUser", "operators", `{"organizationId":"customers","userId":"chosen-account","machine":{}}`, 403},
		{"generated legacy service account ID", legacyMachine, "customers", `{"userName":"fixture-service"}`, 204},
		{"explicit legacy customer service account ID", legacyMachine, "customers", `{"userId":"chosen-account"}`, 403},
		{"explicit unrelated legacy service account ID", legacyMachine, "operators", `{"userId":"fixture-service"}`, 204},
		{"unbound legacy service organization", legacyMachine, "", `{"userId":"chosen-account"}`, 403},
		{"explicit unrelated user ID", stable + "CreateUser", "operators", `{"organizationId":"operators","userId":"fixture-operator","human":{}}`, 204},
		{"unbound current organization", stable + "CreateUser", "operators", `{"userId":"chosen-account","human":{}}`, 403},
		{"generated schema user ID", schema, "customers", `{"organization":{"orgId":"customers"},"user":{"schemaId":"fixture"}}`, 204},
		{"explicit schema user ID", schema, "operators", `{"organization":{"orgId":"customers"},"user":{"userId":"chosen-account"}}`, 403},
		{"schema signed organization fallback", schema, "customers", `{"organization":{"orgDomain":"other.example.test"},"user":{"userId":"chosen-account"}}`, 403},
		{"unrelated schema user ID", schema, "customers", `{"organization":{"orgId":"operators"},"user":{"userId":"fixture-operator"}}`, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"instanceID": "fixture-instance", "userID": "fixture-operator", "orgID": tc.org,
				"fullMethod": tc.method, "request": json.RawMessage(tc.request),
			})
			if err != nil {
				t.Fatal(err)
			}
			payload := string(body)
			if got := callGrantGuard(guard, payload, signGrantPayload(time.Now(), payload)); got != tc.status {
				t.Fatalf("guard returned %d, want %d", got, tc.status)
			}
		})
	}
}
