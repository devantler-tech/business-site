package identity

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// A schedule with a field still in braces, as an operator could save it before
// new offer versions refused braces (#912).
var bracedProcessingSchedule = processingSchedule{
	English: "Fictional project processing schedule with {an unfilled field}.",
	Danish:  "Aftale til test, {Projekt A}.",
}

func setProcessingScheduleForm(form url.Values, schedule processingSchedule) {
	form.Set("processing_schedule_en", schedule.English)
	form.Set("processing_schedule_da", schedule.Danish)
}

// saveProposalBeforeTheBraceCheck commits the offer version that the
// operator's save wrote before the authoring check existed: the same parser,
// contract hash and statement as persistProposal, without the new check.
func saveProposalBeforeTheBraceCheck(t *testing.T, b *browserFixture, form url.Values) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	d, invalid := parseProposal(r)
	if invalid != "" || d.Processing.filled() || d.Processing == (processingSchedule{}) {
		t.Fatalf("fixture is not an offer with a braced schedule: %q", invalid)
	}
	d, err := prepareProposalContract(d)
	if err != nil {
		t.Fatal(err)
	}
	values := []any{proposalRequestID, "private-client-key", d.Expected + 1, d.Expected, d.Key, b.f.issuer, "proposal-operator",
		d.Scope, d.Deliverables, d.Currency, d.OneTimeMinor, d.MonthlyMinor, d.OneTimeTerms, d.MonthlyTerms}
	values = append(values, proposalServiceValues(d)...)
	values = append(values, d.Updates.values()...)
	values = append(values, d.RequestRevision, d.CataloguePriceKey, nil, nil, d.AgentDraftID, d.Processing.English, d.Processing.Danish)
	fixtureExec(t, b.pool, insertProposalVersion, values...)
}

func proposalVersions(t *testing.T, b *browserFixture) int {
	t.Helper()
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// The brace rule applies to a new offer version only. An identical retry of a
// save that committed before the rule is acknowledged, and a fresh save with a
// brace is returned for correction without writing a version.
func TestProposalBraceRuleAppliesOnlyToNewOfferVersions(t *testing.T) {
	b := proposalFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	fresh := serviceProposalForm(t, b, proposalServiceSoftware)
	setProcessingScheduleForm(fresh, bracedProcessingSchedule)
	status, body, _ := b.request(http.MethodPost, path, fresh, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(body, "fill in or delete every field in braces") ||
		!strings.Contains(body, bracedProcessingSchedule.English) || proposalVersions(t, b) != 0 {
		t.Fatalf("a fresh save with braces was not returned for correction: %d, %d versions", status, proposalVersions(t, b))
	}

	saveProposalBeforeTheBraceCheck(t, b, fresh)
	if status, _, headers := b.request(http.MethodPost, path, fresh, b.site.URL); status != http.StatusSeeOther ||
		!strings.Contains(headers.Get("Location"), "review_version=1") || proposalVersions(t, b) != 1 {
		t.Fatalf("an identical retry of a committed braced save was not acknowledged: %d, %d versions", status, proposalVersions(t, b))
	}

	next := serviceProposalForm(t, b, proposalServiceSoftware)
	setProcessingScheduleForm(next, bracedProcessingSchedule)
	if status, body, _ := b.request(http.MethodPost, path, next, b.site.URL); status != http.StatusBadRequest ||
		!strings.Contains(body, "fill in or delete every field in braces") || proposalVersions(t, b) != 1 {
		t.Fatalf("a new version with braces was saved: %d, %d versions", status, proposalVersions(t, b))
	}
	setProcessingScheduleForm(next, fixtureProcessingSchedule)
	saveFixtureProposal(t, b, next)
	if proposalVersions(t, b) != 2 {
		t.Fatal("a filled schedule did not save the next version")
	}
}

// An offer saved with a braced schedule before the rule stays verifiable: it can
// be shared, accepted and ordered, its stored confirmation downloads, and its
// Pace change terms load. Once it is ordered, a new braced version gets the
// read-only conflict, not the brace correction, and the old save still replays.
func TestHostedOrderWithABracedScheduleSavedBeforeTheRuleKeepsVerifying(t *testing.T) {
	b := proposalFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	form := serviceProposalForm(t, b, proposalServiceSoftware)
	setProcessingScheduleForm(form, bracedProcessingSchedule)
	saveProposalBeforeTheBraceCheck(t, b, form)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	next := serviceProposalForm(t, b, proposalServiceSoftware)
	setProcessingScheduleForm(next, bracedProcessingSchedule)
	operator := b.client
	acceptanceFlags(t, b, true, true, true, true, true, true)
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	requestPath := "/portal/requests/" + proposalRequestID
	if status, _, _ := b.request(http.MethodPost, requestPath+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the shared offer with a braced schedule could not be accepted: %d", status)
	}
	billingFlags(t, b, true)
	prepareServiceOrderConfirmation(t, b)
	order := orderForm(t, b, "en")
	order["addon"] = []string{"statistics:1:75"}
	if status, _, _ := b.request(http.MethodPost, requestPath+"/orders", order, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the first order from the recorded acceptance was refused: %d", status)
	}

	var client, acceptance, orderID, original string
	var format int
	if err := b.pool.QueryRow(t.Context(), `SELECT o.client_id,o.acceptance_id,o.id,m.body,m.producer_format FROM portal_orders o
 JOIN portal_mail_outbox m ON m.order_id=o.id AND m.kind='order-confirmation' WHERE o.request_id=$1`, proposalRequestID).
		Scan(&client, &acceptance, &orderID, &original, &format); err != nil {
		t.Fatal(err)
	}
	if format != 2 || !strings.Contains(original, bracedProcessingSchedule.English) {
		t.Fatalf("the confirmation is not a format-2 confirmation with its schedule: format %d", format)
	}
	stored, err := readOriginalConfirmation(t.Context(), b.pool, proposalRequestID, client, acceptance, orderID)
	if err != nil || stored.State != confirmationPrepared {
		t.Fatalf("the stored confirmation was reported %q: %v", stored.State, err)
	}
	if status, body, _ := b.request(http.MethodGet, requestPath+"/agreement?lang=en", nil, ""); status != http.StatusOK || body != original {
		t.Fatalf("the stored confirmation did not download: %d", status)
	}

	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	setPacePurchaseFixture(t, b, false, true)
	completeFixtureOrder(t)
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_orders SET monthly_from=$1 WHERE request_id=$2`, currentMonth(time.Now()), proposalRequestID); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "da"} {
		if !strings.Contains(receiptPaceReview(t, b, requestPath, lang), bracedProcessingSchedule.forLanguage(lang)) {
			t.Errorf("the %s Pace change terms lost the order's schedule", lang)
		}
	}

	b.client = operator
	proposals := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	status, body, _ := b.request(http.MethodPost, proposals, next, b.site.URL)
	readOnly, correction := strings.Contains(body, "The offer is read-only"), strings.Contains(body, "fill in or delete every field in braces")
	if status != http.StatusConflict || !readOnly || correction {
		t.Fatalf("a braced version after ordering got %d, read-only conflict %v, brace correction %v", status, readOnly, correction)
	}
	if status, _, _ := b.request(http.MethodPost, proposals, form, b.site.URL); status != http.StatusSeeOther || proposalVersions(t, b) != 1 {
		t.Fatalf("the committed braced save did not replay after ordering: %d", status)
	}
}
