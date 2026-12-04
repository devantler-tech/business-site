package identity

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestCustomerCannotDeclineASupersededOffer(t *testing.T) {
	b, client, review := preparedConsentFixture(t, "decline-stale-client")
	operator := enroll(t, b.svc, b.f, "decline-stale-operator", "operator-workspace", "operator")
	revised := review.Proposal
	revised.Key, revised.Expected, revised.Scope = secret(), 1, "A revised fictional website"
	if err := b.svc.persistProposal(t.Context(), operator, proposalRequestID, revised); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.declineProposal(t.Context(), client, proposalRequestID, review.Key, nil); !errors.Is(err, errProposalConflict) {
		t.Fatalf("outdated review recorded a decision: %v", err)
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
	status, body, _ := b.request("GET", request+"?lang=en", nil, "")
	if status != 200 || !strings.Contains(body, "Offer declined") || strings.Contains(body, "You cancelled this request") {
		t.Fatalf("expected a decline receipt for a request that stays open: %d", status)
	}
	status, _, _ = b.request("POST", request+"/proposal-acceptance", form, b.site.URL)
	if status != 409 {
		t.Fatalf("acceptance after decline: %d", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	status, body, _ = b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if status != 200 || !strings.Contains(body, "Offers declined by the customer") {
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
