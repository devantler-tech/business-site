package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOperatorQueueEventsUpdateCustomerStatusAutomatically(t *testing.T) {
	b := projectHandoffFixture(t)
	queue := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "handoff-operator"),
	}
	seedProjectHandoffReady(t, queue.owner)
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	clientPath := "/portal/requests/" + proposalRequestID

	check := func(language, want string) {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, clientPath+"?lang="+language, nil, "")
		if status != http.StatusOK || !strings.Contains(body, want) ||
			!strings.Contains(body, "<h1>Fictional proposal request</h1>") ||
			strings.Contains(body, "Sending a request is free") ||
			strings.Contains(body, "Det er gratis at sende en forespørgsel") ||
			strings.Contains(body, handoffReference) || strings.Contains(body, handoffNote) ||
			strings.Contains(body, "Fictional private decision") {
			t.Errorf("customer status did not show %q safely: HTTP %d", want, status)
		}
	}
	check("en", "We’re reviewing the work")
	queue.decide(t, "recorded", proposalRequestID, nil, "held", "legal", "Fictional private decision")
	queue.decide(t, "recorded", proposalRequestID, nil, "note", nil, "Fictional private decision")
	check("en", "Work is on hold")
	queue.decide(t, "recorded", proposalRequestID, nil, "held", "customer", "Fictional private decision")
	check("da", "Vi afventer dit svar")
	queue.decide(t, "recorded", proposalRequestID, nil, "resumed", nil, nil)
	check("en", "Waiting to start")

	b.signOut()
	triageSignIn(t, b, "another-status-customer", "another-status-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusNotFound {
		t.Fatal("the customer could see another workspace's project status", status)
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, false})
	if status, body, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusOK ||
		strings.Contains(body, "Waiting to start") {
		t.Fatal("the disabled project-progress setting exposed project status", status)
	}
}

func TestOperatorQueueStatusTracksCurrentWorkWindow(t *testing.T) {
	queue := newQueueFixture(t)
	client := authenticateExistingMember(t, queue.browserFixture, "credit-fixture-client")
	read := func(p Principal, want projectQueueStatus) {
		t.Helper()
		view, err := readProjectProgressPage(t.Context(), queue.pool, proposalRequestID, "private-client-key", p)
		if err != nil || view.Status != want || view.Handoff != nil {
			t.Errorf("wanted %q, got %q with error %v", want, view.Status, err)
		}
	}
	read(client, "awaiting-start")
	queue.claims(t, proposalRequestID, "")
	read(client, "in-progress")
	read(queue.operator, "in-progress")
	foreign := enroll(t, queue.svc, queue.f, "foreign-queue-reader", "foreign-queue-workspace", "client")
	read(foreign, "")

	queue.age(t, 45*time.Minute)
	read(client, "awaiting-start")
	queue.decide(t, "recorded", proposalRequestID, nil, "finished", nil, nil)
	read(client, "")
}

func TestOperatorQueueStatusShowsOnlyAnIssuedUnpaidInvoice(t *testing.T) {
	b, fake, config := danishOrderFixture(t)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, true})
	path := "/portal/requests/" + proposalRequestID + "?lang=da"
	check := func(awaitingPayment bool) {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		shown := strings.Contains(body, "<strong>Afventer betaling</strong>")
		if status != http.StatusOK || shown != awaitingPayment {
			t.Errorf("customer status for awaiting payment should be %t, HTTP %d", awaitingPayment, status)
		}
	}
	check(false)
	bookedAfterSync(t, b, config)
	check(true)
	fake.pay("paid", "0")
	if err := b.svc.SyncInvoiceBilling(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	check(false)
}
