package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func deliveryClient(t *testing.T, q *queueFixture) Principal {
	t.Helper()
	var name string
	if err := q.pool.QueryRow(t.Context(), `SELECT client_subject FROM portal_proposal_acceptances WHERE request_id=$1`, proposalRequestID).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return authenticateExistingMember(t, q.browserFixture, name)
}

func TestWorkLeaseDeliveryStopsAfterTwoFailedReports(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	lease := q.claim(t)
	report := deliveryReport(t, q, lease)
	if err := q.svc.releaseWork(ctx, q.worker, report, admitted); !errors.Is(err, workStopped) {
		t.Fatalf("proof accepted with delivery off: %v", err)
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	for index, failure := range []string{"missing", "unreadable"} {
		if index > 0 {
			lease = q.claims(t, lease.Request, lease.Task)
		}
		report = deliveryReport(t, q, lease)
		report.Proof = []string{"", "fictional"}[index]
		for range 2 {
			if err := q.svc.releaseWork(ctx, q.worker, report, admitted); err != nil {
				t.Fatal(err)
			}
		}
		report.Proof += "changed"
		if err := q.svc.releaseWork(ctx, q.worker, report, admitted); !errors.Is(err, workChanged) {
			t.Fatalf("changed proof replayed: %v", err)
		}
		event, state, reason := deliveryState(t, q, lease)
		if state != []string{"retry", "stopped"}[index] || reason != failure {
			t.Fatalf("got %s, %s", state, reason)
		}
		if index == 1 {
			q.idle(t, "twice failed")
			if err := q.svc.decideDelivery(ctx, q.operator, lease.Request, event, "reopen", nil); err != nil {
				t.Fatal(err)
			}
			q.claims(t, lease.Request, "")
		}
	}
}

func TestWorkLeaseDeliveryReopensOnlyTheSameWork(t *testing.T) {
	for _, class := range []workClass{workFix, workFeature, workProject} {
		t.Run(string(class), func(t *testing.T) {
			var q *queueFixture
			switch class {
			case workFix:
				q, _, _ = newFixQueueFixture(t)
			case workFeature:
				q, _ = newDeliveryPace(t)
			case workProject:
				q = newQueueFixture(t)
			}
			ctx := t.Context()
			setEligibilityFlags(t, q.browserFixture, deliveryFlags())
			lease := q.claim(t)
			if lease == nil || lease.Class != class {
				t.Fatalf("unavailable %s", class)
			}
			customer := deliveryClient(t, q)
			event := deliverFixture(t, q, lease)
			q.idle(t, "reported work")
			other := enroll(t, q.svc, q.f, "another-bakery", "elsewhere", "client")
			problem := projectFeedback{Answer: "problem", Details: "The link is missing."}
			answer := func(p Principal) error { return q.svc.answerDelivery(ctx, p, lease.Request, event, problem, nil) }
			if answer(other) == nil {
				t.Fatal("other customer reopened work")
			}
			setEligibilityFlags(t, q.browserFixture, queueFlags())
			if answer(customer) == nil {
				t.Fatal("disabled response")
			}
			setEligibilityFlags(t, q.browserFixture, deliveryFlags())
			if err := answer(customer); err != nil {
				t.Fatal(err)
			}
			if answer(customer) == nil {
				t.Fatal("stale response changed the work again")
			}
			if class != workProject {
				seen, _, _ := deliveryState(t, q, lease)
				decide := func(event int64, action string) error {
					return q.svc.decideDelivery(ctx, q.operator, lease.Request, event, action, nil)
				}
				if decide(event, "finish") == nil {
					t.Fatal("operator could overwrite a later decision")
				}
				if err := decide(seen, "finish"); err != nil {
					t.Fatal(err)
				}
				q.idle(t, "operator finish")
				seen, _, _ = deliveryState(t, q, lease)
				if err := decide(seen, "reopen"); err != nil {
					t.Fatal(err)
				}
			}
			q.claims(t, lease.Request, lease.Task)
		})
	}
}

func TestWorkLeaseDeliveryConfirmationRequiresCurrentEvidence(t *testing.T) {
	for _, change := range []string{"withdrawn", "refunded", "disputed", "unsettled", "repository", "site", "gate", "session", "approval"} {
		t.Run(change, func(t *testing.T) {
			q := newQueueFixture(t)
			setEligibilityFlags(t, q.browserFixture, deliveryFlags())
			p := deliveryClient(t, q)
			event := deliverFixture(t, q, q.claim(t))
			var check workResponseCheck
			switch change {
			case "repository":
				q.target(t, proposalRequestID, "devantler-tech/other")
			case "site":
				q.svc.workers.proof.check = nil
			case "gate":
				setEligibilityFlags(t, q.browserFixture, queueFlags())
			case "session":
				check = func(context.Context, pgx.Tx, string) error { return ErrDenied }
			case "approval":
				q.approve(t, proposalRequestID)
			default:
				changeFixtureFunding(t, change)
			}
			if err := q.svc.answerDelivery(t.Context(), p, proposalRequestID, event, projectFeedback{Answer: "works"}, check); err == nil {
				t.Fatal("accepted after " + change)
			}
			assertDeliveryRecords(t, q, 0)
		})
	}
}

func assertDeliveryRecords(t *testing.T, q *queueFixture, want int) {
	t.Helper()
	for _, table := range []string{"portal_order_completions", "portal_project_handoffs", "portal_project_feedback", "portal_delivery_answers"} {
		var got int
		if err := q.owner.QueryRow(t.Context(), "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&got); err != nil || got != want {
			t.Fatalf("%s has %d, want %d: %v", table, got, want, err)
		}
	}
}

func deliveryBillingFixture(t *testing.T, hosted bool) *queueFixture {
	t.Helper()
	var b *browserFixture
	if hosted {
		b, _ = orderWithCheckoutPace(t)
	} else {
		b = proposalFixture(t)
		sharingFlags(t, b, true, true, true, true, true)
		form := serviceProposalForm(t, b, proposalServiceSoftware)
		form.Set("monthly_dkk", "0")
		form.Set("monthly_terms", "No recurring charge")
		dropFixtureProcessingSchedule(form)
		saveFixtureProposal(t, b, form)
		acceptFixtureForBilling(t, acceptanceFixtureForDraft(t, b))
		checkout, _ := orderFormFields(t, b, "en")
		checkout.Set("collection", "invoice")
		if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", checkout, b.site.URL); status != 303 {
			t.Fatalf("standalone order returned %d", status)
		}
	}
	fake, cfg := newFakeNumina(t)
	paidInvoiceOrder(t, b, fake, cfg)
	q := &queueFixture{b, migrationDB(t), authenticateExistingMember(t, b, "proposal-operator"), fixtureWorker(b, "fictional-builder")}
	setEligibilityFlags(t, b, deliveryFlags())
	fixtureExec(t, q.owner, `INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM portal_mail_outbox WHERE kind='order-confirmation' ON CONFLICT DO NOTHING`)
	q.approve(t, proposalRequestID)
	q.target(t, proposalRequestID, fixtureRepository)
	return q
}

func TestWorkLeaseDeliveryHasTheSameEffectAsOperatorCompletion(t *testing.T) {
	type effects struct {
		OneTime, Monthly, PaceMonthly                int64
		Settled, Completed, RightEnded, Withdrawable bool
		Starts, Charges                              int
		Pace, Month                                  string
	}
	run := func(t *testing.T, hosted, manual bool) effects {
		q := deliveryBillingFixture(t, hosted)
		ctx := t.Context()
		p := deliveryClient(t, q)
		order := func() *projectOrder {
			o, err := q.svc.readClientOrder(ctx, p, proposalRequestID)
			if err != nil || o == nil {
				t.Fatal("order unavailable", err)
			}
			return o
		}
		paid := order()
		if paid.Completed != nil || !paid.Withdrawable() {
			t.Fatal("expected open order in withdrawal period")
		}
		if manual {
			if err := q.svc.completeOrderWork(ctx, q.operator, proposalRequestID, paid.ID, true); err != nil {
				t.Fatal(err)
			}
		} else {
			lease := q.claims(t, proposalRequestID, "")
			event := deliverFixture(t, q, lease)
			assertDeliveryRecords(t, q, 0)
			if count, _, _, _ := paceAgreements(t, q.browserFixture); count != 0 {
				t.Fatal("silence started Pace")
			}
			confirm := func() error {
				return q.svc.answerDelivery(ctx, p, proposalRequestID, event, projectFeedback{Answer: "works"}, nil)
			}
			if err := confirm(); err != nil {
				t.Fatal("could not confirm", err)
			}
			if confirm() == nil {
				t.Fatal("stale confirmation accepted")
			}
			assertDeliveryRecords(t, q, 1)
		}
		o := order()
		count, addon, month, monthly := paceAgreements(t, q.browserFixture)
		effect := effects{o.OneTimeMinor, o.MonthlyMinor, monthly, chargeStates(t, q.browserFixture)["acceptance"] == "settled", o.Completed != nil, o.RightEnded(), o.Withdrawable(), count, len(o.Charges), addon, month}
		if !effect.Completed || !effect.Settled || effect.Charges != len(paid.Charges) || effect.OneTime != paid.OneTimeMinor || effect.Monthly != paid.MonthlyMinor ||
			effect.RightEnded == hosted || effect.Withdrawable != hosted || (hosted && (count != 1 || addon != "pace-medium" || monthly != 167400 || month != monthPeriod(currentMonth(time.Now()).AddDate(0, 1, 0)))) || (!hosted && count != 0) {
			t.Fatalf("unexpected completion effects %+v", effect)
		}
		return effect
	}
	for _, hosted := range []bool{false, true} {
		manual := run(t, hosted, true)
		if automatic := run(t, hosted, false); automatic != manual {
			t.Errorf("automatic %+v operator %+v", automatic, manual)
		}
	}
}
