package identity

// cspell:words forslaget juster

import (
	"context"
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) suggestionsReady(ctx context.Context) bool {
	if s == nil || s.flags == nil || s.workers == nil || len(s.workers.proof.key) != ed25519.PublicKeySize || s.workers.proof.check == nil {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-pace-suggestions", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.workReviewReady(ctx) && s.deliveryReady(ctx) && s.paceWorkEnabled(ctx) && s.ready(ctx) && ctx.Err() == nil
}

type suggestionOrder struct {
	id, client, product, lang         string
	repository, tier                  string
	declaredAuto                      bool
	paid, enabled, automatic, stopped bool
	hosted                            bool
	event                             int64
}

// The membership epoch matters even if the same person later comes back.
func readSuggestionOrder(ctx context.Context, db queryRower, project, client string) (suggestionOrder, error) {
	var o suggestionOrder
	err := db.QueryRow(ctx, `SELECT o.id,o.client_id,q.product,coalesce(q.language,'da'),
 public.portal_suggestion_paid(q.id,q.client_id), coalesce(choice.state='enable' AND NOT EXISTS (
 SELECT 1 FROM portal_suggestion_events pending WHERE pending.project=q.id AND pending.state='ready'
 AND pending.recorded_at<=statement_timestamp()-interval '720 hours'
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events newer WHERE newer.feature=pending.feature AND newer.seq>pending.seq))
 AND EXISTS (
 SELECT 1 FROM portal_memberships m WHERE (m.client_id,m.incarnation,m.role)=(o.client_id,choice.member,'client') AND NOT m.revoked),false),
 coalesce((SELECT max(e.seq) FROM portal_suggestion_events e WHERE e.project=q.id),0),
 public.portal_automatic_consent(q.id,q.client_id) IS NOT NULL,
 coalesce(declaration.source_repository,''),coalesce(declaration.source_pace,''),coalesce(declaration.source_automatic,false),
 coalesce((SELECT state='auto-stopped' FROM portal_suggestion_events e WHERE e.project=q.id AND e.feature IS NULL ORDER BY seq DESC LIMIT 1),false),
 `+currentlyBilling+`
 FROM portal_orders o JOIN portal_requests q ON (q.id,q.client_id)=(o.request_id,o.client_id)
 LEFT JOIN LATERAL (SELECT source_repository,source_pace,source_automatic FROM portal_suggestion_events
    WHERE project=q.id AND source_repository IS NOT NULL ORDER BY seq DESC LIMIT 1) declaration ON true
 LEFT JOIN LATERAL (SELECT state,member FROM portal_suggestion_events e WHERE e.project=q.id AND e.state IN ('enable','disable')
 ORDER BY e.seq DESC LIMIT 1) choice ON true
 WHERE o.request_id=$1 AND ($2='' OR o.client_id=$2)
 AND NOT EXISTS (SELECT 1 FROM portal_project_archives a WHERE a.request_id=q.id)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_archives a WHERE a.workspace_id=q.client_id)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=q.client_id AND s.closed_at IS NOT NULL)`, project, client).Scan(&o.id, &o.client, &o.product, &o.lang, &o.paid, &o.enabled, &o.event, &o.automatic, &o.repository, &o.tier, &o.declaredAuto, &o.stopped, &o.hosted)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, errAnswerOutdated
	}
	if err != nil {
		return o, errTriageStorage
	}
	return o, nil
}

func (s *Foundation) readSuggestions(ctx context.Context, p Principal, project string) (suggestionPanel, error) {
	return s.suggestionsAt(ctx, p, project, 0)
}

func (s *Foundation) suggestionsAt(ctx context.Context, p Principal, project string, focus int64) (suggestionPanel, error) {
	var panel suggestionPanel
	if !s.suggestionsReady(ctx) {
		return panel, nil
	}
	client, role, err := s.membership(ctx, p)
	if err != nil || p.membershipIncarnation == "" {
		return panel, ErrDenied
	}
	switch role {
	case "operator":
		if !s.triageReady(ctx) || !s.companyOperatorAllowed(p) {
			return panel, nil
		}
		client = ""
	case "client":
		panel.Owner = true
	default:
		return panel, ErrDenied
	}
	o, err := readSuggestionOrder(ctx, s.pool, project, client)
	if errors.Is(err, errAnswerOutdated) {
		return suggestionPanel{}, nil
	}
	if err != nil {
		return panel, err
	}
	panel.Paid, panel.Enabled, panel.Event = o.paid, o.enabled, o.event
	panel.CanUndo = panel.Owner && o.hosted
	panel.AutoAvailable = s.automaticReady(ctx)
	panel.Automatic = panel.AutoAvailable && o.enabled && o.automatic
	panel.AutoStopped = o.stopped
	if o.repository != "" {
		if !s.applicationChoices(ctx) || o.client != operatorWorkspace || !projectRepositoryName.MatchString(o.repository) {
			return suggestionPanel{}, nil
		}
		panel.SourceRepository, panel.SourcePace = o.repository, o.tier
		panel.Automatic = panel.AutoAvailable && o.enabled && o.declaredAuto && !o.stopped
	}
	// A paused grant can resume. Keep it visible and revocable without
	// treating it as permission for work or asking for a second approval.
	panel.AutoPaused = !panel.AutoAvailable && o.enabled && o.automatic
	if o.enabled && !o.paid {
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_suggestion_events e
 JOIN portal_memberships m ON (m.incarnation,m.client_id,m.role)=(e.member,e.client_id,'client') AND NOT m.revoked
 WHERE e.state='auto-on' AND e.seq=(`+lastSuggestionSetting+`))`, project, o.client).Scan(&panel.AutoPaused)
		if err != nil {
			return suggestionPanel{}, errTriageStorage
		}
	}
	if o.event == 0 {
		return panel, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT CASE WHEN x.state='ready' AND x.recorded_at<=statement_timestamp()-interval '720 hours'
 OR x.state IN ('build','ready','accepted') AND NOT $5 THEN 'withdrawn' WHEN x.state='ready' AND public.portal_automatic_allowed(x.feature) THEN 'automatic'
 ELSE x.state END,x.recorded_at,coalesce(r.preview,'{}'::jsonb),x.reason,x.url,coalesce(x.work_event,0),x.automatic
 FROM (SELECT DISTINCT ON (feature) * FROM portal_suggestion_events
 WHERE project=$1 AND client_id=$2 AND feature IS NOT NULL AND seq<=$3 ORDER BY feature,seq DESC) x
 LEFT JOIN portal_suggestion_events r ON r.feature=x.feature AND r.state='ready'
 ORDER BY (x.state='live' AND x.automatic AND x.work_event=$4) DESC,x.seq DESC LIMIT 100`, project, o.client, o.event, focus, o.hosted)
	if err != nil {
		return panel, errTriageStorage
	}
	panel.Focus = focus
	panel.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[suggestionView])
	if err != nil {
		return suggestionPanel{}, errTriageStorage
	}
	if !s.suggestionsReady(ctx) {
		return suggestionPanel{}, ErrDenied
	}
	return panel, nil
}

func (s *Foundation) answerSuggestion(ctx context.Context, p Principal, project string, event int64, action, details string, check workResponseCheck) error {
	if !s.suggestionsReady(ctx) || p.membershipIncarnation == "" || !validSuggestionAnswer(projectFeedback{Answer: projectFeedbackAnswer(action), Details: details}, event) {
		return ErrDenied
	}
	// Use the Pace change path for permission to start. Any current client
	// member can stop work, including after a plan or payment ends.
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return err
	}
	var tx pgx.Tx
	ready := s.suggestionsReady
	if action == "automatic" {
		ready = s.automaticReady
		if !ready(ctx) {
			return ErrDenied
		}
	}
	if action == "enable" || action == "automatic" {
		o, err := readSuggestionOrder(ctx, s.pool, project, client)
		if err != nil {
			return err
		}
		var order projectOrder
		tx, order, err = s.orderWrite(ctx, p, project, o.id, s.beginClientProposalWrite, true)
		if err != nil {
			return err
		}
		canChangePace := order.Collection == "invoice" && s.invoiceBillingReady(ctx) ||
			order.Collection == "card" && order.Subscribed && s.cardPaceReady(ctx)
		if order.CompanyTestCheckout || !canChangePace {
			rollbackProposalWrite(ctx, tx)
			return ErrDenied
		}
	} else {
		tx, client, err = s.beginServiceRequestAsViewer(ctx, p, project, s.suggestionsReady)
		if err != nil {
			return err
		}
	}
	defer rollbackProposalWrite(ctx, tx)
	o, err := readSuggestionOrder(ctx, tx, project, client)
	if err != nil {
		return err
	}
	if o.repository != "" {
		if !s.applicationChoices(ctx) {
			return ErrDenied
		}
		switch action {
		case "enable", "disable", "automatic", "ask":
			return ErrDenied
		}
		ready = func(ctx context.Context) bool { return s.servesSuggestions(ctx, o.client) }
	}
	if o.event != event {
		return errAnswerOutdated
	}
	switch action {
	case "ask", "automatic":
		err = automaticChoice(ctx, tx, project, p.membershipIncarnation, o, action, details)
	case "undo":
		err = requestUndo(ctx, tx, project, p.membershipIncarnation, o, details)
	default:
		err = saveSuggestionChoice(ctx, tx, project, p.membershipIncarnation, o, action, details)
	}
	if err != nil {
		return err
	}
	return s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, client, check)
}

func saveSuggestionChoice(ctx context.Context, tx pgx.Tx, project, member string, o suggestionOrder, action, details string) error {
	if action == "enable" || action == "disable" {
		if action == "enable" && (!o.paid || o.enabled) {
			return errAnswerOutdated
		}
		if action == "enable" {
			if err := withdrawProjectSuggestion(ctx, tx, project); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,state,member) VALUES ($1,$2,$3,$4)`, project, o.client, action, member)
		if err != nil {
			return errTriageStorage
		}
		return nil
	}
	var feature, idea string
	var preview suggestionPreview
	err := tx.QueryRow(ctx, `SELECT feature,idea,preview FROM portal_suggestion_events e WHERE project=$1 AND client_id=$2
 AND state='ready' AND recorded_at>clock_timestamp()-interval '720 hours'
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events newer WHERE newer.feature=e.feature AND newer.seq>e.seq)`, project, o.client).Scan(&feature, &idea, &preview)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAnswerOutdated
	}
	if err != nil {
		return errTriageStorage
	}
	state := "refused"
	switch action {
	case "accept":
		if !o.paid {
			return errAnswerOutdated
		}
		state = "accepted"
	case "change":
		if !o.paid {
			return errAnswerOutdated
		}
		if err := suggestionRequest(ctx, tx, o, details, preview); err != nil {
			return err
		}
		state = "changed"
	case "refuse":
	default:
		return errAnswerInvalid
	}
	_, err = tx.Exec(ctx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state,member,idea,reason)
 VALUES ($1,$2,$3,$4,$5,$6,$7)`, project, o.client, feature, state, member, idea, details)
	if err != nil {
		return errTriageStorage
	}
	return nil
}

func suggestionRequest(ctx context.Context, tx pgx.Tx, o suggestionOrder, details string, preview suggestionPreview) error {
	title := "Change the suggestion"
	if o.lang == "da" {
		title = "Juster forslaget"
	}
	request := projectRequest{Key: secret(), ProjectOrder: o.id, Product: o.product, Title: title, Brief: details, lang: o.lang}
	if err := checkPaceRequestLimit(ctx, tx, o.client, request.Key, true); err != nil {
		return err
	}
	change := preview.EN.What
	if o.lang == "da" {
		change = preview.DA.What
	}
	if validRequestText(change+"\n"+details, 1200, true) {
		request.Brief = change + "\n" + details
	}
	_, err := saveRequest(ctx, tx, o.client, request)
	return err
}
