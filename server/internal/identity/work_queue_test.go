package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

var otherSent = time.Date(2026, 1, 1, 3, 4, 5, 0, time.UTC)

// The worker names nothing and gets the first item of the one order, with exactly
// that item's brief.
func TestWorkLeaseClaimServesTheOneOrder(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	q.project(t, thirdFixtureRequest, "later-workspace", otherSent.Add(time.Hour))
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	lease := q.claims(t, proposalRequestID, fix)
	if lease.Class != workFix || lease.Client != m.workspace || lease.Repository != fixtureRepository || lease.Event != 0 ||
		lease.Kind != "bug-fix" || lease.Fix != includedTask || lease.Scope == "" || lease.Deliverables != "" ||
		lease.Instruction != "" || len(lease.Notes) != 0 || lease.Title == "" || lease.Brief == "" {
		t.Fatalf("the fix has the wrong brief: %+v", lease)
	}
	if left := time.Until(lease.TurnEnds); left < 4*time.Hour-time.Minute || left > 4*time.Hour {
		t.Fatalf("the turn ends in %s", left)
	}
	if left := time.Until(lease.Expires); left < 29*time.Minute || left > 30*time.Minute {
		t.Fatalf("the window ends in %s", left)
	}
	q.release(t, lease, "ready")
	q.idle(t, "a project that nobody approved")
	for _, id := range []string{thirdFixtureRequest, otherFixtureRequest} {
		q.approve(t, id)
		q.confirm(t, id)
	}
	q.idle(t, "a project without a repository")
	for _, id := range []string{thirdFixtureRequest, otherFixtureRequest} {
		q.target(t, id, fixtureRepository+"-"+strings.ToLower(id[:1]))
	}

	lease = q.claims(t, otherFixtureRequest, "")
	if lease.Class != workProject || lease.Client != "other-workspace" || lease.Repository != fixtureRepository+"-b" || lease.Title != "Site of other-workspace" ||
		lease.Brief != "Brief of other-workspace" || lease.Scope != "Scope of other-workspace" || lease.Deliverables != "Deliverables of other-workspace" ||
		lease.Kind != "" || lease.Fix != "" {
		t.Fatalf("the project has the wrong brief: %+v", lease)
	}
	// A paused item competes again and is still the oldest. A held one is passed over.
	q.release(t, lease, "paused")
	lease = q.claims(t, otherFixtureRequest, "")
	if !slices.Equal(lease.Notes, []string{"Fictional paused"}) || lease.Event == 0 {
		t.Fatalf("the worker's own note is missing: %+v", lease)
	}
	q.release(t, lease, "customer")
	later := q.claims(t, thirdFixtureRequest, "")
	if len(later.Notes) != 0 || later.Event != 0 || later.Repository != fixtureRepository+"-c" {
		t.Fatalf("another customer's history is in the brief: %+v", later)
	}
	// Only the operator lifts a hold. Their instruction is in the next brief, and their
	// own notes are not.
	q.release(t, later, "paused")
	q.decide(t, "recorded", otherFixtureRequest, nil, "resumed", nil, "Use the second layout")
	q.decide(t, "recorded", otherFixtureRequest, nil, "note", nil, "For the operator only")
	lease = q.claims(t, otherFixtureRequest, "")
	if lease.Instruction != "Use the second layout" || !slices.Equal(lease.Notes, []string{"Fictional paused", "Fictional customer"}) ||
		lease.Event != q.latest(t, otherFixtureRequest, nil) {
		t.Fatalf("the resumed brief is wrong: %+v", lease)
	}
	q.release(t, lease, "ready")
	// The latest resume speaks, even when it says nothing.
	q.decide(t, "recorded", otherFixtureRequest, nil, "resumed", nil, nil)
	lease = q.claims(t, otherFixtureRequest, "")
	if lease.Instruction != "" {
		t.Fatalf("an older instruction is still in the brief: %+v", lease)
	}
	q.release(t, lease, "legal")
	// The seven days decide above the projects' age, and the resume restarts them.
	q.age(t, 169*time.Hour)
	fixtureExec(t, q.owner, `UPDATE portal_work_approvals SET decided_at=decided_at-interval '167 hours',expires_at=expires_at-interval '167 hours'`)
	q.decide(t, "recorded", otherFixtureRequest, nil, "resumed", nil, nil)
	q.claims(t, otherFixtureRequest, "")
}

// The brief keeps the latest notes of one item, the oldest of them first.
func TestWorkLeaseBriefBoundsItsNotes(t *testing.T) {
	q := newQueueFixture(t)
	lease := q.claims(t, proposalRequestID, "")
	fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind,note)
 SELECT $1,'private-client-key',$2,repeat('A',25)||chr(64+n),'note','note '||n FROM generate_series(1,22) n ORDER BY n`, proposalRequestID, lease.Fence)
	fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind) VALUES($1,'private-client-key',$2,repeat('B',26),'paused')`, proposalRequestID, lease.Fence)
	// Another project's history is not this project's.
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,'other-workspace',$1,'website','t','b')`, otherFixtureRequest)
	fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,note,operator_issuer,operator_subject) VALUES($1,'other-workspace',repeat('C',26),'resumed','Elsewhere','i','s')`, otherFixtureRequest)
	fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,note,fence) VALUES($1,'other-workspace',repeat('D',26),'note','Elsewhere',$2)`, otherFixtureRequest, lease.Fence)
	got, err := q.svc.currentWork(t.Context(), q.worker, admitted)
	if err != nil || got == nil || got.Instruction != "" || len(got.Notes) != 20 || got.Notes[0] != "note 3" || got.Notes[19] != "note 22" || got.Event != q.latest(t, proposalRequestID, nil) {
		t.Fatalf("the brief has the notes %v: %v", got, err)
	}
	// A draft of another scope is nothing to the agreement this window is for.
	draft := projectProposal{Key: secret(), Expected: 1, Scope: "Another scope", Deliverables: "Other deliverables", Currency: "DKK", OneTimeMinor: 299500, MonthlyMinor: 9900, OneTimeTerms: "One agreed iteration", MonthlyTerms: "Hosting and routine maintenance"}
	if err := q.svc.persistProposal(t.Context(), q.operator, proposalRequestID, draft); err != nil {
		t.Fatal(err)
	}
	q.onlyBrief(t, lease.Scope)
}

// onlyBrief expects exactly one window, with this scope.
func (q *queueFixture) onlyBrief(t *testing.T, scope string) {
	t.Helper()
	worker := q.actor(t)
	var scopes []string
	if err := q.owner.QueryRow(t.Context(), `SELECT array_agg(scope) FROM public.portal_current_work($1)`, worker).Scan(&scopes); err != nil || !slices.Equal(scopes, []string{scope}) {
		t.Errorf("the current windows have the scopes %v, not %q: %v", scopes, scope, err)
	}
}

// A fix and its project are two items. The brief of one has nothing of the other, of
// another fix, of another project or of another revision of the period.
func TestWorkLeaseBriefHoldsItsOwnItem(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	lease := q.claims(t, proposalRequestID, fix)
	another := secret()
	m.authorize(t, "recorded", m.operator, another, m.period, 1, "upkeep", "Another task")
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,'other-workspace',$1,'website','t','b')`, otherFixtureRequest)
	q.decide(t, "recorded", proposalRequestID, fix, "resumed", nil, "For this fix")
	for _, other := range []struct {
		request, workspace string
		task               any
	}{{proposalRequestID, m.workspace, nil}, {proposalRequestID, m.workspace, another}, {otherFixtureRequest, "other-workspace", nil}} {
		for kind, fence := range map[string]any{"resumed": nil, "note": lease.Fence} {
			var operator any = "i"
			if fence != nil {
				operator = nil
			}
			fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,authorization_id,fence,submission_key,kind,note,operator_issuer,operator_subject)
 VALUES($1,$2,$3,$4,$5,$6,'Not for this fix',$7,$7)`, other.request, other.workspace, other.task, fence, secret(), kind, operator)
		}
	}
	fixtureExec(t, q.owner, `INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation)
 SELECT request_id,client_id,period_id,2,acceptance_id,proposal_version,content_hash,starts_at,ends_at,'Another scope',operator_incarnation FROM portal_hosting_period_revisions`)
	got, err := q.svc.currentWork(ctx, q.worker, admitted)
	if err != nil || got == nil || got.Instruction != "For this fix" || len(got.Notes) != 0 || got.Kind != "bug-fix" || got.Fix != includedTask || got.Event != q.latest(t, proposalRequestID, fix) {
		t.Fatalf("the brief is %+v: %v", got, err)
	}
	q.onlyBrief(t, lease.Scope)
	// What the worker writes is about the fix too, and not about its project.
	note := workRenewal{Fence: got.Fence, Event: got.Event, Key: secret(), Note: "About this fix"}
	next, err := q.svc.renewWork(ctx, q.worker, note, admitted)
	if err != nil || next == nil || !slices.Equal(next.Notes, []string{"About this fix"}) || next.Event != q.latest(t, proposalRequestID, fix) {
		t.Errorf("the renewed brief is %+v: %v", next, err)
	}
}

// A window never outlives its authority, also when that ends within thirty minutes.
func TestWorkLeaseWindowsAreCutByTheirAuthority(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	var period, approval time.Time
	if err := q.owner.QueryRow(t.Context(), `UPDATE portal_hosting_period_revisions SET ends_at=clock_timestamp()+interval '10 minutes' WHERE period_id=$1 RETURNING ends_at`, m.period).Scan(&period); err != nil {
		t.Fatal(err)
	}
	if err := q.owner.QueryRow(t.Context(), `WITH at AS MATERIALIZED(SELECT clock_timestamp()+interval '5 minutes' AS value)
 UPDATE portal_work_approvals SET decided_at=at.value-interval '168 hours',expires_at=at.value FROM at RETURNING expires_at`).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		request, task string
		ends          time.Time
	}{{proposalRequestID, fix, period}, {otherFixtureRequest, "", approval}} {
		lease := q.claims(t, item.request, item.task)
		next := q.renew(t, lease)
		if !lease.Expires.Equal(item.ends) || !next.Expires.Equal(item.ends) {
			t.Errorf("the windows of %s end at %s and %s, not at %s", item.request, lease.Expires, next.Expires, item.ends)
		}
		q.release(t, next, "operator")
	}
}

// expireIn gives every approval its last moments and returns their end.
func (q *queueFixture) expireIn(t *testing.T, left time.Duration) (at time.Time) {
	t.Helper()
	if err := q.owner.QueryRow(t.Context(), `WITH at AS MATERIALIZED(SELECT clock_timestamp()+make_interval(secs=>$1) AS value)
 UPDATE portal_work_approvals SET decided_at=at.value-interval '168 hours',expires_at=at.value FROM at RETURNING expires_at`, left.Seconds()).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// A window that ends while the caller's last check runs is neither recorded nor
// answered, and a renewal then leaves the window before it as it was.
func TestWorkLeaseWindowThatEndedIsNotRecorded(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	until := func(at time.Time, call int) workCheck {
		return func(context.Context, pgx.Tx) error {
			if call--; call == 0 {
				time.Sleep(time.Until(at) + 50*time.Millisecond)
			}
			return nil
		}
	}
	// The first transaction of a claim answers for the key and the slot alone.
	if lease, err := q.svc.claimWork(ctx, q.worker, secret(), until(q.expireIn(t, time.Second), 2)); lease != nil || !errors.Is(err, ErrDenied) {
		t.Errorf("a claim whose window ended: %+v, %v", lease, err)
	}
	var leases int
	if err := q.owner.QueryRow(ctx, `SELECT count(*) FROM portal_work_leases`).Scan(&leases); err != nil || leases != 0 {
		t.Errorf("a claim whose window ended left %d windows: %v", leases, err)
	}
	q.expireIn(t, time.Hour)
	held := q.claims(t, proposalRequestID, "")
	at, before := q.expireIn(t, time.Second), q.stored(t, held.Fence)
	if next, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Event: held.Event, Key: secret(), Note: "n"}, until(at, 1)); next != nil || !errors.Is(err, ErrDenied) {
		t.Errorf("a renewal whose window ended: %+v, %v", next, err)
	}
	if q.stored(t, held.Fence) != before || q.latest(t, proposalRequestID, nil) != held.Event {
		t.Error("a renewal whose window ended changed the store")
	}
}

// One key answers once. A lost answer is found again, also after a restart, and only
// by the worker it was for.
func TestWorkLeaseClaimRepeatsItsKey(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	key := secret()
	again := func(p Principal, key string) (*workLease, error) { return q.svc.claimWork(ctx, p, key, admitted) }
	first, err := again(q.worker, key)
	if err != nil || first == nil {
		t.Fatal(err)
	}
	same := func(what string, got *workLease, err error) {
		t.Helper()
		if err != nil || got == nil || got.Fence != first.Fence || !got.Expires.Equal(first.Expires) {
			t.Fatalf("%s: %+v, %v", what, got, err)
		}
	}
	got, err := again(q.worker, key)
	same("a repeated claim", got, err)
	pool := singleConnectionFixturePool(t, q.browserFixture)
	restarted := New(pool, q.f.broker, q.flags.NewClient())
	got, err = restarted.currentWork(ctx, q.worker, admitted)
	same("a restarted worker", got, err)
	got, err = restarted.claimWork(ctx, q.worker, key, admitted)
	same("the same claim after a restart", got, err)

	other := fixtureWorker(q.browserFixture, "another-worker")
	if got, err := q.svc.currentWork(ctx, other, admitted); got != nil || err != nil {
		t.Fatalf("another worker reads the window: %+v, %v", got, err)
	}
	for what, attempt := range map[string]func() error{
		"another worker's claim":    func() error { _, err := again(other, key); return err },
		"another key of the worker": func() error { _, err := again(q.worker, secret()); return err },
	} {
		if err := attempt(); !errors.Is(err, workBusy) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, p := range map[string]Principal{"another worker": other, "another issuer": {issuer: q.f.issuer + "/x", subject: q.worker.subject, expires: q.worker.expires}} {
		if next, err := q.svc.renewWork(ctx, p, workRenewal{Fence: first.Fence, Event: first.Event, Key: secret()}, admitted); next != nil || !errors.Is(err, workLost) {
			t.Errorf("a renewal by %s: %+v, %v", what, next, err)
		}
		if err := q.svc.releaseWork(ctx, p, workRelease{Fence: first.Fence, Event: first.Event, Key: secret(), Outcome: "paused", Note: "n"}, admitted); !errors.Is(err, workLost) {
			t.Errorf("a release by %s: %v", what, err)
		}
	}
	// The renewed window is another answer, so the claim's key has lost its own.
	renewal := workRenewal{Fence: first.Fence, Event: first.Event, Key: secret()}
	next, err := q.svc.renewWork(ctx, q.worker, renewal, admitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again(q.worker, key); !errors.Is(err, workLost) {
		t.Errorf("the claim's key after a renewal: %v", err)
	}
	if _, err := again(q.worker, renewal.Key); !errors.Is(err, workChanged) {
		t.Errorf("a renewal's key in a claim: %v", err)
	}
	q.release(t, next, "paused")
	if _, err := again(q.worker, key); !errors.Is(err, workLost) {
		t.Errorf("the claim's key after its release: %v", err)
	}
	// The renewal's answer ended with it, whatever window the worker holds by then.
	ended := q.claims(t, proposalRequestID, "")
	if _, err := q.svc.renewWork(ctx, q.worker, renewal, admitted); !errors.Is(err, workLost) {
		t.Errorf("an ended renewal's key: %v", err)
	}
	q.release(t, ended, "paused")
	// A key is its own worker's. The same one of another worker is another key.
	borrowed := renewal.Key
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
	fixtureExec(t, q.owner, `UPDATE portal_work_leases SET actor_key=repeat('b',64) WHERE submission_key=$1`, borrowed)
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
	next = q.claims(t, proposalRequestID, "")
	if next, err = q.svc.renewWork(ctx, q.worker, workRenewal{Fence: next.Fence, Event: next.Event, Key: borrowed}, admitted); err != nil {
		t.Fatalf("another worker's key was taken for this worker's: %v", err)
	}
	q.release(t, next, "paused")
	// Nor is a later claim's key the renewal of the window before it.
	key = secret()
	if later, err := again(q.worker, key); err != nil || later == nil || later.Fence != next.Fence+1 {
		t.Fatalf("the later claim is %+v: %v", later, err)
	}
	for _, fence := range []int64{next.Fence, next.Fence + 1} {
		if _, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: fence, Event: next.Event, Key: key}, admitted); !errors.Is(err, workChanged) {
			t.Errorf("a claim's key in a renewal of %d: %v", fence, err)
		}
	}
	if next, err = q.svc.currentWork(ctx, q.worker, admitted); err != nil || next == nil {
		t.Fatalf("the window is not current: %v", err)
	}
	q.release(t, next, "paused")
	// A window that ran out frees the slot, and its key stays lost.
	key = secret()
	second, err := again(q.worker, key)
	if err != nil || second == nil {
		t.Fatalf("the claim served %+v: %v", second, err)
	}
	q.age(t, 31*time.Minute)
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); got != nil || err != nil {
		t.Errorf("an expired window is current: %+v, %v", got, err)
	}
	if third := q.claims(t, proposalRequestID, ""); third.Fence != second.Fence+1 {
		t.Errorf("the expired window's successor has fence %d after %d", third.Fence, second.Fence)
	}
	if got, err := again(q.worker, key); got != nil || !errors.Is(err, workLost) {
		t.Errorf("an expired window's key: %+v, %v", got, err)
	}
	for _, key := range []string{"", "short", strings.Repeat("a", 26)} {
		if _, err := again(q.worker, key); !errors.Is(err, errOperatorInput) {
			t.Errorf("the key %q: %v", key, err)
		}
	}
}

func TestWorkLeaseRenewalKeepsTheTurn(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	first := q.claims(t, proposalRequestID, "")
	renew := func(input workRenewal) (*workLease, error) { return q.svc.renewWork(ctx, q.worker, input, admitted) }
	input := workRenewal{Fence: first.Fence, Event: first.Event, Key: secret(), Note: "Half way"}
	next, err := renew(input)
	if err != nil || next == nil || next.Fence != first.Fence+1 || !next.TurnEnds.Equal(first.TurnEnds) || next.Repository != first.Repository ||
		!next.Expires.After(first.Expires) || !slices.Equal(next.Notes, []string{"Half way"}) || next.Event != q.latest(t, proposalRequestID, nil) {
		t.Fatalf("the renewed window is wrong: %+v, %v", next, err)
	}
	var kept bool
	if err := q.owner.QueryRow(ctx, `SELECT n.turn=l.fence AND l.released_at IS NOT NULL AND n.actor_key=l.actor_key AND n.class=l.class
 AND (n.request_id,n.client_id,n.approval_id,n.approval_generation,n.repository)=(l.request_id,l.client_id,l.approval_id,l.approval_generation,l.repository)
 AND EXISTS(SELECT 1 FROM portal_work_events e WHERE e.fence=l.fence AND e.kind='note' AND e.authorization_id IS NULL)
 FROM portal_work_leases l JOIN portal_work_leases n ON n.fence=l.fence+1 WHERE l.fence=$1`, first.Fence).Scan(&kept); err != nil || !kept {
		t.Fatalf("the renewal did not continue the turn: %v", err)
	}
	// The same renewal answers again. Its key with any other input does not.
	if got, err := renew(input); err != nil || got == nil || got.Fence != next.Fence || !got.Expires.Equal(next.Expires) {
		t.Errorf("a repeated renewal: %+v, %v", got, err)
	}
	for what, change := range map[string]func(*workRenewal){
		"another note":       func(r *workRenewal) { r.Note = "Another note" },
		"no note":            func(r *workRenewal) { r.Note = "" },
		"an earlier window":  func(r *workRenewal) { r.Fence-- },
		"its own window":     func(r *workRenewal) { r.Fence++ },
		"the claim's window": func(r *workRenewal) { r.Fence-- },
	} {
		changed := input
		change(&changed)
		if got, err := renew(changed); got != nil || !errors.Is(err, workChanged) {
			t.Errorf("a renewal's key with %s: %+v, %v", what, got, err)
		}
	}
	// The released window is lost, with or without a note.
	if _, err := renew(workRenewal{Fence: first.Fence, Event: next.Event, Key: secret()}); !errors.Is(err, workLost) {
		t.Errorf("a stale fence: %v", err)
	}
	for _, note := range []string{" \n", strings.Repeat("ø", 1001)} {
		if _, err := renew(workRenewal{Fence: next.Fence, Event: next.Event, Key: secret(), Note: note}); !errors.Is(err, errOperatorInput) {
			t.Errorf("a note of %d bytes: %v", len(note), err)
		}
	}
	for _, key := range []string{"", "short"} {
		if _, err := renew(workRenewal{Fence: next.Fence, Event: next.Event, Key: key}); !errors.Is(err, errOperatorInput) {
			t.Errorf("the key %q: %v", key, err)
		}
	}
	// A key that another event of the project used is another input.
	var used string
	if err := q.owner.QueryRow(ctx, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,operator_issuer,operator_subject)
 VALUES($1,'private-client-key',$2,'note','i','s') RETURNING submission_key`, proposalRequestID, secret()).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if _, err := renew(workRenewal{Fence: next.Fence, Event: q.latest(t, proposalRequestID, nil), Key: used, Note: "n"}); !errors.Is(err, workChanged) {
		t.Errorf("an event's key: %v", err)
	}
	// A window that is not the caller's is lost, whatever became of the one it holds.
	changeFixtureFunding(t, "refunded")
	if _, err := renew(workRenewal{Fence: first.Fence, Event: next.Event, Key: secret()}); !errors.Is(err, workLost) {
		t.Errorf("a stale fence beside a refunded window: %v", err)
	}
	fixtureExec(t, q.owner, `DELETE FROM portal_charge_reversals`)
	// What the caller has not seen refuses it until it reads the item again.
	q.refuses(t, "an event it has not seen", workChanged, next)
	current, err := q.svc.currentWork(ctx, q.worker, admitted)
	if err != nil || current == nil {
		t.Fatalf("the window is not current: %v", err)
	}
	last := q.renew(t, current)
	if last.Fence != next.Fence+1 || !last.TurnEnds.Equal(first.TurnEnds) {
		t.Errorf("the third window is %+v", last)
	}
	// A quiet renewal writes no event, and its repeat answers the same.
	quiet := workRenewal{Fence: last.Fence, Event: last.Event, Key: secret()}
	if last, err = renew(quiet); err != nil || last == nil || last.Event != quiet.Event {
		t.Fatalf("a quiet renewal: %+v, %v", last, err)
	}
	if got, err := renew(quiet); err != nil || got == nil || got.Fence != last.Fence {
		t.Errorf("a repeated quiet renewal: %+v, %v", got, err)
	}

	// The last window ends with the turn, and the turn ends at four hours exactly.
	// Force later windows to be visited first by an unordered update.
	fixtureExec(t, q.owner, `CREATE INDEX fixture_work_leases_newest ON portal_work_leases(fence DESC)`)
	fixtureExec(t, q.owner, `CLUSTER portal_work_leases USING fixture_work_leases_newest`)
	fixtureExec(t, q.owner, `DROP INDEX fixture_work_leases_newest`)
	q.age(t, 25*time.Minute)
	for range 8 {
		last = q.renew(t, last)
		q.age(t, 25*time.Minute)
	}
	if last = q.renew(t, last); !last.Expires.Equal(last.TurnEnds) {
		t.Errorf("the last window ends at %s and its turn at %s", last.Expires, last.TurnEnds)
	}
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
	fixtureExec(t, q.owner, `UPDATE portal_work_leases SET expires_at=expires_at+interval '1 hour' WHERE fence=$1`, last.Fence)
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
	q.age(t, 16*time.Minute)
	q.refuses(t, "the end of its turn", workTurnEnded, last)
	q.release(t, last, "paused")
	if again := q.claims(t, proposalRequestID, ""); again.TurnEnds.Equal(first.TurnEnds) || time.Until(again.TurnEnds) < 3*time.Hour {
		t.Errorf("the next turn ends at %s", again.TurnEnds)
	}
}

// The boundary of a turn and of a window, to the microsecond.
func TestWorkLeaseWindowsEndWithTheirTurnAndAuthority(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.approve(t, otherFixtureRequest)
	ctx := t.Context()
	var approval string
	var expires time.Time
	if err := q.owner.QueryRow(ctx, `SELECT id,expires_at FROM portal_work_approvals`).Scan(&approval, &expires); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		what, request, workspace string
		approval, fix            any
		began, at, want          time.Duration
		authority                time.Time
	}{
		{"a whole window", proposalRequestID, m.workspace, nil, nil, 0, 0, 30 * time.Minute, expires},
		{"the last whole window", proposalRequestID, m.workspace, nil, nil, -210 * time.Minute, 0, 30 * time.Minute, expires},
		{"the end of a turn", proposalRequestID, m.workspace, nil, nil, -210*time.Minute - time.Microsecond, 0, 30*time.Minute - time.Microsecond, expires},
		{"an approval's last whole window", otherFixtureRequest, "other-workspace", approval, nil, -30 * time.Minute, -30 * time.Minute, 0, expires},
		{"an approval's end", otherFixtureRequest, "other-workspace", approval, nil, -30*time.Minute + time.Microsecond, -30*time.Minute + time.Microsecond, 0, expires},
		{"another project's approval", proposalRequestID, m.workspace, approval, nil, 0, 0, 30 * time.Minute, expires},
		{"another workspace's approval", otherFixtureRequest, m.workspace, approval, nil, 0, 0, 30 * time.Minute, expires},
		{"another approval", otherFixtureRequest, "other-workspace", secret(), nil, 0, 0, 30 * time.Minute, expires},
		{"a fix's end", proposalRequestID, m.workspace, nil, fix, -time.Minute, -time.Minute, 0, m.end},
		{"another project's fix", otherFixtureRequest, "other-workspace", nil, fix, 0, 0, 30 * time.Minute, m.end},
	} {
		var got, turn time.Time
		began, at := tc.authority.Add(tc.began), tc.authority.Add(tc.at)
		if err := q.owner.QueryRow(ctx, `SELECT public.portal_work_window_end('project',$1,$2,$3,$4,$5,$6),public.portal_work_turn_end('project',$2,$5)`,
			tc.request, tc.workspace, tc.approval, tc.fix, began, at).Scan(&got, &turn); err != nil || !got.Equal(tc.authority.Add(tc.want)) || !turn.Equal(began.Add(4*time.Hour)) {
			t.Errorf("%s ends at %s and its turn at %s: %v", tc.what, got, turn, err)
		}
	}
}

// An active window is never cut. The next renewal of a project stops after every
// change that ends its authority, and goes on once the change is undone.
func TestWorkLeaseRenewalStopsWithTheProjectsAuthority(t *testing.T) {
	q := newQueueFixture(t)
	lease := q.claims(t, proposalRequestID, "")
	const quietly = `ALTER TABLE portal_memberships DISABLE TRIGGER USER; `
	const restore = `; ALTER TABLE portal_memberships ENABLE TRIGGER USER`
	for _, change := range []struct{ what, apply, undo string }{
		{"a refund", `INSERT INTO portal_charge_reversals(order_id,period,reason,reference) SELECT order_id,period,'refunded','ch_fixture' FROM portal_order_charges`, `DELETE FROM portal_charge_reversals`},
		{"a dispute", `INSERT INTO portal_charge_reversals(order_id,period,reason,reference) SELECT order_id,period,'disputed','du_fixture' FROM portal_order_charges`, `DELETE FROM portal_charge_reversals`},
		{"a withdrawal", `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,'i','s' FROM portal_orders`, `DELETE FROM portal_order_withdrawals`},
		{"another payment", `UPDATE portal_order_charges SET provider_ref='another'`, `UPDATE portal_order_charges SET provider_ref='` + fixtureFundingReference + `'`},
		{"a revocation", `INSERT INTO portal_work_revocations(approval_id,request_id,client_id,submission_key,expected_generation,reason,operator_issuer,operator_subject)
 SELECT id,request_id,client_id,repeat('D',26),1,'revoked','i','s' FROM portal_work_approvals`, `DELETE FROM portal_work_revocations`},
		{"a cleared selection", `UPDATE portal_work_current SET approval_id=NULL`, `UPDATE portal_work_current SET approval_id=(SELECT id FROM portal_work_approvals)`},
		{"a moved selection", `UPDATE portal_work_current SET generation=generation+1`, `UPDATE portal_work_current SET generation=generation-1`},
		{"the deadline", `UPDATE portal_work_approvals SET decided_at=decided_at-interval '168 hours',expires_at=expires_at-interval '168 hours'`,
			`UPDATE portal_work_approvals SET decided_at=decided_at+interval '168 hours',expires_at=expires_at+interval '168 hours'`},
		{"a closed request", `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT id,client_id,'i','s' FROM portal_requests`, `DELETE FROM portal_request_closures`},
		{"a completed order", `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'i','s' FROM portal_orders`, `DELETE FROM portal_order_completions`},
		{"a lost confirmation", `DELETE FROM portal_mail_deliveries`, `INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM portal_mail_outbox`},
		{"a closed workspace", `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING; INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',now())`, `DELETE FROM portal_workspace_settings`},
		{"another repository", `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) SELECT id,client_id,'devantler-tech/another','i','s' FROM portal_requests`,
			`DELETE FROM portal_work_targets WHERE repository='devantler-tech/another'`},
		{"a removed customer", quietly + `UPDATE portal_memberships SET revoked=true WHERE subject='credit-fixture-client'` + restore,
			quietly + `UPDATE portal_memberships SET revoked=false WHERE subject='credit-fixture-client'` + restore},
		{"a removed operator", quietly + `UPDATE portal_memberships SET revoked=true WHERE subject='approval-operator'` + restore,
			quietly + `UPDATE portal_memberships SET revoked=false WHERE subject='approval-operator'` + restore},
	} {
		fixtureExec(t, q.owner, change.apply)
		q.refuses(t, change.what, workStopped, lease)
		fixtureExec(t, q.owner, change.undo)
	}
	for what, kind := range map[string]string{"a hold": "held", "the operator's finish": "finished"} {
		var reason any
		if kind == "held" {
			reason = "legal"
		}
		q.decide(t, "recorded", proposalRequestID, nil, kind, reason, nil)
		q.refuses(t, what+" it has not seen", workStopped, lease)
		lease.Event = q.latest(t, proposalRequestID, nil)
		q.refuses(t, what, workStopped, lease)
		fixtureExec(t, q.owner, `DELETE FROM portal_work_events`)
		lease.Event = 0
	}
	// The end of monthly billing takes nothing from a paid project, and the same
	// repository recorded again is no other one.
	fixtureExec(t, q.owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,'2026-12-01','stripe' FROM portal_orders`)
	q.target(t, proposalRequestID, fixtureRepository)
	lease = q.renew(t, lease)
	// A newer approval is another agreement: the old turn stops, and the new one starts.
	q.approve(t, proposalRequestID)
	q.refuses(t, "a newer approval", workStopped, lease)
	q.release(t, lease, "paused")
	next := q.claims(t, proposalRequestID, "")
	var newer bool
	if err := q.owner.QueryRow(t.Context(), `SELECT n.approval_id<>l.approval_id AND (l.approval_generation,n.approval_generation)=(1,2)
 FROM portal_work_leases l,portal_work_leases n WHERE (l.fence,n.fence)=($1,$2)`, lease.Fence, next.Fence).Scan(&newer); err != nil || !newer {
		t.Errorf("the newer approval was not claimed: %v", err)
	}
}

func TestWorkLeaseRenewalStopsWithTheFixesAuthority(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	lease := q.claims(t, proposalRequestID, fix)
	worker := q.actor(t)
	renew := func(tx pgx.Tx) (word string) {
		if err := tx.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,$4,NULL,revision) FROM portal_work_queue_revision`, worker, lease.Fence, secret(), lease.Event).Scan(&word); err != nil {
			t.Fatal(err)
		}
		return word
	}
	acceptor := m.acceptor(t)
	var word string
	if err := q.owner.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,NULL,0,NULL,revision) FROM portal_work_queue_revision`, worker, lease.Fence).Scan(&word); err != nil || word != "conflict" {
		t.Errorf("a renewal without a key answered %q: %v", word, err)
	}
	for what, change := range map[string]string{
		"a closed workspace":   `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING; INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',now())`,
		"a removed customer":   `UPDATE portal_memberships SET revoked=true WHERE incarnation='` + acceptor + `'`,
		"a removed operator":   `UPDATE portal_memberships SET revoked=true WHERE incarnation='` + m.operator + `'`,
		"a withdrawn decision": `INSERT INTO portal_maintenance_revocations(request_id,client_id,authorization_id,operator_incarnation) SELECT request_id,client_id,authorization_id,operator_incarnation FROM portal_maintenance_authorizations`,
		"a cancelled period":   `SELECT public.portal_revise_hosting_period('` + proposalRequestID + `','` + m.f.issuer + `','proposal-operator','` + m.operator + `','` + m.period + `',1,'cancelled',starts_at,ends_at) FROM portal_hosting_period_revisions`,
		"a disputed period":    `SELECT public.portal_revise_hosting_period('` + proposalRequestID + `','` + m.f.issuer + `','proposal-operator','` + m.operator + `','` + m.period + `',1,'disputed',starts_at,ends_at) FROM portal_hosting_period_revisions`,
		"an ended period":      `UPDATE portal_hosting_period_revisions SET ends_at=now()`,
		"a hold":               `INSERT INTO portal_work_events(request_id,client_id,authorization_id,submission_key,kind,reason,operator_issuer,operator_subject) SELECT request_id,client_id,authorization_id,repeat('C',26),'held','legal','i','s' FROM portal_maintenance_authorizations`,
		"another repository":   `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) SELECT id,client_id,'devantler-tech/another','i','s' FROM portal_requests`,
		"no repository":        `DELETE FROM portal_work_targets`,
	} {
		trial(t, q.owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, change)
			if word := renew(tx); word != "stopped" {
				t.Errorf("a renewal after %s answered %q", what, word)
			}
			var open bool
			if err := tx.QueryRow(ctx, `SELECT released_at IS NULL FROM portal_work_leases WHERE fence=$1`, lease.Fence).Scan(&open); err != nil || !open {
				t.Errorf("a refused renewal after %s released the window: %v", what, err)
			}
		})
	}
	// Another item's hold and the project's delivery end nothing for the fix.
	trial(t, q.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject) VALUES($1,$2,repeat('C',26),'held','legal','i','s')`, proposalRequestID, m.workspace)
		fixtureExec(t, tx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,$2,'i','s')`, proposalRequestID, m.workspace)
		if word := renew(tx); word != "recorded" {
			t.Errorf("the project's own hold and delivery answered the fix %q", word)
		}
	})
	// The turn belongs to this worker and this item, or the window is lost.
	for what, change := range map[string]string{
		"another worker's turn":   `actor_key=repeat('b',64)`,
		"another class's turn":    `class='pace'`,
		"another project's turn":  `request_id=repeat('E',26)`,
		"another customer's turn": `client_id='another-workspace'`,
		"another fix's turn":      `authorization_id=repeat('E',26)`,
		"a turn inside a turn":    `turn=1`,
	} {
		trial(t, q.owner, func(tx pgx.Tx) {
			if word := renew(tx); word != "recorded" {
				t.Fatalf("the control answered %q", word)
			}
			// The next window's turn is the first window, which the owner then changes.
			fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER USER; SET CONSTRAINTS ALL DEFERRED`)
			fixtureExec(t, tx, `ALTER TABLE portal_work_leases DROP CONSTRAINT portal_work_lease_class,DROP CONSTRAINT portal_work_lease_fix,DROP CONSTRAINT portal_work_lease_request,DROP CONSTRAINT portal_work_leases_approval_id_request_id_client_id_fkey`)
			fixtureExec(t, tx, `UPDATE portal_work_leases SET `+change+` WHERE fence=$1`, lease.Fence)
			var word string
			if err := tx.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,$4,NULL,revision) FROM portal_work_queue_revision`, worker, lease.Fence+1, secret(), lease.Event).Scan(&word); err != nil || word != "lost" {
				t.Errorf("%s answered %q: %v", what, word, err)
			}
		})
	}
	setEligibilityFlags(t, q.browserFixture, without(queueFlags(), "portal-included-tasks"))
	q.refuses(t, "its class was closed", workStopped, lease)
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	next := q.renew(t, lease)
	if next.Task != fix || next.Fence != lease.Fence+1 || !next.TurnEnds.Equal(lease.TurnEnds) {
		t.Fatalf("the fix's next window is %+v", next)
	}
	if next.Expires.After(m.end) {
		t.Errorf("the window ends at %s, after its period at %s", next.Expires, m.end)
	}
	q.age(t, 31*time.Minute)
	if _, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: next.Fence, Event: next.Event, Key: secret()}, admitted); !errors.Is(err, workLost) {
		t.Errorf("a renewal after the window's end: %v", err)
	}
}

func without(flags map[string]memprovider.InMemoryFlag, key string) map[string]memprovider.InMemoryFlag {
	delete(flags, key)
	return flags
}

func TestWorkLeaseReleaseRecordsTheOutcome(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	lease := q.claims(t, proposalRequestID, fix)
	pull := "https://github.com/" + fixtureRepository + "/pull/7"
	release := func(r workRelease) error { return q.svc.releaseWork(ctx, q.worker, r, admitted) }
	good := workRelease{Fence: lease.Fence, Event: lease.Event, Outcome: "paused", Note: "Fictional result", Reference: pull}
	for what, change := range map[string]func(*workRelease){
		"no key":              func(r *workRelease) { r.Key = "" },
		"a malformed key":     func(r *workRelease) { r.Key = "short" },
		"no outcome":          func(r *workRelease) { r.Outcome = "" },
		"an unknown outcome":  func(r *workRelease) { r.Outcome = "lunch" },
		"the operator's own":  func(r *workRelease) { r.Outcome = "finished" },
		"a resume":            func(r *workRelease) { r.Outcome = "resumed" },
		"a note as an answer": func(r *workRelease) { r.Outcome = "note" },
		"no note":             func(r *workRelease) { r.Note = "" },
		"a blank note":        func(r *workRelease) { r.Note = " \n" },
		"a long note":         func(r *workRelease) { r.Note = strings.Repeat("ø", 1001) },
		"another address":     func(r *workRelease) { r.Reference = "https://github.com/another/bakery/pull/7" },
	} {
		bad := good
		bad.Key = secret()
		change(&bad)
		if err := release(bad); !errors.Is(err, errOperatorInput) {
			t.Errorf("a release with %s: %v", what, err)
		}
	}
	for what, change := range map[string]func(*workRelease){
		"an event it has not seen": func(r *workRelease) { r.Event++ },
		"the claim's own key": func(r *workRelease) {
			if err := q.owner.QueryRow(ctx, `SELECT submission_key FROM portal_work_leases`).Scan(&r.Key); err != nil {
				t.Fatal(err)
			}
		},
	} {
		changed := good
		changed.Key = secret()
		change(&changed)
		if err := release(changed); !errors.Is(err, workChanged) {
			t.Errorf("a release with %s: %v", what, err)
		}
	}
	stale := good
	stale.Key, stale.Fence = secret(), lease.Fence+1
	if err := release(stale); !errors.Is(err, workLost) {
		t.Errorf("a release of an unknown window: %v", err)
	}
	var untouched bool
	if err := q.owner.QueryRow(ctx, `SELECT released_at IS NULL AND NOT EXISTS(SELECT 1 FROM portal_work_events) FROM portal_work_leases`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("a refused release changed the store: %v", err)
	}
	for _, outcome := range []string{"paused", "ready", "customer", "operator", "legal", "technology", "hosting-price"} {
		r := good
		r.Fence, r.Event, r.Outcome, r.Key = lease.Fence, lease.Event, outcome, secret()
		if err := release(r); err != nil {
			t.Fatalf("release as %s: %v", outcome, err)
		}
		var kind, reason string
		var whole bool
		if err := q.owner.QueryRow(ctx, `SELECT e.kind,COALESCE(e.reason,''),(e.client_id,e.authorization_id,e.fence,e.note,e.reference)=($3,$4,$5,$6,$7)
 AND e.operator_issuer IS NULL AND l.released_at IS NOT NULL FROM portal_work_events e JOIN portal_work_leases l ON l.fence=e.fence
 WHERE e.request_id=$1 AND e.submission_key=$2`, proposalRequestID, r.Key, m.workspace, fix, lease.Fence, r.Note, pull).Scan(&kind, &reason, &whole); err != nil || !whole {
			t.Fatalf("the event of %s is wrong: %v", outcome, err)
		}
		if want := map[string]string{"paused": "paused", "ready": "ready"}[outcome]; kind != want && (want != "" || kind != "held" || reason != outcome) || want != "" && reason != "" {
			t.Errorf("%s was recorded as %s %s", outcome, kind, reason)
		}
		// The same release answers again. Its key with any other input does not.
		if err := release(r); err != nil {
			t.Errorf("a repeated release as %s: %v", outcome, err)
		}
		for what, change := range map[string]func(*workRelease){
			"outcome": func(r *workRelease) {
				r.Outcome = map[bool]string{true: "legal", false: "operator"}[outcome == "operator"]
			},
			"kind": func(r *workRelease) { r.Outcome = map[bool]string{true: "ready", false: "paused"}[outcome == "paused"] },
			"note": func(r *workRelease) { r.Note += "!" }, "address": func(r *workRelease) { r.Reference = "" },
			"window": func(r *workRelease) { r.Fence = lease.Fence - 1 },
		} {
			other := r
			change(&other)
			if err := release(other); what == "window" && errors.Is(err, workLost) {
				continue
			} else if !errors.Is(err, workChanged) {
				t.Errorf("a repeated %s with another %s: %v", outcome, what, err)
			}
		}
		// Another key finds the window already released.
		r.Key, r.Event = secret(), q.latest(t, proposalRequestID, fix)
		if err := release(r); !errors.Is(err, workLost) {
			t.Errorf("a second release as %s: %v", outcome, err)
		}
		if outcome != "paused" {
			q.idle(t, "an item released as "+outcome)
			q.decide(t, "recorded", proposalRequestID, fix, "resumed", nil, nil)
		}
		lease = q.claims(t, proposalRequestID, fix)
	}
	q.age(t, 31*time.Minute)
	late := workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: "ready", Note: "Too late"}
	if err := release(late); !errors.Is(err, workLost) {
		t.Errorf("a release after the window's end: %v", err)
	}
	if n := q.latest(t, proposalRequestID, fix); n != lease.Event {
		t.Errorf("a late release recorded event %d after %d", n, lease.Event)
	}
}

// No call answers while the queue's gate or the caller's own authority is closed, and
// a class without its gates is not served.
func TestWorkLeaseCallsNeedTheirGates(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := t.Context()
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	closed := func(what string, p Principal, check workCheck, want error) {
		t.Helper()
		lease := workLease{Fence: 1}
		if err := q.owner.QueryRow(ctx, `SELECT COALESCE(max(fence),1) FROM portal_work_leases`).Scan(&lease.Fence); err != nil {
			t.Fatal(err)
		}
		_, claim := q.svc.claimWork(ctx, p, secret(), check)
		_, current := q.svc.currentWork(ctx, p, check)
		_, renew := q.svc.renewWork(ctx, p, workRenewal{Fence: lease.Fence, Key: secret()}, check)
		release := q.svc.releaseWork(ctx, p, workRelease{Fence: lease.Fence, Key: secret(), Outcome: "paused", Note: "n"}, check)
		for call, err := range map[string]error{"claim": claim, "current": current, "renewal": renew, "release": release} {
			if !errors.Is(err, want) {
				t.Errorf("%s: the %s answered %v", what, call, err)
			}
		}
	}
	for _, key := range []string{"portal-work-queue", "portal-identity"} {
		for what, flag := range map[string]memprovider.InMemoryFlag{
			"missing":    {},
			"false":      {State: memprovider.Enabled, DefaultVariant: "off", Variants: map[string]any{"off": false}},
			"wrong type": {State: memprovider.Enabled, DefaultVariant: "off", Variants: map[string]any{"off": "true"}},
			"disabled":   {State: memprovider.Disabled, DefaultVariant: "on", Variants: map[string]any{"on": true}},
			"unresolved": {State: memprovider.Enabled, DefaultVariant: "elsewhere", Variants: map[string]any{"on": true}},
		} {
			flags := queueFlags()
			if flag.Key = key; what == "missing" {
				delete(flags, key)
			} else {
				flags[key] = flag
			}
			setEligibilityFlags(t, q.browserFixture, flags)
			closed(key+" "+what, q.worker, admitted, ErrDenied)
		}
	}
	// The portal's own gate is read again after the queue's.
	closing := &finalRequestProvider{FeatureProvider: memprovider.NewInMemoryProvider(queueFlags()), key: "portal-identity", blockAt: 2, blocked: make(chan struct{}), release: make(chan struct{})}
	releaseGate := installAcceptanceWait(t, q.browserFixture, closing, closing.release)
	admittedLate := make(chan bool, 1)
	go func() { admittedLate <- q.svc.workQueueReady(ctx) }()
	select {
	case <-closing.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the portal's gate was not read again")
	}
	closing.denied.Store(true)
	releaseGate()
	if <-admittedLate {
		t.Error("the queue opened after the portal closed")
	}
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	// No call waits for longer than its caller, and none reads a lost database as idle.
	if _, err := q.svc.currentWork(ctx, q.worker, func(ctx context.Context, _ pgx.Tx) error {
		if deadline, bound := ctx.Deadline(); !bound || time.Until(deadline) > 10*time.Second {
			return errors.New("the call is unbounded")
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	pool := q.svc.pool
	q.svc.pool = singleConnectionFixturePool(t, q.browserFixture)
	q.svc.pool.Close()
	closed("a lost database", q.worker, admitted, errTriageStorage)
	q.svc.pool = pool
	expired := q.worker
	expired.expires = time.Now().Add(-time.Second)
	refusal := errors.New("fictional refusal")
	// An open window makes the renewal and the release reach their own last check.
	held := q.claims(t, proposalRequestID, fix)
	closed("an expired caller", expired, admitted, ErrDenied)
	closed("a nameless caller", Principal{issuer: q.f.issuer, expires: q.worker.expires}, admitted, ErrDenied)
	closed("a caller from nowhere", Principal{subject: "fictional-worker", expires: q.worker.expires}, admitted, ErrDenied)
	for what, call := range map[string]func(workCheck) error{
		"current": func(c workCheck) error { _, err := q.svc.currentWork(ctx, q.worker, c); return err },
		"renewal": func(c workCheck) error {
			_, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Key: secret()}, c)
			return err
		},
		"release": func(c workCheck) error {
			return q.svc.releaseWork(ctx, q.worker, workRelease{Fence: held.Fence, Key: secret(), Outcome: "paused", Note: "n"}, c)
		},
	} {
		if err := call(func(context.Context, pgx.Tx) error { return refusal }); !errors.Is(err, refusal) {
			t.Errorf("a refused %s: %v", what, err)
		}
	}
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); err != nil || got == nil || got.Fence != held.Fence || got.Event != 0 {
		t.Fatalf("a refused call changed the store: %+v, %v", got, err)
	}
	q.release(t, held, "paused")
	for last := 1; last <= 2; last++ {
		checks := 0
		if _, err := q.svc.claimWork(ctx, q.worker, secret(), func(context.Context, pgx.Tx) error {
			if checks++; checks == last {
				return refusal
			}
			return nil
		}); !errors.Is(err, refusal) || checks != last {
			t.Errorf("a claim refused at check %d: %v after %d checks", last, err, checks)
		}
	}
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); err != nil || got != nil {
		t.Fatalf("a refused claim left a window: %+v, %v", got, err)
	}
	// Each class answers to its own gates, and closing one never opens another.
	for _, key := range []string{"portal-included-tasks", "portal-hosting-periods"} {
		setEligibilityFlags(t, q.browserFixture, without(queueFlags(), key))
		q.release(t, q.claims(t, otherFixtureRequest, ""), "paused")
	}
	for _, key := range []string{"portal-work-eligibility", "portal-work-approvals", "portal-proposal-acceptance"} {
		setEligibilityFlags(t, q.browserFixture, without(queueFlags(), key))
		held = q.claims(t, proposalRequestID, fix)
		q.release(t, held, "operator")
		q.idle(t, "a project without "+key)
		q.decide(t, "recorded", proposalRequestID, fix, "resumed", nil, nil)
	}
	// A closed class ends the next renewal. It traps neither the window nor its outcome.
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	held = q.claims(t, proposalRequestID, fix)
	setEligibilityFlags(t, q.browserFixture, without(queueFlags(), "portal-included-tasks"))
	q.refuses(t, "its class was closed", workStopped, held)
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); err != nil || got == nil || got.Fence != held.Fence {
		t.Errorf("a closed class hid the open window: %+v, %v", got, err)
	}
	q.release(t, held, "legal")
	if q.svc.workClassReady(ctx, workFeature) || q.svc.workClassReady(ctx, "") {
		t.Error("a class without gates is open")
	}
}

// What the queue reads about each item, and which items it reads at all.
func TestWorkLeaseCandidatesNameTheirFacts(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	var first time.Time
	if err := q.owner.QueryRow(ctx, `SELECT decided_at FROM portal_work_approvals`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	q.approve(t, otherFixtureRequest)
	const facts = `SELECT class,client_id,COALESCE(authorization_id,''),state,sent_at,approved_at,resumed_at,turn_ended_at,observed_at,
 queue_revision=(SELECT revision FROM portal_work_queue_revision),issued_fence=(SELECT issued_fence FROM portal_work_lease_slot),issued_fence IS NULL FROM public.portal_work_candidates(ARRAY['project','maintenance']) WHERE request_id=$1`
	var c queuedWork
	var observed time.Time
	var revision bool
	var fence *bool
	var open bool
	read := func(tx queryRower, request string) error {
		return tx.QueryRow(ctx, facts, request).Scan(&c.class, &c.client, &c.task, &c.state, &c.sent, &c.approved, &c.resumed, &c.turned, &observed, &revision, &fence, &open)
	}
	if err := read(q.owner, otherFixtureRequest); err != nil || c.class != workProject || c.client != "other-workspace" || c.task != "" || c.state != "valid" ||
		!c.sent.Equal(otherSent) || c.approved == nil || !c.approved.Equal(first) || c.resumed != nil || c.turned != nil || !revision || fence == nil || !*fence || open {
		t.Fatalf("the project's facts are %+v (%t, %v, %t): %v", c, revision, fence, open, err)
	}
	var decided time.Time
	if err := q.owner.QueryRow(ctx, `SELECT recorded_at FROM portal_maintenance_authorizations`).Scan(&decided); err != nil {
		t.Fatal(err)
	}
	if err := read(q.owner, proposalRequestID); err != nil || c.class != workFix || c.client != m.workspace || c.task != fix || c.state != "valid" ||
		!c.sent.Equal(decided) || c.approved != nil || c.resumed != nil || c.turned != nil {
		t.Fatalf("the fix's facts are %+v: %v", c, err)
	}
	// While a window is open no claim may follow, and its turn has not ended later than now.
	lease := q.claims(t, proposalRequestID, fix)
	if err := read(q.owner, proposalRequestID); err != nil || !open || c.turned == nil || !c.turned.Equal(observed) {
		t.Fatalf("an open window reads fence-free %t and ends %v at %s: %v", open, c.turned, observed, err)
	}
	if _, reading, err := func() (items []workItem, reading workReading, err error) {
		trial(t, q.pool, func(tx pgx.Tx) { items, reading, err = q.svc.readWorkQueue(ctx, tx) })
		return items, reading, err
	}(); err != nil || reading.fence != nil {
		t.Errorf("a reading beside an open window has the fence %v: %v", reading.fence, err)
	}
	q.release(t, lease, "ready")
	q.decide(t, "recorded", proposalRequestID, fix, "resumed", nil, nil)
	var released, resumed time.Time
	if err := q.owner.QueryRow(ctx, `SELECT (SELECT released_at FROM portal_work_leases),(SELECT recorded_at FROM portal_work_events WHERE kind='resumed')`).Scan(&released, &resumed); err != nil {
		t.Fatal(err)
	}
	if err := read(q.owner, proposalRequestID); err != nil || c.turned == nil || !c.turned.Equal(released) || c.resumed == nil || !c.resumed.Equal(resumed) {
		t.Fatalf("the served fix's facts are %+v: %v", c, err)
	}
	// The newest of several counts, and no other kind of event.
	q.decide(t, "recorded", proposalRequestID, fix, "resumed", nil, nil)
	if err := read(q.owner, proposalRequestID); err != nil || c.resumed == nil || !c.resumed.After(resumed) {
		t.Fatalf("the second resume reads %v: %v", c.resumed, err)
	}
	resumed = *c.resumed
	lease = q.claims(t, proposalRequestID, fix)
	q.release(t, lease, "paused")
	q.decide(t, "recorded", proposalRequestID, fix, "note", nil, "Not a resume")
	if err := q.owner.QueryRow(ctx, `SELECT released_at FROM portal_work_leases WHERE fence=$1`, lease.Fence).Scan(&released); err != nil {
		t.Fatal(err)
	}
	if err := read(q.owner, proposalRequestID); err != nil || !c.resumed.Equal(resumed) || !c.turned.Equal(released) {
		t.Errorf("after a second turn and a note the facts are %+v: %v", c, err)
	}
	// Another item's history is its own: the project's beside its fix, a second fix beside
	// the first, and another project's.
	withdrawn := secret()
	m.authorize(t, "recorded", m.operator, withdrawn, m.period, 1, "upkeep", includedTask)
	m.revoke(t, "recorded", m.operator, withdrawn)
	q.project(t, thirdFixtureRequest, "other-workspace-2", otherSent)
	q.approve(t, thirdFixtureRequest)
	fixtureExec(t, q.owner, `UPDATE portal_work_approvals SET decided_at=decided_at-interval '1 hour',expires_at=expires_at-interval '1 hour' WHERE request_id=$1`, thirdFixtureRequest)
	trial(t, q.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, withoutSelection)
		if _, err := (classLease{class: "pace", order: "o", addon: "a", period: "p"}).insert(ctx, tx); err != nil {
			t.Fatal("record a window of the project itself", err)
		}
		if err := read(tx, proposalRequestID); err != nil || !c.turned.Equal(released) {
			t.Errorf("the project's own turn is its fix's: %+v, %v", c, err)
		}
		if err := read(tx, otherFixtureRequest); err != nil || c.turned != nil || !c.approved.Equal(first) {
			t.Errorf("another project's turn or approval counts: %+v, %v", c, err)
		}
	})
	for _, other := range []struct{ request, workspace string }{{proposalRequestID, m.workspace}, {thirdFixtureRequest, "other-workspace-2"}} {
		fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,$2,$1,'website','t','b') ON CONFLICT DO NOTHING`, other.request, other.workspace)
		fixtureExec(t, q.owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,operator_issuer,operator_subject) VALUES($1,$2,$3,'resumed','i','s')`, other.request, other.workspace, secret())
	}
	if err := read(q.owner, otherFixtureRequest); err != nil || c.resumed != nil || c.turned != nil {
		t.Errorf("another item's history counts: %+v, %v", c, err)
	}
	if err := read(q.owner, proposalRequestID); err != nil || !c.resumed.Equal(resumed) {
		t.Errorf("the project's own resume is its fix's: %+v, %v", c, err)
	}
	for what, change := range map[string]string{
		"an expired approval":   `UPDATE portal_work_approvals SET decided_at=now()-interval '168 hours',expires_at=now()`,
		"a revoked approval":    `INSERT INTO portal_work_revocations(approval_id,request_id,client_id,submission_key,expected_generation,reason,operator_issuer,operator_subject) SELECT approval_id,request_id,client_id,repeat('D',26),1,'revoked','i','s' FROM portal_work_current`,
		"a cleared selection":   `UPDATE portal_work_current SET approval_id=NULL`,
		"a held project":        `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject) VALUES('` + otherFixtureRequest + `','other-workspace',repeat('D',26),'held','legal','i','s')`,
		"a closed request":      `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES('` + otherFixtureRequest + `','other-workspace','i','s')`,
		"no repository":         `DELETE FROM portal_work_targets WHERE request_id='` + otherFixtureRequest + `'`,
		"a revoked fix":         `INSERT INTO portal_maintenance_revocations(request_id,client_id,authorization_id,operator_incarnation) SELECT request_id,client_id,authorization_id,operator_incarnation FROM portal_maintenance_authorizations ON CONFLICT DO NOTHING`,
		"a period to come":      `UPDATE portal_hosting_period_revisions SET starts_at=now()+interval '30 minutes'`,
		"an ended period":       `UPDATE portal_hosting_period_revisions SET ends_at=now()`,
		"a held fix":            `INSERT INTO portal_work_events(request_id,client_id,authorization_id,submission_key,kind,reason,operator_issuer,operator_subject) SELECT request_id,client_id,authorization_id,repeat('D',26),'held','legal','i','s' FROM portal_maintenance_authorizations WHERE kind='bug-fix'`,
		"no fix's repository":   `DELETE FROM portal_work_targets WHERE request_id='` + proposalRequestID + `'`,
		"an unknown item state": `CREATE OR REPLACE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text) RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS 'SELECT NULL::boolean'`,
		"an unknown authority":  `CREATE OR REPLACE FUNCTION public.portal_maintenance_authority(project text, workspace text, period text, bound_revision integer, approver uuid, judged_at timestamptz) RETURNS text LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS 'SELECT NULL::text'`,
	} {
		// Each leaves exactly the other item. What is unknown is listed, never left out.
		want := []string{proposalRequestID}
		if strings.Contains(what, "fix") || strings.Contains(what, "period") {
			want = []string{otherFixtureRequest}
		} else if strings.Contains(what, "unknown") {
			want = []string{proposalRequestID, otherFixtureRequest}
		}
		trial(t, q.owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, change)
			rows, err := tx.Query(ctx, `SELECT request_id FROM public.portal_work_candidates(ARRAY['project','maintenance']) ORDER BY 1`)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(got, want) {
				t.Errorf("%s leaves %v: %v", what, got, err)
			}
		})
	}
}

// manyFixes copies the fixture's only fix.
func manyFixes(t *testing.T, q *queueFixture, period string, count int) {
	t.Helper()
	fixtureExec(t, q.owner, `INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 SELECT request_id,client_id,upper(substr(translate(md5($1||n::text),'0189','AAAA'),1,26)),period_id,revision,kind,task,operator_incarnation
 FROM portal_maintenance_authorizations CROSS JOIN generate_series(1,$2) n`, period, count)
}

// Two hundred items are a queue. One more would hide work, so nothing is served.
func TestWorkLeaseCandidatesAreBounded(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	manyFixes(t, q, m.period, 199)
	q.release(t, q.claims(t, proposalRequestID, fix), "paused")
	m.authorize(t, "conflict", m.operator, secret(), m.period, 1, "upkeep", includedTask)
	for _, extra := range []int{1, 2} {
		fixtureExec(t, q.owner, `INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 SELECT request_id,client_id,$2,period_id,revision,kind,task,operator_incarnation FROM portal_maintenance_authorizations WHERE authorization_id=$1`, fix, secret())
		if lease, err := q.svc.claimWork(t.Context(), q.worker, secret(), admitted); lease != nil || !errors.Is(err, errWorkFacts) {
			t.Fatalf("%d items beyond the bound: %+v, %v", extra, lease, err)
		}
		var listed int
		if err := q.owner.QueryRow(t.Context(), `SELECT count(*) FROM public.portal_work_candidates(ARRAY['project','maintenance'])`).Scan(&listed); err != nil || listed != 201 {
			t.Fatalf("the reading lists %d items: %v", listed, err)
		}
	}
}

// A class that is not served takes no place, however much of it there is.
func TestWorkLeaseClosedClassesTakeNoPlace(t *testing.T) {
	q, m, _ := newFixQueueFixture(t)
	manyFixes(t, q, m.period, 201)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	if lease, err := q.svc.claimWork(t.Context(), q.worker, secret(), admitted); lease != nil || !errors.Is(err, errWorkFacts) {
		t.Fatalf("a reading beyond its bound: %+v, %v", lease, err)
	}
	setEligibilityFlags(t, q.browserFixture, without(queueFlags(), "portal-included-tasks"))
	q.release(t, q.claims(t, otherFixtureRequest, ""), "paused")
}

// One key is one release of its worker, also of another project.
func TestWorkLeaseReleaseKeyIsUsedOnce(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	key := secret()
	release := func(p Principal, lease *workLease) error {
		return q.svc.releaseWork(ctx, p, workRelease{Fence: lease.Fence, Event: lease.Event, Key: key, Outcome: "operator", Note: "n"}, admitted)
	}
	first := q.claims(t, otherFixtureRequest, "")
	if err := release(q.worker, first); err != nil {
		t.Fatal(err)
	}
	second := q.claims(t, proposalRequestID, "")
	before := q.stored(t, second.Fence)
	if err := release(q.worker, second); !errors.Is(err, workChanged) || q.stored(t, second.Fence) != before || q.latest(t, proposalRequestID, nil) != second.Event {
		t.Errorf("a key of another project's release: %v", err)
	}
	if err := release(q.worker, first); err != nil {
		t.Errorf("the repeated release: %v", err)
	}
	// Another worker's key is another key.
	other := fixtureWorker(q.browserFixture, "another-worker")
	name, err := workActor(other)
	if err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release; UPDATE portal_work_leases SET actor_key='`+name+`' WHERE request_id='`+proposalRequestID+`';
 ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
	if err := release(other, second); err != nil {
		t.Errorf("another worker's release under the same key: %v", err)
	}
}

// What cannot be read is never passed over, however much other work there is.
func TestWorkLeaseUnreadableWorkFailsTheClaim(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.project(t, thirdFixtureRequest, "later-workspace", otherSent.Add(time.Hour))
	q.admit(t, otherFixtureRequest)
	q.admit(t, thirdFixtureRequest)
	fails := func(what string, want error) {
		t.Helper()
		if lease, err := q.svc.claimWork(ctx, q.worker, secret(), admitted); lease != nil || !errors.Is(err, want) {
			t.Errorf("%s: %+v, %v", what, lease, err)
		}
	}
	// Inconsistent periods fail even a claim that would serve a project.
	renewal := secret()
	m.record(t, renewal, m.end, m.end.Add(time.Hour))
	fixtureExec(t, q.owner, `UPDATE portal_hosting_period_revisions SET starts_at=starts_at-interval '1 microsecond' WHERE period_id=$1`, renewal)
	fails("inconsistent periods", errWorkFacts)
	// They are nothing to an operator who has closed that class.
	setEligibilityFlags(t, q.browserFixture, without(queueFlags(), "portal-included-tasks"))
	q.release(t, q.claims(t, otherFixtureRequest, ""), "paused")
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	fixtureExec(t, q.owner, `UPDATE portal_hosting_period_revisions SET starts_at=starts_at+interval '1 microsecond' WHERE period_id=$1`, renewal)
	q.release(t, q.claims(t, proposalRequestID, fix), "operator")

	// The first project cannot be read, and the second is not served in its place.
	for _, table := range []string{"portal_mail_outbox", "portal_memberships", "portal_proposals", "portal_order_charges"} {
		fixtureExec(t, q.owner, `REVOKE SELECT ON `+table+` FROM portal_runtime`)
		fails("an unreadable "+table, errTriageStorage)
		fixtureExec(t, q.owner, `GRANT SELECT ON `+table+` TO portal_runtime`)
	}
	// A renewal that cannot judge its project keeps the window it has.
	held := q.claims(t, otherFixtureRequest, "")
	fixtureExec(t, q.owner, `REVOKE SELECT ON portal_mail_outbox FROM portal_runtime`)
	q.refuses(t, "an unreadable confirmation", errTriageStorage, held)
	fixtureExec(t, q.owner, `GRANT SELECT ON portal_mail_outbox TO portal_runtime; REVOKE SELECT ON portal_work_queue_revision FROM portal_runtime`)
	q.refuses(t, "an unreadable revision", errTriageStorage, held)
	fixtureExec(t, q.owner, `GRANT SELECT ON portal_work_queue_revision TO portal_runtime`)
	// So does every call whose own function cannot run.
	for _, call := range []struct {
		function string
		run      func() error
	}{
		{"portal_renew_work(text,bigint,text,bigint,text,bigint)", func() error {
			_, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Key: secret()}, admitted)
			return err
		}},
		{"portal_current_work(text)", func() error { _, err := q.svc.currentWork(ctx, q.worker, admitted); return err }},
		{"portal_current_work(text)", func() error {
			_, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Key: secret()}, admitted)
			return err
		}},
		{"portal_release_work(text,bigint,text,bigint,text,text,text)", func() error {
			return q.svc.releaseWork(ctx, q.worker, workRelease{Fence: held.Fence, Key: secret(), Outcome: "paused", Note: "n"}, admitted)
		}},
		{"portal_claim_work(text,text,text,text,text,text,bigint,bigint,bigint)", func() error { _, err := q.svc.claimWork(ctx, q.worker, secret(), admitted); return err }},
	} {
		fixtureExec(t, q.owner, `REVOKE EXECUTE ON FUNCTION public.`+call.function+` FROM portal_runtime`)
		if err := call.run(); !errors.Is(err, errTriageStorage) {
			t.Errorf("without %s: %v", call.function, err)
		}
		fixtureExec(t, q.owner, `GRANT EXECUTE ON FUNCTION public.`+call.function+` TO portal_runtime`)
	}
	q.release(t, held, "paused")
	// A window that was recorded and cannot be read again is given back.
	var current string
	if err := q.owner.QueryRow(ctx, `SELECT pg_get_functiondef('public.portal_current_work(text)'::regprocedure)`).Scan(&current); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `REVOKE EXECUTE ON FUNCTION public.portal_current_work(text) FROM portal_runtime`)
	fails("an unreadable new window", errTriageStorage)
	fixtureExec(t, q.owner, `GRANT EXECUTE ON FUNCTION public.portal_current_work(text) TO portal_runtime`)
	fixtureExec(t, q.owner, strings.Replace(current, "judged.at<coalesce(l.released_at,l.expires_at)", "false", 1))
	fails("a new window that has ended", workLost)
	fixtureExec(t, q.owner, current)
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); got != nil || err != nil {
		t.Errorf("a claim that could not be answered left %+v: %v", got, err)
	}
	fixtureExec(t, q.owner, `REVOKE EXECUTE ON FUNCTION public.portal_work_candidates(text[]) FROM portal_runtime`)
	fails("unreadable candidates", errTriageStorage)
	fixtureExec(t, q.owner, `GRANT EXECUTE ON FUNCTION public.portal_work_candidates(text[]) TO portal_runtime`)
	for _, fault := range []string{
		`DELETE FROM portal_work_queue_revision`, `DELETE FROM portal_work_lease_slot`,
	} {
		table := strings.Fields(fault)[2]
		fixtureExec(t, q.owner, `CREATE TABLE portal_fixture_saved AS SELECT * FROM `+table)
		fixtureExec(t, q.owner, `DELETE FROM `+table)
		fails("a missing row of "+table, errTriageStorage)
		fixtureExec(t, q.owner, `INSERT INTO `+table+` SELECT * FROM portal_fixture_saved; DROP TABLE portal_fixture_saved`)
	}
	// Nor is one that is unreadable without any error of the database: it has no abort
	// to stop what follows. A pointer to no approval is neither listed nor skipped.
	dangling := func(request string) {
		t.Helper()
		superuser := fixtureOwnerDB(t)
		fixtureExec(t, superuser, `SET session_replication_role=replica; UPDATE portal_work_current SET approval_id=repeat('Z',26) WHERE request_id='`+request+`'`)
		superuser.Close()
	}
	var approval string
	if err := q.owner.QueryRow(ctx, `SELECT approval_id FROM portal_work_current WHERE request_id=$1`, otherFixtureRequest).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	blocked, resume := q.pause(t, "portal_work_candidates($1)", 1)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	dangling(otherFixtureRequest)
	resume()
	if got := <-waiting; got.lease != nil || !errors.Is(got.err, errTriageStorage) {
		t.Errorf("a project that became unreadable was passed over: %+v, %v", got.lease, got.err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_work_current SET approval_id=$2 WHERE request_id=$1`, otherFixtureRequest, approval)
	held = q.claims(t, otherFixtureRequest, "")
	dangling(otherFixtureRequest)
	q.refuses(t, "its project became unreadable", errTriageStorage, held)
	fixtureExec(t, q.owner, `UPDATE portal_work_current SET approval_id=$2 WHERE request_id=$1`, otherFixtureRequest, approval)
	fixtureExec(t, q.owner, `CREATE TABLE portal_fixture_saved AS SELECT * FROM portal_work_queue_revision; DELETE FROM portal_work_queue_revision`)
	if _, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Key: secret()}, admitted); !errors.Is(err, errTriageStorage) {
		t.Errorf("a renewal without a revision: %v", err)
	}
	fixtureExec(t, q.owner, `INSERT INTO portal_work_queue_revision SELECT * FROM portal_fixture_saved; DROP TABLE portal_fixture_saved`)
	// A window that names no repository is an earlier one, and no brief of it is complete.
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
	fixtureExec(t, q.owner, `UPDATE portal_work_leases SET repository=NULL`)
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); got != nil || !errors.Is(err, errTriageStorage) {
		t.Errorf("a window without a repository is %+v: %v", got, err)
	}
	if _, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Key: secret()}, admitted); !errors.Is(err, errTriageStorage) {
		t.Errorf("a renewal of a window without a repository: %v", err)
	}
	for word, want := range map[string]error{"recorded": nil, "conflict": errOperatorInput, "busy": workBusy, "changed": workChanged, "lost": workLost,
		"turn-ended": workTurnEnded, "stopped": workStopped, "stale": workStale, "idle": errTriageStorage, "": errTriageStorage, "Recorded": errTriageStorage} {
		if err := workOutcome(word); !errors.Is(err, want) {
			t.Errorf("the answer %q reads %v", word, err)
		}
		if want != nil && want != errTriageStorage && want != errOperatorInput && want.Error() != "client work: "+word {
			t.Errorf("the refusal %q says %q", word, want)
		}
	}
}

// The queue has no viewer. The approving operator stands in for one, and their lost
// membership is a decision that is no longer valid, never an error or an empty queue.
func TestWorkLeaseNeedsNoViewer(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	inspect := func(viewer *workMember) (item workEligibilityItem, err error) {
		trial(t, q.pool, func(tx pgx.Tx) {
			item, _, err = inspectWorkEligibility(ctx, tx, proposalRequestID, "private-client-key", viewer)
		})
		return item, err
	}
	expect := func(what string, want workEligibilityState) {
		t.Helper()
		if item, err := inspect(nil); err != nil || item.State != want {
			t.Errorf("%s without a viewer reads %s: %v", what, item.State, err)
		}
	}
	expect("an eligible project", eligibilityEligible)
	// A viewer who is named is still required, whoever they are.
	for what, viewer := range map[string]workMember{"nobody": {}, "another operator": {Issuer: q.operator.issuer, Subject: "another", Client: "operator-workspace", Role: "operator"},
		"the approver without their membership": {Issuer: q.operator.issuer, Subject: q.operator.subject, Client: "operator-workspace", Role: "operator", Incarnation: secret()}} {
		if item, err := inspect(&viewer); !errors.Is(err, ErrDenied) || item.State != "" {
			t.Errorf("%s reads %s: %v", what, item.State, err)
		}
	}
	changeFixtureFunding(t, "refunded")
	expect("a refunded project", eligibilityApprovalPaused)
	fixtureExec(t, q.owner, `DELETE FROM portal_charge_reversals; UPDATE portal_work_current SET approval_id=NULL`)
	expect("a project without a selection", eligibilityApprovalRequired)
	if _, err := inspect(&workMember{}); !errors.Is(err, ErrDenied) {
		t.Errorf("nobody reads an empty selection: %v", err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_work_current SET approval_id=(SELECT id FROM portal_work_approvals)`)
	// An unreadable fact is an error without a viewer too, and not a paused decision.
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at='infinity'`)
	if item, err := inspect(nil); !errors.Is(err, errTriageStorage) || item.State != "" {
		t.Errorf("an unreadable order reads %s: %v", item.State, err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at=now()`)
	// A named viewer is required even where the agreement itself has ended before them.
	if err := q.svc.persistVisibilityChecked(ctx, q.operator, proposalRequestID, visibilityDecision{ExpectedProposal: 1, ExpectedEvent: 1, Proposal: 1, Action: "withdraw", Key: secret()}, nil); err != nil {
		t.Fatal(err)
	}
	expect("a withdrawn agreement", eligibilityApprovalPaused)
	if item, err := inspect(&workMember{}); !errors.Is(err, ErrDenied) || item.State != "" {
		t.Errorf("nobody reads a withdrawn agreement as %s: %v", item.State, err)
	}
	fixtureExec(t, q.owner, `DELETE FROM portal_proposal_visibility WHERE action='withdraw'`)
	// Another operator still reviews it, and the queue goes by the approver alone.
	reviewer := enroll(t, q.svc, q.f, "reviewing-operator", "operator-workspace", "operator")
	for _, subject := range []string{"reviewing-operator", "approval-operator"} {
		expect("before the loss of "+subject, eligibilityEligible)
		for range 2 {
			if tag, err := q.pool.Exec(ctx, `UPDATE portal_memberships SET revoked=NOT revoked WHERE issuer=$1 AND subject=$2`, reviewer.issuer, subject); err != nil || tag.RowsAffected() != 1 {
				t.Fatal("change the operator's membership", err)
			}
			want := eligibilityApprovalPaused
			if subject == "reviewing-operator" {
				want = eligibilityEligible
			}
			expect("after a change of "+subject, want)
		}
	}
	q.idle(t, "a project whose approver left")
}

// An item that nobody has read is not open, so its customer's next item goes first.
func TestWorkLeaseUnreadItemsWaitForTheOperator(t *testing.T) {
	now := otherSent.Add(time.Hour)
	for class, open := range map[workClass]bool{workProject: true, workFix: true, workFeature: false, "support": false, "": false} {
		if item := (queuedWork{class: class, request: "r", client: "c", sent: otherSent}).item(); item.Open != open || item.Class != class || item.Request != "r" ||
			item.Client != "c" || !item.Sent.Equal(otherSent) || !item.Approved.IsZero() || !item.Resumed.IsZero() || !item.LastTurn.IsZero() {
			t.Errorf("a %q reads %+v", class, item)
		}
	}
	whole := queuedWork{class: workProject, request: "r", task: "t", client: "c", sent: otherSent, approved: &now, resumed: &otherSent, turned: &now}.item()
	if whole.Task != "t" || !whole.Approved.Equal(now) || !whole.Resumed.Equal(otherSent) || !whole.LastTurn.Equal(now) {
		t.Errorf("the facts read %+v", whole)
	}
	// The pick of one feature for each customer comes after it.
	unread := queuedFeature("unread", "fast", otherSent, now, 0)
	read := queuedFeature("read", "fast", otherSent.Add(time.Minute), now, 0)
	unread.Client = read.Client
	unread.Open = queuedWork{class: workFeature}.item().Open
	expectOrder(t, "read", now, workSettings{}, unread, read)
}

// Worked time is cut at the Copenhagen month. A window counts to its end, and an
// open one counts to now.
func TestWorkLeaseTimeIsCutAtMonths(t *testing.T) {
	m, fix := fixFixture(t)
	ctx := t.Context()
	tx := beginFixtureTransaction(ctx, t, m.owner)
	fixtureExec(t, tx, withoutSelection+`, DISABLE TRIGGER portal_assign_work_lease_fence`)
	fence := 0
	window := func(class, from, until string, released any) {
		fence++
		var task, order, addon, period any
		if class == "maintenance" {
			task = fix.fix
		} else {
			order, addon, period = "o", "a", "p"
		}
		fixtureExec(t, tx, `INSERT INTO portal_work_leases(fence,turn,class,request_id,client_id,authorization_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at,released_at)
 VALUES($1,$1,$2,$3,$4,$5,$6,$7,$8,0,repeat('a',64),$9,$10::timestamp AT TIME ZONE 'Europe/Copenhagen',$11::timestamp AT TIME ZONE 'Europe/Copenhagen',$12::timestamp AT TIME ZONE 'Europe/Copenhagen')`,
			fence, class, proposalRequestID, m.workspace, task, order, addon, period, secret(), from, until, released)
	}
	fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_admit_active_work_lease`)
	window("maintenance", "2025-12-31 23:50:00", "2026-01-01 00:20:00", nil) // ten minutes in December, twenty in January
	window("maintenance", "2026-01-10 10:00:00", "2026-01-10 10:30:00", "2026-01-10 10:05:00")
	window("pace", "2026-01-31 23:45:00", "2026-02-01 00:15:00", "2026-01-31 23:45:00.000001")
	window("pace", "2026-03-31 23:59:59.999999", "2026-04-01 00:29:59.999999", "2026-04-01 00:00:00")
	worked := func(month string) string {
		t.Helper()
		rows, err := tx.Query(ctx, `SELECT client_id||' '||class||' '||worked FROM public.portal_work_time($1) ORDER BY class`, month)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(strings.Join(got, "; "), m.workspace+" ", "")
	}
	for month, want := range map[string]string{
		"2025-11": "", "2025-12": "maintenance 600000000", "2026-01": "maintenance 1500000000; pace 1", "2026-02": "", "2026-03": "pace 1", "2026-04": "",
	} {
		if got := worked(month); got != want {
			t.Errorf("%s worked %q, not %q", month, got, want)
		}
	}
	// A month ends with its own last day.
	window("maintenance", "2026-03-01 00:00:00", "2026-03-01 00:30:00", "2026-03-01 00:00:00.000002")
	if got := worked("2026-02") + "/" + worked("2026-03"); got != "/maintenance 2; pace 1" {
		t.Errorf("the first of March worked %q", got)
	}
	// The clock change makes March an hour shorter, and months follow the local clock.
	window("pace", "2026-03-28 12:00:00", "2026-03-29 12:00:00", nil)
	if got := worked("2026-03"); got != fmt.Sprintf("maintenance 2; pace %d", (23*time.Hour).Microseconds()+1) {
		t.Errorf("a day with a clock change worked %q", got)
	}
	// An open window counts what it has used, and nothing in the months before it.
	fixtureExec(t, tx, `DELETE FROM portal_work_leases`)
	fixtureExec(t, tx, `INSERT INTO portal_work_leases(fence,turn,class,request_id,client_id,authorization_id,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES(99,99,'maintenance',$1,$2,$3,0,repeat('a',64),$4,greatest(clock_timestamp()-interval '1 minute',date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen') AT TIME ZONE 'Europe/Copenhagen'),clock_timestamp()+interval '29 minutes')`, proposalRequestID, m.workspace, fix.fix, secret())
	var earlier, micros, open int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT sum(worked) FROM public.portal_work_time(to_char(began-interval '1 month','YYYY-MM'))),0),
 COALESCE((SELECT sum(worked) FROM public.portal_work_time(to_char(began,'YYYY-MM'))),0),
 (extract(epoch FROM clock_timestamp()-acquired_at)*1000000)::bigint
 FROM portal_work_leases,LATERAL (SELECT date_trunc('month',acquired_at AT TIME ZONE 'Europe/Copenhagen') AS began) month`).Scan(&earlier, &micros, &open); err != nil ||
		earlier != 0 || micros <= 0 || micros > open || open-micros > time.Minute.Microseconds() {
		t.Errorf("a window open for %d microseconds worked %d, and %d in the month before: %v", open, micros, earlier, err)
	}
	for _, month := range []any{nil, "", "2026", "2026-1", "2026-13", "2026-00", "2026-01-01", " 2026-01", "2026-01\n"} {
		inner, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = inner.Exec(ctx, `SELECT * FROM public.portal_work_time($1)`, month)
		refused(t, "22023", fmt.Sprintf("the month %q", month), err)
		if err := inner.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// The operator's own current membership decides who may hold, resume, finish or note.
func TestWorkLeaseOperatorRecordsEvents(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	client := authenticateExistingMember(t, q.browserFixture, "consent-client")
	revoked := enroll(t, q.svc, q.f, "revoked-operator", "operator-workspace", "operator")
	if err := q.owner.QueryRow(ctx, `UPDATE portal_memberships SET revoked=true WHERE subject='revoked-operator' RETURNING incarnation::text`).Scan(&revoked.membershipIncarnation); err != nil {
		t.Fatal(err)
	}
	// The same subject at another issuer is another operator.
	namesake := q.operator
	namesake.issuer = "https://another.invalid"
	if err := q.owner.QueryRow(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'operator-workspace','operator') RETURNING incarnation::text`,
		namesake.issuer, namesake.subject).Scan(&namesake.membershipIncarnation); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,'other-workspace',$1,'website','t','b')`, otherFixtureRequest)
	type event struct {
		request, task, issuer, subject, incarnation, seen, key, kind, reason, note any
	}
	good := event{proposalRequestID, nil, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, int64(0), nil, "held", "legal", "Asked the authority"}
	record := func(e event) (word string) {
		t.Helper()
		if err := q.pool.QueryRow(ctx, operatorEvent, e.request, e.task, e.issuer, e.subject, e.incarnation, e.seen, e.key, e.kind, e.reason, e.note).Scan(&word); err != nil {
			t.Fatal(err)
		}
		return word
	}
	for _, tc := range []struct {
		what, want string
		change     func(*event)
	}{
		{"no request", "missing", func(e *event) { e.request = nil }},
		{"an unknown request", "missing", func(e *event) { e.request = secret() }},
		{"an unknown fix", "missing", func(e *event) { e.task = secret() }},
		{"another project's fix", "missing", func(e *event) { e.request, e.task = otherFixtureRequest, fix }},
		{"a customer", "denied", func(e *event) { e.subject, e.incarnation = client.subject, client.membershipIncarnation }},
		{"an operator who left", "denied", func(e *event) { e.subject, e.incarnation = revoked.subject, revoked.membershipIncarnation }},
		{"another issuer", "denied", func(e *event) { e.issuer = "https://another.invalid" }},
		{"another subject", "denied", func(e *event) { e.subject = client.subject }},
		{"another membership", "denied", func(e *event) { e.incarnation = client.membershipIncarnation }},
		{"no membership", "denied", func(e *event) { e.incarnation = nil }},
		{"a worker's pause", "conflict", func(e *event) { e.kind, e.reason = "paused", nil }},
		{"a worker's claim of readiness", "conflict", func(e *event) { e.kind, e.reason = "ready", nil }},
		{"no kind", "conflict", func(e *event) { e.kind = nil }},
		{"an unknown kind", "conflict", func(e *event) { e.kind = "deleted" }},
		{"a hold without its reason", "conflict", func(e *event) { e.reason = nil }},
		{"a hold for another reason", "conflict", func(e *event) { e.reason = "lunch" }},
		{"a resume with a reason", "conflict", func(e *event) { e.kind = "resumed" }},
		{"a note without its text", "conflict", func(e *event) { e.kind, e.reason, e.note = "note", nil, nil }},
		{"a blank text", "conflict", func(e *event) { e.note = " \n" }},
		{"a long text", "conflict", func(e *event) { e.note = strings.Repeat("ø", 1001) }},
		{"no key", "conflict", func(e *event) { e.key = nil }},
		{"a malformed key", "conflict", func(e *event) { e.key = "short" }},
		{"a later event than there is", "conflict", func(e *event) { e.seen = int64(1) << 40 }},
		{"no event seen", "conflict", func(e *event) { e.seen = nil }},
	} {
		bad := good
		bad.key = secret()
		tc.change(&bad)
		if word := record(bad); word != tc.want {
			t.Errorf("%s answered %q, not %q", tc.what, word, tc.want)
		}
	}
	if _, _, events, _ := itemHistory(t, q.owner); events != 0 {
		t.Fatalf("refused events left %d rows", events)
	}
	for _, task := range []any{nil, fix} {
		for _, kind := range []string{"held", "resumed", "note", "finished", "resumed"} {
			e := good
			e.task, e.kind, e.key, e.seen = task, kind, secret(), q.latest(t, proposalRequestID, task)
			if kind != "held" {
				e.reason = nil
			}
			if word := record(e); word != "recorded" {
				t.Fatalf("the operator's %s answered %q", kind, word)
			}
			var whole bool
			if err := q.owner.QueryRow(ctx, `SELECT (client_id,kind,note,operator_issuer,operator_subject)=($3,$4,$5,$6,$7) AND reason IS NOT DISTINCT FROM $8 AND authorization_id IS NOT DISTINCT FROM $9
 AND fence IS NULL AND reference IS NULL FROM portal_work_events WHERE request_id=$1 AND submission_key=$2`, e.request, e.key, m.workspace, e.kind, e.note, e.issuer, e.subject, e.reason, e.task).Scan(&whole); err != nil || !whole {
				t.Errorf("the %s was recorded wrongly: %v", kind, err)
			}
			// An exact repeat changes nothing, and the key with any other input is refused.
			if word := record(e); word != "recorded" {
				t.Errorf("a repeated %s answered %q", kind, word)
			}
			second := enrolledOperator(t, q)
			for what, change := range map[string]func(*event){
				"kind": func(e *event) {
					e.kind, e.reason = map[bool]string{true: "finished", false: "note"}[kind == "note"], nil
				},
				"reason":   func(e *event) { e.kind, e.reason = "held", "customer" },
				"note":     func(e *event) { e.note = "Another note" },
				"item":     func(e *event) { e.task = map[bool]any{true: fix, false: nil}[task == nil] },
				"operator": func(e *event) { e.subject, e.incarnation = second.subject, second.membershipIncarnation },
				"issuer":   func(e *event) { e.issuer, e.incarnation = namesake.issuer, namesake.membershipIncarnation },
			} {
				other := e
				change(&other)
				if word := record(other); word != "conflict" {
					t.Errorf("a repeated %s with another %s answered %q", kind, what, word)
				}
			}
			// The next event is refused to an operator who has not seen this one.
			unseen := e
			unseen.key = secret()
			if word := record(unseen); word != "conflict" {
				t.Errorf("an event after an unseen %s answered %q", kind, word)
			}
		}
	}
	// The project's own events and its fix's are two histories.
	e := good
	e.key, e.seen = secret(), q.latest(t, proposalRequestID, nil)
	q.decide(t, "recorded", proposalRequestID, fix, "note", nil, "Only about the fix")
	if word := record(e); word != "recorded" {
		t.Errorf("the fix's event moved the project's history: %q", word)
	}
	// A finished or held fix is not served, and a resumed one is.
	q.claims(t, proposalRequestID, fix)
}

func enrolledOperator(t *testing.T, q *queueFixture) Principal {
	t.Helper()
	subject := "operator-" + secret()
	return enroll(t, q.svc, q.f, subject, "operator-workspace", "operator")
}
