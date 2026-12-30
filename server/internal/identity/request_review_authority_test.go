package identity

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestWorkReviewTransactionBoundary(t *testing.T) {
	r := newReport(t, false)
	ctx := t.Context()
	unexpected := func(context.Context, pgx.Tx, string) error { return errTriageStorage }
	if err := r.svc.reviewTransaction(ctx, r.reader, nil, unexpected); !errors.Is(err, ErrDenied) {
		t.Fatal("review opened without a grant check", err)
	}
	closeReview := func() {
		setEligibilityFlags(t, r.browserFixture, without(paceQueueFlags(), "portal-pace-unattended"))
	}
	if err := r.svc.reviewTransaction(ctx, r.reader, admitted, func(context.Context, pgx.Tx, string) error {
		closeReview()
		return nil
	}); !errors.Is(err, ErrDenied) {
		t.Fatal("review committed after the switch closed", err)
	}
	if err := r.svc.reviewTransaction(ctx, r.reader, admitted, unexpected); !errors.Is(err, ErrDenied) {
		t.Fatal("review opened after the switch closed", err)
	}
	setEligibilityFlags(t, r.browserFixture, paceQueueFlags())
	r.submit(t, "The contact link is broken.")
	denied := func(context.Context, pgx.Tx) error { return ErrDenied }
	if brief, err := r.svc.nextWorkReview(ctx, r.reader, denied); brief != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("read survived a revoked grant", err)
	}
	brief, err := r.svc.nextWorkReview(ctx, r.reader, admitted)
	if err != nil || brief == nil {
		t.Fatal("missing review", err)
	}
	v := workReviewVerdict{Token: brief.Token, Class: "fix", Explanation: " Untrimmed "}
	if err := r.svc.recordWorkReview(ctx, r.reader, v, admitted); !errors.Is(err, errOperatorInput) {
		t.Fatal("accepted a malformed verdict", err)
	}
}

// A different order must be refused before looking up its private delivery record.
type reportProbe struct {
	pgx.Tx
	readDelivery bool
}

func (p *reportProbe) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "portal_mail_deliveries") {
		p.readDelivery = true
	}
	return p.Tx.QueryRow(ctx, sql, args...)
}

func TestWorkReviewRequiresSameAcceptedOrder(t *testing.T) {
	r := newReport(t, false)
	ctx := t.Context()
	var acceptance string
	if err := r.owner.QueryRow(ctx, "SELECT acceptance_id FROM portal_orders WHERE id=$1", r.order).Scan(&acceptance); err != nil {
		t.Fatal(err)
	}
	check := func(label, order, accepted string, want bool) {
		t.Helper()
		trial(t, r.pool, func(tx pgx.Tx) {
			probe := &reportProbe{Tx: tx}
			valid, err := r.svc.reportEvidence(ctx, probe, proposalRequestID, "private-client-key", order, accepted)
			if err != nil || valid != want || probe.readDelivery != want {
				t.Fatalf("%s evidence valid=%v delivery=%v err=%v", label, valid, probe.readDelivery, err)
			}
		})
	}
	check("matching", r.order, acceptance, true)
	check("wrong acceptance", r.order, secret(), false)
	check("wrong order", secret(), acceptance, false)
}

func TestWorkReviewQueueAdmission(t *testing.T) {
	r := newReport(t, false)
	ctx := t.Context()
	id := r.review(t, "The contact form no longer works.", "fix", "")
	listed := func(label string, want bool) {
		t.Helper()
		trial(t, r.pool, func(tx pgx.Tx) {
			items, _, err := r.svc.readWorkQueue(ctx, tx)
			if err != nil || (!want && len(items) != 0) || (want && (len(items) != 1 || items[0].Request != id || items[0].Task != reportedTask)) {
				t.Fatalf("%s queue items=%+v err=%v", label, items, err)
			}
		})
	}
	listed("approved", true)
	setEligibilityFlags(t, r.browserFixture, without(paceQueueFlags(), "portal-included-tasks"))
	listed("fix switch off", false)
	setEligibilityFlags(t, r.browserFixture, without(paceQueueFlags(), "portal-pace-unattended"))
	trial(t, r.pool, func(tx pgx.Tx) {
		if ok, err := r.svc.inspectReport(ctx, tx, id, "private-client-key", true); ok || err != nil {
			t.Fatal("inspected despite closed review gate", err)
		}
	})
	setEligibilityFlags(t, r.browserFixture, paceQueueFlags())
	r.svc.operators[sharedOperator] = false
	listed("unlinked maintainer", false)
	r.idle(t, "unlinked maintainer")
	r.svc.operators[sharedOperator] = true
	fixtureExec(t, r.owner, "UPDATE portal_orders SET monthly_minor=monthly_minor+100")
	listed("changed price", false)
	fixtureExec(t, r.owner, "UPDATE portal_orders SET monthly_minor=monthly_minor-100")
	listed("price restored", true)
	fixtureExec(t, r.owner, "DELETE FROM portal_mail_deliveries")
	listed("missing confirmation", false)
	r.idle(t, "missing confirmation")
}

func TestWorkReviewWinningLocksAndLateRelease(t *testing.T) {
	r := newReport(t, false)
	ctx := t.Context()
	id := r.review(t, "The contact link stopped working.", "fix", "")
	actor, key := r.actor(t), secret()
	locked := func(want bool) {
		t.Helper()
		var free bool
		err := r.owner.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(1869820518,hashtext($1))", proposalRequestID).Scan(&free)
		if err != nil || free == want {
			t.Fatalf("want project lock held=%v, free=%v err=%v", want, free, err)
		}
	}
	trial(t, r.pool, func(tx pgx.Tx) {
		if items, _, err := r.svc.readWorkQueue(ctx, tx); err != nil || len(items) != 1 {
			t.Fatal("missing report", err)
		}
		locked(false)
	})
	guard := func(ctx context.Context, tx pgx.Tx) error {
		lease, err := readWorkLease(ctx, tx, actor)
		if lease != nil {
			locked(true)
		}
		return err
	}
	w, err := r.svc.claimWork(ctx, r.worker, key, guard)
	if err != nil || w == nil || !w.Reviewed || w.Request != id {
		t.Fatal("missing reviewed lease", err)
	}
	locked(false)
	setEligibilityFlags(t, r.browserFixture, without(paceQueueFlags(), "portal-pace-unattended"))
	if lease, err := r.svc.claimWork(ctx, r.worker, key, admitted); lease != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("a replay bypassed the closed gate", err)
	}
	setEligibilityFlags(t, r.browserFixture, paceQueueFlags())
	next, err := r.svc.renewWork(ctx, r.worker, workRenewal{Fence: w.Fence, Event: w.Event, Key: secret()}, guard)
	if err != nil || next == nil || !next.Reviewed || next.Request != id {
		t.Fatal("missing renewed lease", err)
	}
	locked(false)
}
