package identity

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func setReviewQueueFixtureFlags(t *testing.T, b *browserFixture, preferences, queue bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress",
		"portal-review-preferences", "portal-review-invitations"),
		[]any{true, true, true, true, true, true, true, true, preferences, queue})
}

func TestVerifiedProjectHandoffQueuesReviewInvitationOnce(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		outcome     string
		preferences bool
		queue       bool
		optedOut    bool
		withdrawn   bool
		want        int
	}{
		{name: "disabled with retry after enablement", outcome: "complete", preferences: true},
		{name: "preferences must be available", outcome: "complete", queue: true},
		{name: "verified full delivery", outcome: "complete", preferences: true, queue: true, want: 1},
		{name: "verified partial delivery after withdrawal", outcome: "partial", preferences: true, queue: true, withdrawn: true, want: 1},
		{name: "customer opted out", outcome: "complete", preferences: true, queue: true, optedOut: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			b := projectHandoffFixture(t)
			owner := migrationDB(t)
			seedProjectHandoffReady(t, owner)
			if scenario.withdrawn {
				b.signOut()
				b.as("consent-client")
				b.finish(b.start())
				withdraw(t, b)
				b.signOut()
				b.as("handoff-operator")
				b.finish(b.start())
			}
			if scenario.optedOut {
				fixtureExec(t, owner, `INSERT INTO portal_review_invitation_opt_outs(issuer,subject)
 SELECT client_issuer,client_subject FROM portal_orders WHERE request_id=$1`, proposalRequestID)
			}
			setReviewQueueFixtureFlags(t, b, scenario.preferences, scenario.queue)
			path := "/portal/operator/requests/" + proposalRequestID
			status, body, _ := b.request(http.MethodGet, path, nil, "")
			if status != http.StatusOK {
				t.Fatalf("the handoff form returned %d", status)
			}
			var before int
			if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&before); err != nil || before != 0 {
				t.Fatalf("the order or readiness record created a queue entry: %d, %v", before, err)
			}
			form := projectHandoffForm(t, b, path, body)
			form.Set("outcome", scenario.outcome)
			if status, _, _ := b.request(http.MethodPost, path+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the verified handoff returned %d", status)
			}
			var total, matching int
			var reference string
			readQueue := func() {
				t.Helper()
				if err := owner.QueryRow(t.Context(), `SELECT count(*),
 count(*) FILTER(WHERE h.request_id=$1 AND h.verified_at=q.verified_at AND (q.issuer,q.subject)=(o.client_issuer,o.client_subject)),
 coalesce(min(q.reference::text),'')
 FROM portal_review_invitation_queue q
 LEFT JOIN portal_project_handoffs h ON h.finished_event=q.handoff_event
 LEFT JOIN portal_orders o ON (o.request_id,o.client_id)=(h.request_id,h.client_id)`, proposalRequestID).
					Scan(&total, &matching, &reference); err != nil {
					t.Fatalf("the verified handoff has no readable review invitation queue: %v", err)
				}
				if total != scenario.want || matching != scenario.want || (reference == "") != (scenario.want == 0) {
					t.Fatalf("the queue did not bind the exact verified event and ordering account: %d rows, %d matching", total, matching)
				}
			}
			readQueue()
			firstReference := reference
			setReviewQueueFixtureFlags(t, b, true, true)
			if status, _, _ := b.request(http.MethodPost, path+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the handoff retry returned %d", status)
			}
			readQueue()
			if firstReference != reference {
				t.Fatal("the handoff retry changed the provider reference")
			}
			if scenario.want == 1 {
				checkReviewQueueAccountRetention(t, b, firstReference)
			}
		})
	}
}

func TestCustomerDeletionWhileHandoffWaitsPreventsReviewInvitation(t *testing.T) {
	b := projectHandoffFixture(t)
	owner := migrationDB(t)
	seedProjectHandoffReady(t, owner)
	setReviewQueueFixtureFlags(t, b, true, true)
	path := "/portal/operator/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK {
		t.Fatalf("the handoff form returned %d", status)
	}
	form := projectHandoffForm(t, b, path, body)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deletion := beginFixtureTransaction(ctx, t, owner)
	release := func() {
		if err := deletion.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Error("could not release the pending account deletion")
		}
	}
	if _, err := deletion.Exec(ctx, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at)
 SELECT client_issuer,client_subject,'fictional-customers','2026-01-01T00:00:00Z' FROM portal_orders WHERE request_id=$1`,
		proposalRequestID); err != nil {
		t.Fatal(err)
	}
	response, _ := startBrowserRequest(t, b, http.MethodPost, path+"/handoff", form, b.site.URL, release)
	waitForFixtureDatabaseLock(ctx, t, owner, `SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE locktype='advisory' AND NOT granted AND $1=ANY(pg_blocking_pids(pid)))`, deletion.Conn().PgConn().PID())
	if err := deletion.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-response:
		if result.status != http.StatusSeeOther {
			t.Fatalf("the delivery was lost after account deletion: %d", result.status)
		}
	case <-ctx.Done():
		t.Fatal("the delivery did not finish after account deletion")
	}
	var retained int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("the delivery queued an invitation for the deleted account: %d, %v", retained, err)
	}
}

func checkReviewQueueAccountRetention(t *testing.T, b *browserFixture, reference string) {
	t.Helper()
	ctx := t.Context()
	owner := migrationDB(t)
	fixtureExec(t, owner, `DELETE FROM portal_project_handoffs WHERE request_id=$1`, proposalRequestID)
	var unlinked bool
	if err := owner.QueryRow(ctx, `SELECT handoff_event IS NULL FROM portal_review_invitation_queue WHERE reference=$1::uuid`,
		reference).Scan(&unlinked); err != nil || !unlinked {
		t.Fatalf("removing the handoff did not revoke eligibility and retain the account limit: %t, %v", unlinked, err)
	}
	tag, err := owner.Exec(ctx, `INSERT INTO portal_review_invitation_queue(issuer,subject,verified_at)
 SELECT client_issuer,client_subject,now() FROM portal_orders WHERE request_id=$1 ON CONFLICT DO NOTHING`, proposalRequestID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Fatalf("the same account acquired another invitation after its first evidence was removed: %v", err)
	}
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at)
 SELECT client_issuer,client_subject,'fictional-customers','2026-01-01T00:00:00Z' FROM portal_orders WHERE request_id=$1`, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	var retained int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("deleting the account retained an invitation entry: %d, %v", retained, err)
	}
}
