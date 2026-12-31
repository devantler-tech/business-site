package identity

import (
	"strings"
	"testing"
)

func TestPortalMenuAndPayments(t *testing.T) {
	b := newBrowserFixture(t)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-appointment-history"}, []any{true, true, true})
	b.as(customerSubject)
	b.invite(customerSubject, "spruce-design", "client")
	callback := b.startAt("/portal/sign-in?lang=en")
	if status, _, _ := b.request("GET", callback, nil, ""); status != 303 {
		t.Fatal(status)
	}
	for _, lang := range []string{"en", "da"} {
		for _, route := range []string{"/", "/contact", "/appointments", "/requests", "/requests/new", "/requests?view=payments&"} {
			path := "/portal" + route + "?lang=" + lang
			path = strings.Replace(path, "&?", "&", 1)
			status, body, _ := b.request("GET", path, nil, "")
			if status != 200 {
				t.Fatalf("%s: %d", path, status)
			}
			checkWorkspaceMenu(t, body, lang, false)
			if strings.Contains(route, "view=payments") {
				if !strings.Contains(body, `view=payments" aria-current="page"`) || !strings.Contains(body, `view=payments" lang="`) || strings.Contains(body, `class="request-history-row"`) {
					t.Error("the empty payments page must keep its place and language switch")
				}
			}
		}
	}
}

func checkWorkspaceMenu(t *testing.T, body, lang string, operator bool) {
	t.Helper()
	links := []string{"Home", "Projects", "Payments", "Meetings", "Account"}
	if operator {
		links = []string{"Overview", "Projects", "Customers", "Meetings", "More"}
	}
	if lang == "da" {
		links = []string{"Hjem", "Projekter", "Betalinger", "Møder", "Konto"}
		if operator {
			links = []string{"Oversigt", "Projekter", "Kunder", "Møder", "Mere"}
		}
	}
	if strings.Count(body, `class="workspace-toggle"`) != 1 || !strings.Contains(body, `aria-controls="workspace-menu">Menu</summary>`) {
		t.Error("missing native phone menu")
	}
	_, nav, found := strings.Cut(body, `id="workspace-menu"`)
	nav, _, _ = strings.Cut(nav, "</nav>")
	if !found || !strings.Contains(nav, "/logout?lang=") {
		t.Error("menu missing sign out")
	}
	for _, label := range links {
		_, nav, found = strings.Cut(nav, ">"+label+"<")
		if !found {
			t.Fatalf("missing menu item %q or wrong order", label)
		}
	}
}

func TestPaymentsDuringPauses(t *testing.T) {
	b, _, _ := danishOrderFixture(t)
	for _, state := range []struct{ sharing, acceptance bool }{{true, false}, {false, true}, {true, true}} {
		// Payment collection stays off. Existing orders only need the receipt gates.
		acceptanceFlags(t, b, true, true, true, true, state.sharing, state.acceptance)
		available := state.sharing && state.acceptance
		for lang, notice := range map[string]string{
			"en": "You can’t see payments right now. Try again later.",
			"da": "Du kan ikke se betalinger lige nu. Prøv igen senere.",
		} {
			list := mustPage(t, b, "/portal/requests?view=payments&lang="+lang)
			order := receipt(t, b, lang)
			if strings.Contains(list, proposalRequestID+"?lang="+lang+"#order-payment") != available ||
				strings.Contains(list, notice) == available || strings.Contains(order, notice) == available ||
				strings.Count(order, `id="order-payment"`) != 1 ||
				strings.Contains(order, orderFactsWordings[lang].invoiceReceipt) != available {
				t.Errorf("%s payment list and receipt disagree for %+v", lang, state)
			}
		}
	}
}
