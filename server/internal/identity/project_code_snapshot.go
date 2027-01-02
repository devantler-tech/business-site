package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const snapshotRunLock = 1869820541

// snapshotExporter names the revisions a customer is owed, and packs them later.
type snapshotExporter interface {
	SelectWork(ctx context.Context, repository string, paid []string, pulls []int) (projectcode.Selection, error)
	ExportSelection(ctx context.Context, repository string, selection projectcode.Selection) ([]byte, []string, bool, error)
}

func (s *Foundation) codeSnapshotsReady(ctx context.Context) bool {
	if !s.projectCodeReady(ctx) || !s.collectionEnabled(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-project-snapshot", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// RunCodeSnapshots records what customers are owed soon after paid work stops. Every
// replica wakes up, so another can take over when a pod stops.
func (s *Foundation) RunCodeSnapshots(ctx context.Context, every time.Duration) {
	for {
		run, cancel := context.WithTimeout(ctx, every)
		if err := s.recordCodeSnapshots(run); err != nil && ctx.Err() == nil {
			slog.Warn("portal: the code of a stopped project could not be recorded")
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// owedCode lists the stopped projects whose code a customer can still collect, as owed.
// Any member's own view of the project decides what is owed, as in collectionOwed. A project
// whose hosting still runs has no final revision yet.
const owedCode = stoppedCode + ` AND since.at>statement_timestamp()-interval '30 days')`

// stoppedCode starts owedCode without the 30 days. End it with a closing parenthesis.
const stoppedCode = `WITH ` + projectHosting + `, owed AS (
 SELECT DISTINCT q.request,q.client,a.repository,handover.state,since.at AS since,since.at+interval '30 days' AS until,a.paid,a.pulls
 FROM (SELECT DISTINCT request_id AS request,client_id AS client FROM portal_orders) q
 CROSS JOIN LATERAL (SELECT issuer,subject,incarnation FROM portal_memberships
   WHERE client_id=q.client AND role='client' AND NOT revoked LIMIT 1) m
 CROSS JOIN LATERAL public.portal_project_collection(q.request,q.client,m.issuer,m.subject,m.incarnation,false) a` + movedHosting + `
 WHERE since.at<=statement_timestamp()
 AND NOT EXISTS (SELECT 1 FROM hosting h WHERE (h.request_id,h.client_id)=(q.request,q.client) AND h.monthly_minor>0 AND h.ends_at IS NULL)`

// recordedCode is true when the revisions for the row o of owedCode are recorded.
const recordedCode = `EXISTS (SELECT 1 FROM portal_code_snapshots n
 WHERE (n.request_id,n.client_id,n.repository,n.collect_until,n.paid,n.pulls)=(o.request,o.client,o.repository,o.until,o.paid,o.pulls))`

const dueSnapshots = owedCode + ` SELECT o.request,o.client,o.repository,o.until,o.paid,o.pulls FROM owed o
 WHERE o.repository IS NOT NULL AND NOT ` + recordedCode

type snapshotTarget struct {
	Request, Client, Repository string
	Until                       time.Time
	Paid                        []string
	Pulls                       []int
}

// recordCodeSnapshots goes on with the next project after a failure. The next run tries again.
// The random order keeps projects that fail each time from using up every run before the others.
func (s *Foundation) recordCodeSnapshots(ctx context.Context) error {
	exporter, ok := s.code.(snapshotExporter)
	if !ok || !s.codeSnapshotsReady(ctx) {
		return nil
	}
	return s.withRunLock(ctx, snapshotRunLock, func(conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, dueSnapshots+" ORDER BY random()")
		if err != nil {
			return errTriageStorage
		}
		targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[snapshotTarget])
		if err != nil {
			return errTriageStorage
		}
		var failed error
		for _, project := range targets {
			if !s.codeSnapshotsReady(ctx) {
				return ctx.Err()
			}
			selection, err := exporter.SelectWork(ctx, project.Repository, project.Paid, project.Pulls)
			if err == nil {
				err = project.record(ctx, conn, selection)
			}
			failed = errors.Join(failed, err)
		}
		return failed
	})
}

// No lock is held while GitHub is read. The project must therefore still be owed exactly
// this work when the answer is stored.
func (project snapshotTarget) record(ctx context.Context, conn *pgx.Conn, selection projectcode.Selection) error {
	revisions, purposes, reviewed := []string{}, []string{}, []bool{}
	for _, work := range selection.Work {
		revisions, purposes, reviewed = append(revisions, work.Revision), append(purposes, work.Purpose), append(reviewed, work.Review)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO portal_code_snapshots
 (request_id,client_id,repository,collect_until,paid,pulls,revision,work_revisions,work_purposes,work_reviewed,work_omitted)
 SELECT due.*,$7::text,$8::text[],$9::text[],$10::boolean[],$11::boolean FROM (`+dueSnapshots+`) due
 WHERE (due.request,due.client,due.repository,due.until,due.paid,due.pulls)=($1,$2,$3,$4,$5,$6::integer[])
 ON CONFLICT DO NOTHING`, project.Request, project.Client, project.Repository, project.Until, project.Paid, project.Pulls,
		selection.Revision, revisions, purposes, reviewed, selection.Omitted); err != nil {
		return errTriageStorage
	}
	return nil
}

// readCodeSnapshot gives the recorded revisions for exactly what the customer is owed now,
// or nil when nothing is recorded yet.
func readCodeSnapshot(ctx context.Context, tx pgx.Tx, client, id string, owed codeSelection, until *time.Time) (*projectcode.Selection, error) {
	var recorded projectcode.Selection
	var revisions, purposes []string
	var reviewed []bool
	err := tx.QueryRow(ctx, `SELECT revision,work_revisions,work_purposes,work_reviewed,work_omitted FROM portal_code_snapshots
 WHERE (request_id,client_id,repository,collect_until,paid,pulls)=($1,$2,$3,$4,$5,$6::integer[])`,
		id, client, owed.repository, until, owed.paid, owed.pulls).Scan(&recorded.Revision, &revisions, &purposes, &reviewed, &recorded.Omitted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	for i, revision := range revisions {
		recorded.Work = append(recorded.Work, projectcode.Work{Revision: revision, Purpose: purposes[i], Review: reviewed[i]})
	}
	return &recorded, nil
}
