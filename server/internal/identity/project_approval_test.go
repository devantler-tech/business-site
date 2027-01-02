package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A real share by the configured operator, followed by a customer order
// through the native forms. Nobody visits the work review page to approve it.
func sharedProjectFixture(t *testing.T) *queueFixture {
	t.Helper()
	b := newBrowserFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	seedTriageRequest(t, b, proposalRequestID, "Fictional request", time.Now().UTC())
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	b.as(sharedOperator)
	b.finish(b.start())
	op := authenticateExistingMember(t, b, sharedOperator)
	session := b.client
	saveFixtureProposal(t, b, serviceProposalForm(t, b, proposalServiceSoftware))
	second := serviceProposalForm(t, b, proposalServiceSoftware)
	second.Set("scope", "A different fictional offer")
	saveFixtureProposal(t, b, second)
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "1", "share"))
	acceptanceFlags(t, b, true, true, true, true, true, true)
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	acceptFixtureForBilling(t, b)
	placeInvoiceOrder(t, b)
	fake, cfg := newFakeNumina(t)
	paidInvoiceOrder(t, b, fake, cfg)
	b.client = session
	setEligibilityFlags(t, b, queueFlags())
	q := &queueFixture{b, migrationDB(t), op, fixtureWorker(b, "fictional-worker")}
	q.target(t, proposalRequestID, fixtureRepository)
	return q
}

func confirmSharedProject(t *testing.T, q *queueFixture) {
	t.Helper()
	if err := q.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkApprovalProjectLifetime(t *testing.T) {
	q := sharedProjectFixture(t)
	ctx := t.Context()
	assertEligibilityState(t, q.browserFixture, q.operator, eligibilityConfirmationPending)
	q.idle(t, "no sender receipt")
	confirmSharedProject(t, q)
	assertEligibilityState(t, q.browserFixture, q.operator, eligibilityEligible)
	checks := 0
	deny := func(context.Context, pgx.Tx) error {
		checks++
		if checks == 1 { // The initial idle-slot check can pass.
			return nil
		}
		return ErrDenied
	}
	if lease, err := q.svc.claimWork(ctx, q.worker, secret(), deny); lease != nil || !errors.Is(err, ErrDenied) || checks != 2 {
		t.Fatal("claim passed the final refusal", err)
	}
	var receipts int
	if err := q.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_work_approvals)+(SELECT count(*) FROM portal_service_fulfillments)`).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatal("a read or refused claim recorded authority", err)
	}
	first := q.claims(t, proposalRequestID, "")
	if err := q.pool.QueryRow(ctx, `SELECT count(*) FROM portal_service_fulfillments f
 JOIN portal_service_consumers c ON (c.fulfillment_id,c.aggregate_id)=(f.id,f.order_id)
 JOIN portal_work_approvals a ON (a.request_id,a.order_id,a.content_hash)=(f.request_id,f.order_id,f.proposal_sha256)
 WHERE a.shared_by=$1 AND f.service_kind='software'`, q.operator.membershipIncarnation).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("the claim did not bind the exact shared order", err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_work_approvals SET decided_at=decided_at-interval '60 days',expires_at=expires_at-interval '60 days'`)
	next := q.renew(t, first)
	if left := time.Until(next.Expires); left < 29*time.Minute || left > 31*time.Minute {
		t.Fatal("wrong renewed window", left)
	}
	q.release(t, next, "paused")
	again := q.claims(t, proposalRequestID, "")
	review, err := q.svc.readWorkReview(ctx, q.operator, proposalRequestID, false, triageCursor{})
	if err != nil || review.State != workCurrent || !review.Current.ByShare || !review.Current.Expires.IsZero() || len(review.History) != 1 || review.Pointer.Generation != 1 {
		t.Fatal("second turn did not retain the single approval", err)
	}
	for lang, word := range map[string]string{"en": "no approval deadline", "da": "uden frist"} {
		status, body, _ := q.request("GET", workReviewPath+"?lang="+lang, nil, "")
		if status != 200 || strings.Count(body, word) != 2 || strings.Contains(body, "0001-01-01") {
			t.Errorf("%s review does not show the current approval and history (%d)", lang, status)
		}
	}
	input := workRevocationInput{Key: secret(), Approval: review.Current.ID, Expected: 1}
	if err := q.svc.revokeWorkApproval(ctx, q.operator, proposalRequestID, input); err != nil {
		t.Fatal(err)
	}
	q.refuses(t, "revoked approval", workStopped, again)
	q.release(t, again, "paused")
	q.idle(t, "revoked approval")
	assertEligibilityState(t, q.browserFixture, q.operator, eligibilityApprovalRequired)
}

func TestWorkApprovalProjectAuthority(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	ctx := t.Context()
	owner := q.svc.projectApprover()
	other := owner
	other.Issuer = "https://other.invalid"
	if owner.sharedProject(other) {
		t.Fatal("accepted a subject at another broker")
	}
	other = owner
	other.Client = "another-workspace"
	if owner.sharedProject(other) {
		t.Fatal("accepted an operator outside the company workspace")
	}
	for _, subjects := range [][]string{{operatorSubject}, {operatorSubject, sharedOperator}} {
		if err := q.svc.LinkOperators(subjects); err != nil {
			t.Fatal(err)
		}
		q.idle(t, "wrong or ambiguous maintainer")
	}
	if err := q.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	for _, gate := range []string{"portal-work-queue", "portal-work-eligibility", "portal-work-approvals", "portal-proposal-sharing"} {
		flags := queueFlags()
		delete(flags, gate)
		setEligibilityFlags(t, q.browserFixture, flags)
		lease, err := q.svc.claimWork(ctx, q.worker, secret(), admitted)
		var want error
		if gate == "portal-work-queue" {
			want = ErrDenied
		}
		if lease != nil || !errors.Is(err, want) {
			t.Fatal("claim without", gate, err)
		}
	}
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	lease := q.claims(t, proposalRequestID, "")
	if err := q.svc.LinkOperators([]string{operatorSubject}); err != nil {
		t.Fatal(err)
	}
	q.refuses(t, "the operator grant changed", workStopped, lease)
	q.release(t, lease, "paused")
	q.idle(t, "the original grant was removed")
}

func TestWorkApprovalProjectOriginalMemberships(t *testing.T) {
	for _, role := range []string{"client", "operator"} {
		t.Run(role, func(t *testing.T) {
			q := sharedProjectFixture(t)
			confirmSharedProject(t, q)
			lease := q.claims(t, proposalRequestID, "")
			fixtureExec(t, q.owner, `UPDATE portal_memberships SET revoked=true WHERE role=$1`, role)
			q.refuses(t, "revocation", workStopped, lease)
			fixtureExec(t, q.owner, `UPDATE portal_memberships SET revoked=false WHERE role=$1`, role)
			q.refuses(t, "restored membership", workStopped, lease)
			q.release(t, lease, "paused")
			q.idle(t, "restored membership")
		})
	}
}

func TestWorkApprovalProjectFirstCharge(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	for _, tc := range []struct{ what, change, undo string }{
		{"monthly price", "UPDATE portal_orders SET monthly_minor=monthly_minor+100", "UPDATE portal_orders SET monthly_minor=monthly_minor-100"},
		{"tax split", "UPDATE portal_order_charges SET net_minor=net_minor+1,vat_minor=vat_minor-1",
			"UPDATE portal_order_charges SET net_minor=net_minor-1,vat_minor=vat_minor+1"},
		{"funded amount", "UPDATE portal_order_charges SET gross_minor=gross_minor-125,net_minor=net_minor-100,vat_minor=vat_minor-25",
			"UPDATE portal_order_charges SET gross_minor=gross_minor+125,net_minor=net_minor+100,vat_minor=vat_minor+25"},
		{"one-time price", `UPDATE portal_orders SET one_time_minor=one_time_minor+125;
 UPDATE portal_order_charges SET gross_minor=gross_minor+125,net_minor=net_minor+100,vat_minor=vat_minor+25`,
			`UPDATE portal_orders SET one_time_minor=one_time_minor-125;
 UPDATE portal_order_charges SET gross_minor=gross_minor-125,net_minor=net_minor-100,vat_minor=vat_minor-25`},
		{"no settlement", `UPDATE portal_order_charges SET state='booked',settled_at=NULL`,
			`UPDATE portal_order_charges SET state='settled',settled_at=clock_timestamp()`},
	} {
		t.Run(tc.what, func(t *testing.T) {
			fixtureExec(t, q.owner, tc.change)
			defer fixtureExec(t, q.owner, tc.undo)
			assertEligibilityState(t, q.browserFixture, q.operator, eligibilityApprovalRequired)
			q.idle(t, tc.what)
		})
	}
	changeFixtureFunding(t, "no-early-start")
	q.idle(t, "no right to start yet")
	changeFixtureFunding(t, "period-passed")
	q.claims(t, proposalRequestID, "")
}

// Keep the first accepted offer in place and use the fixture owner to
// simulate later evidence that the ordinary order writer would refuse.
func TestWorkApprovalProjectStops(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	for _, tc := range []struct{ what, change, undo string }{
		{"new share", `INSERT INTO portal_proposal_visibility
 (request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,
 operator_issuer,operator_subject,operator_client,operator_incarnation,content_hash)
 SELECT v.request_id,v.client_id,2,1,2,2,'share',repeat('X',26),v.operator_issuer,v.operator_subject,
 v.operator_client,v.operator_incarnation,p.content_sha256 FROM portal_proposal_visibility v
 JOIN portal_proposals p ON p.request_id=v.request_id AND p.version=2`, "DELETE FROM portal_proposal_visibility WHERE event=2"},
		{"refund", `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'refunded','ch_fixture' FROM portal_order_charges`, "DELETE FROM portal_charge_reversals"},
		{"dispute", `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture' FROM portal_order_charges`, "DELETE FROM portal_charge_reversals"},
		{"withdrawal", `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`, "DELETE FROM portal_order_withdrawals"},
		{"early start", "UPDATE portal_orders SET early_start_at=NULL", "UPDATE portal_orders SET early_start_at=placed_at"},
		{"confirmation", "DELETE FROM portal_mail_deliveries", "INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM portal_mail_outbox"},
		{"closure", `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT request_id,client_id,operator_issuer,operator_subject FROM portal_work_approvals`, "DELETE FROM portal_request_closures"},
		{"completion", `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT order_id,operator_issuer,operator_subject FROM portal_work_approvals`, "DELETE FROM portal_order_completions"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			lease := q.claims(t, proposalRequestID, "")
			fixtureExec(t, q.owner, tc.change)
			defer fixtureExec(t, q.owner, tc.undo)
			if tc.what == "closure" || tc.what == "completion" {
				assertEligibilityState(t, q.browserFixture, q.operator, eligibilityClosed)
			}
			q.refuses(t, tc.what, workStopped, lease)
			q.release(t, lease, "paused")
			q.idle(t, tc.what)
		})
	}
	lease := q.claims(t, proposalRequestID, "")
	changeFixtureFunding(t, "reference")
	q.refuses(t, "changed payment reference", workStopped, lease)
	q.release(t, lease, "paused")
	q.idle(t, "changed payment reference")
}

func TestWorkApprovalProjectHold(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	lease := q.claims(t, proposalRequestID, "")
	q.decide(t, "recorded", proposalRequestID, nil, "held", "legal", nil)
	lease.Event = q.latest(t, proposalRequestID, nil)
	q.refuses(t, "maintainer hold", workStopped, lease)
	q.age(t, 31*time.Minute)
	q.idle(t, "maintainer hold")
}
