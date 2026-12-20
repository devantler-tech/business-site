package identity

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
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
		!strings.Contains(body, "Declining reopens editing if you haven’t accepted an offer.") {
		t.Fatalf("the held offer could not be reviewed for a decline alone: %d", status)
	}
	form := workNativeForm(t, body, "proposal-decline")
	if status, _, _ := b.request(http.MethodPost, request+"/proposal-acceptance", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a direct acceptance bypassed the delivery hold: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, request+"/proposal-decline", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a customer could not decline the held offer: %d", status)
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
	if err := b.svc.declineProposal(t.Context(), client, proposalRequestID, review.Key, nil); !errors.Is(err, errProposalConflict) {
		t.Fatalf("superseded shared offer recorded a decision: %v", err)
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
	for _, trial := range []struct{ lang, stage, cancelled, offer, original, acceptTip string }{
		{"en", "Offer declined", "You cancelled this request", "Declined offer", "Your original request", "Accepting saves your decision"},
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
