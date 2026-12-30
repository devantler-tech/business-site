package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func (q *queueFixture) setPause(t *testing.T, item, scope string, pause bool) {
	t.Helper()
	actor := q.operator
	args := []any{item, actor.issuer, actor.subject, actor.membershipIncarnation, scope}
	var seen int64
	if err := q.pool.QueryRow(t.Context(), `SELECT seq FROM public.portal_work_pause_state($1,$2,$3,$4::uuid) WHERE scope=$5`, args...).Scan(&seen); err != nil {
		t.Fatal("pause state", err)
	}
	var outcome string
	if err := q.pool.QueryRow(t.Context(), `SELECT public.portal_set_work_pause($1,$2,$3,$4::uuid,$5,$6,$7,$8)`, append(args, seen, secret(), pause)...).Scan(&outcome); err != nil || outcome != "recorded" {
		t.Fatal("pause decision", outcome, err)
	}
}

func TestWorkLeasePauseAfterSelection(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	blocked, resume := q.pause(t, "portal_work_candidates($1)", 1)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	q.setPause(t, proposalRequestID, "project", true)
	resume()
	if got := <-waiting; got.lease != nil || got.err != nil {
		t.Fatalf("selected before the pause, claimed after it: %+v", got)
	}
	q.setPause(t, proposalRequestID, "project", false)
	lease := q.claims(t, proposalRequestID, "")
	q.setPause(t, proposalRequestID, "all", true)
	q.idle(t, "all work paused")
	q.setPause(t, proposalRequestID, "all", false)
	if renewed, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: lease.Fence, Event: lease.Event, Key: secret()}, admitted); renewed != nil || !errors.Is(err, workLost) {
		t.Fatal("old lease revived", renewed, err)
	}
	q.claims(t, proposalRequestID, "")
}

// Both calls inspected the old window. Neither can publish a result when
// the pause that already holds the slot commits first.
func TestWorkLeasePauseBeforeRenewalAndReady(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := raceContext(t)
	lease := q.claims(t, proposalRequestID, fix)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	report := deliveryReport(t, q, lease)
	tx := beginFixtureTransaction(ctx, t, q.pool)
	op := q.operator
	var outcome string
	err := tx.QueryRow(ctx, `SELECT public.portal_set_work_pause($1,$2,$3,$4::uuid,'customer',0,$5,true)`,
		proposalRequestID, op.issuer, op.subject, op.membershipIncarnation, secret()).Scan(&outcome)
	if err != nil || outcome != "recorded" {
		t.Fatal("pause", outcome, err)
	}
	done := make(chan error, 2)
	go func() {
		_, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: lease.Fence, Event: lease.Event, Key: secret()}, admitted)
		done <- err
	}()
	go func() {
		done <- q.svc.releaseWork(ctx, q.worker, report, admitted)
	}()
	q.waiting(ctx, t, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; !errors.Is(err, workLost) {
			t.Errorf("pause did not retire the window: %v", err)
		}
	}
	if q.latest(t, proposalRequestID, fix) != lease.Event {
		t.Fatal("the worker wrote after a pause")
	}
	q.idle(t, "customer's included task")
	q.setPause(t, proposalRequestID, "customer", false)
	q.claims(t, proposalRequestID, fix)
}

// Upgrading a v158 queue must keep the active draft. Pausing severs its
// window, so neither retrying nor continuing can send the old question.
func TestWorkLeasePauseAfterQuestionMigration(t *testing.T) {
	ctx := t.Context()
	q, lease, reviewer := pendingFixture(t)
	rewindAgentActivityFixture(t, q.owner)
	ask := questionInput(lease, "Which page is missing?")
	if status, err := q.svc.askWork(ctx, q.worker, ask, admitted); err != nil || status != "review" {
		t.Fatal("draft before upgrade", status, err)
	}
	if err := MigrateWithRuntimeRole(ctx, q.owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	draft, err := q.svc.nextQuestion(ctx, reviewer, admitted)
	if draft == nil || err != nil {
		t.Fatal("draft lost during upgrade", err)
	}
	q.setPause(t, lease.Request, "project", true)
	if next, err := q.svc.nextQuestion(ctx, reviewer, admitted); next != nil || err != nil {
		t.Fatal("paused question still available", err)
	}
	if _, err := q.svc.askWork(ctx, q.worker, ask, admitted); !errors.Is(err, workLost) {
		t.Fatal("draft retry retained its window", err)
	}
	q.setPause(t, lease.Request, "project", false)
	pass := questionDecision{Event: draft.Event, Key: draft.Key, Decision: "pass"}
	if q.svc.reviewQuestion(ctx, reviewer, pass, admitted) == nil || q.latest(t, lease.Request, nil) != lease.Event {
		t.Fatal("stale question published after continuing")
	}
	q.claims(t, lease.Request, "")
}

func TestWorkLeasePausesOverlap(t *testing.T) {
	q := newQueueFixture(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	q.setPause(t, proposalRequestID, "project", true)
	lease := q.claims(t, otherFixtureRequest, "")
	q.setPause(t, proposalRequestID, "customer", true)
	q.renew(t, lease)
	q.setPause(t, proposalRequestID, "all", true)
	q.setPause(t, proposalRequestID, "project", false)
	q.idle(t, "customer and global pauses")
	q.setPause(t, otherFixtureRequest, "all", false)
	q.release(t, q.claims(t, otherFixtureRequest, ""), "ready")
	q.idle(t, "customer pause after continuing this project")
	q.setPause(t, proposalRequestID, "customer", false)
	q.claims(t, proposalRequestID, "")
}

func TestWorkLeasePauseMaintainerForm(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	path := "/portal/operator/requests/" + proposalRequestID
	action := path + "/work-pause"
	setEligibilityFlags(t, b, agentHistoryFlags())
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "work-pause")
	if form.Get("scope") != "project" || form.Get("seen") != "0" {
		t.Fatal("wrong pause scope")
	}
	post := func(want int) {
		t.Helper()
		if got, _, _ := b.request(http.MethodPost, action, form, b.site.URL); got != want {
			t.Fatalf("pause status %d, want %d", got, want)
		}
	}
	form.Set("decision", "pause")
	for field, bad := range map[string]string{"decision": "accept", "scope": "everyone", "key": "wrong", "seen": "-1"} {
		saved := form.Get(field)
		form.Set(field, bad)
		post(http.StatusBadRequest)
		form.Set(field, saved)
	}
	form.Add("scope", "all")
	post(http.StatusBadRequest)
	form.Set("scope", "project")
	for _, gate := range []string{"portal-agent-activity", "portal-work-queue"} {
		setEligibilityFlags(t, b, without(agentHistoryFlags(), gate))
		if strings.Contains(mustPage(t, b, path+"?lang=en"), action) {
			t.Fatalf("pause shown without %s", gate)
		}
		post(http.StatusForbidden)
	}
	setEligibilityFlags(t, b, agentHistoryFlags())
	original, csrf := b.client, form.Get("csrf_token")
	triageSignIn(t, b, "other-operator", "operator-workspace", "operator")
	form.Set("csrf_token", b.csrf("/portal/?lang=en"))
	post(http.StatusForbidden)
	b.client = original
	form.Set("csrf_token", csrf)
	// Withdrawing authority after SQL must roll back this pause, leaving the
	// same form usable after the gate is restored.
	blocked, resume := r.pause(t, "portal_set_work_pause(", 1)
	answer, _ := startBrowserRequest(t, b, http.MethodPost, action, form, b.site.URL, resume)
	select {
	case <-blocked:
	case <-raceContext(t).Done():
		t.Fatal("pause did not reach the database")
	}
	setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-triage"))
	resume()
	if got := <-answer; got.status != http.StatusForbidden {
		t.Fatal("committed without triage", got.status)
	}
	setEligibilityFlags(t, b, agentHistoryFlags())
	post(http.StatusSeeOther)
	form.Set("key", secret())
	post(http.StatusConflict)
	id := r.submit(t, "Another fictional fault")
	setEligibilityFlags(t, b, paceQueueFlags())
	if next, err := r.svc.nextWorkReview(t.Context(), r.reader, admitted); next != nil || err != nil {
		t.Fatal("paused work reached a reviewer", err)
	}
	setEligibilityFlags(t, b, agentHistoryFlags())
	form = workNativeForm(t, mustPage(t, b, path+"?lang=da"), "work-pause")
	if form.Get("seen") == "0" {
		t.Fatal("missing pause revision")
	}
	triageSignIn(t, b, "other-client", "elsewhere", "client")
	if got, _, _ := b.request("GET", "/portal/requests/"+id, nil, ""); got != http.StatusNotFound {
		t.Fatal("foreign request visible", got)
	}
	triageSignIn(t, b, "client-in-workspace", "private-client-key", "client")
	for lang, want := range map[string]string{"en": "Work is on hold.", "da": "Arbejdet er sat på pause."} {
		for _, item := range []string{id, proposalRequestID} {
			body := mustPage(t, b, "/portal/requests/"+item+"?lang="+lang)
			if !strings.Contains(body, want) || strings.Contains(body, "work-pause") {
				t.Fatalf("customer hold %s", lang)
			}
		}
	}
	b.client = original
	form.Set("decision", "continue")
	post(http.StatusSeeOther)
	if next, err := r.svc.nextWorkReview(t.Context(), r.reader, admitted); next == nil || err != nil {
		t.Fatal("continued work did not reach review", err)
	}
}
