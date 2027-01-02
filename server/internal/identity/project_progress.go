package identity

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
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

// NeedsNote says that the customer has to read what is missing.
func (s projectProgressStage) NeedsNote() bool { return s == progressAwaitInput }

// NeedsLink says that the customer has to open what is ready.
func (s projectProgressStage) NeedsLink() bool { return s == progressReadyReview }

// projectProgressUpdate has no note or link when the status came before they existed.
type projectProgressUpdate struct {
	Revision    int64
	Stage       projectProgressStage
	At          time.Time
	Note, Link  string
	NoteVersion int64
	Answer      *projectFeedback // what the customer answered
}

// LinkHost names the place a link leads to.
func (u projectProgressUpdate) LinkHost() string {
	link, err := url.Parse(u.Link)
	if err != nil {
		return ""
	}
	return link.Hostname()
}

func (u projectProgressUpdate) Date(lang string) string {
	if lang == "da" {
		return u.At.In(copenhagen).Format("02.01.2006")
	}
	return u.At.In(copenhagen).Format("2 Jan 2006")
}

// projectCodeHandoff holds the facts shown alongside the project's code.
// Only the operator sees State. A download still needs its own access check.
type projectCodeHandoff struct {
	State       string
	Hosting     bool
	IncludeWork bool
	Until       *time.Time
}

type projectProgressPage struct {
	PartOnly            bool
	CloseoutNote        string
	Updates             []projectProgressUpdate
	Key                 string
	FirstWorkAt         *time.Time
	HandoffReadyAt      *time.Time
	Handoff             *projectHandoff
	CodeHandoff         *projectCodeHandoff
	Feedback            *projectFeedback
	Confirmable         *projectHandoffCandidate
	Status              projectQueueStatus
	customerWaitMinutes *int64
	operatorWaitMinutes *int64
	techHoldMinutes     *int64
	Repository          string // where the project is built
	ContentStatus       string // what a hosted project stores besides the code, empty when unavailable
	ContentRevision     int64
	Mail                string // the email about the current status or the delivery, for the operator
	RepositoryEditable  bool   // the operator can record or correct it
	NewsAvailable       bool   // the operator can open the news of the website
	News                newsSite
	Website             *hostedWebsite
	deliverBy           *time.Time
	open                bool // the project can still get a status and an answer
	Answerable          bool // the customer is asked to answer the newest status
	TakenOver           bool // the order is for an application that already ran
	MonthCheck          bool // the operator should ask whether everything works
	ShowProject         bool // the operator should ask if we may show the project
}

type projectQueueStatus string

// A work pause does not change delivery, a payment or an open customer question.
func (s projectQueueStatus) Visible(paused bool) bool {
	return s != "" && (!paused || s == "awaiting-payment" || s == "awaiting-input")
}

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

// Delivered reports that everything agreed was verified as delivered.
func (p projectProgressPage) Delivered() bool {
	return p.Handoff != nil && p.Handoff.Outcome == "complete"
}

func (p projectProgressPage) HasActivity() bool {
	return p.Handoff != nil || p.Status != "" || len(p.Updates) > 0 || p.DeliverBy("en") != ""
}

func (p projectProgressPage) Revision() int64 {
	if len(p.Updates) == 0 {
		return 0
	}
	return p.Updates[0].Revision
}

// projectProgressChoice is another status, or a correction of the current one.
type projectProgressChoice struct {
	Stage       projectProgressStage
	Note, Link  string
	NoteVersion int64
	Correction  bool
}

// Choices are what the operator can publish now. The status the customer already
// sees can only be corrected, and only when it comes with a message or a link that the
// customer has not answered.
func (p projectProgressPage) Choices() []projectProgressChoice {
	choices := make([]projectProgressChoice, 0, 3)
	for _, stage := range []projectProgressStage{progressInProgress, progressAwaitInput, progressReadyReview} {
		choice := projectProgressChoice{Stage: stage}
		if len(p.Updates) > 0 && p.Updates[0].Stage == stage {
			if !stage.NeedsNote() && !stage.NeedsLink() || p.Answered() {
				continue
			}
			choice.Note, choice.Link, choice.Correction = p.Updates[0].Note, p.Updates[0].Link, true
			choice.NoteVersion = p.Updates[0].NoteVersion
		}
		choices = append(choices, choice)
	}
	return choices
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

func (s *Foundation) operatorTechnicalHoldsEnabled(ctx context.Context) bool {
	enabled, err := s.flags.BooleanValue(ctx, "portal-project-technical-holds", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && ctx.Err() == nil
}

type projectProgressReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// customerHomeProgress returns only one customer-visible label for each visible
// order, without fetching delivery evidence, notes, or feedback.
func (s *Foundation) customerHomeProgress(ctx context.Context, p Principal, client, lang string, ids []string, paused map[string]bool) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.request_id,COALESCE(h.outcome,''),
 CASE WHEN h.request_id IS NULL THEN public.portal_project_queue_status(o.request_id,o.client_id,$3,$4,$5::uuid) ELSE '' END,
 COALESCE(latest.stage,''),`+takenOverOrder+`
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
		var takenOver bool
		if err := rows.Scan(&id, &handoff, &status, &latest, &takenOver); err != nil {
			return nil, errTriageStorage
		}
		switch {
		case handoff == "complete" || handoff == "partial":
			labels[id] = (projectHandoff{Outcome: handoff, TakenOver: takenOver}).Label(lang)
		case status.Visible(paused[id]):
			labels[id] = status.Label(lang)
		case !paused[id] || latest != progressInProgress:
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
 CASE WHEN h.request_id IS NULL THEN public.portal_project_queue_status(p.id,p.client,$3,$4,$5::uuid) ELSE '' END,`+projectProgressOpen+`,`+agreedDeliveryDate+`,
 EXISTS(SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=($1,$2) AND `+takenOverOrder+`)
 FROM (VALUES ($1::text,$2::text)) p(id,client)
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(p.id,p.client)
 LEFT JOIN portal_project_feedback f ON (f.request_id,f.client_id)=(h.request_id,h.client_id)
 LEFT JOIN portal_feedback_follow_ups u ON (u.request_id,u.client_id)=(f.request_id,f.client_id)`,
		id, client, p.issuer, p.subject, p.membershipIncarnation).Scan(&outcome, &verifiedAt, &event, &response, &details, &receivedAt, &handledAt, &page.Status, &page.open, &page.deliverBy, &page.TakenOver)
	if err != nil || (page.Status != "" && page.Status.Label("en") == "") {
		return projectProgressPage{}, errTriageStorage
	}
	if outcome != nil && verifiedAt != nil && event != nil {
		page.Handoff = &projectHandoff{Outcome: *outcome, At: *verifiedAt, Event: *event, TakenOver: page.TakenOver}
	}
	if response != nil && details != nil && receivedAt != nil {
		page.Feedback = &projectFeedback{Answer: projectFeedbackAnswer(*response), Details: *details, At: *receivedAt, Handled: handledAt}
	}
	return page, nil
}

func readProjectProgress(ctx context.Context, db projectProgressReader, id, client string) ([]projectProgressUpdate, error) {
	rows, err := db.Query(ctx, `SELECT p.revision,p.stage,p.recorded_at,COALESCE(n.version,0),COALESCE(n.note,''),COALESCE(n.link,''),COALESCE(a.outcome,''),COALESCE(a.details,''),a.received_at FROM portal_project_progress p
 LEFT JOIN portal_project_progress_answers a ON (a.request_id,a.client_id,a.revision)=(p.request_id,p.client_id,p.revision)
 LEFT JOIN LATERAL (
  SELECT version,note,link FROM portal_project_progress_notes WHERE (request_id,client_id,revision)=(p.request_id,p.client_id,p.revision)
  ORDER BY version DESC LIMIT 1
 ) n ON true
 WHERE (p.request_id,p.client_id)=($1,$2) ORDER BY p.revision DESC LIMIT 10`, id, client)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	var updates []projectProgressUpdate
	for rows.Next() {
		var update projectProgressUpdate
		var answer projectFeedback
		var answeredAt *time.Time
		if err := rows.Scan(&update.Revision, &update.Stage, &update.At, &update.NoteVersion, &update.Note, &update.Link, &answer.Answer, &answer.Details, &answeredAt); err != nil || update.Stage.Label("en") == "" {
			return nil, errTriageStorage
		}
		if answeredAt != nil {
			answer.At = *answeredAt
			update.Answer = &answer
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
	// An agent view can borrow an operator membership. The wait total is for a signed-in operator.
	err = review.tx.QueryRow(review.ctx, `SELECT public.portal_order_work_start($1,$2,$3,$4,$5,$6::uuid),
 (SELECT floor(extract(epoch FROM sum(w.ends_at-w.starts_at))/60)::bigint
  FROM portal_orders o CROSS JOIN LATERAL `+recordedCustomerWaits+` w
  WHERE (o.id,o.request_id,o.client_id)=($1,$2,$3) AND w.ends_at<=statement_timestamp()),
 CASE WHEN $7::boolean THEN public.portal_operator_request_wait_minutes($1,$2,$3,$4,$5,$6::uuid) END`,
		orderID, id, review.client, actor.Issuer, actor.Subject, actor.Incarnation, p.viewer == nil).
		Scan(&page.FirstWorkAt, &page.customerWaitMinutes, &page.operatorWaitMinutes)
	if err != nil {
		return projectProgressPage{}, errTriageStorage
	}
	if p.viewer == nil && s.operatorTechnicalHoldsEnabled(review.ctx) {
		if err := review.tx.QueryRow(review.ctx, `SELECT public.portal_technical_hold_request_minutes($1,$2,$3,$4,$5,$6::uuid)`,
			orderID, id, review.client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&page.techHoldMinutes); err != nil {
			return projectProgressPage{}, errTriageStorage
		}
	}
	if page.Repository, err = readProjectRepository(review.ctx, review.tx, id, review.client); err != nil {
		return projectProgressPage{}, err
	}
	if s.projectCodeReady(review.ctx) && s.collectionEnabled(review.ctx) {
		_, page.CodeHandoff, err = readCollection(review.ctx, review.tx, p, review.client, id, true)
		if err != nil {
			return projectProgressPage{}, err
		}
	}
	if s.newsReady(review.ctx) {
		if page.News, err = readNewsSite(review.ctx, review.tx, id, review.client); err != nil {
			return projectProgressPage{}, err
		}
		page.NewsAvailable = page.News.available
	}
	if s.websiteReady(review.ctx) {
		if page.Website, err = readHostedWebsite(review.ctx, review.tx, id, review.client, p, true); err != nil {
			return projectProgressPage{}, err
		}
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
	ready := s.operatorProjectProgressReady
	if s.contentInventoryEnabled(review.ctx) {
		content, err := readProjectContentInventory(review.ctx, review.tx, id, review.client, review.viewer)
		if err != nil {
			return projectProgressPage{}, err
		}
		page.ContentStatus, page.ContentRevision = content.Status, content.Revision
		if page.ContentStatus != "" {
			ready = s.operatorContentInventoryReady
		}
	}
	if page.techHoldMinutes != nil {
		projectReady := ready
		ready = func(ctx context.Context) bool {
			return projectReady(ctx) && s.operatorTechnicalHoldsEnabled(ctx)
		}
	}
	if err := s.finishWorkResponse(review.ctx, p, review.tx, ready, time.Time{}, review.viewer.Client, check); err != nil {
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
	if page.Order.Completed != nil {
		progress.Status = ""
	}
	if candidate := progress.Confirmable; candidate != nil {
		progress.PartOnly = candidate.Withdrawn || page.Order.Withdrawn != nil || !page.Order.Completable()
		if !progress.TakenOver && r.URL.Query().Get("tab") == "delivery" && r.URL.Query().Get("part") == "1" {
			progress.PartOnly = true
			page.LanguageURL += "&tab=delivery&part=1#review-delivery"
		}
	}
	if progress.Handoff != nil {
		monthChecks, err := b.foundation.readMonthChecks(ctx, p)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(monthChecks, func(check monthCheck) bool { return check.project == id }); i >= 0 {
			progress.MonthCheck, progress.ShowProject = !monthChecks[i].works, monthChecks[i].works
		}
	}
	progress.RepositoryEditable = page.Requests[0].Closed == nil
	if progress.Website != nil && progress.Website.Address == "" && r.URL.Query().Get("website") != "edit" {
		progress.Website = nil
	}
	page.Progress = progress
	return nil
}

// projectProgressInput names the status the operator saw in Expected. The same
// stage as that status corrects its note and link, of which the operator saw
// version ExpectedNote.
type projectProgressInput struct {
	Key          string
	Expected     int64
	ExpectedNote int64
	Stage        projectProgressStage
	Note, Link   string
}

func (s *Foundation) publishProjectProgress(ctx context.Context, p Principal, id string, input projectProgressInput, check workResponseCheck) error {
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	ctx, tx, client := review.ctx, review.tx, review.client
	var same bool
	err = tx.QueryRow(ctx, `SELECT p.revision=$4::bigint+(p.submission_key=$3)::int AND p.stage=$5
 AND COALESCE(n.operator_issuer,p.operator_issuer)=$6 AND COALESCE(n.operator_subject,p.operator_subject)=$7
 AND COALESCE(n.note,'')=$8 AND COALESCE(n.link,'')=$9
 FROM portal_project_progress p
 LEFT JOIN portal_project_progress_notes n ON (n.request_id,n.client_id,n.revision,n.submission_key)=(p.request_id,p.client_id,p.revision,$3)
 WHERE (p.request_id,p.client_id)=($1,$2) AND (p.submission_key=$3 OR n.submission_key=$3)`,
		id, client, input.Key, input.Expected, input.Stage, p.issuer, p.subject, input.Note, input.Link).Scan(&same)
	switch {
	case err == nil && !same:
		return errProposalConflict
	case err == nil:
		return s.finishWorkResponse(ctx, p, tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check)
	case !errors.Is(err, pgx.ErrNoRows):
		return errTriageStorage
	}
	corrected, err := correctProjectProgress(ctx, tx, p, id, client, input)
	if err != nil {
		return err
	}
	if !corrected {
		if err := appendProjectProgress(ctx, tx, p, id, client, input); err != nil {
			return err
		}
		if err := s.queueProgressMail(ctx, tx, id, string(input.Stage), input.Expected+1); err != nil {
			return err
		}
	}
	return s.finishWorkResponse(ctx, p, tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check)
}

// projectProgressOpen holds while the project can still get a status: it is not
// delivered, closed, withdrawn or completed.
const projectProgressOpen = `NOT EXISTS (SELECT 1 FROM portal_project_handoffs WHERE (request_id,client_id)=($1,$2))
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)
 AND EXISTS (
  SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=($1,$2)
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
   AND NOT EXISTS (SELECT 1 FROM portal_order_completions c WHERE c.order_id=o.id)
 )`

// correctProjectProgress replaces the note and link of the current status. It
// reports false when the form publishes another status, or when somebody else has
// corrected the text or the customer has answered it since. The request is locked, so
// the version it adds is the next one.
func correctProjectProgress(ctx context.Context, tx pgx.Tx, p Principal, id, client string, input projectProgressInput) (bool, error) {
	if input.Note == "" && input.Link == "" {
		return false, nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_project_progress_notes (request_id,client_id,revision,version,submission_key,note,link,operator_issuer,operator_subject)
SELECT $1,$2,latest.revision,$10::bigint+1,$3,$6,$7,$8,$9
FROM (SELECT revision,stage FROM portal_project_progress WHERE (request_id,client_id)=($1,$2) ORDER BY revision DESC LIMIT 1) latest
WHERE (latest.revision,latest.stage)=($4,$5)
 AND COALESCE((SELECT max(version) FROM portal_project_progress_notes WHERE (request_id,client_id,revision)=($1,$2,latest.revision)),0)=$10
 AND NOT EXISTS (SELECT 1 FROM portal_project_progress_answers WHERE (request_id,client_id,revision)=($1,$2,latest.revision))
 AND `+projectProgressOpen,
		id, client, input.Key, input.Expected, input.Stage, input.Note, input.Link, p.issuer, p.subject, input.ExpectedNote)
	if err != nil {
		return false, errTriageStorage
	}
	return tag.RowsAffected() == 1, nil
}

func appendProjectProgress(ctx context.Context, tx pgx.Tx, p Principal, id, client string, input projectProgressInput) error {
	tag, err := tx.Exec(ctx, `WITH previous AS (
 SELECT revision,stage FROM portal_project_progress WHERE (request_id,client_id)=($1,$2) ORDER BY revision DESC LIMIT 1
)
INSERT INTO portal_project_progress (request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
SELECT $1,$2,$4::bigint+1,$3,$5,$6,$7
WHERE COALESCE((SELECT revision FROM previous),0)=$4
 AND NOT EXISTS (SELECT 1 FROM previous WHERE stage=$5)
 AND `+projectProgressOpen, id, client, input.Key, input.Expected, input.Stage, p.issuer, p.subject)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	if input.Note == "" && input.Link == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_project_progress_notes (request_id,client_id,revision,version,submission_key,note,link,operator_issuer,operator_subject)
VALUES ($1,$2,$4::bigint+1,1,$3,$5,$6,$7,$8)`, id, client, input.Key, input.Expected, input.Note, input.Link, p.issuer, p.subject); err != nil {
		return errTriageStorage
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
	if errors.Is(err, errRepositoryRefused) {
		page := b.data(r, "project-repository-refused", "", "")
		page.RequestID = id
		page.Title = "Repository not saved"
		if page.Lang == "da" {
			page.Title = "Repository blev ikke gemt"
		}
		b.renderPortalPage(w, http.StatusConflict, page)
		return
	}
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
		case "csrf_token", "lang", "progress_key", "expected_revision", "expected_note", "stage", "note", "link":
		default:
			return projectProgressInput{}, false
		}
	}
	key := r.PostForm.Get("progress_key")
	stage := projectProgressStage(r.PostForm.Get("stage"))
	revision, err := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	// A form that publishes another status has no text to correct.
	var seen int64
	if value := r.PostForm.Get("expected_note"); value != "" && err == nil {
		seen, err = strconv.ParseInt(value, 10, 64)
	}
	note := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(r.PostForm.Get("note"), "\r\n", "\n"), "\r", "\n"))
	link := strings.TrimSpace(r.PostForm.Get("link"))
	return projectProgressInput{Key: key, Expected: revision, ExpectedNote: seen, Stage: stage, Note: note, Link: link},
		err == nil && revision >= 0 && revision < math.MaxInt64 && seen >= 0 && seen < math.MaxInt64 && opaqueRequestID.MatchString(key) && stage.Label("en") != "" &&
			validProgressContent(stage, note, link)
}

// validProgressContent asks for what the customer needs with each status, and
// refuses what the status does not show.
func validProgressContent(stage projectProgressStage, note, link string) bool {
	switch {
	case stage.NeedsNote():
		return link == "" && requestTextIssue(note, 1000, true) == ""
	case stage.NeedsLink():
		return validProgressLink(link) && (note == "" || requestTextIssue(note, 1000, true) == "")
	default:
		return note == "" && link == ""
	}
}

// validProgressLink accepts a plain https address, without sign-in details in it.
func validProgressLink(link string) bool {
	address, err := url.Parse(link)
	return err == nil && len(link) <= 2000 && strings.HasPrefix(link, "https://") && address.Hostname() != "" && address.User == nil
}
