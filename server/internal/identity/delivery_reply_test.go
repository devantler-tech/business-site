package identity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
)

// A customer can first clarify a request, then report a problem with
// its delivery. The replacement must satisfy both pieces of evidence.
func TestWorkLeaseDeliveryBindsReplyAndProblem(t *testing.T) {
	q, first, _ := pendingFixture(t)
	ctx := t.Context()
	flags := questionFlags()
	flags["portal-work-delivery"] = deliveryFlags()["portal-work-delivery"]
	setEligibilityFlags(t, q.browserFixture, flags)
	const question = "Which menu should appear?"
	asked := askFixture(t, q, first, question)
	answer := projectFeedback{Answer: "answer", Details: "The lunch menu."}
	if err := q.svc.answerQuestion(ctx, deliveryClient(t, q), first.Request, asked, answer, nil); err != nil {
		t.Fatal(err)
	}
	clarified := q.claims(t, first.Request, "")
	if !slices.Equal(clarified.Answers, []string{question + ": " + answer.Details}) {
		t.Fatal("missing reply")
	}
	setEligibilityFlags(t, q.browserFixture, without(questionFlags(), "portal-work-eligibility"))
	if l, err := q.svc.currentWork(ctx, q.worker, admitted); err == nil || l != nil {
		t.Fatal("read replies after the project switch closed")
	}
	setEligibilityFlags(t, q.browserFixture, flags)
	problem := reportProblem(t, q, clarified)
	held := q.claims(t, first.Request, "")
	view := workerLeaseResponse(held)
	if view.DeliveryProblem == nil || *view.DeliveryProblem != problem || !slices.Equal(view.CustomerAnswers, clarified.Answers) {
		t.Fatal("worker needs the clarification and report together")
	}
	fields := []string{held.Title, held.Brief, held.Scope, held.Deliverables, held.Kind, held.Fix, held.Instruction,
		"delivery-problem", strconv.FormatInt(problem.Event, 10), problem.Details, "customer-answers", clarified.Answers[0]}
	raw, err := json.Marshal(fields)
	if err != nil || workRequestDigest(held) != workProofDigest(string(raw)) {
		t.Fatal("replacement evidence does not cover both customer inputs")
	}
	report := deliveryReport(t, q, held)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	if err := q.svc.releaseWork(ctx, q.worker, report, admitted); !errors.Is(err, workStopped) {
		t.Fatal("closed question switch weakened the required evidence", err)
	}
	setEligibilityFlags(t, q.browserFixture, flags)
	// Change the fixture during the live check, after verifying the signed
	// digest. The final transaction must notice the different reply.
	q.svc.workers.proof.check = func(context.Context, string, string) bool {
		fixtureExec(t, q.owner, `UPDATE portal_work_replies SET answer='The evening menu.' WHERE question=$1`, asked)
		return true
	}
	if err := q.svc.releaseWork(ctx, q.worker, report, admitted); !errors.Is(err, workChanged) {
		t.Fatal("reply changed during the live check", err)
	}
	current, err := q.svc.currentWork(ctx, q.worker, admitted)
	if err != nil || current == nil || current.Fence != held.Fence || current.DeliveryProblem == nil || *current.DeliveryProblem != problem ||
		!slices.Equal(current.Answers, []string{question + ": The evening menu."}) {
		t.Fatal("wrong window after stale receipt", err)
	}
	deliverFixture(t, q, current)
}
