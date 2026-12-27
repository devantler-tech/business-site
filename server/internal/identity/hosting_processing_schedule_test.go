package identity

// cspell:words behandlingsbilag

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

var fixtureProcessingSchedule = processingSchedule{
	English: "Fictional project processing schedule for the bakery site.",
	Danish:  "Aftale til test. Projekt A.",
}

func addFixtureProcessingSchedule(form url.Values) {
	form.Set("processing_schedule_en", fixtureProcessingSchedule.English)
	form.Set("processing_schedule_da", fixtureProcessingSchedule.Danish)
}

// dropFixtureProcessingSchedule suits an offer without hosting, which takes no schedule.
func dropFixtureProcessingSchedule(form url.Values) {
	form.Del("processing_schedule_en")
	form.Del("processing_schedule_da")
}

func TestNewHostedOrderRequiresItsProjectSchedule(t *testing.T) {
	b := acceptHostingOfferWithoutSchedule(t)
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK || strings.Contains(body, `id="order-boundary"`) ||
		!strings.Contains(body, "Devantler Tech needs to finish the data processing agreement in this proposal before you can order.") {
		t.Errorf("hosted project without its schedule showed an unexpected checkout state: %d", status)
	}
	_, legacyTerms := b.svc.termsFor("en", true)
	form := url.Values{"csrf_token": {b.csrf("/portal/contact")}, "lang": {"en"},
		"acceptance": {fixtureAcceptanceID(t, b)}, "terms_hash": {legacyTerms}, "collection": {"invoice"}, "early_start": {"yes"}, "terms_accepted": {"yes"}}
	status, _, _ = b.request(http.MethodPost, path+"/orders", form, b.site.URL)
	var orders, confirmations int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders),
		(SELECT count(*) FROM portal_mail_outbox WHERE kind='order-confirmation')`).Scan(&orders, &confirmations); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusServiceUnavailable || orders != 0 || confirmations != 0 {
		t.Errorf("hosted checkout without schedule: POST=%d, orders=%d, confirmations=%d", status, orders, confirmations)
	}
}

func TestOperatorSavesCompleteProcessingScheduleWithOfferVersion(t *testing.T) {
	b := proposalFixture(t)
	form := serviceProposalForm(t, b, proposalServiceSoftware)
	addFixtureProcessingSchedule(form)
	form.Del("processing_schedule_da")
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	status, body, _ := b.request(http.MethodPost, path, form, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(body, fixtureProcessingSchedule.English) {
		t.Fatalf("partially completed schedule was not returned for correction: %d", status)
	}
	addFixtureProcessingSchedule(form)
	saveFixtureProposal(t, b, form)
	p := authenticateExistingMember(t, b, "proposal-operator")
	rows, err := b.svc.readProposals(t.Context(), p, proposalRequestID)
	if err != nil || len(rows) != 1 || rows[0].Processing != fixtureProcessingSchedule {
		t.Fatalf("saved proposal did not retain both schedule texts: %v", err)
	}
	original := rows[0]
	original.Processing = processingSchedule{}
	if hash, err := proposalContentHash(original); err != nil || hash == rows[0].ContentSHA256 {
		t.Fatalf("saved offer hash did not bind the processing schedule: %v", err)
	}
	form.Set("processing_schedule_en", "Different processing instructions")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("same-key retry with another schedule returned %d", status)
	}
}

func TestOperatorReviewsTheScheduleForEachSavedOffer(t *testing.T) {
	b := proposalFixture(t)
	schedules := []processingSchedule{
		{English: "First instructions for <A> & <B>.", Danish: "Aftale til test. Projekt A."},
		{English: "Revised instructions for <A> & <B>.", Danish: "Aftale til test. Projekt B."},
	}
	for _, schedule := range schedules {
		form := serviceProposalForm(t, b, proposalServiceSoftware)
		form.Set("processing_schedule_en", schedule.English)
		form.Set("processing_schedule_da", schedule.Danish)
		saveFixtureProposal(t, b, form)
	}
	for _, trial := range []struct{ lang, heading, label string }{
		{"en", "Offer version 1", "Project processing schedule"},
		{"da", "Tilbud, version 1", "Projektets behandlingsbilag"},
	} {
		page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?review_version=1&lang="+trial.lang)
		doc, err := html.Parse(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]processingSchedule{trial.heading: schedules[0], "Version 2": schedules[1]}
		for _, offer := range serviceQuoteElements(doc, "article") {
			headings := serviceQuoteElements(offer, "h3")
			if len(headings) != 1 {
				continue
			}
			heading := serviceQuoteText(headings[0])
			schedule, expected := want[heading]
			if !expected {
				continue
			}
			content := serviceQuoteText(offer)
			if strings.Count(content, schedule.English) > 1 || strings.Count(content, schedule.Danish) > 1 {
				t.Fatalf("%s %s repeats the saved schedule", trial.lang, heading)
			}
			for _, details := range serviceQuoteElements(offer, "details") {
				summaries := serviceQuoteElements(details, "summary")
				if len(summaries) != 1 || serviceQuoteText(summaries[0]) != trial.label {
					continue
				}
				fields := serviceQuoteElements(details, "dd")
				if len(fields) != 2 || serviceQuoteAttr(fields[0], "lang") != "en" || serviceQuoteText(fields[0]) != schedule.English ||
					serviceQuoteAttr(fields[1], "lang") != "da" || serviceQuoteText(fields[1]) != schedule.Danish {
					t.Fatalf("%s %s did not show both texts from its saved version", trial.lang, heading)
				}
				delete(want, heading)
			}
		}
		if len(want) != 0 {
			t.Fatalf("%s saved offers are missing their schedule in the review", trial.lang)
		}
	}
}
