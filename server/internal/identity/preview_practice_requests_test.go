package identity

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
)

func TestPracticeRequestFollowsTheOperatorOfferFlow(t *testing.T) {
	b := newBrowserFixture(t)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	demo, _ := unifiedPreviewFixture(t, b.pool)
	if err := b.svc.LinkClientPreview(demo, func(ctx context.Context) error { return CheckSchemaCurrent(ctx, demo) }); err != nil {
		t.Fatal(err)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage",
		"portal-proposals", "portal-proposal-sharing", "portal-proposal-acceptance"},
		[]any{true, true, true, true, true, true})
	b.atRoot()
	signIn := func(subject string) http.CookieJar {
		t.Helper()
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		b.client.Jar = jar
		b.as(subject)
		if status, _, headers := b.request(http.MethodGet, b.startAt("/sign-in?lang=en"), nil, ""); status != http.StatusSeeOther || headers.Get("Location") != "/?lang=en" {
			t.Fatalf("shared sign-in failed: %d", status)
		}
		return jar
	}
	post := func(path string, form url.Values) string {
		t.Helper()
		status, _, headers := b.request(http.MethodPost, path, form, b.site.URL)
		if status != http.StatusSeeOther {
			t.Fatalf("POST %s = %d, want 303", path, status)
		}
		return headers.Get("Location")
	}
	submit := func(title string) string {
		t.Helper()
		form := workNativeForm(t, mustPage(t, b, "/requests/new?lang=en"), "requests")
		return post("/requests", url.Values{
			"csrf_token": {form.Get("csrf_token")}, "submission_key": {form.Get("submission_key")},
			"lang": {"en"}, "product": {"website"}, "title": {title},
			"brief": {"Build an accessible contact page for this fictional workspace."},
		})
	}
	const (
		inbox         = "/operator/requests"
		practice      = "/operator/practice/requests"
		customerName  = "Customer request for the live inbox"
		practiceName  = "Practice request for the operator"
		practiceOffer = "An accessible practice contact form"
	)
	b.invite(customerSubject, "fixture-customer", "client")
	customer := signIn(customerSubject)
	customerReceipt := submit(customerName)
	if status, _, _ := b.request(http.MethodGet, practice, nil, ""); status != http.StatusForbidden {
		t.Fatalf("customer practice inbox status = %d, want 403", status)
	}

	operator := signIn(sharedOperator)
	post("/preview", url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}})
	practiceReceipt := submit(practiceName)
	if status, _, _ := b.request(http.MethodGet, practice, nil, ""); status != http.StatusForbidden {
		t.Fatalf("customer preview practice inbox status = %d, want 403", status)
	}
	post("/preview/leave", url.Values{"csrf_token": {b.csrf("/?lang=en")}, "lang": {"en"}})
	live := mustPage(t, b, inbox+"?lang=en")
	if !strings.Contains(live, customerName) || strings.Contains(live, practiceName) ||
		!strings.Contains(live, practice+"?lang=en") {
		t.Fatal("live inbox did not list the customer request and link to the separate practice inbox")
	}
	practicePage := mustPage(t, b, practice+"?lang=en")
	detail := strings.Replace(practiceReceipt, "/requests/", practice+"/", 1)
	if !strings.Contains(practicePage, practiceName) || strings.Contains(practicePage, customerName) ||
		!strings.Contains(practicePage, strings.Split(detail, "?")[0]) {
		t.Fatal("practice inbox did not provide the practice request link")
	}
	if practiceMatch := mustPage(t, b, practice+"?lang=en&q=operator"); !strings.Contains(practiceMatch, practiceName) {
		t.Fatal("practice search did not return its own request")
	}
	for _, path := range []string{practice + "?lang=en&q=live+inbox", inbox + "?lang=en&q=for+the+operator"} {
		if noMatch := mustPage(t, b, path); !strings.Contains(noMatch, "No project requests match this search.") ||
			strings.Contains(noMatch, practiceName) || strings.Contains(noMatch, customerName) {
			t.Fatal("inbox search disclosed a request from a different scope")
		}
	}
	detail = strings.Split(detail, "?")[0]
	customerDetail := strings.Split(strings.Replace(customerReceipt, "/requests/", practice+"/", 1), "?")[0]
	liveDetail := strings.Replace(detail, practice, inbox, 1)
	for _, path := range []string{customerDetail, liveDetail} {
		if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
			t.Fatalf("cross-store request %s = %d, want 404", path, status)
		}
	}
	if document := mustPage(t, b, detail+"?lang=da"); !strings.Contains(document, "Forespørgsler fra kundevisningen") ||
		!strings.Contains(document, practice+"?lang=da") {
		t.Fatal("Danish practice request lost its localized inbox link")
	}
	offer := workNativeForm(t, mustPage(t, b, detail+"?lang=en"), "proposals")
	offer.Set("scope", practiceOffer)
	offer.Set("deliverables", "A contact form and confirmation screen")
	offer.Set("currency", "DKK")
	offer.Set("one_time_dkk", "2995")
	offer.Set("one_time_terms", "One iteration")
	offer.Set("monthly_dkk", "0")
	savedOffer := post(detail+"/proposals", offer)
	if savedOffer != detail+"?lang=en&review_version=1#review-offer-version" {
		t.Fatalf("practice offer save redirected to %q", savedOffer)
	}
	assertOfferReviewHeading(t, mustPage(t, b, strings.TrimSuffix(savedOffer, "#review-offer-version")), "Offer version 1")
	share := workNativeForm(t, mustPage(t, b, detail+"?lang=en"), "proposal-visibility")
	b.client.Jar = customer
	share.Set("csrf_token", b.csrf("/?lang=en"))
	if status, _, _ := b.request(http.MethodPost, detail+"/proposal-visibility", share, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("customer shared a practice offer or got an unexpected status: %d", status)
	}
	b.client.Jar = operator
	share.Set("csrf_token", b.csrf(detail+"?lang=en"))
	if location := post(detail+"/proposal-visibility", share); location != detail+"?lang=en" {
		t.Fatalf("practice offer share redirected to %q", location)
	}
	post("/preview", url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}})
	body := mustPage(t, b, practiceReceipt)
	if !strings.Contains(body, practiceOffer) {
		t.Fatal("shared practice offer was missing from the customer preview")
	}
	requestPath := strings.Split(practiceReceipt, "?")[0]
	review := workNativeForm(t, body, "proposal-review")
	status, decision, _ := b.request(http.MethodPost, requestPath+"/proposal-review", review, b.site.URL)
	if status != http.StatusOK {
		t.Fatalf("practice offer review = %d, want 200", status)
	}
	post(requestPath+"/proposal-decline", workNativeForm(t, decision, "proposal-decline"))
	post("/preview/leave", url.Values{"csrf_token": {b.csrf("/?lang=en")}, "lang": {"en"}})
	if updated := mustPage(t, b, detail+"?lang=en"); !strings.Contains(updated, "Offers declined by the customer") {
		t.Fatal("customer decision was missing from the practice request")
	}
	var livePractices, external int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_requests WHERE client_id=$1) +
		(SELECT count(*) FROM portal_memberships WHERE issuer=$2) + (SELECT count(*) FROM portal_proposals WHERE operator_issuer=$2)`,
		previewWorkspace, "urn:devantler:preview").Scan(&livePractices); err != nil || livePractices != 0 {
		t.Fatalf("the live store contains practice data: %d, %v", livePractices, err)
	}
	if err := demo.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_mail_outbox) +
		(SELECT count(*) FROM portal_invoices) + (SELECT count(*) FROM portal_card_checkouts)`).Scan(&external); err != nil || external != 0 {
		t.Fatalf("practice offer created external work: %d, %v", external, err)
	}
}
