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

func TestOrderWorkStartKeepsTheFirstAuthorizedClaim(t *testing.T) {
	queue := newQueueFixture(t)
	client := authenticateExistingMember(t, queue.browserFixture, "credit-fixture-client")
	actor := queue.operator
	var order, workspace string
	if err := queue.pool.QueryRow(t.Context(), `SELECT id,client_id FROM portal_orders WHERE request_id=$1`,
		proposalRequestID).Scan(&order, &workspace); err != nil {
		t.Fatal(err)
	}
	check := func(p Principal, order, request, workspace string, want *time.Time) {
		t.Helper()
		var got *time.Time
		err := queue.pool.QueryRow(t.Context(), `SELECT public.portal_order_work_start($1,$2,$3,$4,$5,$6::uuid)`,
			order, request, workspace, p.issuer, p.subject, p.membershipIncarnation).Scan(&got)
		if err != nil || (got == nil) != (want == nil) || (got != nil && !got.Equal(*want)) {
			t.Errorf("work started at %v, wanted %v: %v", got, want, err)
		}
	}
	fixtureExec(t, queue.owner, `INSERT INTO portal_project_progress
		(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
		SELECT request_id,client_id,v.revision,v.key,'in-progress',$3,$4,
			CASE v.revision WHEN 1 THEN placed_at-interval '1 minute' ELSE clock_timestamp()+interval '1 hour' END
		FROM portal_orders CROSS JOIN (VALUES (1,$1::text),(2,$2::text)) v(revision,key) WHERE id=$5`,
		secret(), secret(), actor.issuer, actor.subject, order)
	check(actor, order, proposalRequestID, workspace, nil)

	lease := queue.claims(t, proposalRequestID, "")
	var startedAt time.Time
	if err := queue.owner.QueryRow(t.Context(), `SELECT acquired_at FROM portal_work_leases WHERE fence=$1`,
		lease.Fence).Scan(&startedAt); err != nil {
		t.Fatal(err)
	}
	check(actor, order, proposalRequestID, workspace, &startedAt)
	next := queue.renew(t, lease)
	queue.release(t, next, "paused")
	queue.approve(t, proposalRequestID)
	check(actor, order, proposalRequestID, workspace, &startedAt)
	check(actor, "unrelated-order", proposalRequestID, workspace, nil)
	check(actor, order, otherFixtureRequest, workspace, nil)
	check(actor, order, proposalRequestID, "unrelated-workspace", nil)
	check(client, order, proposalRequestID, workspace, nil)

	fixtureExec(t, queue.owner, `UPDATE portal_memberships SET revoked=true WHERE incarnation=$1::uuid`, actor.membershipIncarnation)
	check(actor, order, proposalRequestID, workspace, nil)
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

// TestOrderCompletedHidesTheWorkStatus covers work that was on hold when the project was completed.
func TestOrderCompletedHidesTheWorkStatus(t *testing.T) {
	b := projectHandoffFixture(t)
	queue := &queueFixture{browserFixture: b, owner: migrationDB(t), operator: authenticateExistingMember(t, b, "handoff-operator")}
	seedProjectHandoffReady(t, queue.owner)
	queue.decide(t, "recorded", proposalRequestID, nil, "held", "legal", "Fictional private decision")
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	path := "/portal/requests/" + proposalRequestID + "?lang=en"
	if !strings.Contains(mustPage(t, b, path), "Work is on hold") {
		t.Fatal("the fixture is not on hold")
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'https://fixture.invalid','fixture-operator' FROM portal_orders WHERE request_id=$1`, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	if page := mustPage(t, b, path); !strings.Contains(page, "Delivered, hosting runs") || strings.Contains(page, "Work is on hold") {
		t.Error("a completed project is also shown as on hold")
	}
}
