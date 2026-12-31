package identity

// cspell:words overtag kører engangsprisen mellem lille overtagelse ændrer

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func takeoverFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-delivery-window", "portal-hosting-intake"),
		[]any{true, true, true, true, true, true, true, on})
}

func TestTakeoverOffersFitTheStoredOffer(t *testing.T) {
	prices := map[string]int64{"small": 150000, "medium": 400000, "large": 900000}
	for _, offering := range offerings.Offerings {
		request := projectRequest{Product: offering.ID, Title: strings.Repeat("ø", 120)}
		for id, price := range prices {
			for _, lang := range []string{"en", "da"} {
				draft, ok := takeoverProposal(request, id, lang, true)
				if !ok || draft.OneTimeMinor != price || draft.MonthlyMinor != offering.MonthlyDKK*100 || draft.AlreadyRuns() || draft.CataloguePriceKey != "" {
					t.Fatalf("%s %s %s: %+v", offering.ID, id, lang, draft)
				}
				if !validRequestText(draft.Scope, 1200, true) || !validRequestText(draft.Deliverables, 1200, true) || !validRequestText(draft.OneTimeTerms, 600, true) {
					t.Errorf("%s %s %s doesn't fit the stored offer", offering.ID, id, lang)
				}
			}
		}
	}
	for _, unknown := range []struct{ product, size string }{{"website", "huge"}, {"website", ""}, {"other", "small"}} {
		if _, ok := takeoverProposal(projectRequest{Product: unknown.product, Title: "x"}, unknown.size, "en", true); ok {
			t.Errorf("%+v got a price", unknown)
		}
	}
}

func TestTheOperatorStartsAnOfferFromTheTakeoverSize(t *testing.T) {
	b := proposalFixture(t)
	takeoverFlags(t, b, false)
	for _, draft := range []string{"", "&draft=takeover-small"} {
		if page := mustPage(t, b, progressOperatorPath+"?lang=en"+draft); strings.Contains(page, "takeover-") || strings.Contains(page, "Takeover and hosting") {
			t.Fatal("the sizes show while customers can't hand in a project")
		}
	}
	takeoverFlags(t, b, true)
	for _, trial := range []struct{ lang, size, price, agree string }{
		{"en", "small", "1500", "you agree that I change the project’s code"},
		{"da", "medium", "4000", "siger du ja til, at jeg ændrer projektets kode"},
		{"en", "large", "9000", "you agree that I change the project’s code"},
	} {
		page := html.UnescapeString(mustPage(t, b, progressOperatorPath+"?lang="+trial.lang))
		if link := "draft=takeover-" + trial.size + "#offer-editor-title"; !strings.Contains(page, link) || strings.Contains(page, trial.agree) {
			t.Errorf("the %s editor doesn't start from a new project with a way to the size %s", trial.lang, trial.size)
		}
		page = html.UnescapeString(mustPage(t, b, progressOperatorPath+"?draft=takeover-"+trial.size+"&lang="+trial.lang))
		for _, want := range []string{trial.agree, `step="1" value="` + trial.price + `"`, offerings.HostingEnd[trial.lang]} {
			if !strings.Contains(page, want) {
				t.Errorf("the %s draft for %s lacks %q", trial.lang, trial.size, want)
			}
		}
	}
}

func TestACustomerAcceptsATakeoverOffer(t *testing.T) {
	b := proposalFixture(t)
	takeoverFlags(t, b, true)
	draft, ok := takeoverProposal(projectRequest{Product: "app", Title: "Fictional takeover"}, "medium", "en", false)
	if !ok {
		t.Fatal("no draft for a takeover")
	}
	form := proposalForm(t, b)
	for name, value := range map[string]string{
		"scope": draft.Scope, "deliverables": draft.Deliverables, "one_time_dkk": strconv.FormatInt(draft.OneTimeDKK(), 10),
		"one_time_terms": draft.OneTimeTerms, "monthly_terms": draft.MonthlyTerms, "service_kind": "software", "delivery_days": "21",
	} {
		form.Set(name, value)
	}
	saveFixtureProposal(t, b, form)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	page := html.UnescapeString(mustPage(t, b, runningCustomerPath+"?lang=en"))
	for _, want := range []string{"Takeover and hosting: Fictional takeover", "you agree that I change the project’s code"} {
		if !strings.Contains(page, want) {
			t.Errorf("the customer's offer lacks %q", want)
		}
	}
	review := workNativeForm(t, page, "proposal-review")
	status, body, _ := b.request(http.MethodPost, runningCustomerPath+"/proposal-review", review, b.site.URL)
	if status != http.StatusOK {
		t.Fatalf("the offer's review returned %d", status)
	}
	accepted := workNativeForm(t, body, "proposal-acceptance")
	if status, _, _ := b.request(http.MethodPost, runningCustomerPath+"/proposal-acceptance", accepted, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("accepting the offer returned %d", status)
	}
}
