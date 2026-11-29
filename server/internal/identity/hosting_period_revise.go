package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// hostingPeriodListed bounds the correction list. The page says so when a
// project has more periods; it never presents a shortened list as complete.
const hostingPeriodListed = 100

type hostingPeriod struct {
	ID               string
	Revision         int
	State            string
	ProposalVersion  int
	StartsAt, EndsAt time.Time
}

type hostingRevisionInput struct {
	id         string
	revision   int
	state      string
	start, end time.Time
}

func (s *Foundation) readHostingPeriods(ctx context.Context, p Principal, project string) (periods []hostingPeriod, more bool, err error) {
	rows, err := s.pool.Query(ctx, `SELECT h.period_id,h.revision,h.state,h.proposal_version,h.starts_at,h.ends_at
 FROM portal_requests q CROSS JOIN LATERAL public.portal_operator_hosting_periods(q.id,q.client_id,$2,$3,$4::uuid,$5) h
 WHERE q.id=$1 ORDER BY h.starts_at DESC,h.period_id`,
		project, p.issuer, p.subject, p.membershipIncarnation, hostingPeriodListed+1)
	if err != nil {
		return nil, false, errTriageStorage
	}
	periods, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d hostingPeriod, err error) {
		err = row.Scan(&d.ID, &d.Revision, &d.State, &d.ProposalVersion, &d.StartsAt, &d.EndsAt)
		return d, err
	})
	if err != nil {
		return nil, false, errTriageStorage
	}
	if len(periods) > hostingPeriodListed {
		return periods[:hostingPeriodListed], true, nil
	}
	return periods, false, nil
}

func parseHostingRevision(r *http.Request) (hostingRevisionInput, bool) {
	start, end, ok := parseHostingForm(r, "period_id", "revision", "state")
	if !ok {
		return hostingRevisionInput{}, false
	}
	d := hostingRevisionInput{id: r.PostForm.Get("period_id"), state: r.PostForm.Get("state"), start: start, end: end}
	revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 32)
	if err != nil || revision < 1 || strconv.FormatInt(revision, 10) != r.PostForm.Get("revision") {
		return hostingRevisionInput{}, false
	}
	d.revision = int(revision)
	return d, opaqueRequestID.MatchString(d.id) && (d.state == "agreed" || d.state == "cancelled" || d.state == "disputed")
}

// hostingRevisionReady keeps recording a cancellation or dispute available
// while agreement capture is off. Stating agreed coverage needs both gates.
func (s *Foundation) hostingRevisionReady(ctx context.Context, state string) bool {
	if state == "agreed" {
		return s.hostingRecordingReady(ctx)
	}
	return s.hostingCoverageReady(ctx)
}

func (b *browser) submitHostingRevision(w http.ResponseWriter, r *http.Request) {
	b.submitHostingForm(w, r, b.foundation.hostingCoverageReady, func(ctx context.Context, p Principal, project string, check func(context.Context, pgx.Tx) bool) error {
		input, valid := parseHostingRevision(r)
		if !valid {
			return errHostingForm
		}
		return b.foundation.reviseHostingPeriod(ctx, p, project, input, check)
	})
}

func (s *Foundation) reviseHostingPeriod(ctx context.Context, p Principal, project string, input hostingRevisionInput, check func(context.Context, pgx.Tx) bool) error {
	return s.writeHostingPeriod(ctx, p, func(ctx context.Context, tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `SELECT public.portal_revise_hosting_period($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9)`,
			project, p.issuer, p.subject, p.membershipIncarnation, input.id, input.revision, input.state, input.start, input.end)
	}, func(ctx context.Context, tx pgx.Tx) bool {
		return s.hostingRevisionReady(ctx, input.state) && check(ctx, tx)
	})
}

var errHostingForm = errors.New("invalid hosting period form")
