package identity

import (
	"errors"
	"testing"
	"time"
)

func TestWorkLeaseSuggestionLastEvenAfterAWeek(t *testing.T) {
	now := time.Now()
	old := queuedFeature("suggestion", "fast", now.Add(-8*24*time.Hour), now, 0)
	old.Suggestion = true
	old.LastTurn = now.Add(-8 * 24 * time.Hour)
	own := queuedFeature("own", "slow", now, now, 5*time.Hour)
	project := queuedProject("project", now)
	expectOrder(t, "project own suggestion", now, workSettings{hourDKK: 100}, old, own, project)
	own.Client = old.Client
	expectOrder(t, "own", now, workSettings{}, old, own)
}

func TestWorkReviewSuggestionSwitchAndMembership(t *testing.T) {
	r, p := newSuggestion(t)
	ctx := t.Context()
	panel := suggestionState(t, r, p)
	if panel.Enabled || !panel.Paid || panel.Event != 0 {
		t.Fatal("a fresh project was already enabled or unpaid")
	}
	setEligibilityFlags(t, r.browserFixture, deliveryFlags())
	if r.svc.answerSuggestion(ctx, p, proposalRequestID, 0, "enable", "", nil) == nil {
		t.Fatal("closed switch")
	}
	id := r.review(t, "Add our lunch menu.", "feature", "")
	own := r.claims(t, id, "")
	if own.Suggestion != nil {
		t.Fatal("customer request treated as suggestion")
	}
	r.release(t, own, "paused")
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	suggestionChoice(t, r, p, 0, "enable", "")
	panel = suggestionState(t, r, p)
	if !panel.Enabled || panel.Event == 0 {
		t.Fatal("not enabled")
	}
	r.claims(t, id, "")
	if len(suggestionState(t, r, p).Items) != 0 {
		t.Fatal("discovery during customer work")
	}
	fixtureExec(t, r.owner, `UPDATE portal_memberships SET revoked=true WHERE incarnation=$1`, p.membershipIncarnation)
	if r.svc.answerSuggestion(ctx, p, proposalRequestID, panel.Event, "disable", "", nil) == nil {
		t.Fatal("removed member")
	}
	if suggestionState(t, r, r.operator).Enabled {
		t.Fatal("revoked choice still effective")
	}
}

func TestWorkReviewSuggestionGivesWayAndRechecksConsent(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	l := buildSuggestion(t, r)
	setEligibilityFlags(t, r.browserFixture, without(suggestionFlags(), "portal-pace-suggestions"))
	r.refuses(t, "flag", workStopped, l)
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	if r.svc.releaseWork(t.Context(), r.worker, deliveryReport(t, r.queueFixture, l), admitted) == nil {
		t.Fatal("published before approval")
	}
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "disable", "")
	r.refuses(t, "disabled", workStopped, l)
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "enable", "")
	id := r.review(t, "Fix the menu label.", "feature", "")
	r.refuses(t, "customer submitted work", workStopped, l)
	r.release(t, l, "paused")
	if own := r.claims(t, id, ""); own.Suggestion != nil {
		t.Fatal("wrong turn")
	}
}

func publishSuggestion(t *testing.T, r *reportFixture, l *workLease) {
	t.Helper()
	ref := l.Suggestion.Reference
	proof := signedSuggestionDelivery(t, r.svc, r.worker, l, ref)
	input := workRelease{Key: secret(), Fence: l.Fence, Event: l.Event, Outcome: "ready", Note: "Checked", Reference: ref, Proof: proof}
	if err := r.svc.releaseWork(t.Context(), r.worker, input, admitted); err != nil {
		t.Fatal("publication", err)
	}
}

func TestWorkReviewSuggestionNeedsYesAndLiveProof(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	r.idle(t, "unanswered preview")
	if panel := suggestionState(t, r, p); len(panel.Items) != 1 || panel.Event != event {
		t.Fatal("another preview started")
	}
	suggestionChoice(t, r, p, event, "accept", "")
	if r.svc.answerSuggestion(t.Context(), p, proposalRequestID, event, "refuse", "", nil) == nil {
		t.Fatal("stale reply changed approval")
	}
	l := claimSuggestion(t, r, "publish")
	report := deliveryReport(t, r.queueFixture, l)
	if err := r.svc.releaseWork(t.Context(), r.worker, report, admitted); err != nil {
		t.Fatal(err)
	}
	if suggestionState(t, r, p).Items[0].State != "accepted" {
		t.Fatal("ordinary proof promoted a preview")
	}
	retry := claimSuggestion(t, r, "publish")
	publishSuggestion(t, r, retry)
	item := suggestionState(t, r, p).Items[0]
	if item.State != "live" || item.URL == "" {
		t.Fatal("missing live evidence")
	}
}

// A worker whose first reply was lost sends the same release again.
func TestWorkReviewSuggestionPreviewRetry(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	l := buildSuggestion(t, r)
	input := offerSuggestion(t, r, l, "menu")
	if err := r.svc.releaseWork(t.Context(), r.worker, input, admitted); err != nil {
		t.Fatal(err)
	}
	event := suggestionState(t, r, p).Event
	counts := func() (previews, notices int) {
		if err := r.owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_suggestion_events WHERE state='ready'),
 (SELECT count(*) FROM portal_work_notices WHERE kind='suggestion')`).Scan(&previews, &notices); err != nil {
			t.Fatal(err)
		}
		return previews, notices
	}
	previews, notices := counts()
	if err := r.svc.releaseWork(t.Context(), r.worker, input, admitted); err != nil {
		t.Fatal("the same release was refused", err)
	}
	if again, sent := counts(); again != previews || sent != notices || suggestionState(t, r, p).Event != event {
		t.Fatal("the retry was recorded twice")
	}
	for name, change := range map[string]func(*workRelease){
		"other preview": func(w *workRelease) { w.Preview = offerSuggestion(t, r, l, "contrast").Preview },
		"other key":     func(w *workRelease) { w.Key = secret() },
	} {
		other := input
		change(&other)
		if r.svc.releaseWork(t.Context(), r.worker, other, admitted) == nil {
			t.Fatal(name, "accepted as a retry")
		}
	}
}

func TestWorkReviewSuggestionSilenceAndTwoRefusals(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	suggestionChoice(t, r, p, event, "refuse", "We already have a menu.")
	l := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, l, "menu"), admitted); !errors.Is(err, workStopped) {
		t.Fatal("repeated idea", err)
	}
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, l, "contrast"), admitted); err != nil {
		t.Fatal(err)
	}
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "refuse", "")
	r.idle(t, "two refusals")
	if len(suggestionState(t, r, p).Items) != 2 {
		t.Fatal("started again this month")
	}
	fixtureExec(t, r.owner, `UPDATE portal_suggestion_events SET recorded_at=recorded_at-interval '32 days'`)
	l = buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, l, "keyboard"), admitted); err != nil {
		t.Fatal(err)
	}
	event = suggestionState(t, r, p).Event
	ageSuggestionPreview(t, r, 720)
	if r.svc.answerSuggestion(t.Context(), p, proposalRequestID, event, "accept", "", nil) == nil {
		t.Fatal("accepted after expiry")
	}
	r.idle(t, "silence")
	panel := suggestionState(t, r, p)
	if panel.Enabled || panel.Items[0].State != "withdrawn" || len(panel.Items) != 3 {
		t.Fatal("silence did not stop suggestions")
	}
	r.idle(t, "no new opt-in")
	if suggestionState(t, r, p).Event != panel.Event {
		t.Fatal("withdrawal repeated")
	}
}

func TestWorkFundingSuggestionPausedWhenPaceUnpaid(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	suggestionChoice(t, r, p, event, "accept", "")
	l := claimSuggestion(t, r, "publish")
	fixtureExec(t, r.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture_suggestion' FROM portal_order_charges WHERE order_id=$1 AND period<>'acceptance'`, r.order)
	r.refuses(t, "unpaid", workStopped, l)
	if suggestionState(t, r, p).Paid {
		t.Fatal("charge reversed")
	}
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "disable", "")
	if r.svc.answerSuggestion(t.Context(), p, proposalRequestID, suggestionState(t, r, p).Event, "enable", "", nil) == nil {
		t.Fatal("unpaid opt-in")
	}
}
func TestWorkLeaseSuggestionWithdrawalRecordedOnce(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	ageSuggestionPreview(t, r, 720)
	r.idle(t, "withdrawal")
	r.idle(t, "withdrawal replay")
	var persisted bool
	err := r.owner.QueryRow(t.Context(), "SELECT count(*)=2 AND count(*) FILTER(WHERE state='withdrawn')=1 AND count(*) FILTER(WHERE state='disable')=1 FROM portal_suggestion_events WHERE project=$1 AND seq>$2", proposalRequestID, event).Scan(&persisted)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted {
		t.Fatal("withdrawal and disable not recorded once")
	}
}
