package identity

import (
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"testing"
)

func questionFlags() map[string]memprovider.InMemoryFlag {
	flags := without(deliveryFlags(), "portal-work-delivery")
	key := "portal-work-questions"
	flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	return flags
}

func questionInput(lease *workLease, code string) workQuestion {
	return workQuestion{Key: secret(), Fence: lease.Fence, Event: lease.Event, Question: code}
}

// draftFixture has one question that waits for the reviewer.
func draftFixture(t *testing.T) (*queueFixture, *workLease, Principal, workQuestion) {
	t.Helper()
	q, lease, reviewer := pendingFixture(t)
	ask := questionInput(lease, "Which page is missing?")
	if status, err := q.svc.askWork(t.Context(), q.worker, ask, admitted); err != nil || status != "review" {
		t.Fatal("draft", status, err)
	}
	return q, lease, reviewer, ask
}

func askFixture(t *testing.T, q *queueFixture, lease *workLease, text string) int64 {
	t.Helper()
	ask := questionInput(lease, text)
	for range 2 {
		if status, err := q.svc.askWork(t.Context(), q.worker, ask, admitted); err != nil || status != "review" {
			t.Fatalf("ask: %q, %v", status, err)
		}
	}
	event := reviewFixture(t, q, "pass", "")
	if status, err := q.svc.askWork(t.Context(), q.worker, ask, admitted); err != nil || status != "waiting" {
		t.Fatalf("retry: %q, %v", status, err)
	}
	return event
}

func reviewFixture(t *testing.T, q *queueFixture, decision, reason string) int64 {
	t.Helper()
	ctx := t.Context()
	reviewer := fixtureWorker(q.browserFixture, "independent-reviewer")
	draft, err := q.svc.nextQuestion(ctx, reviewer, admitted)
	if err != nil || draft == nil {
		t.Fatalf("draft: %v, %v", draft, err)
	}
	d := questionDecision{Event: draft.Event, Key: draft.Key, Decision: decision, Reason: reason}
	for range 2 {
		if err := q.svc.reviewQuestion(ctx, reviewer, d, admitted); err != nil {
			t.Fatalf("decision: %v", err)
		}
	}
	if decision == "rewrite" {
		return 0
	}
	var event int64
	if err := q.pool.QueryRow(ctx, `SELECT event FROM public.portal_question_history() ORDER BY event DESC LIMIT 1`).Scan(&event); err != nil {
		t.Fatal(err)
	}
	return event
}

func pendingFixture(t *testing.T) (*queueFixture, *workLease, Principal) {
	t.Helper()
	q := newQueueFixture(t)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language='en'`)
	return q, q.claims(t, proposalRequestID, ""), fixtureWorker(q.browserFixture, "independent-reviewer")
}
