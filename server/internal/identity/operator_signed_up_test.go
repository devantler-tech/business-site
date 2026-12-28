package identity

// cspell:words Oprettet kunden

import (
	"net/http"
	"strings"
	"testing"
)

func TestOperatorSeesWhichCustomersSignedUpThemselves(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	b.invite("invited-customer", "client-a", "client")
	const directory = "/portal/operator/customers?lang="
	page := func(query string) string {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, directory+query, nil, "")
		if status != http.StatusOK {
			t.Fatalf("%s: %d", query, status)
		}
		return body
	}
	// Nobody needs the choice before the first customer signs up.
	if body := page("en"); strings.Contains(body, `name="origin"`) || strings.Contains(body, "Opened by the customer") {
		t.Fatal("the page talks about sign-ups without having any")
	}
	markSignedUp(t, "ws-signed-up")
	fixtureExec(t, migrationDB(t), `UPDATE portal_workspace_settings SET signed_up_at='2026-12-31 23:30:00+00' WHERE workspace_id='ws-signed-up'`)
	const day = `<time datetime="2027-01-01">2027-01-01</time>` // In Copenhagen.
	for lang, label := range map[string]string{"en": "Opened by the customer ", "da": "Oprettet af kunden "} {
		if body := page(lang); strings.Count(body, label+day) != 1 || !strings.Contains(body, `name="origin"`) {
			t.Errorf("%s: the list doesn't mark exactly the customer who signed up", lang)
		}
	}
	const invited, signedUp = "workspace=client-a\"", "workspace=ws-signed-up\""
	for query, want := range map[string][2]bool{
		"en":                            {true, true},
		"en&origin=signed-up":           {false, true},
		"en&origin=invited":             {true, false},
		"en&origin=invited&q=nobody":    {false, false},
		"en&origin=signed-up&q=example": {false, true},
	} {
		if body := page(query); strings.Contains(body, invited) != want[0] || strings.Contains(body, signedUp) != want[1] {
			t.Errorf("%s shows the wrong workspaces", query)
		}
	}
	if body := page("en&workspace=ws-signed-up"); !strings.Contains(body, "without an invitation on "+day) {
		t.Error("the workspace doesn't say when the customer opened it")
	}
	if body := page("en&workspace=client-a"); strings.Contains(body, "without an invitation") {
		t.Error("an invited customer's workspace says that they signed up")
	}
	for _, query := range []string{"en&origin=other", "en&origin=invited&workspace=client-a", "en&origin=invited&view=closed"} {
		if status, _, _ := b.request(http.MethodGet, directory+query, nil, ""); status != http.StatusBadRequest {
			t.Errorf("%s: %d", query, status)
		}
	}
}
