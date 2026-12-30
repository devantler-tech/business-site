package identity

import (
	"errors"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

type classFixture struct {
	class workClass
	key   string
	setup func(*testing.T) *queueFixture
}

func classFixtures() []classFixture {
	return []classFixture{
		{workFix, "portal-included-tasks", func(t *testing.T) *queueFixture { q, _, _ := newFixQueueFixture(t); return q }},
		{workFeature, "portal-pace-work", func(t *testing.T) *queueFixture { q, _ := newDeliveryPace(t); return q }},
		{workProject, "portal-work-eligibility", newQueueFixture},
	}
}

func TestWorkLeaseDeliveryClassControls(t *testing.T) {
	for _, tc := range classFixtures() {
		t.Run(string(tc.class), func(t *testing.T) {
			q := tc.setup(t)
			ctx := t.Context()
			setEligibilityFlags(t, q.browserFixture, deliveryFlags())
			l := q.claim(t)
			if l == nil || l.Class != tc.class {
				t.Fatal("wrong fixture class")
			}
			p := deliveryClient(t, q)
			event := deliverFixture(t, q, l)
			problem := projectFeedback{Answer: "problem", Details: "The first link does not open."}
			attempt := func(action string, check workResponseCheck) error {
				if action == "problem" {
					return q.svc.answerDelivery(ctx, p, l.Request, event, problem, check)
				}
				return q.svc.decideDelivery(ctx, q.operator, l.Request, event, action, check)
			}
			guard := func(action string) {
				t.Helper()
				disable := func() { setEligibilityFlags(t, q.browserFixture, without(deliveryFlags(), tc.key)) }
				disable()
				if !q.svc.deliveryReady(ctx) || q.svc.workClassReady(ctx, tc.class) {
					t.Fatal("class switch did not act alone")
				}
				if err := attempt(action, nil); !errors.Is(err, ErrDenied) {
					t.Fatalf("%s allowed with %s off: %v", action, tc.key, err)
				}
				checkClassAtCommit(t, q, deliveryFlags(), tc.key, action, func() error { return attempt(action, nil) })
				if got, _, _ := deliveryState(t, q, l); got != event {
					t.Fatalf("%s left a change after refusal", action)
				}
			}
			guard("problem")
			guard("reopen")
			if err := attempt("problem", nil); err != nil {
				t.Fatal("enabled problem", err)
			}
			if tc.class == workProject {
				return
			}
			event, _, _ = deliveryState(t, q, l)
			guard("finish")
			if err := attempt("finish", nil); err != nil {
				t.Fatal("enabled finish", err)
			}
			event, _, _ = deliveryState(t, q, l)
			if err := attempt("reopen", nil); err != nil {
				t.Fatal("enabled reopen", err)
			}
		})
	}
}

func checkClassAtCommit(t *testing.T, q *queueFixture, flags map[string]memprovider.InMemoryFlag, key, action string, attempt func() error) {
	t.Helper()
	ctx := t.Context()
	gate := &finalRequestProvider{FeatureProvider: memprovider.NewInMemoryProvider(flags), key: key, blockAt: 2, blocked: make(chan struct{}), release: make(chan struct{})}
	if err := q.flags.SetProviderAndWait(ctx, gate); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- attempt() }()
	select {
	case <-gate.blocked:
		gate.denied.Store(true)
		close(gate.release)
	case err := <-done:
		t.Fatalf("%s missed the final check of %s: %v", action, key, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; !errors.Is(err, ErrDenied) {
		t.Fatalf("%s failed to recheck %s before commit: %v", action, key, err)
	}
	setEligibilityFlags(t, q.browserFixture, flags)
}

func TestWorkLeaseDeliveryScheduledHostingEnd(t *testing.T) {
	q := deliveryBillingFixture(t, true)
	ctx := t.Context()
	p := deliveryClient(t, q)
	event := deliverFixture(t, q, q.claims(t, proposalRequestID, ""))
	fixtureExec(t, q.owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())+interval '2 months','stripe' FROM portal_orders WHERE request_id=$1`, proposalRequestID)
	order, err := q.svc.readClientOrder(ctx, p, proposalRequestID)
	if err != nil || order == nil || order.End == nil || !order.completableAt(time.Now()) {
		t.Fatal("expected a completable project with a later end", err)
	}
	if err := q.svc.answerDelivery(ctx, p, proposalRequestID, event, projectFeedback{Answer: "works"}, nil); err != nil {
		t.Fatal("scheduled end blocked confirmation", err)
	}
	assertDeliveryRecords(t, q, 1)
	after, err := q.svc.readClientOrder(ctx, p, proposalRequestID)
	if err != nil || after == nil || after.Withdrawn != nil || after.End == nil || after.Completed == nil {
		t.Fatal("lost scheduled end or completed a withdrawn order", err)
	}
}

func TestWorkLeaseDeliveryLinkedRepair(t *testing.T) {
	r := newReport(t, true)
	ctx := t.Context()
	setEligibilityFlags(t, r.browserFixture, deliveryFlags())
	p := deliveryClient(t, r.queueFixture)
	id := r.review(t, "The menu no longer opens.", "fix", "")
	l := r.claims(t, id, "")
	if l.Class != workFix || l.Task != "" {
		t.Fatal("expected reported fault")
	}
	for range paceRequestLimit - 1 {
		r.feature(t, r.order, time.Now())
	}
	check := func(finished bool) {
		t.Helper()
		tx := beginFixtureTransaction(ctx, t, r.pool)
		err := checkPaceRequestLimit(ctx, tx, l.Client, secret(), true)
		rollbackProposalWrite(ctx, tx)
		if finished && err != nil || !finished && !errors.Is(err, errPaceRequestLimit) {
			t.Fatal("wrong number of open places", finished, err)
		}
		rows, err := r.svc.readRequests(ctx, p, id)
		if err != nil || len(rows) != 1 || (rows[0].FinishedFeature() != nil) != finished || rows[0].Editable == finished {
			t.Fatal("wrong customer receipt", err)
		}
		selection := requestSelection{projectOrder: r.order, openOnly: true, limit: paceRequestLimit}
		open, err := r.svc.readRequestRows(ctx, p, "", selection)
		if err != nil || (len(open) == paceRequestLimit) == finished {
			t.Fatal("wrong open list", len(open), err)
		}
		for _, item := range open {
			if item.ID == id && finished {
				t.Fatal("finished fault still listed")
			}
		}
		inbox, err := r.svc.readTriage(ctx, r.operator, id, triageCursor{}, triageListQuery{})
		if err != nil || len(inbox) != 1 || (inbox[0].Closed != nil) != finished {
			t.Fatal("wrong operator list", err)
		}
		var closed, outstanding int
		err = r.pool.QueryRow(ctx, paceUsageTotals(true), monthPeriod(time.Now().In(copenhagen)), l.Client, 100+vatPercent).Scan(nil, nil, nil, &closed, &outstanding, nil)
		if err != nil || closed+outstanding != paceRequestLimit || outstanding != len(open) {
			t.Fatal("wrong monthly report", err)
		}
	}
	check(false)
	event := deliverFixture(t, r.queueFixture, l)
	check(true)
	tx := beginFixtureTransaction(ctx, t, r.pool)
	if !errors.Is(r.svc.checkFeatureWrite(ctx, tx, id, l.Client, false), errRequestConflict) ||
		!errors.Is(r.svc.checkFeatureWrite(ctx, tx, id, l.Client, true), errProposalConflict) {
		t.Fatal("stale form can change a finished repair")
	}
	rollbackProposalWrite(ctx, tx)
	if err := r.svc.decideDelivery(ctx, r.operator, id, event, "reopen", nil); err != nil {
		t.Fatal("reopen", err)
	}
	check(false)
}

func TestWorkLeaseDeliverySeparateTaskLeavesParentAlone(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	l := q.claims(t, proposalRequestID, task)
	if l.Task == "" {
		t.Fatal("missing separate task")
	}
	deliverFixture(t, q, l)
	var closed bool
	if err := q.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM `+requestClosures(true, false)+` d WHERE d.request_id=$1 AND d.client_subject IS NULL AND d.finished
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=d.request_id AND c.closed_at=d.closed_at))`, proposalRequestID).Scan(&closed); err != nil || closed {
		t.Fatal("task completion closed the parent project", err)
	}
}
