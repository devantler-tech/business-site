package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// fairUseLock serializes one client's new requests, so two at once cannot both
// pass the request limits. Its second advisory-lock key identifies the workspace.
const fairUseLock = 1869820523

// errRequestInProgress refuses a hosting client's second request in progress.
var errRequestInProgress = errors.New("a request is already in progress")

var errPaceProjectUnavailable = errors.New("project is unavailable for new features")

const paceRequestLimit = 10

var errPaceRequestLimit = errors.New("the workspace has reached its open feature request limit")

func (s *Foundation) paceWorkEnabled(ctx context.Context) bool {
	enabled, err := s.flags.BooleanValue(ctx, "portal-pace-work", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

// Order end and withdrawal take the same project request lock. Acquire it
// before any membership lock, matching the existing proposal write order.
func lockPaceProject(ctx context.Context, tx pgx.Tx, client, order string) error {
	var project string
	err := tx.QueryRow(ctx, `SELECT request_id FROM portal_orders WHERE client_id=$1 AND id=$2`, client, order).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return errPaceProjectUnavailable
	}
	if err != nil {
		return errTriageStorage
	}
	return lockProposalRequest(ctx, tx, project)
}

type paceProjectOption struct {
	Order, Request, Product, Title string
}

// The composer lists every available project. On a receipt, look up only
// that project or the project to which the feature belongs.
func (s *Foundation) readPaceProjectOptions(ctx context.Context, client string, receipt projectRequest) ([]paceProjectOption, error) {
	var project string
	if receipt.Ordered {
		project = receipt.ID
	}
	rows, err := s.pool.Query(ctx, `SELECT o.id,q.id,`+requestCurrentHeading+` AS title FROM portal_orders o
 JOIN portal_requests q ON (q.id,q.client_id)=(o.request_id,o.client_id)`+requestLatestRevision+`
 WHERE `+billsMonthly+` AND ($2='' OR q.id=$2) AND ($3='' OR o.id=$3)
 ORDER BY title,o.id`, client, project, receipt.ProjectOrder)
	if err != nil {
		return nil, errTriageStorage
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[paceProjectOption])
}

func (s *Foundation) loadProjectQueue(ctx context.Context, p Principal, client string, page *requestPageData) error {
	project := page.Request
	if (!project.Ordered && project.ProjectOrder == "") || !s.paceWorkEnabled(ctx) {
		return nil
	}
	options, err := s.readPaceProjectOptions(ctx, client, project)
	if err != nil || len(options) == 0 {
		return err
	}
	page.PaceProject = &options[0]
	if project.Ordered {
		page.PaceRequests, err = s.readRequestRows(ctx, p, "", requestSelection{
			projectOrder: page.PaceProject.Order, openOnly: true, limit: paceRequestLimit,
		})
	}
	return err
}

func (p *requestPageData) selectPaceProject(query url.Values) bool {
	ids, supplied := query["project"]
	if !supplied {
		return true
	}
	if len(ids) != 1 || !opaqueRequestID.MatchString(ids[0]) {
		return false
	}
	for _, project := range p.ProjectOptions {
		if project.Request == ids[0] {
			p.Request.ProjectOrder, p.Request.Product = project.Order, project.Product
			p.LanguageURL += "&project=" + url.QueryEscape(project.Request)
			return true
		}
	}
	return false
}

// loadPaceTriage checks the original operator session after reading funding
// and review controls and evaluating the flags.
func (b *browser) loadPaceTriage(r *http.Request, request projectRequest, page *triagePageData) error {
	ctx, cancel, snapshot, ok := b.captureWorkResponse(r)
	defer cancel()
	if !ok {
		return ErrDenied
	}
	s, p := b.foundation, snapshot.original.principal
	funding := ""
	var review *paceReview
	if s.paceWorkEnabled(ctx) {
		source, err := s.confirmedPaceFunding(ctx, p, request)
		if err != nil {
			return err
		}
		funding = source
		if p.membershipIncarnation != "" && s.proposalsReady(ctx) {
			review, err = s.readPaceReview(ctx, p, request.ID, request.Revision)
			if err != nil {
				return err
			}
		}
	}
	if !s.triageReady(ctx) {
		return ErrDenied
	}
	operator, role, err := s.membership(ctx, p)
	if err != nil && !errors.Is(err, ErrDenied) {
		return errTriageStorage
	}
	if role != "operator" || !b.durableSnapshotAllowed(ctx, snapshot, operator, "operator", s.pool) {
		return ErrDenied
	}
	page.PaceFunding, page.PaceReview = funding, review
	return nil
}

// confirmedPaceFunding reads the sponsoring order for triage. The work queue
// will apply its own admission checks to the same scoped funding function.
func (s *Foundation) confirmedPaceFunding(ctx context.Context, p Principal, request projectRequest) (string, error) {
	var funding string
	err := s.pool.QueryRow(ctx, `SELECT CASE
 WHEN sponsor.collection='internal' THEN 'internal'
 WHEN sponsor.id IS NOT NULL THEN 'confirmed'
 ELSE 'unconfirmed' END
 FROM portal_requests q
 LEFT JOIN LATERAL public.portal_pace_funding(q.id,q.client_id,clock_timestamp()) pace ON true
 LEFT JOIN portal_orders sponsor ON (sponsor.id,sponsor.client_id)=(pace.payment_order,q.client_id)
 WHERE q.id=$1 AND q.project_order_id=$2
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$3 AND m.subject=$4
 AND m.role='operator' AND NOT m.revoked AND ($5='' OR m.incarnation::text=$5))`,
		request.ID, request.ProjectOrder, p.issuer, p.subject, p.membershipIncarnation).Scan(&funding)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrDenied
	}
	if err != nil {
		return "", errTriageStorage
	}
	if !s.paceWorkEnabled(ctx) {
		return "", ErrDenied
	}
	return funding, nil
}

// monthlyOrderBeforeEnd compares the order's end with a supplied billing month.
const monthlyOrderBeforeEnd = `o.client_id=$1 AND ` + monthlyBeforeEnd

const monthlyBeforeEnd = `o.monthly_minor>0
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM ` + effectiveOrderEnds + ` e WHERE e.order_id=o.id AND e.last_month<`

// Company test checkouts renew with Stripe even though their collection is internal.
const renewsInUTC = `o.collection='card' OR o.company_test_checkout`

// billsMonthly evaluates hosting against the current month of its payment method.
const billsMonthly = `o.client_id=$1 AND ` + currentlyBilling

const currentlyBilling = monthlyBeforeEnd +
	`date_trunc('month',now() AT TIME ZONE (CASE WHEN ` + renewsInUTC + ` THEN 'UTC' ELSE 'Europe/Copenhagen' END))::date)`

// featureState is how the operator's page shows a client's feature requests:
// the client's pace and whether this request is finished.
type featureState struct {
	Pace    string // slow, medium or fast, and empty without one
	Hosting bool
	Closed  *time.Time
}

// paces are the tiers of the Pace add-ons, from the first served to the last.
var paces = []string{"fast", "medium", "slow"}

// clientPace is the client's pace at now: the first served among the monthly
// add-ons of their orders that still bill, or empty without one. An ended
// add-on counts through its last billed month on the same clock as hosting.
func clientPace(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, client string, now time.Time) (string, error) {
	const month = `CASE WHEN ` + renewsInUTC + ` THEN $2::date ELSE $3::date END`
	rows, err := q.Query(ctx, `SELECT pricing.addon_id FROM portal_orders o
 CROSS JOIN LATERAL public.portal_pace_pricing(o.id,to_char(`+month+`,'YYYY-MM'),$4) pricing
 WHERE pricing.addon_id IS NOT NULL AND `+monthlyOrderBeforeEnd+month+`)`, client, billingMonth("card", now), billingMonth("invoice", now), now)
	if err != nil {
		return "", errTriageStorage
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", errTriageStorage
	}
	held := map[string]bool{}
	for _, id := range ids {
		if a, ok := findAddon(id); ok {
			held[a.Tier] = true
		}
	}
	for _, pace := range paces {
		if held[pace] {
			return pace, nil
		}
	}
	return "", nil
}

// requestBusy reports, under the client's fair-use lock, whether a new
// submission from a client with hosting must wait for another project request.
// Finishing, delivering or closing ends that wait. An existing submission
// keeps its original receipt.
func requestBusy(ctx context.Context, tx pgx.Tx, client, key string) (bool, error) {
	if err := lockRequestIntake(ctx, tx, client); err != nil {
		return false, err
	}
	var busy bool
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM portal_requests r WHERE r.client_id=$1 AND r.submission_key=$2)
 AND EXISTS (SELECT 1 FROM portal_orders o WHERE `+billsMonthly+`)
 AND EXISTS (SELECT 1 FROM portal_requests q WHERE q.client_id=$1 AND q.submission_key<>$2 AND q.project_order_id IS NULL
   AND NOT `+projectArchived+`
   AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
   AND NOT EXISTS (SELECT 1 FROM portal_project_handoffs h WHERE (h.request_id,h.client_id)=(q.id,q.client_id)))`, client, key).Scan(&busy)
	if err != nil {
		return false, errTriageStorage
	}
	return busy, nil
}

// checkRequestInProgress refuses a new project while a hosted customer has one under way.
func (s *Foundation) checkRequestInProgress(ctx context.Context, tx pgx.Tx, client, key string) error {
	if !s.orderReady(ctx) {
		return nil
	}
	busy, err := requestBusy(ctx, tx, client, key)
	if err == nil && busy {
		err = errRequestInProgress
	}
	return err
}

// A reviewed repair belongs to its linked request. A separate maintenance
// authorization identifies a task on the parent and cannot close the parent.
const linkedDelivery = `(d.class='pace' OR (d.class='maintenance' AND d.task IS NULL AND EXISTS (
 SELECT 1 FROM portal_requests f WHERE (f.id,f.client_id)=(d.request_id,d.client_id) AND f.project_order_id IS NOT NULL)))`

// A delivered feature frees a place while its latest event says finished.
// Preserve cancellations and permanent closures, including in past reports.
// The monthly report supplies p.cutoff in the same statement.
func requestClosures(delivery, monthly bool) string {
	const permanent = `SELECT request_id,client_id,closed_at,client_subject,
 operator_subject IS NOT NULL AS finished FROM portal_request_closures`
	if !delivery {
		return "(" + permanent + ")"
	}
	cutoff, before := "", ""
	if monthly {
		cutoff, before = "p.cutoff", " AND c.closed_at < p.cutoff"
	}
	return "(" + permanent + `
 UNION ALL
 SELECT d.request_id,d.client_id,d.decided_at,NULL,true
 FROM public.portal_delivery_history(` + cutoff + `) d
 WHERE ` + linkedDelivery + ` AND d.state='finished'
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c
   WHERE (c.request_id,c.client_id)=(d.request_id,d.client_id)` + before + "))"
}

// The queue uses a feature ID for a suggestion. Only a separate request
// from the customer, including a change to that suggestion, counts as intake.
const suggestionFeature = `EXISTS (SELECT 1 FROM portal_suggestion_events s WHERE s.feature=q.id)`

// checkPaceRequestLimit holds one workspace's admission lock through commit.
// An existing key still reaches content comparison and the original receipt.
func checkPaceRequestLimit(ctx context.Context, tx pgx.Tx, client, key string, delivery ...bool) error {
	closures := requestClosures(len(delivery) == 1 && delivery[0], false)
	return refuseFullIntake(ctx, tx, errPaceRequestLimit, `SELECT NOT EXISTS (
 SELECT 1 FROM portal_requests r WHERE r.client_id=$1 AND r.submission_key=$2)
 AND (SELECT count(*) FROM (
   SELECT 1 FROM portal_requests q WHERE q.client_id=$1 AND q.project_order_id IS NOT NULL
   AND NOT `+suggestionFeature+`
   AND NOT EXISTS (SELECT 1 FROM `+closures+` c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
   LIMIT $3
 ) AS open_features) = $3`, client, key, paceRequestLimit)
}

// refuseFullIntake takes the workspace's admission lock and returns refusal when
// the query, which reads the workspace, the key and the limit, finds it full.
func refuseFullIntake(ctx context.Context, tx pgx.Tx, refusal error, query, client, key string, limit int) error {
	if err := lockRequestIntake(ctx, tx, client); err != nil {
		return err
	}
	var full bool
	if err := tx.QueryRow(ctx, query, client, key, limit).Scan(&full); err != nil {
		return errTriageStorage
	}
	if full {
		return refusal
	}
	return nil
}

func lockRequestIntake(ctx context.Context, tx pgx.Tx, client string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int,hashtext($2))`, fairUseLock, client); err != nil {
		return errTriageStorage
	}
	return nil
}

// readFeature reads, in the operator's request transaction, the client's
// feature-request level and whether this request is finished.
func (s *Foundation) readFeature(ctx context.Context, tx pgx.Tx, client, id string) (*featureState, error) {
	f := &featureState{}
	var err error
	if f.Pace, err = clientPace(ctx, tx, client, time.Now()); err != nil {
		return nil, err
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_orders o WHERE `+billsMonthly+`),
 LEAST(
   (SELECT closed_at FROM `+requestClosures(s.deliveryReady(ctx), false)+` c WHERE client_id=$1 AND request_id=$2),
   (SELECT verified_at FROM portal_project_handoffs WHERE client_id=$1 AND request_id=$2)
 )`, client, id).Scan(&f.Hosting, &f.Closed); err != nil {
		return nil, errTriageStorage
	}
	return f, nil
}

// closeRequest records once that the operator finished the request or that it
// will not go ahead, so a hosting client can send the next one.
func (s *Foundation) closeRequest(ctx context.Context, p Principal, id string) error {
	tx, client, feature, err := s.beginOperatorRequestWrite(ctx, p, id)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	ready := s.orderReady
	if feature {
		// Finishing an already submitted feature does not place or collect an order.
		ready = s.proposalsReady
		if err := s.checkFeatureWrite(ctx, tx, id, client, true); err != nil {
			return err
		}
	}
	if !ready(ctx) {
		return ErrDenied
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,$2,$3,$4) ON CONFLICT(request_id) DO NOTHING`, id, client, p.issuer, p.subject); err != nil {
		return errTriageStorage
	}
	return commitProposalWrite(ctx, p, tx, ready)
}

// Reject stale forms under the request lock. A delivery decision needs its
// current event, so the old close form cannot make it irreversible.
func (s *Foundation) checkFeatureWrite(ctx context.Context, tx pgx.Tx, id, client string, closeForm bool) error {
	if !s.deliveryReady(ctx) {
		return nil
	}
	var conflict bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.portal_delivery_history() d
 WHERE d.request_id=$1 AND d.client_id=$2 AND `+linkedDelivery+` AND (d.state='finished' OR $3))`,
		id, client, closeForm).Scan(&conflict); err != nil {
		return errTriageStorage
	}
	if conflict {
		if closeForm {
			return errProposalConflict
		}
		return errRequestConflict
	}
	return nil
}

// finishRequest is the operator's form to mark a request finished.
func (b *browser) finishRequest(w http.ResponseWriter, r *http.Request) {
	if err := b.foundation.proposalOperator(r.Context(), b.principal(r.Context())); err != nil {
		b.triageError(w, r, err)
		return
	}
	if !onlyFields(r, "confirmation") || r.PostForm.Get("confirmation") != "yes" {
		b.render(w, r, 400, "error", "", "")
		return
	}
	b.proposalMutationResult(w, r, b.foundation.closeRequest(r.Context(), b.principal(r.Context()), r.PathValue("id")), "error")
}
