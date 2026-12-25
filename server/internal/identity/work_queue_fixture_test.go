package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

const (
	thirdFixtureRequest = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
	fixtureRepository   = "devantler-tech/fictional-bakery"
)

// queueFixture opens every gate of the queue. All customers and workers are fictional.
type queueFixture struct {
	*browserFixture
	owner            *pgxpool.Pool
	operator, worker Principal
}

func queueFlags() map[string]memprovider.InMemoryFlag {
	flags := eligibilityFlags()
	for _, key := range []string{"portal-work-queue", "portal-hosting-periods", "portal-included-tasks"} {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

func fixtureWorker(b *browserFixture, name string) Principal {
	return Principal{issuer: b.f.issuer, subject: name, expires: time.Now().Add(time.Hour)}
}

// newQueueFixture has one eligible project with its repository.
func newQueueFixture(t *testing.T) *queueFixture {
	t.Helper()
	b, operator := approvalFixture(t)
	setEligibilityFlags(t, b, queueFlags())
	q := &queueFixture{b, migrationDB(t), operator, fixtureWorker(b, "fictional-worker")}
	q.admit(t, proposalRequestID)
	return q
}

// newFixQueueFixture has one included fix with its project's repository.
func newFixQueueFixture(t *testing.T) (*queueFixture, *maintenanceFixture, string) {
	t.Helper()
	m, fix := fixFixture(t)
	setEligibilityFlags(t, m.browserFixture, queueFlags())
	q := &queueFixture{m.browserFixture, m.owner, authenticateExistingMember(t, m.browserFixture, "proposal-operator"), fixtureWorker(m.browserFixture, "fictional-worker")}
	q.target(t, proposalRequestID, fixtureRepository)
	return q, m, fix.fix.(string)
}

// project adds an accepted and funded project of its own customer.
func (q *queueFixture) project(t *testing.T, id, workspace string, sent time.Time) {
	t.Helper()
	ctx := t.Context()
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','Site of '||$2,'Brief of '||$2,$3)`, id, workspace, sent)
	proposal := projectProposal{Key: secret(), Scope: "Scope of " + workspace, Deliverables: "Deliverables of " + workspace, Currency: "DKK", OneTimeMinor: 299500, MonthlyMinor: 9900, OneTimeTerms: "One agreed iteration", MonthlyTerms: "Hosting and routine maintenance", Processing: fixtureProcessingSchedule}
	if err := q.svc.persistProposal(ctx, q.operator, id, proposal); err != nil {
		t.Fatal(err)
	}
	if err := q.svc.persistVisibilityChecked(ctx, q.operator, id, visibilityDecision{ExpectedProposal: 1, Proposal: 1, Action: "share", Key: secret()}, nil); err != nil {
		t.Fatal(err)
	}
	client := enroll(t, q.svc, q.f, "client-of-"+workspace, workspace, "client")
	review, err := q.svc.prepareProposalReview(ctx, client, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.svc.acceptProposalChecked(ctx, client, id, review.Key, nil); err != nil {
		t.Fatal(err)
	}
	fundFixtureRequest(t, id)
}

// admit makes a funded project eligible: approved, confirmed and with a repository.
func (q *queueFixture) admit(t *testing.T, id string) {
	t.Helper()
	q.approve(t, id)
	q.confirm(t, id)
	q.target(t, id, fixtureRepository)
}

func (q *queueFixture) approve(t *testing.T, id string) {
	t.Helper()
	input, err := q.svc.prepareWorkApproval(t.Context(), q.operator, id)
	if err == nil {
		_, err = q.svc.persistWorkApproval(t.Context(), q.operator, id, input)
	}
	if err != nil {
		t.Fatal("the fixture project was not approved", err)
	}
}

func (q *queueFixture) confirm(t *testing.T, id string) {
	t.Helper()
	fixtureExec(t, q.owner, `WITH mail AS (INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body,producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256)
 SELECT $2,o.id,'order-confirmation','client@example.invalid','Fictional','Fictional',1,a.id,a.proposal_version,a.content_hash,repeat('0',64),encode(sha256('Fictional'),'hex')
 FROM portal_orders o JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id WHERE o.request_id=$1 RETURNING id)
 INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM mail`, id, secret())
}

func (q *queueFixture) target(t *testing.T, id, repository string) {
	t.Helper()
	fixtureExec(t, q.owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) SELECT id,client_id,$2,'i','s' FROM portal_requests WHERE id=$1`, id, repository)
}

// admitted is a caller whose own authority still holds.
func admitted(context.Context, pgx.Tx) error { return nil }

// actor is the name that the fixture's worker has on its leases.
func (q *queueFixture) actor(t *testing.T) string {
	t.Helper()
	worker, err := workActor(q.worker)
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func (q *queueFixture) claim(t *testing.T) *workLease {
	t.Helper()
	lease, err := q.svc.claimWork(t.Context(), q.worker, secret(), admitted)
	if err != nil {
		t.Fatal("the claim was refused", err)
	}
	return lease
}

// claims expects the next claim to serve exactly this item.
func (q *queueFixture) claims(t *testing.T, request, task string) *workLease {
	t.Helper()
	lease := q.claim(t)
	if lease == nil || lease.Request != request || lease.Task != task {
		t.Fatalf("the claim served %+v, not %s %s", lease, request, task)
	}
	return lease
}

func (q *queueFixture) idle(t *testing.T, what string) {
	t.Helper()
	if lease := q.claim(t); lease != nil {
		t.Fatalf("%s was served: %+v", what, lease)
	}
}

func (q *queueFixture) renew(t *testing.T, lease *workLease) *workLease {
	t.Helper()
	next, err := q.svc.renewWork(t.Context(), q.worker, workRenewal{Fence: lease.Fence, Event: lease.Event, Key: secret()}, admitted)
	if err != nil || next == nil {
		t.Fatalf("the renewal was refused: %v", err)
	}
	return next
}

// refuses expects a renewal to be refused in exactly this way and to change nothing.
func (q *queueFixture) refuses(t *testing.T, what string, want error, lease *workLease) {
	t.Helper()
	before := q.stored(t, lease.Fence)
	next, err := q.svc.renewWork(t.Context(), q.worker, workRenewal{Fence: lease.Fence, Event: lease.Event, Key: secret(), Note: "Fictional note"}, admitted)
	if next != nil || !errors.Is(err, want) {
		t.Errorf("a renewal after %s: %+v, %v", what, next, err)
	}
	var untouched bool
	if err := q.owner.QueryRow(t.Context(), `SELECT released_at IS NULL AND NOT EXISTS(SELECT 1 FROM portal_work_leases n WHERE n.fence>l.fence)
 AND NOT EXISTS(SELECT 1 FROM portal_work_events WHERE note='Fictional note') FROM portal_work_leases l WHERE fence=$1`, lease.Fence).Scan(&untouched); err != nil || !untouched || q.stored(t, lease.Fence) != before {
		t.Errorf("a refused renewal after %s changed the store: %v", what, err)
	}
}

// stored is a recorded window exactly as the store has it.
func (q *queueFixture) stored(t *testing.T, fence int64) (row string) {
	t.Helper()
	if err := q.owner.QueryRow(t.Context(), `SELECT to_jsonb(l)::text FROM portal_work_leases l WHERE fence=$1`, fence).Scan(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

func (q *queueFixture) release(t *testing.T, lease *workLease, outcome string) {
	t.Helper()
	if err := q.svc.releaseWork(t.Context(), q.worker, workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: outcome, Note: "Fictional " + outcome}, admitted); err != nil {
		t.Fatalf("release as %s: %v", outcome, err)
	}
}

const operatorEvent = `SELECT public.portal_record_work_event($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9,$10)`

// decide records one operator event on an item the operator has just read.
func (q *queueFixture) decide(t *testing.T, want, request string, task any, kind string, reason, note any) {
	t.Helper()
	var word string
	if err := q.pool.QueryRow(t.Context(), operatorEvent, request, task, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation,
		q.latest(t, request, task), secret(), kind, reason, note).Scan(&word); err != nil || word != want {
		t.Fatalf("an operator's %s returned %q, not %q: %v", kind, word, want, err)
	}
}

func (q *queueFixture) latest(t *testing.T, request string, task any) (seq int64) {
	t.Helper()
	if err := q.owner.QueryRow(t.Context(), `SELECT COALESCE(max(seq),0) FROM portal_work_events WHERE request_id=$1 AND authorization_id IS NOT DISTINCT FROM $2`, request, task).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

// age moves recorded windows into the past, as though they had been taken earlier.
func (q *queueFixture) age(t *testing.T, by time.Duration) {
	t.Helper()
	// In one transaction: a failed move must not leave the guard off.
	tx := beginFixtureTransaction(t.Context(), t, q.owner)
	fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
	// Move older ranges first. The exclusion constraint checks each update
	// against the ranges that are still at their original times.
	var fences []int64
	if err := tx.QueryRow(t.Context(), `SELECT array_agg(fence ORDER BY acquired_at, fence) FROM portal_work_leases`).Scan(&fences); err != nil {
		t.Fatal(err)
	}
	for _, fence := range fences {
		fixtureExec(t, tx, `UPDATE portal_work_leases
   SET acquired_at=acquired_at-make_interval(secs=>$1),expires_at=expires_at-make_interval(secs=>$1),
       released_at=released_at-make_interval(secs=>$1)
 WHERE fence=$2`, by.Seconds(), fence)
	}
	fixtureExec(t, tx, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// waiting returns once this many sessions of the web login wait for a lock.
func (q *queueFixture) waiting(ctx context.Context, t *testing.T, sessions int) {
	t.Helper()
	waitForFixtureDatabaseLock(ctx, t, q.owner, `SELECT count(DISTINCT l.pid)=$1 FROM pg_locks l JOIN pg_stat_activity a USING (pid)
 WHERE NOT l.granted AND a.usename='portal_runtime'`, sessions)
}

// slotFree proves that nobody holds the slot while another call waits.
func (q *queueFixture) slotFree(t *testing.T, what string) {
	t.Helper()
	trial(t, q.owner, func(tx pgx.Tx) {
		if _, err := tx.Exec(t.Context(), `SELECT 1 FROM portal_work_lease_slot FOR UPDATE NOWAIT`); err != nil {
			t.Errorf("%s waits with the slot: %v", what, err)
		}
	})
}

// pause stops the service after a chosen read has completed, and resumes it once.
func (q *queueFixture) pause(t *testing.T, query string, at int32) (blocked <-chan struct{}, resume func()) {
	t.Helper()
	pause := installCompletedRead(t, q.browserFixture, query)
	pause.blockAt = at
	resume = onceRelease(pause.release)
	t.Cleanup(resume)
	return pause.blocked, resume
}

// reached returns once the claim is at the chosen read. One that ended before it fails.
func reached(t *testing.T, blocked <-chan struct{}, waiting <-chan claimResult) {
	t.Helper()
	select {
	case <-blocked:
	case got := <-waiting:
		t.Fatalf("the claim ended before its pause: %+v, %v", got.lease, got.err)
	case <-time.After(8 * time.Second):
		t.Fatal("the claim did not reach its pause")
	}
}

type claimResult struct {
	lease *workLease
	err   error
}

func (q *queueFixture) claimLater(ctx context.Context, worker Principal, key string, check workCheck) <-chan claimResult {
	result := make(chan claimResult, 1)
	go func() {
		lease, err := q.svc.claimWork(ctx, worker, key, check)
		result <- claimResult{lease, err}
	}()
	return result
}
