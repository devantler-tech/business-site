package identity

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCustomerCanDeclineOfferHeldForTerms(t *testing.T) {
	b := acceptanceFixture(t)
	enableRequiredDeliveryWindows(t, b)
	request := "/portal/requests/" + proposalRequestID
	page := mustPage(t, b, request+"?lang=en")
	review := workNativeForm(t, page, "proposal-review")
	status, body, _ := b.request(http.MethodPost, request+"/proposal-review", review, b.site.URL)
	if status != http.StatusOK || strings.Contains(body, request+`/proposal-acceptance"`) ||
		strings.Contains(body, "Accepting saves your decision") || !strings.Contains(body, "Devantler Tech needs to update this quote") ||
		!strings.Contains(body, "Declining reopens editing if you haven’t accepted a proposal.") {
		t.Fatalf("the held offer could not be reviewed for a decline alone: %d", status)
	}
	form := workNativeForm(t, body, "proposal-decline")
	accept := cloneValues(form)
	accept.Del("reason")
	if status, _, _ := b.request(http.MethodPost, request+"/proposal-acceptance", accept, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a direct acceptance bypassed the delivery hold: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, request+"/proposal-decline", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a customer could not decline the held offer: %d", status)
	}
	assertStoredDeclineReason(t, b, "")
}

// Declining takes two steps, so one wrong click never rejects an offer (#1715).
func TestCustomerIsAskedBeforeDecliningAnOffer(t *testing.T) {
	b := acceptanceFixture(t)
	request := "/portal/requests/" + proposalRequestID
	for lang, want := range map[string][2]string{
		"da": {"Afvis tilbud", "Ja, afvis tilbuddet"},
		"en": {"Decline proposal", "Yes, decline this proposal"},
	} {
		review := workNativeForm(t, mustPage(t, b, request+"?lang="+lang), "proposal-review")
		status, body, _ := b.request(http.MethodPost, request+"/proposal-review", review, b.site.URL)
		closed := strings.Index(body, `<details class="offer-decline"><summary>`+want[0]+`</summary>`)
		confirm := strings.Index(body, `>`+want[1]+`</button>`)
		if status != http.StatusOK || closed < 0 || confirm < closed || strings.Contains(body, `>`+want[0]+`</button>`) {
			t.Fatalf("%s: one click declines the offer: %d", lang, status)
		}
		if !strings.Contains(body[closed:confirm], `href="mailto:ned@devantler.tech"`) {
			t.Fatalf("%s: the customer is not told how to ask for a change instead", lang)
		}
		if strings.Contains(body, `name="reason"`) {
			t.Errorf("%s: the decline asks for feedback by default", lang)
		}
	}
}

func TestCustomerDeclineConflictLanguageLinksBackToTheRequest(t *testing.T) {
	b := acceptanceFixture(t)
	form := acceptanceForm(t, b)
	form.Set("context_key", "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	request := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodPost, request+"/proposal-decline", form, b.site.URL)
	if status != http.StatusConflict || !strings.Contains(body, `href="`+request+`?lang=da"`) ||
		strings.Contains(body, `href="`+request+`/proposal-decline?lang=da"`) {
		t.Fatalf("the language link did not return to the request: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, request+"?lang=da", nil, ""); status != http.StatusOK {
		t.Fatalf("the translated request failed: %d", status)
	}
}

func TestCustomerCannotDeclineASupersededOffer(t *testing.T) {
	b, client, review := preparedConsentFixture(t, "decline-stale-client")
	operator := enroll(t, b.svc, b.f, "decline-stale-operator", "operator-workspace", "operator")
	revised := review.Proposal
	revised.Key, revised.Expected, revised.Scope = secret(), 1, "A revised fictional website"
	if err := b.svc.persistProposal(t.Context(), operator, proposalRequestID, revised); err != nil {
		t.Fatal(err)
	}
	share := visibilityDecision{Key: secret(), Action: "share", ExpectedEvent: 1, ExpectedProposal: 2, Proposal: 2}
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, proposalRequestID, share, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.declineProposal(t.Context(), client, proposalRequestID, review.Key, "", nil); !errors.Is(err, errProposalConflict) {
		t.Fatalf("superseded shared offer recorded a decision: %v", err)
	}
}

func TestCustomerDeclineRejectsUnknownAndRepeatedReasons(t *testing.T) {
	b := acceptanceFixture(t)
	setDeclineFeedbackFlag(t, b, true)
	form := acceptanceForm(t, b)
	path := "/portal/requests/" + proposalRequestID + "/proposal-decline"
	for _, reasons := range [][]string{{"too-expensive"}, {" price"}, {"price", ""}, {"price", "price"}} {
		form["reason"] = reasons
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusBadRequest {
			t.Errorf("invalid reason fields %q returned %d", reasons, status)
		}
	}
	if fixtureCount(t, "portal_proposal_declines") != 0 {
		t.Fatal("an invalid reason recorded a decline")
	}
	form.Set("reason", "price")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("acceptance admitted a decline-only field: %d", status)
	}
	form.Set("reason", "")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("an explicitly empty reason blocked the decline: %d", status)
	}
	assertStoredDeclineReason(t, b, "")
	if status, body, _ := b.request(http.MethodGet, path+"/1/receipt", nil, ""); status != http.StatusOK || strings.Contains(body, `"reason"`) {
		t.Fatalf("the download did not omit an empty reason: %d", status)
	}
}

func TestCustomerDeclineIgnoresAReasonWhenFeedbackIsOff(t *testing.T) {
	b := acceptanceFixture(t)
	setDeclineFeedbackFlag(t, b, true)
	request := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodPost, request+"/proposal-review", acceptanceReviewForm(t, b), b.site.URL)
	if status != http.StatusOK || !strings.Contains(body, `name="reason"`) {
		t.Fatalf("the enabled decline form did not ask for a reason: %d", status)
	}
	form := workNativeForm(t, body, "proposal-decline")
	setDeclineFeedbackFlag(t, b, false)

	path := request + "/proposal-decline"
	form.Set("reason", "unlisted")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("an unlisted reason with feedback off returned %d", status)
	}
	if fixtureCount(t, "portal_proposal_declines") != 0 {
		t.Fatal("an unlisted reason recorded a decline with feedback off")
	}
	form.Set("reason", "price")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a stale reason blocked the decline: %d", status)
	}
	assertStoredDeclineReason(t, b, "")
}

func TestCustomerDeclineRechecksFeedbackBeforeCommit(t *testing.T) {
	b := acceptanceFixture(t)
	form := acceptanceForm(t, b)
	form.Set("reason", "price")
	provider := installReadProvider(t, b, proposalDeclineFeedbackFlag, 2, "portal-proposal-acceptance", proposalDeclineFeedbackFlag)
	release := onceRelease(provider.release)
	path := "/portal/requests/" + proposalRequestID + "/proposal-decline"
	result, _ := startBrowserRequest(t, b, http.MethodPost, path, form, b.site.URL, release)
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("decline did not recheck feedback before commit")
	}
	provider.denied.Store(true)
	release()
	select {
	case got := <-result:
		if got.status != http.StatusForbidden {
			t.Fatalf("decline with feedback closed during commit returned %d", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("decline did not return after the feedback check")
	}
	if fixtureCount(t, "portal_proposal_declines") != 0 {
		t.Fatal("feedback closed during commit but recorded a decline")
	}
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("decline retried with feedback off returned %d", status)
	}
	assertStoredDeclineReason(t, b, "")
}

func setDeclineFeedbackFlag(t *testing.T, b *browserFixture, value bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), proposalDeclineFeedbackFlag), []any{true, true, true, true, true, true, value})
}

func assertStoredDeclineReason(t *testing.T, b *browserFixture, expected string) {
	t.Helper()
	var matches bool
	if err := b.pool.QueryRow(t.Context(), `SELECT reason IS NOT DISTINCT FROM NULLIF($2,'')
 FROM portal_proposal_declines WHERE request_id=$1`, proposalRequestID, expected).Scan(&matches); err != nil || !matches {
		t.Fatalf("decline did not store %q (empty means NULL): %v", expected, err)
	}
}

func TestCustomerCanDeclineOfferWithoutCancellingRequest(t *testing.T) {
	b := acceptanceFixture(t)
	form := acceptanceForm(t, b)
	request := "/portal/requests/" + proposalRequestID
	decline := request + "/proposal-decline"
	for range 2 {
		status, _, _ := b.request("POST", decline, form, b.site.URL)
		if status != 303 {
			t.Fatalf("decline or exact retry: %d", status)
		}
	}
	assertStoredDeclineReason(t, b, "")
	for _, trial := range []struct{ lang, stage, cancelled, offer, original, acceptTip string }{
		{"en", "Proposal declined", "You cancelled this request", "Declined proposal", "Your original request", "Accepting saves your decision"},
		{"da", "Tilbud afvist", "Du annullerede forespørgslen", "Afvist tilbud", "Din oprindelige forespørgsel", "Accept gemmer dit svar"},
	} {
		status, body, _ := b.request("GET", request+"?lang="+trial.lang, nil, "")
		if status != 200 || !strings.Contains(body, trial.stage) || strings.Contains(body, trial.cancelled) {
			t.Fatalf("expected a %s decline receipt for a request that stays open: %d", trial.lang, status)
		}
		edit := `href="` + request + "/edit?lang=" + trial.lang + `"`
		receipt := strings.Index(body, `<dl class="request-receipt">`)
		if strings.Count(body, edit) != 1 || receipt < 0 || strings.Index(body, edit) > receipt {
			t.Fatalf("the %s decline receipt must offer one edit action before the original request", trial.lang)
		}
		const disclosure = `<details class="offer-original-request"><summary>`
		offer := disclosure + trial.offer + " · Version 1</summary>"
		original := disclosure + trial.original + "</summary>"
		offerAt, originalAt := strings.Index(body, offer), strings.Index(body, original)
		if offerAt <= strings.Index(body, edit) || originalAt <= offerAt ||
			!strings.Contains(body[offerAt:originalAt], "A fictional first iteration") ||
			!strings.Contains(body[originalAt:], `<dl class="request-receipt">`) {
			t.Fatalf("the %s receipt must keep the declined offer and original request in separate disclosures after Edit request", trial.lang)
		}
		if strings.Contains(body, trial.acceptTip) || strings.Contains(body, `id="portal-order"`) {
			t.Fatalf("the %s declined offer still directs the customer to accept or pay", trial.lang)
		}
	}
	status, _, _ := b.request("POST", request+"/proposal-acceptance", form, b.site.URL)
	if status != 409 {
		t.Fatalf("acceptance after decline: %d", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if status != 200 || !strings.Contains(body, "Offers declined by the customer") ||
		!strings.Contains(body, "Review the declined offer") || strings.Contains(body, "Waiting for customer decision") {
		t.Fatalf("decline was missing from the operator's request: %d", status)
	}
}

func TestDeclinedOfferShowsAvailableLaunchPriceWithoutCheckout(t *testing.T) {
	b := acceptanceFixture(t)
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	withLaunch(t, 1)

	path := "/portal/requests/" + proposalRequestID
	before := mustPage(t, b, path+"?lang=en")
	if !strings.Contains(before, "<dd>2,246 DKK</dd>") {
		t.Fatal("the shared offer did not qualify for the fixture's launch price")
	}
	if status, _, _ := b.request("POST", path+"/proposal-decline", acceptanceForm(t, b), b.site.URL); status != 303 {
		t.Fatalf("decline returned %d", status)
	}
	for _, trial := range []struct{ lang, summary, price, original string }{
		{"en", "Declined proposal", "One-time price with discount", "Original price"},
		{"da", "Afvist tilbud", "Engangspris med rabat", "Normalpris"},
	} {
		body := mustPage(t, b, path+"?lang="+trial.lang)
		_, reference, found := strings.Cut(body, "<summary>"+trial.summary+" · Version 1</summary>")
		reference, _, closed := strings.Cut(reference, "</details>")
		if !found || !closed || !strings.Contains(reference, "<dt>"+trial.price+"</dt>") ||
			!strings.Contains(reference, "<dd>"+dkk(trial.lang, 2246)+"</dd>") || !strings.Contains(reference, trial.original+": "+dkk(trial.lang, 2995)) ||
			!strings.Contains(reference, "<dd>99 DKK</dd>") || !strings.Contains(reference, publishedLaunch.Text[trial.lang]) {
			t.Errorf("%s declined offer lost its price breakdown or discount terms", trial.lang)
		}
		if strings.Contains(body, `id="portal-order"`) || strings.Contains(body, `action="`+path+`/proposal-review"`) {
			t.Errorf("%s declined offer still offers checkout or acceptance", trial.lang)
		}
	}
	fillLaunchPlaces(t, 1, 1)
	after := mustPage(t, b, path+"?lang=en")
	if !strings.Contains(after, "<dd>2,995 DKK</dd>") || strings.Contains(after, "One-time price with discount") {
		t.Fatal("an exhausted discount should leave only the original offer price")
	}
}

func TestAcceptAndDeclineCannotBothWin(t *testing.T) {
	b := acceptanceFixture(t)
	form := acceptanceForm(t, b)
	var requests sync.WaitGroup
	statuses := make(chan int, 2)
	for _, action := range []string{"proposal-acceptance", "proposal-decline"} {
		requests.Go(func() {
			status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/"+action, form, b.site.URL)
			statuses <- status
		})
	}
	requests.Wait()
	close(statuses)
	outcomes := map[int]int{}
	for status := range statuses {
		outcomes[status]++
	}
	if outcomes[303] != 1 || outcomes[409] != 1 {
		t.Fatalf("expected one recorded decision and one conflict, got %v", outcomes)
	}
}
