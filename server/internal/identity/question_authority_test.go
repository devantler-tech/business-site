package identity

import (
	"errors"
	"testing"
)

// A successful eligibility check on a replacement approval must not carry
// a draft across windows. The same rule holds for repairs and paid features.
func TestWorkReviewQuestionPendingAuthority(t *testing.T) {
	t.Run("replacement approval", func(t *testing.T) {
		q := newQueueFixture(t)
		checkPendingAuthority(t, q, proposalRequestID, "", func() { q.approve(t, proposalRequestID) })
	})
	t.Run("revoked task", func(t *testing.T) {
		q, m, task := newFixQueueFixture(t)
		checkPendingAuthority(t, q, proposalRequestID, task, func() { m.revoke(t, "recorded", m.operator, task) })
	})
	t.Run("refunded feature", func(t *testing.T) {
		q, feature := newDeliveryPace(t)
		checkPendingAuthority(t, q, feature, "", func() { changeFixtureFunding(t, "refunded") })
	})
}

func checkPendingAuthority(t *testing.T, q *queueFixture, request, task string, invalidate func()) {
	t.Helper()
	ctx := t.Context()
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language='en' WHERE id=$1`, request)
	held := q.claims(t, request, task)
	ask := questionInput(held, "Which page is missing?")
	if status, err := q.svc.askWork(ctx, q.worker, ask, admitted); err != nil || status != "review" {
		t.Fatal("draft refused", status, err)
	}
	reader := fixtureWorker(q.browserFixture, "independent-reviewer")
	draft, err := q.svc.nextQuestion(ctx, reader, admitted)
	if err != nil || draft == nil || draft.Question != ask.Question {
		t.Fatal("missing authorized draft", err)
	}
	invalidate()
	if next, err := q.svc.nextQuestion(ctx, reader, admitted); next != nil || !errors.Is(err, workStopped) {
		t.Error("reviewer could read a draft after authority ended", err)
	}
	if status, err := q.svc.askWork(ctx, q.worker, ask, admitted); status != "" || !errors.Is(err, workStopped) {
		t.Error("worker still saw a pending review after authority ended", status, err)
	}
	d := questionDecision{Event: draft.Event, Key: draft.Key, Decision: "pass"}
	if err := q.svc.reviewQuestion(ctx, reader, d, admitted); !errors.Is(err, workStopped) {
		t.Fatal("a prior review could publish the stale draft", err)
	}
}
