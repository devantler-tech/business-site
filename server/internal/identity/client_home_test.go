package identity

// cspell:words følge

import (
	"net/http"
	"strings"
	"testing"
)

// The contact-maintenance inventory compares the current home with an
// independently specified main while retaining its historical task references.
const clientHomeMainExpectation = `<main id="main"><div class="client-home">
  <h1>@TITLE@</h1>
  <p class="client-workspace">@WORKSPACE@ <strong>fictional-client</strong></p>
  @REQUESTS@<p>@BOUNDARY@</p>
  <div class="portal-account-actions">
    <a class="back" href="@PUBLIC_HOME@">@BACK@</a>
    <form method="post" action="/portal/logout?lang=@LANG@">
      <input type="hidden" name="csrf_token" value="fictional-csrf">
      <button type="submit">@LOGOUT@</button>
    </form>
  </div>
</div></main>`

func ordinaryClientHomeExpectation(lang string, requests bool) string {
	words := []string{
		"@TITLE@", "Your client portal", "@WORKSPACE@", "Workspace",
		"@BOUNDARY@", "Ordering and payments are not available yet.",
		"@PUBLIC_HOME@", "/", "@BACK@", "Back to the website", "@LOGOUT@", "Sign out",
	}
	requestTitle := "New request"
	guidance := "Tell us about your project. You can follow it under Requests."
	if lang == "da" {
		words = []string{
			"@TITLE@", "Din kundeportal", "@WORKSPACE@", "Arbejdsområde",
			"@BOUNDARY@", "Bestilling og betaling er endnu ikke tilgængelig.",
			"@PUBLIC_HOME@", "/da/", "@BACK@", "Tilbage til hjemmesiden", "@LOGOUT@", "Log ud",
		}
		requestTitle = "Ny forespørgsel"
		guidance = "Fortæl os om dit projekt. Du kan følge det under Forespørgsler."
	}
	request := ""
	if requests {
		request = `<p>` + guidance + `</p>
  <p><a class="button" href="/portal/requests/new?lang=` + lang + `">` + requestTitle + `</a></p>
  `
	}
	return strings.NewReplacer(append(words, "@LANG@", lang, "@REQUESTS@", request)...).Replace(clientHomeMainExpectation)
}

func TestClientHomePutsAvailableTasksBeforeAccountActions(t *testing.T) {
	b := newBrowserFixture(t)
	b.atRoot()
	b.as(customerSubject)
	b.invite(customerSubject, "spruce-design", "client")
	callback := b.startAt("/sign-in?lang=en")
	if status, _, _ := b.request(http.MethodGet, callback, nil, ""); status != http.StatusSeeOther {
		t.Fatal("the fictional customer could not sign in")
	}
	flags := []string{"portal-identity", "portal-requests", "portal-appointment-history"}
	setFixturePortalFlags(t, b, flags, []any{true, false, false})
	status, page, _ := b.request(http.MethodGet, "/?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, `href="/contact?lang=en"`) ||
		strings.Contains(page, `href="/requests?lang=en"`) || strings.Contains(page, `href="/appointments?lang=en"`) {
		t.Fatal("the home page did not keep contact available by itself")
	}

	setFixturePortalFlags(t, b, flags, []any{true, true, true})
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			status, page, _ := b.request(http.MethodGet, "/?lang="+lang, nil, "")
			if status != http.StatusOK || !strings.Contains(page, "spruce-design") || !csrfInput.MatchString(page) {
				t.Fatal("workspace or protected sign-out is missing")
			}
			if !strings.Contains(page, `href="/requests/new?lang=`+lang+`"`) ||
				strings.Count(page, `href="/contact?lang=`+lang+`"`) != 1 {
				t.Fatal("home did not show a direct request action and a single contact link")
			}
			last := -1
			for _, marker := range []string{
				`href="/requests?lang=` + lang + `"`, `href="/appointments?lang=` + lang + `"`,
				`href="/contact?lang=` + lang + `"`, `action="/logout?lang=` + lang + `"`,
			} {
				next := strings.Index(page, marker)
				if next <= last {
					t.Fatalf("task or account action is missing or out of order: %s", marker)
				}
				last = next
			}
		})
	}
}

func TestClientHomeDoesNotReleaseWorkspaceNameAfterRevocation(t *testing.T) {
	b := newBrowserFixture(t)
	b.as(customerSubject)
	b.finish(b.startInvited(customerSubject, "spruce-design", "client"))
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id)
 VALUES ('spruce-design') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES ('spruce-design','Private workshop')`); err != nil {
		t.Fatal(err)
	}
	status, page := requestAfterReadRevocation(t, b, "SELECT display_name FROM portal_workspace_settings", "/portal/", customerSubject)
	if status != http.StatusForbidden || strings.Contains(page, "Private workshop") {
		t.Fatal("a revoked customer could still read the workspace name")
	}
}

func TestClientHomeSaysOrderingIsClosedOnlyWhenItIs(t *testing.T) {
	b := billingFixture(t)
	flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-order-intake-paused")
	closed := map[string]string{"en": "Ordering and payments are not available yet.", "da": "Bestilling og betaling er endnu ikke tilgængelig."}
	paused := map[string]string{"en": "New orders are paused.", "da": "Bestilling er sat på pause."}
	for name, trial := range map[string]struct {
		invoice, paused any
		closed, held    bool
	}{
		"open":        {true, false, false, false},
		"no payments": {false, false, true, false},
		"paused":      {true, true, false, true},
	} {
		setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, trial.invoice, false, trial.paused})
		for lang, sentence := range closed {
			page := mustPage(t, b, "/portal/?lang="+lang)
			if strings.Contains(page, sentence) != trial.closed || strings.Contains(page, paused[lang]) != trial.held {
				t.Errorf("%s in %s: the sentence is shown when it should not be, or missing", name, lang)
			}
		}
	}
}
