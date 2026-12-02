package identity

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type hostingPeriodInput struct {
	id, acceptance string
	start, end     time.Time
}

var hostingClock = regexp.MustCompile(`^[0-9]{2}:[0-9]{2}(:[0-9]{2}(\.[0-9]{1,6})?)?$`)

func parseHostingBound(date, clock string) (time.Time, bool) {
	if !hostingClock.MatchString(clock) {
		return time.Time{}, false
	}
	if len(clock) == len("15:04") {
		clock += ":00"
	}
	bound, err := time.Parse("2006-01-02 15:04:05", date+" "+clock)
	return bound, err == nil && bound.Year() > 0
}

// singleFormFields admits only the named fields, each at most once.
func singleFormFields(r *http.Request, allowed ...string) bool {
	if r.ParseForm() != nil {
		return false
	}
	for field, values := range r.PostForm {
		if len(values) != 1 || !slices.Contains(allowed, field) {
			return false
		}
	}
	return true
}

// parseHostingForm admits only the shared period fields and the named extra
// ones, each once, with ordered bounds and an explicit confirmation.
func parseHostingForm(r *http.Request, extra ...string) (start, end time.Time, ok bool) {
	if !singleFormFields(r, append([]string{"start_date", "start_time", "end_date", "end_time", "confirm", "csrf_token", "lang"}, extra...)...) {
		return time.Time{}, time.Time{}, false
	}
	start, startOK := parseHostingBound(r.PostForm.Get("start_date"), r.PostForm.Get("start_time"))
	end, endOK := parseHostingBound(r.PostForm.Get("end_date"), r.PostForm.Get("end_time"))
	return start, end, startOK && endOK && start.Before(end) && r.PostForm.Get("confirm") == "yes"
}

func parseHostingPeriod(r *http.Request) (hostingPeriodInput, bool) {
	start, end, ok := parseHostingForm(r, "period_id", "acceptance_id")
	d := hostingPeriodInput{id: r.PostForm.Get("period_id"), acceptance: r.PostForm.Get("acceptance_id"), start: start, end: end}
	return d, ok && opaqueRequestID.MatchString(d.id) && opaqueRequestID.MatchString(d.acceptance)
}

func (b *browser) submitHostingPeriod(w http.ResponseWriter, r *http.Request) {
	b.submitHostingForm(w, r, b.foundation.hostingRecordingReady, func(ctx context.Context, p Principal, project string, check func(context.Context, pgx.Tx) bool) error {
		input, valid := parseHostingPeriod(r)
		if !valid {
			return errHostingForm
		}
		return b.foundation.recordHostingPeriod(ctx, p, project, input, check)
	})
}

type hostingWrite func(context.Context, Principal, string, func(context.Context, pgx.Tx) bool) error

// writeHostingForm admits one current operator session. The write receives a
// check that rereads that session inside its own transaction before commit.
func (b *browser) writeHostingForm(r *http.Request, ready func(context.Context) bool, write hostingWrite) error {
	project := r.PathValue("id")
	if !ready(r.Context()) || !opaqueRequestID.MatchString(project) {
		return pgx.ErrNoRows
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	p := b.principal(r.Context())
	if !current || p.membershipIncarnation == "" || p.isClientPreview() {
		return ErrDenied
	}
	client, role, err := b.foundation.membership(ctx, p)
	if err != nil || role != "operator" {
		return ErrDenied
	}
	return write(ctx, p, project, func(ctx context.Context, tx pgx.Tx) bool {
		return b.durableSnapshotAllowed(ctx, snapshot, client, "operator", tx)
	})
}

func (b *browser) submitHostingForm(w http.ResponseWriter, r *http.Request, ready func(context.Context) bool, write hostingWrite) {
	err := b.writeHostingForm(r, ready, write)
	switch {
	case errors.Is(err, errHostingForm):
		b.hostingPeriodError(w, r, http.StatusBadRequest)
	case errors.Is(err, errProposalConflict):
		b.hostingPeriodError(w, r, http.StatusConflict)
	default:
		b.proposalMutationResult(w, r, err, "")
	}
}

func (s *Foundation) recordHostingPeriod(ctx context.Context, p Principal, project string, input hostingPeriodInput, check func(context.Context, pgx.Tx) bool) error {
	return s.writeHostingPeriod(ctx, p, func(ctx context.Context, tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `SELECT public.portal_record_hosting_period($1,$2,$3,$4::uuid,$5,$6,$7,$8)`,
			project, p.issuer, p.subject, p.membershipIncarnation, input.id, input.acceptance, input.start, input.end)
	}, func(ctx context.Context, tx pgx.Tx) bool {
		return s.hostingRecordingReady(ctx) && check(ctx, tx)
	})
}

// writeHostingPeriod runs one owner-controlled hosting function and commits
// only when it recorded and the caller's final check still holds.
func (s *Foundation) writeHostingPeriod(ctx context.Context, p Principal, statement func(context.Context, pgx.Tx) pgx.Row, check func(context.Context, pgx.Tx) bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	var result string
	if err = statement(ctx, tx).Scan(&result); err != nil {
		return errTriageStorage
	}
	switch result {
	case "recorded":
		return commitProposalWrite(ctx, p, tx, func(ctx context.Context) bool { return check(ctx, tx) })
	case "conflict":
		return errProposalConflict
	case "missing":
		return pgx.ErrNoRows
	case "denied":
		return ErrDenied
	default:
		return errTriageStorage
	}
}

func (b *browser) hostingPeriodError(w http.ResponseWriter, r *http.Request, status int) {
	b.render(w, r, status, "hosting-period-error", "", "")
}
