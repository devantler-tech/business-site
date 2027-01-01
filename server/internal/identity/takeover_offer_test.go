package identity

// cspell:words overtag kører engangsprisen mellem lille overtagelse ændrer bygges startes sikkerhedshuller

import (
	"net/http"
	"net/url"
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
	for index, trial := range []struct {
		size, product, title, fact, price string
		guide, work                       [2]string
	}{
		{
			size: "small", product: "website", title: "Museum opening hours",
			fact: "One static site builds and passes its tests. It has no database.", price: "1500",
			guide: [2]string{"It builds and starts at once", "Det kan bygges og startes med det samme"},
			work:  [2]string{"set up to be built, started and monitored", "gjort klar til at blive bygget, startet og overvåget"},
		},
		{
			size: "medium", product: "app", title: "Workshop booking",
			fact: "One tested application has a database with working backups.", price: "4000",
			guide: [2]string{"It has a database", "Det har en database"},
			work:  [2]string{"Your data moved, and known security faults", "Dine data flyttet, og kendte sikkerhedshuller"},
		},
		{
			size: "large", product: "service", title: "Library inventory sync",
			fact: "Several services share a data store that needs a backup solution.", price: "9000",
			guide: [2]string{"It has several parts", "Det har flere dele"},
			work: [2]string{
				"the parts that can’t be tested or backed up today rebuilt first",
				"de dele, der ikke kan testes eller tages backup af i dag",
			},
		},
	} {
		t.Run(trial.size, func(t *testing.T) {
			id := strings.Repeat(string(rune('B'+index)), 26)
			fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
				VALUES($1,'private-client-key',$1,$2,$3,$4)`, id, trial.product, trial.title, trial.fact)
			path := "/portal/operator/requests/" + id
			for i, lang := range []string{"en", "da"} {
				base := path + "?lang=" + lang
				choice := "&draft=takeover-" + trial.size
				page := html.UnescapeString(mustPage(t, b, base))
				agreement := [2]string{"you agree that I change the project’s code", "siger du ja til, at jeg ændrer projektets kode"}[i]
				if strings.Contains(page, agreement) {
					t.Errorf("the %s editor loaded a takeover draft before the operator chose the size", lang)
				}
				for _, want := range []string{trial.fact, trial.guide[i], choice + "#offer-editor-title"} {
					if !strings.Contains(page, want) {
						t.Errorf("the %s operator page lacks %q", lang, want)
					}
				}

				standard, ok := generatedProposal(trial.product, trial.title, lang, false)
				if !ok {
					t.Fatalf("no published offering for %s", trial.product)
				}
				assertTakeoverRehearsal(t, b, base+choice, map[string]string{
					"one_time_dkk": trial.price, "monthly_dkk": strconv.FormatInt(standard.MonthlyDKK(), 10),
				}, map[string]string{
					"scope": trial.title, "deliverables": trial.work[i], "one_time_terms": agreement,
				})
			}
		})
	}
}

func assertTakeoverRehearsal(t *testing.T, b *browserFixture, path string, equal, contains map[string]string) {
	t.Helper()
	for attempt := 1; attempt <= 2; attempt++ {
		values := takeoverEditorValues(t, mustPage(t, b, path))
		for field, want := range equal {
			if got := values.Get(field); got != want {
				t.Errorf("%s on open %d has %s %q, want %q", path, attempt, field, got, want)
			}
		}
		for field, want := range contains {
			if !strings.Contains(values.Get(field), want) {
				t.Errorf("%s on open %d lacks %q in %s", path, attempt, want, field)
			}
		}
	}
}

func takeoverEditorValues(t *testing.T, page string) url.Values {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range serviceQuoteElements(doc, "form") {
		if serviceQuoteAttr(form, "aria-labelledby") == "offer-editor-title" {
			return serviceQuoteFormValues(form)
		}
	}
	t.Fatal("operator page has no takeover offer editor")
	return nil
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
