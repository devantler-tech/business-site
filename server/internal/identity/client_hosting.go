package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// clientHostingPeriods bounds the current and coming periods a customer sees.
const clientHostingPeriods = 12

// clientHostingPeriod is one recorded period as the customer agreed to it.
type clientHostingPeriod struct {
	State, Scope     string
	StartsAt, EndsAt time.Time
}

// clientHosting is what a customer reads about their own project's hosting.
type clientHosting struct {
	Periods []clientHostingPeriod
	Tasks   []includedTaskRow
	More    bool
}

// readClientHosting returns nil when nothing is recorded. The release checks may
// wait, so they come before the reads, which check the membership themselves.
// The last access check then follows without waiting on a release check.
func (s *Foundation) readClientHosting(ctx context.Context, p Principal, project string, tasks bool) (*clientHosting, error) {
	client, err := s.requestClient(ctx, p)
	if err != nil || p.membershipIncarnation == "" || !s.hostingCoverageReady(ctx) || (tasks && !s.includedTasksReady(ctx)) {
		return nil, ErrDenied
	}
	var hosting clientHosting
	hosting.Periods, err = storedRows(ctx, s.pool, pgx.RowToStructByPos[clientHostingPeriod],
		`SELECT state,scope,starts_at,ends_at FROM public.portal_client_hosting_periods($1,$2,$3,$4::uuid,$5)`,
		project, p.issuer, p.subject, p.membershipIncarnation, clientHostingPeriods)
	if err != nil {
		return nil, err
	}
	if tasks {
		hosting.Tasks, err = storedRows(ctx, s.pool, scanClientTask,
			`SELECT kind,task,state,recorded_at,revoked_at FROM public.portal_client_maintenance_authorizations($1,$2,$3,$4::uuid,$5)`,
			project, p.issuer, p.subject, p.membershipIncarnation, includedTasksListed+1)
		if err != nil {
			return nil, err
		}
		if hosting.More = len(hosting.Tasks) > includedTasksListed; hosting.More {
			hosting.Tasks = hosting.Tasks[:includedTasksListed]
		}
	}
	current, role, err := s.membership(ctx, p)
	if err != nil || role != "client" || current != client || !time.Now().Before(p.expires) {
		return nil, ErrDenied
	}
	if len(hosting.Periods)+len(hosting.Tasks) == 0 {
		return nil, nil
	}
	return &hosting, nil
}

func scanClientTask(row pgx.CollectableRow) (d includedTaskRow, err error) {
	err = row.Scan(&d.Kind, &d.Task, &d.State, &d.Recorded, &d.Revoked)
	return d, err
}

// storedRows reads a complete bounded list, and hides why a read failed.
func storedRows[T any](ctx context.Context, pool *pgxpool.Pool, scan pgx.RowToFunc[T], query string, args ...any) ([]T, error) {
	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return nil, errTriageStorage
	}
	result, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, errTriageStorage
	}
	return result, nil
}

// KindLabel names an included task's kind for the customer in the page's language.
func (p requestPageData) KindLabel(kind string) string { return includedTaskKindLabel(kind, p.Lang) }
