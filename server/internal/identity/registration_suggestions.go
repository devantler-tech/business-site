package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) applicationChoices(ctx context.Context) bool {
	if s == nil || s.flags == nil {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-application-suggestions", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && s.internalRegistrationReady(ctx) && ctx.Err() == nil
}

func (s *Foundation) servesSuggestions(ctx context.Context, client string) bool {
	return s.suggestionsReady(ctx) && (client != operatorWorkspace || s.applicationChoices(ctx))
}

// An unchanged file cannot restore a choice paused by silence or two changes undone.
// The identity check is the same one used for refreshing the display title.
func (s *Foundation) applyApplicationChoices(ctx context.Context, op, client Principal, a internalApplication) error {
	if !s.applicationChoices(ctx) {
		return nil
	}
	state, err := s.readInternalRegistration(ctx, a)
	if err != nil {
		return err
	}
	if state.Closed || state.Changed || !state.TakenOver || state.Repository != a.Repository || !projectRepositoryName.MatchString(a.Repository) {
		return nil
	}
	review, err := s.beginProjectProgress(ctx, op, state.Request)
	if err != nil {
		return err
	}
	defer review.close()
	var allowed bool
	err = review.tx.QueryRow(review.ctx, `SELECT public.portal_suggestion_registration($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10)`,
		state.Request, op.issuer, op.subject, op.membershipIncarnation, a.submissionKey("request"), a.submissionKey("offer"), a.submissionKey("share"), a.submissionKey("takeover"), a.Repository, a.Product).Scan(&allowed)
	if err != nil {
		return errTriageStorage
	}
	if !allowed {
		return nil
	}
	if err = saveApplicationChoices(review.ctx, review.tx, state.Request, op.membershipIncarnation, client.membershipIncarnation, a); err != nil {
		return err
	}
	return s.finishWorkResponse(review.ctx, op, review.tx, s.applicationChoices, time.Time{}, review.viewer.Client, nil)
}

func saveApplicationChoices(ctx context.Context, tx pgx.Tx, id, op, member string, a internalApplication) error {
	state := "disable"
	var minor int64
	if a.Suggestions.Enabled {
		addon, ok := findAddon(a.Pace)
		if !ok || !isPaceAddon(orderAddon{ID: a.Pace}) {
			return errRegistrationWaits
		}
		state = "enable"
		minor = addon.Price * 100
	}
	var same bool
	err := tx.QueryRow(ctx, `SELECT (source_repository,state,source_pace,source_automatic) = ($2,$3,$4,$5)
 FROM portal_suggestion_events WHERE project=$1 AND source_repository IS NOT NULL ORDER BY seq DESC LIMIT 1`,
		id, a.Repository, state, a.Pace, a.Suggestions.Automatic).Scan(&same)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return errTriageStorage
	}
	if same {
		return nil
	}
	if err := withdrawProjectSuggestion(ctx, tx, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events
 (project,client_id,state,member,source_repository,source_operator,source_pace,source_minor,source_automatic)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, operatorWorkspace, state, member, a.Repository, op, a.Pace, minor, a.Suggestions.Automatic)
	if err != nil {
		return errTriageStorage
	}
	if !a.Suggestions.Automatic {
		return nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,state,member,language,wording)
 VALUES($1,$2,'auto-on',$3,'en',$4)`, id, operatorWorkspace, member, ".github/devantler-tech.yaml: suggestions.enabled=true, goLive=automatic, pace="+a.Pace); err != nil {
		return errTriageStorage
	}
	return nil
}

// Hold company notices while the file reader is off. Customer mail keeps
// the ordinary outbox checks. A flag change during lookup stops the batch.
func (s *Foundation) guardApplicationMail(q *requestMailQueue, applications bool) {
	if !applications {
		if q.hold != "" {
			q.hold += " OR "
		}
		q.hold += "r.client_id='devantler-tech'"
	}
	q.ready = func(ctx context.Context) bool {
		return s.suggestionsReady(ctx) && applications == s.applicationChoices(ctx)
	}
}
