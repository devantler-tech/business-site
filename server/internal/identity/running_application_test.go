package identity

// cspell:words applikationen applikation tilbyd kører allerede hosting overtaget begynder

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const runningCustomerPath = "/portal/requests/" + proposalRequestID

// runningFlags are the settings of the real portal: a delivery time is required, and
// customers are invited to review a delivery.
func runningFlags(t *testing.T, b *browserFixture) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress",
		"portal-review-preferences", "portal-review-invitations", "portal-delivery-window"),
		[]any{true, true, true, true, true, true, true, true, true, true, true})
}

// runningOffer is the operator's form for an application that already runs.
func runningOffer(t *testing.T, b *browserFixture, lang string) url.Values {
	t.Helper()
	draft, ok := runningApplicationProposal(projectRequest{ID: proposalRequestID, Product: "app", Title: "Fictional proposal request"}, lang, false)
	if !ok {
		t.Fatal("no draft for an application that already runs")
	}
	form := proposalForm(t, b)
	for name, value := range map[string]string{
		"scope": draft.Scope, "deliverables": draft.Deliverables, "one_time_dkk": "0", "one_time_terms": draft.OneTimeTerms,
		"monthly_terms": draft.MonthlyTerms, "service_kind": "software", "already_runs": "yes", "lang": lang,
	} {
		form.Set(name, value)
	}
	return form
}

// acceptRunningApplication brings the offer to the customer's order form, and returns the
// form with the page around it.
func acceptRunningApplication(t *testing.T, b *browserFixture, lang string) (url.Values, string) {
	t.Helper()
	saveFixtureProposal(t, b, runningOffer(t, b, lang))
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	review := workNativeForm(t, mustPage(t, b, runningCustomerPath+"?lang="+lang), "proposal-review")
	status, body, _ := b.request(http.MethodPost, runningCustomerPath+"/proposal-review", review, b.site.URL)
	if status != http.StatusOK {
		t.Fatalf("the offer's review returned %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, runningCustomerPath+"/proposal-acceptance", workNativeForm(t, body, "proposal-acceptance"), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("accepting the offer returned %d", status)
	}
	insertFixtureClientContact(t, b)
	order, page := orderFormFields(t, b, lang)
	order.Set("collection", "invoice")
	return order, page
}

// orderRunningApplication orders the offer, and returns what the customer read on the
// page they ordered from.
func orderRunningApplication(t *testing.T, b *browserFixture, lang string) string {
	t.Helper()
	order, page := acceptRunningApplication(t, b, lang)
	if status, _, _ := b.request(http.MethodPost, runningCustomerPath+"/orders", order, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("ordering without a delivery time returned %d", status)
	}
	return page
}

func TestTheEditorDraftsAnOfferForARunningApplication(t *testing.T) {
	b := proposalFixture(t)
	runningFlags(t, b)
	for _, trial := range []struct{ lang, link, scope string }{
		{"en", "Does the application already run? Offer only hosting", "Your application already runs."},
		{"da", "Kører applikationen allerede? Tilbyd kun hosting", "Din applikation kører allerede."},
	} {
		if page := mustPage(t, b, progressOperatorPath+"?lang="+trial.lang); !strings.Contains(page, trial.link) || strings.Contains(page, trial.scope) {
			t.Errorf("the %s editor does not start from new work with a way to the other offer", trial.lang)
		}
		page := html.UnescapeString(mustPage(t, b, progressOperatorPath+"?draft=running&lang="+trial.lang))
		for _, want := range []string{trial.scope, `step="1" value="0"`, `name="already_runs" checked`, offerings.HostingEnd[trial.lang]} {
			if !strings.Contains(page, want) {
				t.Errorf("the %s draft lacks %q", trial.lang, want)
			}
		}
	}
}

func TestARunningApplicationIsOrderedAndTakenOverWithoutADelivery(t *testing.T) {
	for _, trial := range []struct{ lang, start, takenOver, feedback, record string }{
		{"en", "Your application already runs, so hosting and maintenance start right away.", "Taken over by Devantler Tech", "Give feedback on the delivery", "Record as taken over"},
		{"da", "Din applikation kører allerede, så hosting og vedligeholdelse begynder med det samme.", "Overtaget af Devantler Tech", "Giv feedback på leveringen", "Registrer som overtaget"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := proposalFixture(t)
			runningFlags(t, b)
			confirmationFixture(t, b)
			checkout := orderRunningApplication(t, b, trial.lang)
			if !strings.Contains(checkout, trial.start) || strings.Contains(checkout, `id="order-delivery-window"`) {
				t.Error("the order form speaks of a new project")
			}
			for _, discount := range []string{"Normal price", "Normalpris"} {
				if strings.Contains(checkout, discount) {
					t.Error("the order form shows a discount on work that nobody does")
				}
			}

			b.signOut()
			triageSignIn(t, b, "running-operator", "operator-workspace", "operator")
			m := mailFixture(t, b)
			page := mustPage(t, b, progressOperatorPath+"?lang="+trial.lang)
			if !strings.Contains(page, trial.record) || strings.Contains(page, `id="handoff-outcome"`) {
				t.Fatal("the operator is asked what was delivered")
			}
			form := workNativeForm(t, page, "closeout")
			form.Set("delivery_evidence", "Took over the fictional application.")
			postProgressAction(t, b, "closeout", form)
			if sent := progressMails(t, b, m); len(sent) != 0 {
				t.Errorf("the customer was emailed about a delivery: %+v", sent)
			}
			var invited int
			if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&invited); err != nil || invited != 0 {
				t.Errorf("%d customers are asked to review a delivery: %v", invited, err)
			}

			b.signOut()
			b.as("consent-client")
			b.finish(b.start())
			page = mustPage(t, b, runningCustomerPath+"?lang="+trial.lang)
			if !strings.Contains(page, trial.takenOver) || strings.Contains(page, trial.feedback) {
				t.Error("the customer's page speaks of a delivery")
			}
		})
	}
}

func TestATakeoverOffersNoNewWorkBesideIt(t *testing.T) {
	b := proposalFixture(t)
	runningFlags(t, b)
	confirmationFixture(t, b)
	order, _ := acceptRunningApplication(t, b, "en")
	page := mustPage(t, b, runningCustomerPath+"?lang=en&edit-addons=1")
	if !strings.Contains(page, `name="addon" value="email"`) || strings.Contains(page, `name="addon" value="language"`) {
		t.Error("the order form offers new work, or lost the monthly add-ons")
	}
	work, known := findAddon("language")
	if !known {
		t.Fatal("the catalogue lost its one-time add-on")
	}
	price := orderAddon{ID: work.ID, Kind: work.Kind, Quantity: 1, UnitMinor: work.Price * 100}
	order.Set("addon", price.Value())
	if status, _, _ := b.request(http.MethodPost, runningCustomerPath+"/orders", order, b.site.URL); status == http.StatusSeeOther {
		t.Error("new work was ordered without a delivery time")
	}
	var orders int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 0 {
		t.Errorf("%d orders were recorded: %v", orders, err)
	}
	page = mustPage(t, b, runningCustomerPath+"?lang=en&addon=language")
	if !strings.Contains(page, "That combination of add-ons is unavailable") {
		t.Error("a link with new work leads to an order form")
	}
}

func TestOnlyATickedOfferMayLeaveOutTheDeliveryTime(t *testing.T) {
	b := proposalFixture(t)
	runningFlags(t, b)
	save := func(change func(url.Values)) (int, string) {
		form := runningOffer(t, b, "en")
		change(form)
		status, body, _ := b.request(http.MethodPost, progressOperatorPath+"/proposals", form, b.site.URL)
		return status, body
	}
	const problem = "An application that already runs needs a monthly price, a one-time price of 0 and no delivery time."
	for name, change := range map[string]func(url.Values){
		"new work at no charge": func(f url.Values) { f.Del("already_runs") },
		"a price for the work":  func(f url.Values) { f.Set("one_time_dkk", "2995") },
		"a delivery time":       func(f url.Values) { f.Set("delivery_days", "21") },
		"no hosting": func(f url.Values) {
			f.Set("monthly_dkk", "0")
			dropFixtureProcessingSchedule(f)
		},
	} {
		if status, body := save(change); status != http.StatusBadRequest || !strings.Contains(body, problem) {
			t.Errorf("%s returned %d without the explanation", name, status)
		}
	}
	if status, _ := save(func(f url.Values) {
		f.Del("already_runs")
		f.Set("delivery_days", "21")
	}); status != http.StatusSeeOther {
		t.Errorf("new work at no charge with its delivery time returned %d", status)
	}
}

func TestATakenOverApplicationHasNoDiscountOnTheWork(t *testing.T) {
	hosted := projectProposal{ContentFormat: 2, Service: proposalServiceTerms{Kind: proposalServiceSoftware}, MonthlyMinor: 9900, CatalogueOneTimeMinor: 299500, CatalogueMonthlyMinor: 9900}
	if !hosted.AlreadyRuns() || hosted.OneTimeDiscount() != nil || hosted.MissingDeliveryWindow() {
		t.Error("hosting an application that already runs is treated as new work")
	}
	hosted.Service.DeliveryDays = 21
	if hosted.AlreadyRuns() || hosted.OneTimeDiscount() == nil {
		t.Error("new work at no charge lost its discount")
	}
}
