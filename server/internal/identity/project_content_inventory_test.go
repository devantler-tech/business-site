package identity

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const inventoryPath = progressOperatorPath + "/content-inventory"

func setInventoryFlag(t *testing.T, b *browserFixture, value any) {
	t.Helper()
	names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-content-inventory")
	values := make([]any, len(names))
	for i := range values {
		values[i] = true
	}
	values[len(values)-1] = value
	setFixturePortalFlags(t, b, names, values)
}

func TestParseProjectContentInventory(t *testing.T) {
	for _, tc := range []struct {
		form string
		ok   bool
	}{
		{form: "content=records&expected=0", ok: true},
		{form: "content=none&expected=2", ok: true},
		{form: "content=undecided&expected=3", ok: true},
		{form: "content=none"},
		{form: "content=none&expected=-1"},
		{form: "content=unknown&expected=0"},
		{form: "content=records&content=none&expected=0"},
		{form: "content=none&expected=0&client_id=other"},
	} {
		r := httptest.NewRequest(http.MethodPost, inventoryPath, strings.NewReader(tc.form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if _, ok := parseProjectContentInventory(r); ok != tc.ok {
			t.Errorf("%s was accepted=%t, want %t", tc.form, ok, tc.ok)
		}
	}
}

func TestOperatorRecordsHostedProjectContentInventory(t *testing.T) {
	b, customer := deliveredWithoutRepository(t)
	operator := b.client
	setInventoryFlag(t, b, true)
	if page := mustPage(t, b, progressOperatorPath+"?lang=en"); strings.Contains(page, "content-inventory") {
		t.Fatal("an operator can classify a project without a hosting entitlement")
	}

	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_hosting_entitlements(request_id,client_id)
	 SELECT id,client_id FROM portal_requests WHERE id=$1`, proposalRequestID)
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "content-inventory")
	if form.Get("content") != "undecided" || form.Get("expected") != "0" {
		t.Fatal("a new hosting entitlement did not start undecided")
	}
	form.Set("content", "records")
	b.client = customer
	own := url.Values{"csrf_token": {b.csrf(codeTokenPath)}, "lang": {"en"}, "content": {"records"}, "expected": {"0"}}
	if status, _, _ := b.request(http.MethodPost, inventoryPath, own, b.site.URL); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("the customer's inventory post returned %d", status)
	}
	b.client = operator
	setInventoryFlag(t, b, false)
	if status, _, _ := b.request(http.MethodPost, inventoryPath, form, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("the disabled inventory post returned %d", status)
	}
	setInventoryFlag(t, b, true)
	if status, _, _ := b.request(http.MethodPost, inventoryPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator's inventory post returned %d", status)
	}
	form.Set("content", "none")
	if status, _, _ := b.request(http.MethodPost, inventoryPath, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the stale inventory post returned %d", status)
	}
	correction := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "content-inventory")
	if correction.Get("content") != "records" || correction.Get("expected") == "0" {
		t.Fatal("the operator did not see the saved records status")
	}
	correction.Set("content", "none")
	if status, _, _ := b.request(http.MethodPost, inventoryPath, correction, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the inventory correction returned %d", status)
	}
	var history string
	if err := owner.QueryRow(t.Context(), `SELECT string_agg(status,',' ORDER BY revision) FROM portal_project_content_inventory
	 WHERE request_id=$1`, proposalRequestID).Scan(&history); err != nil || history != "records,none" {
		t.Fatalf("inventory history was %q: %v", history, err)
	}
}
