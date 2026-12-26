package runtimeapp

import (
	"maps"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestRetentionCheckSettings(t *testing.T) {
	settings, err := parsePortalSettings([]byte(`PORTAL_DATABASE_URL=fixture
PORTAL_OIDC_ISSUER=` + customeridentity.PortalIssuer + `
PORTAL_OPERATOR_SUBJECTS=fictional
PORTAL_ZITADEL_URL=https://directory.example.invalid
PORTAL_ZITADEL_ORG_ID=fictional
PORTAL_ZITADEL_TOKEN_PROJECTION_FILE=/reader
PORTAL_RETENTION_CONTROL_ID=control
`))
	if err != nil || !retentionSettings(settings) {
		t.Fatal("incomplete test settings")
	}
	for key := range settings {
		partial := maps.Clone(settings)
		delete(partial, key)
		if retentionSettings(partial) {
			t.Fatal("partial projection accepted")
		}
	}
	settings["PORTAL_OIDC_ISSUER"] += "/"
	if retentionSettings(settings) {
		t.Fatal("different issuer accepted")
	}
	settings["PORTAL_OIDC_ISSUER"] = customeridentity.PortalIssuer
	settings["PORTAL_ACCOUNT_REMOVAL_WRITER_PROJECTION_FILE"] = "/private"
	if retentionSettings(settings) {
		t.Fatal("writer accepted")
	}
	if got, err := CheckCustomerRetention(t.Context(), "private"); err != ErrCustomerRetention || got != (identity.CustomerRetention{}) {
		t.Fatal("unconfined projection accepted")
	}
}
