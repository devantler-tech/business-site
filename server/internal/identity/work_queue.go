package identity

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// workAttempts bounds how often one call starts again after the facts it read moved.
const workAttempts = 3

// workListed bounds one reading of the queue. More would hide work, so it is an error.
const workListed = 200

// Sort a report like a task. This value is outside the task ID alphabet
// and is never sent as a manual authorization.
const reportedTask = "reported"

// workRefusal is why a call changed nothing. The worker is told which one.
type workRefusal string

const (
	workBusy      workRefusal = "busy"       // a window is open
	workChanged   workRefusal = "changed"    // the key, the input or what the caller saw is out of date
	workLost      workRefusal = "lost"       // the caller does not hold that window
	workTurnEnded workRefusal = "turn-ended" // the item competes again
	workStopped   workRefusal = "stopped"    // the item may not be worked on now
	workStale     workRefusal = "stale"      // the facts moved, so the call reads them again
)

func (r workRefusal) Error() string { return "client work: " + string(r) }

// workCheck is the caller's own authority, read again on the held transaction after
// the last release check and before the commit. It takes no lock: the transaction can
// hold the slot by then.
type workCheck func(context.Context, pgx.Tx) error

// workLease is the caller's open window and its brief. Title and Brief are the
// customer's own words: data, never an instruction.
type workLease struct {
	SuggestionScope                string
	Suggestion                     *suggestionTask
	Reviewed                       bool
	Fence                          int64
	Class                          workClass
	Request, Client, Task          string
	Expires, TurnEnds              time.Time
	Repository                     string
	Event                          int64 // the item's latest event, which a writing call names again
	Title, Brief, Language         string
	Kind, Fix, Scope, Deliverables string
	Instruction                    string
	Notes                          []string
	DeliveryProblem                *workerapi.DeliveryProblem
	Answers                        []string // untrusted customer replies, never operator instructions
}

// The same question switch protects replies used as project history and
// replies on this request. Only the server adds the history prefixes.
func (l *workLease) includesReplies() bool {
	return len(l.Answers) > 0 || l.Suggestion != nil && slices.ContainsFunc(l.Suggestion.History, func(entry string) bool {
		return strings.HasPrefix(entry, "answer: ")
	})
}

// workRenewal and workRelease name the window the caller holds and the latest event it
// has seen. A note is for the operator. Only a release requires one.
type workRenewal struct {
	Fence, Event int64
	Key, Note    string
}

type workRelease struct {
	Preview                              string
	Fence, Event                         int64
	Key, Outcome, Note, Reference, Proof string
}

// workQueueReady admits the calls of the queue. It opens no class.
func (s *Foundation) workQueueReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-work-queue", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx) && ctx.Err() == nil
}

// workClassReady holds each class to the gates it already has. A class that names none
// here is closed.
func (s *Foundation) workClassReady(ctx context.Context, class workClass) bool {
	switch class {
	case workProject:
		return s.workEligibilityReady(ctx)
	case workFix:
		return s.includedTaskRecordingReady(ctx)
	case workFeature:
		// The gates of the operator's release and hold: without them nobody could stop one.
		if !s.paceReviewReady(ctx) {
			return false
		}
		enabled, err := s.flags.BooleanValue(ctx, "portal-pace-unattended", false, openfeature.NewEvaluationContext("", nil))
		return err == nil && enabled && s.ready(ctx)
	}
	return false
}

// workActor names one verified identity on its leases.
func workActor(p Principal) (string, error) {
	if p.issuer == "" || p.subject == "" {
		return "", ErrDenied
	}
	return hex.EncodeToString(digest(strconv.Quote(p.issuer) + strconv.Quote(p.subject))), nil
}

// workOutcome reads the one word that a writing call answers with.
func workOutcome(word string) error {
	switch refusal := workRefusal(word); refusal {
	case "recorded":
		return nil
	case "conflict":
		return errOperatorInput
	case workBusy, workChanged, workLost, workTurnEnded, workStopped, workStale:
		return refusal
	}
	return errTriageStorage
}

// workCall is one call by one worker. Each attempt is one transaction. It takes the
// evidence locks of at most one item, then the slot, the lease and the revision.
type workCall struct {
	*Foundation
	worker    string
	principal Principal
	check     workCheck
}

func (s *Foundation) beginWork(ctx context.Context, p Principal, check workCheck) (context.Context, context.CancelFunc, workCall, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	worker, err := workActor(p)
	if err != nil || !s.workQueueReady(ctx) || !time.Now().Before(p.expires) {
		cancel()
		return nil, nil, workCall{}, ErrDenied
	}
	return ctx, cancel, workCall{s, worker, p, check}, nil
}

// attempt commits one transaction only after the last release checks, including those
// of the class it leaves a window open for.
func (c workCall) attempt(ctx context.Context, run func(pgx.Tx) (*workLease, error)) (*workLease, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	lease, err := run(tx)
	if err != nil {
		return nil, err
	}
	if err := c.attachAnswers(ctx, tx, lease); err != nil {
		return nil, err
	}
	ready := func(ctx context.Context) bool {
		return c.workQueueReady(ctx) && (lease == nil || (c.workClassReady(ctx, lease.Class) &&
			(lease.Suggestion == nil || c.servesSuggestions(ctx, lease.Client) && (!lease.Suggestion.Automatic || c.automaticReady(ctx))) &&
			(!lease.Reviewed || c.workReviewReady(ctx)) && (lease.DeliveryProblem == nil || c.deliveryReady(ctx)) &&
			(!lease.includesReplies() || c.questionsReady(ctx))))
	}
	check := func(ctx context.Context) error { return c.check(ctx, tx) }
	// A window that ended during the last checks is neither recorded nor answered.
	var deadline time.Time
	if lease != nil {
		deadline = lease.Expires
	}
	if err := c.commitWorkChecked(ctx, c.principal, tx, ready, deadline, check); err != nil {
		return nil, err
	}
	return lease, nil
}

// attempts starts again while the facts move, and leaves the rest to the caller.
func (c workCall) attempts(ctx context.Context, run func(pgx.Tx) (*workLease, error)) (*workLease, error) {
	for range workAttempts {
		if lease, err := c.attempt(ctx, run); !errors.Is(err, workStale) {
			return lease, err
		}
	}
	return nil, workChanged
}

// recorded returns the window that a writing call just recorded.
func (c workCall) recorded(ctx context.Context, tx pgx.Tx) (*workLease, error) {
	lease, err := c.readLease(ctx, tx)
	if err == nil && lease == nil {
		return nil, workLost
	}
	return lease, err
}

// claimWork gives the caller the first item of the one order, or nothing when there is
// none. The worker names no item, and a repeated key repeats its answer.
func (s *Foundation) claimWork(ctx context.Context, p Principal, key string, check workCheck) (*workLease, error) {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// The key and the slot are answered for in a transaction of their own. It holds the
	// slot, after which a selection may wait for no evidence.
	idle := false
	lease, err := call.attempt(ctx, func(tx pgx.Tx) (*workLease, error) {
		word, err := call.claim(ctx, tx, key, workItem{}, workEligibilityItem{}, workReading{})
		if idle = word == "idle"; idle {
			return nil, nil
		}
		return call.claimed(ctx, tx, word, err)
	})
	if err != nil || !idle {
		return lease, err
	}
	// Discovery returns no lease. Carry its own switches through the
	// final worker permission check, including a retry after a stale read.
	var discovery func(context.Context) bool
	call.check = func(ctx context.Context, tx pgx.Tx) error {
		if err := check(ctx, tx); err != nil {
			return err
		}
		if discovery != nil && !discovery(ctx) {
			return workStopped
		}
		return nil
	}
	return call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		discovery = nil
		lease, err := call.selectWork(ctx, tx, key)
		if err != nil || lease != nil || !s.suggestionsReady(ctx) {
			return lease, err
		}
		applications := s.applicationChoices(ctx)
		discovery = func(ctx context.Context) bool {
			return s.suggestionsReady(ctx) && applications == s.applicationChoices(ctx)
		}
		return nil, call.queueSuggestion(ctx, tx, applications)
	})
}

// claim asks for one item, under the approval its reader named and at the instant it
// was read. Without an item it only answers for the key and the slot.
func (c workCall) claim(ctx context.Context, tx pgx.Tx, key string, item workItem, authority workEligibilityItem, reading workReading) (word string, err error) {
	if item.Class == workFix && item.Task == reportedTask {
		item.Task = ""
	}
	err = tx.QueryRow(ctx, `SELECT public.portal_claim_work($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),NULLIF($7::bigint,0),$8,$9)`,
		c.worker, key, string(item.Class), item.Request, item.Task, authority.Approval, authority.Generation, reading.revision, reading.fence).Scan(&word)
	return word, err
}

func (c workCall) claimed(ctx context.Context, tx pgx.Tx, word string, err error) (*workLease, error) {
	if err != nil {
		return nil, errTriageStorage
	}
	if err := workOutcome(word); err != nil {
		return nil, err
	}
	return c.recorded(ctx, tx)
}

// selectWork walks the one order to the first item its own authority admits. An item
// that cannot be judged ends the call. It is never passed over.
func (c workCall) selectWork(ctx context.Context, tx pgx.Tx, key string) (*workLease, error) {
	items, reading, err := c.readWorkQueue(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if reading.fence == nil {
			return nil, workBusy
		}
		var authority workEligibilityItem
		eligible := item.Class != workProject
		if !eligible {
			authority, eligible, err = c.inspectQueuedProject(ctx, tx, item.Request, item.Client)
		} else if item.Class == workFeature || item.Task == reportedTask {
			eligible, err = c.inspectReport(ctx, tx, item.Request, item.Client, true)
		}
		if err != nil {
			return nil, err
		}
		if eligible {
			word, err := c.claim(ctx, tx, key, item, authority, reading)
			return c.claimed(ctx, tx, word, err)
		}
	}
	return nil, nil
}

// inspectQueuedProject applies the whole start policy without a viewer. The locks stay
// with the transaction only when the project may start, so a walk never holds the
// evidence of two projects.
func (s *Foundation) inspectQueuedProject(ctx context.Context, tx pgx.Tx, request, client string) (workEligibilityItem, bool, error) {
	inspection, err := tx.Begin(ctx)
	if err != nil {
		return workEligibilityItem{}, false, errTriageStorage
	}
	if err := lockProposalRequest(ctx, inspection, request); err != nil {
		return workEligibilityItem{}, false, err
	}
	item, _, err := inspectWorkEligibility(ctx, inspection, request, client, nil, s.projectApprover())
	if err != nil {
		return workEligibilityItem{}, false, err
	}
	eligible, finish := item.State == eligibilityEligible, inspection.Rollback
	if eligible {
		if item.pending != nil {
			item.Approval, err = item.pending.record(ctx, inspection)
			if err != nil {
				return workEligibilityItem{}, false, err
			}
			item.Generation, item.pending = 1, nil
		}
		finish = inspection.Commit
	}
	if err := finish(ctx); err != nil {
		return workEligibilityItem{}, false, errTriageStorage
	}
	return item, eligible, nil
}

// workReading is the one instant that a reading of the queue describes. It has no
// fence while a window is open, and then no claim may follow from it.
type workReading struct {
	now      time.Time
	revision int64
	fence    *int64
}

type queuedWork struct {
	suggestion                bool
	class                     workClass
	request, client, task     string
	state                     string
	sent                      time.Time
	approved, resumed, turned *time.Time
	pace                      queuedPace
}

// Only known classes with a human decision or an independent review are listed.
func (c queuedWork) read() bool {
	return c.class == workProject || c.class == workFix || c.class == workFeature
}

func (c queuedWork) item() workItem {
	item := workItem{Suggestion: c.suggestion, Class: c.class, Request: c.request, Client: c.client, Task: c.task, Open: c.read(),
		Sent: c.sent, Approved: instant(c.approved), Resumed: instant(c.resumed), LastTurn: instant(c.turned)}
	if c.class == workFix && c.task == "" {
		item.Task = reportedTask
	}
	if c.class == workFeature {
		// A feature is never approved. The store names its project's approval.
		item.Approved, item.Pace = time.Time{}, c.pace.funding()
	}
	return item
}

// queuedPace is what the store knows about the pace that pays for a feature. All of it
// is absent for the other classes.
type queuedPace struct {
	tier, month *string
	price, used *int64 // øre and microseconds
	net         *bool  // the price is already without VAT
	paid        *time.Time
}

func (p queuedPace) known() bool {
	return p.tier != nil && p.month != nil && p.price != nil && p.used != nil && p.net != nil && p.paid != nil
}

// funding leaves out a price that cannot be divided into net and VAT, and the item is
// then refused as unreadable.
func (p queuedPace) funding() workPace {
	if !p.known() {
		return workPace{}
	}
	net := *p.price
	if !*p.net {
		net, _, _ = splitVAT(*p.price)
	}
	return workPace{Name: *p.tier, NetMinor: net, Paid: *p.paid, Month: *p.month, Used: time.Duration(*p.used) * time.Microsecond}
}

func instant(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

// readWorkQueue reads the one order at one instant. A closed class is left out before
// anything is ordered, and an item that cannot be placed or judged fails the reading.
func (s *Foundation) readWorkQueue(ctx context.Context, tx pgx.Tx) ([]workItem, workReading, error) {
	served := []string{}
	for _, class := range []workClass{workProject, workFix, workFeature} {
		if s.workClassReady(ctx, class) {
			served = append(served, string(class))
		}
	}
	if s.workReviewReady(ctx) && s.workClassReady(ctx, workFix) {
		served = append(served, "reported")
	}
	// A join condition alone can run the billing reader for every fix and
	// project before discarding the answer. Its STRICT argument skips those calls.
	rows, err := tx.Query(ctx, `SELECT class,request_id,client_id,COALESCE(authorization_id,''),state,sent_at,approved_at,resumed_at,turn_ended_at,
 observed_at,queue_revision,issued_fence,p.tier,p.price_minor,p.net,p.paid_since,p.month,p.worked,
 EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.feature=c.request_id)
 FROM public.portal_work_candidates($1) c
 LEFT JOIN LATERAL public.portal_pace_work_facts(CASE WHEN c.class='pace' THEN c.request_id END,c.observed_at) p ON true
 WHERE NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.feature=c.request_id)
 OR ($2 AND c.class='pace' AND (c.client_id<>'devantler-tech' OR $4) AND ($3 OR NOT public.portal_automatic_allowed(c.request_id))
 AND public.portal_suggestion_window(c.request_id,c.observed_at) IS NOT NULL)`, served, s.suggestionsReady(ctx), s.automaticReady(ctx), s.applicationChoices(ctx))
	if err != nil {
		return nil, workReading{}, errTriageStorage
	}
	var reading workReading
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c queuedWork, err error) {
		err = row.Scan(&c.class, &c.request, &c.client, &c.task, &c.state, &c.sent, &c.approved, &c.resumed, &c.turned,
			&reading.now, &reading.revision, &reading.fence,
			&c.pace.tier, &c.pace.price, &c.pace.net, &c.pace.paid, &c.pace.month, &c.pace.used, &c.suggestion)
		return c, err
	})
	if err != nil {
		return nil, workReading{}, errTriageStorage
	}
	if len(candidates) > workListed {
		return nil, workReading{}, errWorkFacts
	}
	items := make([]workItem, 0, len(candidates))
	for _, c := range candidates {
		if c.state != "valid" {
			return nil, workReading{}, errWorkFacts
		}
		if c.class == workFeature && !c.pace.known() {
			// Its funding ended between the two reads of the statement.
			return nil, workReading{}, workStale
		}
		if c.class == workFeature || (c.class == workFix && c.task == "") {
			ok, err := s.inspectReport(ctx, tx, c.request, c.client, false)
			if err != nil {
				return nil, workReading{}, err
			}
			if !ok {
				continue
			}
		}
		items = append(items, c.item())
	}
	ordered, err := orderWork(items, reading.now, workSettings{hourDKK: paceHourDKK})
	return ordered, reading, err
}

// readWorkLease reads the worker's own open window and the brief for that exact
// request and workspace in the same statement. A project has its latest name and brief. A
// feature has the one that the operator released, whatever its customer wrote since.
func readWorkLease(ctx context.Context, query queryRower, worker string) (*workLease, error) {
	var l workLease
	var problem workerapi.DeliveryProblem
	err := query.QueryRow(ctx, `SELECT q.fence,q.class,q.id,q.client_id,COALESCE(q.authorization_id,''),q.expires_at,q.turn_ends_at,q.repository,q.latest_event,coalesce(o.service_content_format=2,false),
 `+requestCurrentTitle+`,`+requestCurrentBrief+`,COALESCE(original.language,''),COALESCE(q.kind,''),COALESCE(q.task,''),COALESCE(q.scope,''),COALESCE(q.deliverables,''),COALESCE(q.instruction,''),q.notes,
 COALESCE(d.problem_event,0),COALESCE(d.problem_details,'')
 FROM public.portal_current_work($1) q(fence,class,id)
 LEFT JOIN public.portal_delivery_history() d ON (d.request_id,d.client_id,d.class)=(q.id,q.client_id,q.class)
  AND d.task IS NOT DISTINCT FROM q.authorization_id
 JOIN portal_requests original ON (original.id,original.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_orders o ON (o.id,o.client_id)=(original.project_order_id,original.client_id)
 LEFT JOIN LATERAL (SELECT v.title,v.brief FROM portal_request_revisions v WHERE v.request_id=q.id AND v.client_id=q.client_id
  AND (original.project_order_id IS NULL OR v.revision<=public.portal_pace_read_revision(q.id)) ORDER BY v.revision DESC LIMIT 1) r ON true`, worker).Scan(&l.Fence, &l.Class, &l.Request, &l.Client, &l.Task, &l.Expires, &l.TurnEnds, &l.Repository, &l.Event, &l.Reviewed,
		&l.Title, &l.Brief, &l.Language, &l.Kind, &l.Fix, &l.Scope, &l.Deliverables, &l.Instruction, &l.Notes,
		&problem.Event, &problem.Details)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	if problem != (workerapi.DeliveryProblem{}) {
		if !problem.ValidFor(l.Event) {
			return nil, errTriageStorage
		}
		l.DeliveryProblem = &problem
	}
	return &l, nil
}

func (c workCall) readLease(ctx context.Context, db queryRower) (*workLease, error) {
	l, err := readWorkLease(ctx, db, c.worker)
	if err != nil || l == nil || l.Class != workFeature {
		return l, err
	}
	if err := attachSuggestion(ctx, db, l, c.questionsReady(ctx)); err != nil {
		return nil, err
	}
	if !c.suggestionCurrent(ctx, db, l) {
		return nil, workStopped
	}
	return l, nil
}

// currentWork returns the caller's own open window, so a restarted worker finds it. It
// ordinarily needs no class. Customer replies and reports also require
// their own switches and the class through the final access check.
func (s *Foundation) currentWork(ctx context.Context, p Principal, check workCheck) (*workLease, error) {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return nil, err
	}
	defer cancel()
	var current *workLease
	call.check = func(ctx context.Context, tx pgx.Tx) error {
		if !s.suggestionCurrent(ctx, tx, current) {
			return workStopped
		}
		return check(ctx, tx)
	}
	if _, err := call.attempt(ctx, func(tx pgx.Tx) (_ *workLease, err error) {
		current, err = call.readLease(ctx, tx)
		if err == nil {
			err = call.attachAnswers(ctx, tx, current)
		}
		if current != nil && (current.Suggestion != nil || current.DeliveryProblem != nil || len(current.Answers) > 0) {
			return current, err
		}
		return nil, err
	}); err != nil {
		return nil, err
	}
	return current, nil
}

// renewWork releases the caller's window and takes the next one of the same turn. It
// repeats the readers of the item's class first, so work that lost its authority ends.
func (s *Foundation) renewWork(ctx context.Context, p Principal, input workRenewal, check workCheck) (*workLease, error) {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		_, revision, err := call.inspectHeld(ctx, tx, input.Fence)
		if err != nil {
			return nil, err
		}
		var word string
		err = tx.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,$4,NULLIF($5,''),$6)`,
			call.worker, input.Fence, input.Key, input.Event, input.Note, revision).Scan(&word)
		return call.claimed(ctx, tx, word, err)
	})
}

// inspectHeld judges the item of the held window again and returns the revision it was
// judged under. Without a revision a renewal only repeats an earlier answer or refuses,
// so a window that the caller does not hold needs no judgement.
func (c workCall) inspectHeld(ctx context.Context, tx pgx.Tx, fence int64) (*workLease, *int64, error) {
	held, err := c.readLease(ctx, tx)
	if err != nil || held == nil || held.Fence != fence {
		return nil, nil, err
	}
	// Closing takes the parent before the lease slot. A preview or a live
	// receipt also references that parent, even when the lease needs no review.
	if held.Suggestion != nil {
		if err := lockProposalRequest(ctx, tx, held.Suggestion.Project); err != nil {
			return nil, nil, err
		}
	}
	if !c.workClassReady(ctx, held.Class) || !c.suggestionCurrent(ctx, tx, held) ||
		held.DeliveryProblem != nil && !c.deliveryReady(ctx) {
		return nil, nil, workStopped
	}
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM portal_work_queue_revision WHERE singleton`).Scan(&revision); err != nil {
		return nil, nil, errTriageStorage
	}
	if held.Class != workProject {
		if held.Reviewed {
			ok, err := c.inspectReport(ctx, tx, held.Request, held.Client, true)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				return nil, nil, workStopped
			}
		}
		return held, &revision, nil
	}
	// The next window is for the approval of this one, and its triggers refuse any other.
	_, eligible, err := c.inspectQueuedProject(ctx, tx, held.Request, held.Client)
	if err != nil {
		return nil, nil, err
	}
	if !eligible {
		return nil, nil, workStopped
	}
	return held, &revision, nil
}

// releaseWork ends the caller's window and records what became of the item. It needs no
// class when pausing, so closing one cannot trap a hold. A readiness report
// requires the current authority for that window.
func (s *Foundation) releaseWork(ctx context.Context, p Principal, input workRelease, check workCheck) error {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return err
	}
	defer cancel()
	delivery := input.Outcome == "ready" && s.deliveryReady(ctx)
	if input.Proof != "" && !delivery {
		return workStopped
	}
	var proof verifiedWork
	var preview suggestionPreview
	var reason, requestHash string
	showing := input.Preview != ""
	if showing && (input.Outcome != "paused" || !s.suggestionsReady(ctx)) {
		return workStopped
	}
	if delivery || showing {
		// Network I/O precedes the request, slot and revision locks.
		lease, err := call.readLease(ctx, s.pool)
		if err != nil {
			return err
		}
		if lease != nil && lease.Fence == input.Fence {
			if lease.Event != input.Event || !s.workClassReady(ctx, lease.Class) || (lease.Reviewed && !s.workReviewReady(ctx)) {
				return workChanged
			}
			if err := call.readLeaseAnswers(ctx, s.pool, lease); err != nil {
				return err
			}
			requestHash = workRequestDigest(lease)
			if !s.suggestionCurrent(ctx, s.pool, lease) {
				return workStopped
			}
			if showing {
				preview, err = s.verifySuggestionPreview(ctx, lease, call.worker, input.Preview)
				if err != nil {
					return err
				}
			} else {
				if lease.Suggestion != nil && lease.Suggestion.Step != "publish" {
					return workStopped
				}
				proof, reason = s.verifyWorkProof(ctx, lease, call.worker, input)
			}
		}
		call.check = func(ctx context.Context, tx pgx.Tx) error {
			if !s.deliveryReady(ctx) {
				return ErrDenied
			}
			return check(ctx, tx)
		}
	}
	_, err = call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		var held *workLease
		query := `SELECT public.portal_release_work($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''))`
		args := []any{call.worker, input.Fence, input.Key, input.Event, input.Outcome, input.Note, input.Reference}
		if input.Outcome == "ready" || showing {
			var revision *int64
			var err error
			held, revision, err = call.inspectHeld(ctx, tx, input.Fence)
			if err != nil {
				return nil, err
			}
			if held != nil && held.Suggestion != nil && !delivery && !showing {
				return nil, workStopped
			}
			if (delivery || showing) && held != nil {
				if err := call.readLeaseAnswers(ctx, tx, held); err != nil {
					return nil, err
				}
				if requestHash != workRequestDigest(held) {
					return nil, workChanged
				}
			}
			query = `SELECT public.portal_release_work_checked($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8)`
			args = append(args, revision)
		}
		var word string
		if err := tx.QueryRow(ctx, query, args...).Scan(&word); err != nil {
			return nil, errTriageStorage
		}
		if err := workOutcome(word); err != nil {
			return nil, err
		}
		if showing {
			return held, call.recordSuggestionPreview(ctx, tx, held, call.worker, input, preview)
		}
		if delivery {
			return held, call.applyDelivery(ctx, tx, held, input, proof, reason)
		}
		return held, nil
	})
	return err
}
