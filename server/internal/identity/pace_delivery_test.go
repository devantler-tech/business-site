package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPaceDeliveryFreesOnePlaceUntilReopened(t *testing.T) {
	q, id := newDeliveryPace(t)
	ctx := t.Context()
	p := deliveryClient(t, q)
	lease := q.claims(t, id, "")
	var order string
	if err := q.pool.QueryRow(ctx, "SELECT project_order_id FROM portal_requests WHERE id=$1", id).Scan(&order); err != nil {
		t.Fatal(err)
	}
	for range paceRequestLimit - 1 {
		q.feature(t, order, time.Now())
	}

	check := func(done bool) {
		t.Helper()
		stage, finished := requestStage("feature-received"), 0
		if done {
			stage, finished = "request-closed", 1
		}
		rows, err := q.svc.readRequests(ctx, p, id)
		if err != nil || len(rows) != 1 || (rows[0].FinishedFeature() != nil) != done || rows[0].Editable == done {
			t.Fatalf("wrong receipt after delivery (finished %t): %v", done, err)
		}
		stages, err := q.svc.readRequestStages(ctx, lease.Client, rows)
		if err != nil || stages[id] != stage {
			t.Fatalf("history shows %q, want %q: %v", stages[id], stage, err)
		}
		inbox, err := q.svc.readTriage(ctx, q.operator, id, triageCursor{}, triageListQuery{})
		if err != nil || len(inbox) != 1 || (inbox[0].Closed != nil) != done {
			t.Fatalf("operator inbox disagrees with receipt: %v", err)
		}
		_, state, err := q.svc.readOperatorOrder(ctx, q.operator, id)
		if err != nil || state == nil || (state.Closed != nil) != done {
			t.Fatalf("operator detail disagrees with receipt: %v", err)
		}
		selection := requestSelection{projectOrder: order, openOnly: true, limit: paceRequestLimit}
		open, err := q.svc.readRequestRows(ctx, p, "", selection)
		if err != nil || len(open) != paceRequestLimit-finished || (open[0].ID == id) == done {
			t.Fatalf("wrong open features after delivery: %d, %v", len(open), err)
		}
		var closed, outstanding int
		month := monthPeriod(time.Now().In(copenhagen))
		err = q.pool.QueryRow(ctx, paceUsageTotals(q.svc.deliveryReady(ctx)), month, lease.Client, 100+vatPercent).
			Scan(nil, nil, nil, &closed, &outstanding, nil)
		if err != nil || closed != finished || outstanding != len(open) {
			t.Fatalf("monthly report shows %d finished and %d open: %v", closed, outstanding, err)
		}
	}
	check(false)
	event := deliverFixture(t, q, lease)
	check(true)
	if err := q.svc.closeRequest(ctx, q.operator, id); !errors.Is(err, errProposalConflict) {
		t.Fatalf("old form could close a delivered request: %v", err)
	}
	edit := projectRequest{ID: id, Key: secret(), Product: "website", Title: "A new title", Brief: "Menu page"}
	if err := q.svc.persistRequestRevision(ctx, p, edit, nil); !errors.Is(err, errRequestConflict) {
		t.Fatalf("a stale edit was not refused: %v", err)
	}
	tx := beginFixtureTransaction(ctx, t, q.pool)
	cancel, err := q.svc.inspectCancellation(ctx, tx, id, lease.Client, "en")
	if err != nil || !cancel.Refused {
		t.Fatalf("cancellation available after delivery: %v", err)
	}
	rollbackProposalWrite(ctx, tx)

	setEligibilityFlags(t, q.browserFixture, without(deliveryFlags(), "portal-work-delivery"))
	check(false)
	edit.ID, edit.ProjectOrder = "", order
	guard := func(context.Context, pgx.Tx, string) error { return nil }
	if _, err := q.svc.persistRequest(ctx, p, edit, guard); !errors.Is(err, errPaceRequestLimit) {
		t.Fatalf("a disabled delivery freed a place: %v", err)
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	if err := q.svc.decideDelivery(ctx, q.operator, id, event, "reopen", nil); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := q.svc.persistRequest(ctx, p, edit, guard); !errors.Is(err, errPaceRequestLimit) {
		t.Fatalf("a reopened feature still freed a place: %v", err)
	}
	deliverFixture(t, q, q.claims(t, id, ""))
	if _, err := q.svc.persistRequest(ctx, p, edit, guard); err != nil {
		t.Fatalf("a delivered feature did not free a place: %v", err)
	}
}
