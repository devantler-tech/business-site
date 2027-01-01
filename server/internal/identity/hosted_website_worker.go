package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/jackc/pgx/v5"
)

const websiteRunLock = 1869820540

// ownWebsite is asked only when no customer's website answered in a run. Without an answer from
// it either, the fault may be our own connection.
const ownWebsite = "https://devantler.tech/"

var errNoWebsiteAnswers = errors.New("no website answers, and neither does our own")

// RunHostedWebsiteChecks runs just after the five-minute marks. Every replica
// wakes up, so another can take over when a pod stops. The check never runs on a
// customer's page load or in the mail worker.
func (s *Foundation) RunHostedWebsiteChecks(ctx context.Context) {
	runEveryFiveMinutes(ctx, "portal: website checks did not finish", func(run context.Context) error {
		return s.checkHostedWebsites(run, websitecheck.Check)
	})
}

func runEveryFiveMinutes(ctx context.Context, warning string, check func(context.Context) error) {
	// The database decides what is due, and its clock can be a little behind this one.
	const every, after = 5 * time.Minute, 5 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(time.Now().Truncate(every).Add(every + after))):
		}
		run, cancel := context.WithTimeout(ctx, every-2*after)
		if err := check(run); err != nil && ctx.Err() == nil {
			slog.Warn(warning)
		}
		cancel()
	}
}

// Compare scheduled intervals even if two requests take different amounts
// of time. A slow first result must not hide a missed interval.
const websiteIntervalStart = `date_bin(interval '5 minutes',statement_timestamp(),timestamptz 'epoch')`

// Take one snapshot of the due revisions. A second replica or restart in
// the same interval cannot count one failure twice. A correction during a
// run waits for the next run. Check the revision again before each request.
const dueWebsites = `SELECT request_id,revision::text FROM portal_hosted_websites
 WHERE checked_at IS NULL OR checked_at<` + websiteIntervalStart + `
 ORDER BY checked_at NULLS FIRST,request_id`

type websiteTarget struct {
	Request, Revision string
}

// websiteFailure waits for the end of the run, which shows if it counts against the website.
type websiteFailure struct {
	websiteTarget
	down, previousFailure bool
}

func (s *Foundation) checkHostedWebsites(ctx context.Context, check func(context.Context, string) websitecheck.Result) error {
	if s.operatorMail.Load() == nil || s.sender() == nil || !s.websiteReady(ctx) {
		return nil
	}
	return s.withRunLock(ctx, websiteRunLock, func(conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, dueWebsites)
		if err != nil {
			return errTriageStorage
		}
		targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[websiteTarget])
		if err != nil {
			return errTriageStorage
		}
		var failures []websiteFailure
		answered := false
		for _, site := range targets {
			if !s.websiteReady(ctx) {
				return ctx.Err()
			}
			var address string
			var down, previousFailure bool
			err := conn.QueryRow(ctx, `SELECT w.address,w.down,
 w.result='failed' AND w.checked_at>=`+websiteIntervalStart+`-interval '5 minutes'
 FROM portal_hosted_websites w JOIN portal_orders o USING(request_id,client_id)
 WHERE w.request_id=$1 AND w.revision=$2::uuid AND `+liveHostedProject, site.Request, site.Revision).Scan(&address, &down, &previousFailure)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return errTriageStorage
			}
			result := check(ctx, address)
			if !s.websiteReady(ctx) {
				return ctx.Err()
			}
			if result == websitecheck.Failed {
				failures = append(failures, websiteFailure{site, down, previousFailure})
				continue
			}
			answered = answered || result == websitecheck.Answered
			if err := site.record(ctx, conn, result, down, previousFailure); err != nil {
				return err
			}
		}
		if len(failures) == 0 {
			return nil
		}
		result := websitecheck.Failed
		if !answered && check(ctx, ownWebsite) != websitecheck.Answered {
			result = websitecheck.Unchecked
		}
		if !s.websiteReady(ctx) {
			return ctx.Err()
		}
		for _, site := range failures {
			if err := site.record(ctx, conn, result, site.down, site.previousFailure); err != nil {
				return err
			}
		}
		if result == websitecheck.Unchecked {
			return errNoWebsiteAnswers // The log says so, because the pages only say "Not checked".
		}
		return nil
	})
}

// Missing a check interrupts an unconfirmed pair. Once an incident is open,
// only an answer closes it. Keep the time of the first failure throughout.
func (site websiteTarget) record(ctx context.Context, conn *pgx.Conn, result websitecheck.Result, down, previousFailure bool) error {
	notice := ""
	switch result {
	case websitecheck.Failed:
		if !down && previousFailure {
			down, notice = true, "website-down"
		}
	case websitecheck.Answered:
		if down {
			down, notice = false, "website-up"
		}
	default:
		result = websitecheck.Unchecked
	}
	// Recheck the order and address revision. A late reply cannot describe
	// a replacement. The notice and the transition commit together.
	_, err := conn.Exec(ctx, `WITH saved AS (
 UPDATE portal_hosted_websites w SET checked_at=statement_timestamp(),result=$3,down=$4,
  failed_since=CASE WHEN $4 THEN w.failed_since WHEN $3='failed' THEN statement_timestamp() END,
  incident=w.incident+CASE WHEN $5='website-down' THEN 1 ELSE 0 END
 FROM portal_orders o WHERE (w.request_id,w.client_id)=(o.request_id,o.client_id)
 AND w.request_id=$1 AND w.revision=$2::uuid AND `+liveHostedProject+`
 RETURNING w.request_id,w.incident)
 INSERT INTO portal_operator_mails(kind,request_id,version)
 SELECT $5,request_id,incident FROM saved WHERE $5<>''`, site.Request, site.Revision, result, down, notice)
	if err != nil {
		return errTriageStorage
	}
	return nil
}
