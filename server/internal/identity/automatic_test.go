package identity

import (
	"errors"
	"strconv"
	"testing"
)

func TestAutomaticLeaseChoice(t *testing.T) {
	r, p := newSuggestion(t)
	ctx := t.Context()
	panel := suggestionState(t, r, p)
	choose := func(event int64, details string) error {
		return r.svc.answerSuggestion(ctx, p, proposalRequestID, event, "automatic", details, nil)
	}
	if panel.AutoAvailable || choose(0, panel.Consent("en")) == nil {
		t.Fatal("automatic publishing on by default")
	}
	suggestionChoice(t, r, p, 0, "enable", "")
	panel = suggestionState(t, r, p)
	if choose(panel.Event, panel.Consent("en")) == nil {
		t.Fatal("closed switch allowed automatic publishing")
	}
	setEligibilityFlags(t, r.browserFixture, automaticFlags())
	suggestionChoice(t, r, p, panel.Event, "disable", "")
	panel = suggestionState(t, r, p)
	if choose(panel.Event, panel.Consent("en")) == nil {
		t.Fatal("consent without suggestions")
	}
	suggestionChoice(t, r, p, panel.Event, "enable", "")
	panel = suggestionState(t, r, p)
	if choose(panel.Event, "en:"+workProofDigest("expired")) == nil {
		t.Fatal("wrong consent text")
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- choose(panel.Event, panel.Consent("en")) }()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("expected one winner: %v %v", a, b)
	}
	var count int
	if err := r.owner.QueryRow(ctx, `SELECT count(*) FROM portal_suggestion_events WHERE state='auto-on'
 AND member=$1 AND wording=$2 AND language='en' AND recorded_at IS NOT NULL`, p.membershipIncarnation, automaticWording("en")).Scan(&count); err != nil || count != 1 {
		t.Fatal("consent record", err, count)
	}
	panel = suggestionState(t, r, p)
	if !panel.Automatic {
		t.Fatal("lost valid choice")
	}
	if !errors.Is(choose(panel.Event, panel.Consent("en")), errAnswerOutdated) {
		t.Fatal("duplicate automatic consent")
	}
	if !errors.Is(r.svc.answerSuggestion(ctx, p, proposalRequestID, panel.Event-1, "ask", "", nil), errAnswerOutdated) {
		t.Fatal("stale automatic choice")
	}
	suggestionChoice(t, r, p, panel.Event, "disable", "")
	panel = suggestionState(t, r, p)
	if panel.Automatic || panel.Enabled {
		t.Fatal("disable left automatic publishing on")
	}
	suggestionChoice(t, r, p, panel.Event, "enable", "")
	if suggestionState(t, r, p).Automatic {
		t.Fatal("old consent came back")
	}
}

func TestAutomaticReviewAsksWithoutAssessment(t *testing.T) {
	r, p := newSuggestion(t)
	enableAutomatic(t, r, p)
	l := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, l, "menu"), admitted); err != nil {
		t.Fatal(err)
	}
	if item := suggestionState(t, r, p).Items[0]; item.State != "ready" || item.Automatic {
		t.Fatal("missing review took automatic route")
	}
	r.idle(t, "needs manual answer")
}

func TestAutomaticLeaseDeliveryEvidence(t *testing.T) {
	r, p := newSuggestion(t)
	enableAutomatic(t, r, p)
	automaticBuild(t, r, "intro")
	l := claimSuggestion(t, r, "publish")
	if !l.Suggestion.Automatic {
		t.Fatal("missing automatic release")
	}
	if err := r.svc.releaseWork(t.Context(), r.worker, deliveryReport(t, r.queueFixture, l), admitted); err != nil {
		t.Fatal("recording incomplete evidence", err)
	}
	if item := suggestionState(t, r, p).Items[0]; item.State != "automatic" || item.URL != "" {
		t.Fatal("went live without proof")
	}
	l = claimSuggestion(t, r, "publish")
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	r.refuses(t, "automatic off", workStopped, l)
	setEligibilityFlags(t, r.browserFixture, automaticFlags())
	panel := suggestionState(t, r, p)
	suggestionChoice(t, r, p, panel.Event, "ask", "")
	r.refuses(t, "cancelled consent", workStopped, l)
	panel = suggestionState(t, r, p)
	if panel.Automatic || panel.Items[0].State != "ready" {
		t.Fatal("manual approval unavailable")
	}
	suggestionChoice(t, r, p, panel.Event, "automatic", panel.Consent("da"))
	r.refuses(t, "older preview", workStopped, l)
	if suggestionState(t, r, p).Items[0].State != "ready" {
		t.Fatal("new choice approved old work")
	}
}

func TestAutomaticLeaseLosesAuthority(t *testing.T) {
	for label, sql := range map[string]string{
		"removed": `UPDATE portal_memberships SET revoked=true WHERE incarnation=(SELECT member FROM portal_suggestion_events WHERE state='auto-on')`,
		"ended":   `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders`,
		"unpaid": `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture_auto' FROM portal_order_charges WHERE period<>'acceptance'`,
	} {
		t.Run(label, func(t *testing.T) {
			r, p := newSuggestion(t)
			enableAutomatic(t, r, p)
			automaticBuild(t, r, "intro")
			l := claimSuggestion(t, r, "publish")
			fixtureExec(t, r.owner, sql)
			r.refuses(t, label, workStopped, l)
			want := "ready"
			if label == "ended" {
				want = "withdrawn"
			}
			if panel := suggestionState(t, r, r.operator); panel.Automatic || panel.Items[0].State != want {
				t.Fatal("stale authorization")
			}
			if label == "unpaid" {
				panel := suggestionState(t, r, p)
				if !errors.Is(r.svc.answerSuggestion(t.Context(), p, proposalRequestID, panel.Event, "automatic", panel.Consent("en"), nil), errAnswerOutdated) {
					t.Fatal("unpaid consent")
				}
			}
		})
	}
}

func TestAutomaticLeaseUndoAfterNewerChange(t *testing.T) {
	r, p := newSuggestion(t)
	first := automaticSuggestion(t, r, p)
	second := publishAutomatic(t, r, p, "contrast")
	panel := suggestionState(t, r, p)
	undo := func(event int64) error {
		return r.svc.answerSuggestion(t.Context(), p, proposalRequestID, panel.Event, "undo", strconv.FormatInt(event, 10), nil)
	}
	if undo(second+100) == nil {
		t.Fatal("unrelated change")
	}
	checkUndoScope(t, r, p, first)
	if err := undo(first); err != nil {
		t.Fatal("earlier change", err)
	}
	panel = suggestionState(t, r, p)
	if !panel.Automatic || panel.Items[0].State != "undo" || panel.Items[1].WorkEvent != second {
		t.Fatal("newer change lost or paused too soon")
	}
	if !errors.Is(undo(first), errAnswerOutdated) {
		t.Fatal("undid a change twice")
	}
	if err := undo(second); err != nil {
		t.Fatal(err)
	}
	panel = suggestionState(t, r, p)
	if panel.Automatic || !panel.Enabled || !panel.AutoStopped {
		t.Fatal("two changes undone in a row did not pause automatic publishing")
	}
	var ok bool
	err := r.owner.QueryRow(t.Context(), `SELECT count(DISTINCT q.id)=2 AND bool_and(q.project_order_id=$1
 AND position(l.live_head IN q.brief)>0 AND position(l.preview->>'Reference' IN q.brief)>0)
 FROM portal_suggestion_events u JOIN portal_suggestion_events l ON l.work_event=u.reverses
 JOIN portal_requests q ON q.id=u.undo_request AND q.client_id=l.client_id WHERE u.state='undo'`, r.order).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("agent did not get both changes with their original references", err)
	}
}

func checkUndoScope(t *testing.T, r *reportFixture, p Principal, event int64) {
	t.Helper()
	ctx := t.Context()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackProposalWrite(ctx, tx)
	o, err := readSuggestionOrder(ctx, tx, proposalRequestID, "")
	if err != nil {
		t.Fatal(err)
	}
	undo := func(project string) error {
		return requestUndo(ctx, tx, project, p.membershipIncarnation, o, strconv.FormatInt(event, 10))
	}
	if !errors.Is(undo("other-project"), errAnswerOutdated) {
		t.Fatal("undo crossed project")
	}
	o.client = "another-workspace"
	if !errors.Is(undo(proposalRequestID), errAnswerOutdated) {
		t.Fatal("undo crossed workspace")
	}
}

func TestAutomaticLeaseUndoRefusesManual(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	suggestionChoice(t, r, p, event, "accept", "")
	publishSuggestion(t, r, claimSuggestion(t, r, "publish"))
	panel := suggestionState(t, r, p)
	setEligibilityFlags(t, r.browserFixture, automaticFlags())
	err := r.svc.answerSuggestion(t.Context(), p, proposalRequestID, panel.Event, "undo", strconv.FormatInt(panel.Items[0].WorkEvent, 10), nil)
	if !errors.Is(err, errAnswerOutdated) {
		t.Fatal("manual publication got automatic undo", err)
	}
}

func TestAutomaticLeaseUndoRespectsNewConsent(t *testing.T) {
	r, p := newSuggestion(t)
	first := automaticSuggestion(t, r, p)
	panel := suggestionState(t, r, p)
	suggestionChoice(t, r, p, panel.Event, "ask", "")
	panel = suggestionState(t, r, p)
	suggestionChoice(t, r, p, panel.Event, "automatic", panel.Consent("en"))
	second := publishAutomatic(t, r, p, "contrast")
	for _, event := range []int64{first, second} {
		panel = suggestionState(t, r, p)
		suggestionChoice(t, r, p, panel.Event, "undo", strconv.FormatInt(event, 10))
	}
	if !suggestionState(t, r, p).Automatic {
		t.Fatal("counted an undo from an earlier choice")
	}
}
