package identity

// cspell:words Find forbedring aftalte rammer forslag pris

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// A worker that exhausted the ordinary queue can leave one discovery
// request for independent review. The review never gives a worker a lease.
// The first lease pays for discovery as well as implementation and checks.
// A customer whose share is used up keeps their place, so read every choice.
const nextSuggestion = `WITH choices AS (
 SELECT DISTINCT ON (project) * FROM portal_suggestion_events WHERE state IN ('enable','disable') ORDER BY project,seq DESC
)
SELECT c.project,c.client_id FROM choices c
WHERE c.state='enable' AND public.portal_suggestion_enabled(c.project,c.client_id)
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.project=c.project
    AND e.state IN ('build','ready','accepted') AND NOT EXISTS (
      SELECT 1 FROM portal_suggestion_events done WHERE done.feature=e.feature AND done.seq>e.seq))
 AND NOT (SELECT count(*)=2 AND bool_and(state='refused') AND
    max(recorded_at)>=date_trunc('month',statement_timestamp() AT TIME ZONE 'Europe/Copenhagen') AT TIME ZONE 'Europe/Copenhagen'
    FROM (SELECT e.state,e.recorded_at FROM portal_suggestion_events e WHERE e.project=c.project
      AND e.state IN ('refused','accepted','changed') ORDER BY e.seq DESC LIMIT 2) decisions)
 ORDER BY c.client_id='devantler-tech',(SELECT max(recorded_at) FROM portal_suggestion_events b WHERE b.project=c.project AND b.state='build') NULLS FIRST,c.seq`

func (c workCall) queueSuggestion(ctx context.Context, tx pgx.Tx, applications bool) error {
	// A workspace close locks its projects in order. Never follow the
	// sorted expiry sweep by locking an arbitrary earlier project.
	if swept, err := withdrawSuggestions(ctx, tx, applications); err != nil || swept {
		return err
	}
	rows, err := tx.Query(ctx, nextSuggestion)
	if err != nil {
		return errTriageStorage
	}
	type candidate struct{ Project, Client string }
	candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return errTriageStorage
	}
	for _, candidate := range candidates {
		if !c.servesSuggestions(ctx, candidate.Client) {
			continue
		}
		trial, err := tx.Begin(ctx)
		if err != nil {
			return errTriageStorage
		}
		created, err := startSuggestion(ctx, trial, candidate.Project, candidate.Client)
		if err != nil {
			return err
		}
		if created {
			if !c.servesSuggestions(ctx, candidate.Client) {
				return workStopped
			}
			if trial.Commit(ctx) != nil {
				return errTriageStorage
			}
			return nil
		}
		if trial.Rollback(ctx) != nil {
			return errTriageStorage
		}
	}
	return nil
}

func startSuggestion(ctx context.Context, tx pgx.Tx, project, client string) (bool, error) {
	if err := lockProposalRequest(ctx, tx, project); err != nil {
		return false, err
	}
	// A parallel claim may already have used this choice.
	var current bool
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+nextSuggestion+`) x WHERE x.project=$1 AND x.client_id=$2),
 revision FROM portal_work_queue_revision WHERE singleton`, project, client).Scan(&current, &revision); err != nil {
		return false, errTriageStorage
	}
	if !current {
		return false, nil
	}
	o, err := readSuggestionOrder(ctx, tx, project, client)
	if err != nil {
		return false, err
	}
	if !o.paid || !o.enabled {
		return false, nil
	}
	d := projectRequest{Key: secret(), ProjectOrder: o.id, Product: o.product, lang: o.lang, Title: "Pace suggestion",
		Brief: "Find one improvement within the agreed scope. Keep the same price."}
	if o.lang == "da" {
		d.Title = "Forslag med Pace"
		d.Brief = "Find en forbedring inden for de aftalte rammer. Behold samme pris."
	}
	if err := checkPaceRequestLimit(ctx, tx, client, d.Key, true); err != nil {
		if errors.Is(err, errPaceRequestLimit) {
			return false, nil
		}
		return false, err
	}
	saved, err := saveRequest(ctx, tx, client, d)
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state) VALUES($1,$2,$3,'build')`, project, client, saved.ID); err != nil {
		return false, errTriageStorage
	}
	var enough bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(public.portal_suggestion_window($1,clock_timestamp())>clock_timestamp()+interval '1 second',false)`, saved.ID).Scan(&enough); err != nil {
		return false, errTriageStorage
	}
	if !enough {
		return false, nil
	}
	// A pause or a change to the paying order can commit during discovery.
	// Use the queue's final revision check before keeping the new request.
	if err := tx.QueryRow(ctx, "SELECT public.portal_lock_work_queue_revision($1)", revision).Scan(&current); err != nil {
		return false, errTriageStorage
	}
	if !current {
		return false, workStale
	}
	return true, nil
}

// A restored, closed project must not block other customers' notices.
const suggestionProjectOpen = `NOT EXISTS (SELECT 1 FROM portal_project_archives a WHERE a.request_id=e.project)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_archives a WHERE a.workspace_id=e.client_id)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=e.client_id AND s.closed_at IS NOT NULL)`

// The same lock orders a reply, withdrawal and explicit opt-in. Time on
// its own can close an unanswered preview, never approve one.
func withdrawSuggestions(ctx context.Context, tx pgx.Tx, applications bool) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT e.project FROM portal_suggestion_events e WHERE state='ready' AND `+suggestionProjectOpen+`
 AND ($1 OR e.client_id<>'devantler-tech') AND recorded_at<=statement_timestamp()-interval '720 hours' AND NOT EXISTS
 (SELECT 1 FROM portal_suggestion_events x WHERE x.feature=e.feature AND x.seq>e.seq)
 ORDER BY project LIMIT 20`, applications)
	if err != nil {
		return false, errTriageStorage
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, errTriageStorage
	}
	for _, id := range projects {
		if err := lockProposalRequest(ctx, tx, id); err != nil {
			return false, err
		}
		if err := withdrawProjectSuggestion(ctx, tx, id); err != nil {
			return false, err
		}
	}
	return len(projects) > 0, nil
}

// The project lock also protects a fresh opt-in before the next sweep.
func withdrawProjectSuggestion(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `WITH expired AS (
 INSERT INTO portal_suggestion_events(project,client_id,feature,state)
 SELECT project,client_id,feature,'withdrawn' FROM portal_suggestion_events e WHERE project=$1 AND state='ready' AND `+suggestionProjectOpen+`
 AND recorded_at<=clock_timestamp()-interval '720 hours'
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events x WHERE x.feature=e.feature AND x.seq>e.seq)
 RETURNING project,client_id)
 INSERT INTO portal_suggestion_events(project,client_id,state) SELECT project,client_id,'disable' FROM expired`, id)
	if err != nil {
		return errTriageStorage
	}
	return nil
}

func attachSuggestion(ctx context.Context, db queryRower, l *workLease, answers bool) error {
	var task suggestionTask
	var enabled bool
	var preview suggestionPreview
	err := db.QueryRow(ctx, `SELECT x.project,x.state='accepted',x.state='ready' AND public.portal_automatic_allowed(x.feature),coalesce(shown.preview,'{}'::jsonb),`+requestDisplayBrief+`,
 ARRAY(SELECT 'request: '||left(`+requestCurrentTitle+`||': '||`+requestCurrentBrief+`,400) FROM portal_requests q`+requestLatestRevision+`
 WHERE q.project_order_id=o.id AND q.client_id=x.client_id
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.feature=q.id)
 ORDER BY q.submitted_at DESC LIMIT 5) ||
 ARRAY(SELECT 'answer: '||left(a.question||' '||a.answer,400) FROM public.portal_question_history() a
 JOIN portal_requests prior ON (a.request_id,a.client_id)=(prior.id,prior.client_id)
 WHERE $3 AND a.state='answered' AND a.client_id=x.client_id AND (prior.id=x.project OR prior.project_order_id=o.id)
 ORDER BY a.event DESC LIMIT 5)
 FROM (SELECT * FROM portal_suggestion_events WHERE feature=$1 AND client_id=$2 ORDER BY seq DESC LIMIT 1) x
 JOIN portal_requests q ON (x.project,x.client_id)=(q.id,q.client_id)`+requestApplicationDetails+requestLatestRevision+`
 JOIN portal_orders o ON (o.request_id,o.client_id)=(x.project,x.client_id)
 LEFT JOIN portal_suggestion_events shown ON shown.feature=x.feature AND shown.state='ready'`, l.Request, l.Client, answers).
		Scan(&task.Project, &enabled, &task.Automatic, &preview, &task.Goals, &task.History)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	task.Step = "build"
	if enabled || task.Automatic {
		l.SuggestionScope = preview.ScopeSHA256
		task.Step = "publish"
		task.Preview = preview.Fingerprint
		task.Reference = preview.Reference
	}
	l.Suggestion = &task
	return nil
}

func (s *Foundation) suggestionCurrent(ctx context.Context, db queryRower, l *workLease) bool {
	if l == nil || l.Suggestion == nil {
		return true
	}
	if !s.servesSuggestions(ctx, l.Client) || l.Class != workFeature || l.Suggestion.Automatic && !s.automaticReady(ctx) {
		return false
	}
	var current bool
	return db.QueryRow(ctx, `SELECT public.portal_suggestion_window($1,clock_timestamp()) IS NOT NULL`, l.Request).Scan(&current) == nil && current
}

func (c workCall) recordSuggestionPreview(ctx context.Context, tx pgx.Tx, lease *workLease, worker string, input workRelease, preview suggestionPreview) error {
	if lease == nil {
		return replayedSuggestionPreview(ctx, tx, input.Preview)
	}
	if lease.Suggestion == nil {
		return workLost
	}
	var event int64
	var consent *int64
	if preview.SafeForAutomatic && c.automaticReady(ctx) {
		if err := tx.QueryRow(ctx, "SELECT public.portal_automatic_consent($1,$2)", lease.Suggestion.Project, lease.Client).Scan(&consent); err != nil {
			return errTriageStorage
		}
	}
	err := tx.QueryRow(ctx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state,idea,preview,work_event,automatic,consent)
 SELECT $1,$2,$3,'ready',$4,$5,public.portal_suggestion_pause($6,$7,$8),$9::bigint IS NOT NULL,$9
 WHERE NOT EXISTS (SELECT 1 FROM portal_suggestion_events WHERE project=$1 AND state='refused' AND idea=$4)
 AND public.portal_suggestion_window($3,clock_timestamp()) IS NOT NULL RETURNING work_event`,
		lease.Suggestion.Project, lease.Client, lease.Request, preview.Idea, preview, worker, input.Fence, input.Key, consent).Scan(&event)
	if errors.Is(err, pgx.ErrNoRows) {
		return workStopped
	}
	if err != nil {
		return errTriageStorage
	}
	return enqueueWorkNotice(ctx, tx, lease.Suggestion.Project, event, "suggestion")
}

// The first release closed the lease, so a retry after a lost reply holds
// nothing. The checked release has already matched its worker, window and key.
// The signed preview was verified for that window when it was stored.
func replayedSuggestionPreview(ctx context.Context, tx pgx.Tx, raw string) error {
	var stored bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_suggestion_events
 WHERE state='ready' AND preview->>'Fingerprint'=$1)`, workProofDigest(raw)).Scan(&stored); err != nil {
		return errTriageStorage
	}
	if !stored {
		return workLost
	}
	return nil
}

func recordSuggestionLive(ctx context.Context, tx pgx.Tx, lease *workLease, event int64, proof verifiedWork) error {
	if !time.Now().Before(lease.Expires) {
		return workLost
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state,work_event,url,automatic,consent,preview,live_head)
 SELECT $1,$2,$3,'live',$4,$5,$6,r.consent,r.preview,$7 FROM portal_suggestion_events r
 WHERE r.feature=$3 AND r.state='ready' AND CASE WHEN $6 THEN public.portal_automatic_allowed($3)
 ELSE (SELECT state FROM portal_suggestion_events WHERE feature=$3 ORDER BY seq DESC LIMIT 1)='accepted' END`,
		lease.Suggestion.Project, lease.Client, lease.Request, event, proof.URL, lease.Suggestion.Automatic, proof.Head)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return workStopped
	}
	return nil
}
