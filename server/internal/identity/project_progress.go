package identity

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type projectProgressStage string

const (
	progressInProgress  projectProgressStage = "in-progress"
	progressAwaitInput  projectProgressStage = "awaiting-input"
	progressReadyReview projectProgressStage = "ready-for-review"
)

func (s projectProgressStage) Label(lang string) string {
	var en, da string
	switch s {
	case progressInProgress:
		en, da = "Work in progress", "Arbejdet er i gang"
	case progressAwaitInput:
		en, da = "Waiting for your input", "Vi afventer dit svar"
	case progressReadyReview:
		en, da = "Ready for review", "Klar til gennemgang"
	}
	if lang == "da" {
		return da
	}
	return en
}

type projectProgressUpdate struct {
	Revision int64
	Stage    projectProgressStage
	At       time.Time
}

func (u projectProgressUpdate) Date(lang string) string {
	if lang == "da" {
		return u.At.In(copenhagen).Format("02.01.2006")
	}
	return u.At.In(copenhagen).Format("2 Jan 2006")
}

type projectProgressPage struct {
	CloseoutNote        string
	Updates             []projectProgressUpdate
	Key                 string
	FirstWorkAt         *time.Time
	HandoffReadyAt      *time.Time
	Handoff             *projectHandoff
	Feedback            *projectFeedback
	Confirmable         *projectHandoffCandidate
	Status              projectQueueStatus
	customerWaitMinutes *int64
	Mail                string // the email about the current status or the delivery, for the operator
}

type projectQueueStatus string

func (s projectQueueStatus) Label(lang string) string {
	var en, da string
	switch s {
	case "awaiting-payment":
		en, da = "Waiting for payment", "Afventer betaling"
	case "awaiting-start":
		en, da = "Waiting to start", "Afventer opstart"
	case "in-progress":
		return progressInProgress.Label(lang)
	case "awaiting-input":
		return progressAwaitInput.Label(lang)
	case "on-hold":
		en, da = "Work is on hold", "Arbejdet er sat på pause"
	case "under-review":
		en, da = "We’re reviewing the work", "Arbejdet gennemgås"
	}
	if lang == "da" {
		return da
	}
	return en
}

func (p projectProgressPage) HasActivity() bool {
	return p.Handoff != nil || p.Status != "" || len(p.Updates) > 0
}

func (p projectProgressPage) Revision() int64 {
	if len(p.Updates) == 0 {
		return 0
	}
	return p.Updates[0].Revision
}

func (p projectProgressPage) Stages() []projectProgressStage {
	var current projectProgressStage
	if len(p.Updates) > 0 {
		current = p.Updates[0].Stage
	}
	stages := make([]projectProgressStage, 0, 3)
	for _, stage := range []projectProgressStage{progressInProgress, progressAwaitInput, progressReadyReview} {
		if stage != current {
			stages = append(stages, stage)
		}
	}
	return stages
}

func (s *Foundation) projectProgressReady(ctx context.Context) bool {
	if !s.requestsReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-project-progress", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && ctx.Err() == nil
}

func (s *Foundation) operatorProjectProgressReady(ctx context.Context) bool {
	return s.projectProgressReady(ctx) && s.triageReady(ctx)
}

type projectProgressReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// customerHomeProgress returns only one customer-visible label for each visible
// order, without fetching delivery evidence, notes, or feedback.
func (s *Foundation) customerHomeProgress(ctx context.Context, p Principal, client, lang string, ids []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.request_id,COALESCE(h.outcome,''),
 CASE WHEN h.request_id IS NULL THEN public.portal_project_queue_status(o.request_id,o.client_id,$3,$4,$5::uuid) ELSE '' END,
 COALESCE(latest.stage,'')
 FROM portal_orders o
 JOIN portal_memberships m ON m.client_id=o.client_id AND m.issuer=$3 AND m.subject=$4
   AND m.incarnation=$5::uuid AND m.role='client' AND NOT m.revoked
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(o.request_id,o.client_id)
 LEFT JOIN LATERAL (
  SELECT stage FROM portal_project_progress WHERE (request_id,client_id)=(o.request_id,o.client_id)
  ORDER BY revision DESC LIMIT 1
 ) latest ON true
 WHERE o.client_id=$1 AND o.request_id=ANY($2)
 AND NOT EXISTS(SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 AND NOT EXISTS(SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(o.request_id,o.client_id))`,
		client, ids, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	labels := make(map[string]string, len(ids))
	for rows.Next() {
		var id, handoff string
		var status projectQueueStatus
		var latest projectProgressStage
		if err := rows.Scan(&id, &handoff, &status, &latest); err != nil {
			return nil, errTriageStorage
		}
		switch {
		case handoff == "complete" || handoff == "partial":
			labels[id] = (projectHandoff{Outcome: handoff}).Label(lang)
		case status != "":
			labels[id] = status.Label(lang)
		default:
			labels[id] = latest.Label(lang)
		}
	}
	if rows.Err() != nil {
		return nil, errTriageStorage
	}
	return labels, nil
}

func readProjectProgressPage(ctx context.Context, db projectProgressReader, id, client string, p Principal) (projectProgressPage, error) {
	updates, err := readProjectProgress(ctx, db, id, client)
	if err != nil {
		return projectProgressPage{}, err
	}
	page := projectProgressPage{Updates: updates}
	var outcome *string
	var verifiedAt *time.Time
	var receivedAt, handledAt *time.Time
	var event *int64
	var response, details *string
	err = db.QueryRow(ctx, `SELECT h.outcome,h.verified_at,h.finished_event,f.outcome,f.details,f.received_at,u.handled_at,
 CASE WHEN h.request_id IS NULL THEN public.portal_project_queue_status(p.id,p.client,$3,$4,$5::uuid) ELSE '' END
 FROM (VALUES ($1::text,$2::text)) p(id,client)
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(p.id,p.client)
 LEFT JOIN portal_project_feedback f ON (f.request_id,f.client_id)=(h.request_id,h.client_id)
 LEFT JOIN portal_feedback_follow_ups u ON (u.request_id,u.client_id)=(f.request_id,f.client_id)`,
		id, client, p.issuer, p.subject, p.membershipIncarnation).Scan(&outcome, &verifiedAt, &event, &response, &details, &receivedAt, &handledAt, &page.Status)
	if err != nil || (page.Status != "" && page.Status.Label("en") == "") {
		return projectProgressPage{}, errTriageStorage
	}
	if outcome != nil && verifiedAt != nil && event != nil {
		page.Handoff = &projectHandoff{Outcome: *outcome, At: *verifiedAt, Event: *event}
	}
	if response != nil && details != nil && receivedAt != nil {
		page.Feedback = &projectFeedback{Answer: projectFeedbackAnswer(*response), Details: *details, At: *receivedAt, Handled: handledAt}
	}
	return page, nil
}

func readProjectProgress(ctx context.Context, db projectProgressReader, id, client string) ([]projectProgressUpdate, error) {
	rows, err := db.Query(ctx, `SELECT revision,stage,recorded_at FROM portal_project_progress
 WHERE (request_id,client_id)=($1,$2) ORDER BY revision DESC LIMIT 10`, id, client)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	var updates []projectProgressUpdate
	for rows.Next() {
		var update projectProgressUpdate
		if err := rows.Scan(&update.Revision, &update.Stage, &update.At); err != nil || update.Stage.Label("en") == "" {
			return nil, errTriageStorage
		}
		updates = append(updates, update)
	}
	if rows.Err() != nil {
		return nil, errTriageStorage
	}
	return updates, nil
}

func (s *Foundation) beginProjectProgress(ctx context.Context, p Principal, id string) (*workReview, error) {
	review, err := s.beginWorkReview(ctx, p, id, s.projectProgressReady)
	if err != nil {
		return nil, err
	}
	if err := requireWorkViewer(review.ctx, review.tx, review.viewer); err != nil {
		review.close()
		return nil, err
	}
	return review, nil
}

func (s *Foundation) operatorProjectProgress(ctx context.Context, p Principal, id, orderID string, check workResponseCheck) (projectProgressPage, error) {
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return projectProgressPage{}, err
	}
	defer review.close()
	page, err := readProjectProgressPage(review.ctx, review.tx, id, review.client, p)
	if err != nil {
		return projectProgressPage{}, err
	}
	actor := review.viewer
	err = review.tx.QueryRow(review.ctx, `SELECT public.portal_order_work_start($1,$2,$3,$4,$5,$6::uuid),
 (SELECT floor(extract(epoch FROM sum(w.ends_at-w.starts_at))/60)::bigint
  FROM portal_orders o CROSS JOIN LATERAL `+recordedCustomerWaits+` w
  WHERE (o.id,o.request_id,o.client_id)=($1,$2,$3) AND w.ends_at<=statement_timestamp())`,
		orderID, id, review.client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&page.FirstWorkAt, &page.customerWaitMinutes)
	if err != nil {
		return projectProgressPage{}, errTriageStorage
	}
	if page.Handoff == nil {
		page.Confirmable, err = readProjectHandoffCandidate(review, id)
		if err != nil {
			return projectProgressPage{}, err
		}
		if page.Confirmable == nil {
			page.Confirmable, err = readProjectCloseoutCandidate(review, id)
			if err != nil {
				return projectProgressPage{}, err
			}
		}
	} else {
		err = review.tx.QueryRow(review.ctx, `SELECT public.portal_project_closeout_note($1,$2,$3,$4,$5::uuid),
 public.portal_project_handoff_ready_at($1,$2,$6,$3,$4,$5::uuid)`,
			id, review.client, actor.Issuer, actor.Subject, actor.Incarnation, page.Handoff.Event).Scan(&page.CloseoutNote, &page.HandoffReadyAt)
		if err != nil {
			return projectProgressPage{}, errTriageStorage
		}
	}
	if page.Mail, err = readProgressMail(review.ctx, review.tx, id, page); err != nil {
		return projectProgressPage{}, err
	}
	if err := s.finishWorkResponse(review.ctx, p, review.tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check); err != nil {
		return projectProgressPage{}, err
	}
	return page, nil
}

func (b *browser) loadOperatorProjectProgress(r *http.Request, p Principal, id string, page *triagePageData) error {
	ctx, cancel, _, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok {
		return ErrDenied
	}
	progress, err := b.foundation.operatorProjectProgress(ctx, p, id, page.Order.ID, check)
	if err != nil {
		return err
	}
	if progress.Handoff == nil && page.Requests[0].Closed == nil && page.Order.Withdrawn == nil && page.Order.Completed == nil {
		progress.Key = secret()
	}
	page.Progress = progress
	return nil
}

type projectProgressInput struct {
	Key      string
	Expected int64
	Stage    projectProgressStage
}

func (s *Foundation) publishProjectProgress(ctx context.Context, p Principal, id string, input projectProgressInput, check workResponseCheck) error {
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	ctx, tx, client := review.ctx, review.tx, review.client
	var same bool
	err = tx.QueryRow(ctx, `SELECT revision=$4 AND stage=$5 AND operator_issuer=$6 AND operator_subject=$7
 FROM portal_project_progress WHERE (request_id,client_id,submission_key)=($1,$2,$3)`,
		id, client, input.Key, input.Expected+1, input.Stage, p.issuer, p.subject).Scan(&same)
	switch {
	case err == nil && !same:
		return errProposalConflict
	case err == nil:
		return s.finishWorkResponse(ctx, p, tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check)
	case !errors.Is(err, pgx.ErrNoRows):
		return errTriageStorage
	}
	if err := appendProjectProgress(ctx, tx, p, id, client, input); err != nil {
		return err
	}
	if err := s.queueProgressMail(ctx, tx, id, string(input.Stage), input.Expected+1); err != nil {
		return err
	}
	return s.finishWorkResponse(ctx, p, tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check)
}

func appendProjectProgress(ctx context.Context, tx pgx.Tx, p Principal, id, client string, input projectProgressInput) error {
	tag, err := tx.Exec(ctx, `WITH previous AS (
 SELECT revision,stage FROM portal_project_progress WHERE (request_id,client_id)=($1,$2) ORDER BY revision DESC LIMIT 1
)
INSERT INTO portal_project_progress (request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
SELECT $1,$2,$4::bigint+1,$3,$5,$6,$7
WHERE COALESCE((SELECT revision FROM previous),0)=$4
 AND NOT EXISTS (SELECT 1 FROM previous WHERE stage=$5)
 AND NOT EXISTS (SELECT 1 FROM portal_project_handoffs WHERE (request_id,client_id)=($1,$2))
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)
 AND EXISTS (
  SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=($1,$2)
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
   AND NOT EXISTS (SELECT 1 FROM portal_order_completions c WHERE c.order_id=o.id)
 )`, id, client, input.Key, input.Expected, input.Stage, p.issuer, p.subject)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	return nil
}

func (b *browser) submitProjectProgress(w http.ResponseWriter, r *http.Request) {
	runProjectProgressAction(b, w, r, parseProjectProgress, b.foundation.publishProjectProgress)
}

func runProjectProgressAction[Input any](b *browser, w http.ResponseWriter, r *http.Request,
	parse func(*http.Request) (Input, bool),
	apply func(context.Context, Principal, string, Input, workResponseCheck) error,
) {
	if !b.foundation.projectProgressReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	input, valid := parse(r)
	if !valid {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	ctx, cancel, principal, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	id := r.PathValue("id")
	b.projectProgressResult(w, r, id, apply(ctx, principal, id, input, check))
}

func (b *browser) projectProgressResult(w http.ResponseWriter, r *http.Request, id string, err error) {
	if errors.Is(err, errProposalConflict) {
		page := b.data(r, "project-progress-conflict", "", "")
		page.RequestID = id
		page.Title = "Update not published"
		if page.Lang == "da" {
			page.Title = "Status blev ikke delt"
		}
		b.renderPortalPage(w, http.StatusConflict, page)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	http.Redirect(w, r, "/portal/operator/requests/"+id+"?lang="+language(r)+"#project-progress", http.StatusSeeOther)
}

func parseProjectProgress(r *http.Request) (projectProgressInput, bool) {
	if r.ParseForm() != nil {
		return projectProgressInput{}, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return projectProgressInput{}, false
		}
		switch name {
		case "csrf_token", "lang", "progress_key", "expected_revision", "stage":
		default:
			return projectProgressInput{}, false
		}
	}
	key := r.PostForm.Get("progress_key")
	stage := projectProgressStage(r.PostForm.Get("stage"))
	revision, err := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	return projectProgressInput{Key: key, Expected: revision, Stage: stage},
		err == nil && revision >= 0 && revision < math.MaxInt64 && opaqueRequestID.MatchString(key) && stage.Label("en") != ""
}
