package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

// includedTasksListed bounds the list. Tasks that still carry authority come
// first, and the page says so when older ended ones are left out.
const includedTasksListed = 100

var includedTaskKinds = []string{"optimization", "accessibility", "bug-fix", "upkeep"}

type includedTaskRow struct {
	ID, Kind, Task, Period string
	Revision               int
	State                  string
	Recorded               time.Time
	Revoked                *time.Time
}

type includedTasksPageData struct {
	pageData
	Path, Base string
	Tasks      []includedTaskRow
	More       bool
	Kinds      []string
	Period     *hostingPeriod
	Scope      string
	TaskID     string
}

// includedTasksReady admits the page and revocation. Revoking never needs the
// hosting capability, so switching that off cannot trap a recorded task.
func (s *Foundation) includedTasksReady(ctx context.Context) bool {
	if !s.triageReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-included-tasks", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx) && ctx.Err() == nil
}

func (s *Foundation) includedTaskRecordingReady(ctx context.Context) bool {
	return s.hostingCoverageReady(ctx) && s.includedTasksReady(ctx)
}

func (s *Foundation) readIncludedTasks(ctx context.Context, p Principal, project string) ([]includedTaskRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.authorization_id,d.kind,d.task,d.period_id,d.revision,d.state,d.recorded_at,d.revoked_at
 FROM portal_requests q CROSS JOIN LATERAL public.portal_operator_maintenance_authorizations(q.id,q.client_id,$2,$3,$4::uuid,$5)
 WITH ORDINALITY AS d(authorization_id,kind,task,period_id,revision,state,recorded_at,revoked_at,place)
 WHERE q.id=$1 ORDER BY d.place`, project, p.issuer, p.subject, p.membershipIncarnation, includedTasksListed+1)
	if err != nil {
		return nil, errTriageStorage
	}
	tasks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (d includedTaskRow, err error) {
		err = row.Scan(&d.ID, &d.Kind, &d.Task, &d.Period, &d.Revision, &d.State, &d.Recorded, &d.Revoked)
		return d, err
	})
	if err != nil {
		return nil, errTriageStorage
	}
	return tasks, nil
}

// governingPeriod returns the current period that coverage names, so the form
// binds a decision to the exact revision the operator reads on the page.
func (s *Foundation) governingPeriod(ctx context.Context, p Principal, project string) (*hostingPeriod, string, error) {
	coverage, err := s.readHostingCoverage(ctx, p, project)
	if err != nil || coverage.State != "active" || coverage.StartsAt == nil || coverage.EndsAt == nil || coverage.Scope == nil || coverage.ProposalVersion == nil {
		return nil, "", err
	}
	periods, _, err := s.readHostingPeriods(ctx, p, project)
	if err != nil {
		return nil, "", err
	}
	for i := range periods {
		if governs(coverage, periods[i]) {
			return &periods[i], *coverage.Scope, nil
		}
	}
	return nil, "", nil
}

// governs matches a period with coverage read before it. A period's scope is its
// accepted proposal's own, so the version also refuses a period that replaced
// the covering one between the two reads.
func governs(coverage *hostingCoverage, period hostingPeriod) bool {
	return period.State == "agreed" && period.StartsAt.Equal(*coverage.StartsAt) && period.EndsAt.Equal(*coverage.EndsAt) &&
		period.ProposalVersion == *coverage.ProposalVersion
}

func (b *browser) showIncludedTasks(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("id")
	if !b.foundation.includedTasksReady(r.Context()) || !opaqueRequestID.MatchString(project) {
		http.NotFound(w, r)
		return
	}
	recording := b.foundation.includedTaskRecordingReady(r.Context())
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	p := b.principal(r.Context())
	if !current || p.membershipIncarnation == "" || p.isClientPreview() {
		b.triageError(w, r, ErrDenied)
		return
	}
	client, role, err := b.foundation.membership(ctx, p)
	if err != nil || role != "operator" {
		b.triageError(w, r, ErrDenied)
		return
	}
	page, err := b.includedTasksPage(ctx, r, p, project, recording)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	read := page.Tasks
	if page.More = len(read) > includedTasksListed; page.More {
		page.Tasks = read[:includedTasksListed]
	}
	var html bytes.Buffer
	if err = b.templates().ExecuteTemplate(&html, "included-tasks.html", page); err != nil {
		b.triageError(w, r, err)
		return
	}
	// A task can end while the last release check waits, so the states shown
	// are read again after it.
	if !b.foundation.includedTasksReady(ctx) || (page.Period != nil && !b.foundation.includedTaskRecordingReady(ctx)) {
		b.triageError(w, r, ErrDenied)
		return
	}
	latest, err := b.foundation.readIncludedTasks(ctx, p, project)
	if !b.durableSnapshotAllowed(ctx, snapshot, client, "operator", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	if err != nil || !slices.EqualFunc(read, latest, func(a, b includedTaskRow) bool { return a.ID == b.ID && a.State == b.State }) {
		b.triageError(w, r, errTriageStorage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html.Bytes())
}

// includedTasksFrame builds presentation only, before any private read.
func (b *browser) includedTasksFrame(r *http.Request, project string) includedTasksPageData {
	page := includedTasksPageData{pageData: b.data(r, "included-tasks", "", nosurf.Token(r)),
		Base: b.visible("/portal/operator/requests/" + project), Kinds: includedTaskKinds}
	page.Path, page.TriageEnabled = page.Base+"/included-tasks", true
	page.OperatorMenu = true
	page.Title, page.Intro = "Included maintenance", "Record that one described task is covered by the agreed hosting period. Recording starts no work."
	other := "da"
	if page.Lang == "da" {
		page.Title, page.Intro, other = "Inkluderet vedligeholdelse", "Registrér, at én beskrevet opgave er dækket af den aftalte hostingperiode. Registreringen starter intet arbejde.", "en"
	}
	page.LanguageURL = page.Path + "?lang=" + other
	return page
}

func (b *browser) includedTasksPage(ctx context.Context, r *http.Request, p Principal, project string, recording bool) (page includedTasksPageData, err error) {
	page = b.includedTasksFrame(r, project)
	rows, err := b.foundation.readTriage(ctx, p, project, triageCursor{}, triageListQuery{})
	if missingProjectRequest(project, rows, err) {
		return page, pgx.ErrNoRows
	}
	if err != nil {
		return page, err
	}
	if recording {
		if page.Period, page.Scope, err = b.foundation.governingPeriod(ctx, p, project); err != nil {
			return page, err
		}
		page.TaskID = secret()
	}
	page.Tasks, err = b.foundation.readIncludedTasks(ctx, p, project)
	return page, err
}

type includedTaskInput struct {
	id, period, kind, task string
	revision               int
}

// parseIncludedTask trims Unicode spaces, which the database's own check does
// not, and admits no control characters other than line breaks and tabs.
func parseIncludedTask(r *http.Request) (includedTaskInput, bool) {
	if !singleFormFields(r, "task_id", "period_id", "revision", "kind", "task", "confirm", "csrf_token", "lang") {
		return includedTaskInput{}, false
	}
	task := strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("task"), "\r\n", "\n"))
	revision, ok := parseHostingRevisionNumber(r.PostForm.Get("revision"))
	d := includedTaskInput{id: r.PostForm.Get("task_id"), period: r.PostForm.Get("period_id"), kind: r.PostForm.Get("kind"), task: task, revision: revision}
	return d, ok && r.PostForm.Get("confirm") == "yes" && opaqueRequestID.MatchString(d.id) && opaqueRequestID.MatchString(d.period) &&
		slices.Contains(includedTaskKinds, d.kind) && task != "" && utf8.ValidString(task) && utf8.RuneCountInString(task) <= 1200 &&
		!strings.ContainsFunc(task, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' })
}

func (b *browser) submitIncludedTask(w http.ResponseWriter, r *http.Request) {
	b.submitIncludedTaskForm(w, r, b.foundation.includedTaskRecordingReady, func(ctx context.Context, p Principal, project string, check func(context.Context, pgx.Tx) bool) error {
		input, valid := parseIncludedTask(r)
		if !valid {
			return errHostingForm
		}
		return b.foundation.recordIncludedTask(ctx, p, project, input, check)
	})
}

// recordIncludedTask repeats its own statement after the last release check: an
// exact repeat records nothing and answers whether the decision still counts.
func (s *Foundation) recordIncludedTask(ctx context.Context, p Principal, project string, input includedTaskInput, check func(context.Context, pgx.Tx) bool) error {
	authorize := func(ctx context.Context, tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `SELECT public.portal_authorize_maintenance($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9)`,
			project, p.issuer, p.subject, p.membershipIncarnation, input.id, input.period, input.revision, input.kind, input.task)
	}
	return s.writeHostingPeriod(ctx, p, authorize, func(ctx context.Context, tx pgx.Tx) bool {
		var result string
		return s.includedTaskRecordingReady(ctx) && check(ctx, tx) && authorize(ctx, tx).Scan(&result) == nil && result == "recorded"
	})
}

func (b *browser) submitIncludedTaskRevocation(w http.ResponseWriter, r *http.Request) {
	b.submitIncludedTaskForm(w, r, b.foundation.includedTasksReady, func(ctx context.Context, p Principal, project string, check func(context.Context, pgx.Tx) bool) error {
		if !singleFormFields(r, "task_id", "csrf_token", "lang") || !opaqueRequestID.MatchString(r.PostForm.Get("task_id")) {
			return errHostingForm
		}
		return b.foundation.revokeIncludedTask(ctx, p, project, r.PostForm.Get("task_id"), check)
	})
}

func (s *Foundation) revokeIncludedTask(ctx context.Context, p Principal, project, id string, check func(context.Context, pgx.Tx) bool) error {
	return s.writeHostingPeriod(ctx, p, func(ctx context.Context, tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `SELECT public.portal_revoke_maintenance($1,$2,$3,$4::uuid,$5)`, project, p.issuer, p.subject, p.membershipIncarnation, id)
	}, func(ctx context.Context, tx pgx.Tx) bool { return s.includedTasksReady(ctx) && check(ctx, tx) })
}

func (b *browser) submitIncludedTaskForm(w http.ResponseWriter, r *http.Request, ready func(context.Context) bool, write hostingWrite) {
	err := b.writeHostingForm(r, ready, write)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errHostingForm):
		b.render(w, r, http.StatusBadRequest, "included-task-error", "", "")
	case errors.Is(err, errProposalConflict):
		b.render(w, r, http.StatusConflict, "included-task-error", "", "")
	case err != nil:
		b.triageError(w, r, err)
	default:
		http.Redirect(w, r, "/portal/operator/requests/"+r.PathValue("id")+"/included-tasks?lang="+language(r), http.StatusSeeOther)
	}
}

func parseHostingRevisionNumber(raw string) (int, bool) {
	revision, err := strconv.ParseInt(raw, 10, 32)
	return int(revision), err == nil && revision >= 1 && strconv.FormatInt(revision, 10) == raw
}

// KindLabel names a kind for the operator in the page's language.
func (p includedTasksPageData) KindLabel(kind string) string {
	return includedTaskKindLabel(kind, p.Lang)
}

func includedTaskKindLabel(kind, lang string) string {
	labels := map[string][2]string{
		"optimization": {"Optimization", "Optimering"}, "accessibility": {"Accessibility", "Tilgængelighed"},
		"bug-fix": {"Bug fix", "Fejlrettelse"}, "upkeep": {"Routine upkeep", "Løbende vedligeholdelse"},
	}
	if lang == "da" {
		return labels[kind][1]
	}
	return labels[kind][0]
}
