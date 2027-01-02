package identity

// cspell:words fortryd ændringen bevar senere ændringer ændring undos

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) automaticReady(ctx context.Context) bool {
	if !s.suggestionsReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-pace-automatic", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && s.ready(ctx) && ctx.Err() == nil
}

func automaticChoice(ctx context.Context, tx pgx.Tx, project, member string, o suggestionOrder, action, details string) error {
	if action == "ask" {
		if _, err := tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,state,member) VALUES($1,$2,'auto-off',$3)`, project, o.client, member); err != nil {
			return errTriageStorage
		}
		return nil
	}
	lang, hash, found := strings.Cut(details, ":")
	if !found || (lang != "en" && lang != "da") || hash != workProofDigest(automaticWording(lang)) {
		return errAnswerInvalid
	}
	if !o.enabled || !o.paid || o.automatic {
		return errAnswerOutdated
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,state,member,language,wording)
 VALUES($1,$2,'auto-on',$3,$4,$5)`, project, o.client, member, lang, automaticWording(lang)); err != nil {
		return errTriageStorage
	}
	return nil
}

// A payment interruption suspends work without changing a saved choice.
// Use the last setting to count undos even when the project cannot run.
const lastSuggestionSetting = `SELECT seq FROM portal_suggestion_events
 WHERE project=$1 AND client_id=$2 AND feature IS NULL ORDER BY seq DESC LIMIT 1`

// An agent reverses only this change. A portal cannot restore a whole old
// deployment without losing newer work. The original delivery stays final.
func requestUndo(ctx context.Context, tx pgx.Tx, project, member string, o suggestionOrder, raw string) error {
	event, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || event <= 0 {
		return errAnswerInvalid
	}
	var feature, head string
	var preview suggestionPreview
	err = tx.QueryRow(ctx, `SELECT e.feature,e.live_head,e.preview FROM portal_suggestion_events e
 WHERE (e.project,e.client_id,e.state,e.work_event)=($1,$2,'live',$3) AND e.automatic
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events u WHERE u.reverses=e.work_event)`,
		project, o.client, event).Scan(&feature, &head, &preview)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAnswerOutdated
	}
	if err != nil {
		return errTriageStorage
	}
	request := projectRequest{Key: secret(), ProjectOrder: o.id, Product: o.product, lang: o.lang, Title: "Undo this change",
		Brief: "Undo only this change. Keep later changes. " + preview.EN.What}
	if o.lang == "da" {
		request.Title = "Fortryd ændringen"
		request.Brief = "Fortryd kun denne ændring. Bevar senere ændringer. " + preview.DA.What
	}
	request.Brief += "\n" + preview.Reference + "\n" + head
	if !validRequestText(request.Brief, 1200, true) {
		return errAnswerInvalid
	}
	if err := checkPaceRequestLimit(ctx, tx, o.client, request.Key, true); err != nil {
		return err
	}
	saved, err := saveRequest(ctx, tx, o.client, request)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state,member,reverses,undo_request,url)
 SELECT project,client_id,feature,'undo',$3,work_event,$4,$4 FROM portal_suggestion_events WHERE feature=$1 AND work_event=$2`,
		feature, event, member, saved.ID)
	if err != nil {
		return errTriageStorage
	}
	// Two consecutive publications under this opt-in have now both been undone.
	_, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,state)
 SELECT $1,$2,'auto-stopped' FROM (
   SELECT e.work_event FROM portal_suggestion_events e WHERE e.project=$1 AND e.state='live' AND e.automatic
     AND e.consent=(`+lastSuggestionSetting+`) ORDER BY e.seq DESC LIMIT 2
 ) recent JOIN portal_suggestion_events u ON u.reverses=recent.work_event HAVING count(*)=2`, project, o.client)
	if err != nil {
		return errTriageStorage
	}
	return nil
}
