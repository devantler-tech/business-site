package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkLeasePauseRemainsLiftable(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	op := b.client
	const path = "/portal/operator/requests/" + proposalRequestID
	customer := triageSignIn(t, b, customerSubject, "private-client-key", "client")
	for gate, scope := range map[string]string{"portal-agent-activity": "project", "portal-work-queue": "customer"} {
		t.Run(gate, func(t *testing.T) {
			flags := agentHistoryFlags()
			flags["portal-invoice-billing"] = flags["portal-identity"]
			setEligibilityFlags(t, b, flags)
			r.setPause(t, proposalRequestID, scope, true)
			setEligibilityFlags(t, b, without(flags, gate))
			b.client = customer
			for _, address := range []string{"/portal/", "/portal/requests/" + proposalRequestID} {
				body := mustPage(t, b, address+"?lang=en")
				if !strings.Contains(body, "Work is on hold.") || strings.Contains(body, "work-pause") {
					t.Errorf("wrong hold for customer at %s", address)
				}
			}
			b.client = op
			body := mustPage(t, b, path+"?lang=en")
			expectText(t, body, "Review pauses", "Lift this pause", `id="work-pause"`)
			if strings.Contains(body, `value="pause"`) || strings.Contains(body, "#agent-history") {
				t.Fatal("switch exposed new controls")
			}
			form := workNativeForm(t, body, "work-pause")
			if form.Get("scope") != scope {
				t.Fatal("wrong pause")
			}
			form.Set("decision", "pause")
			if code, _, _ := b.request(http.MethodPost, path+"/work-pause", form, b.site.URL); code != http.StatusForbidden {
				t.Fatal("new pause allowed", code)
			}
			form.Set("decision", "continue")
			if code, _, _ := b.request(http.MethodPost, path+"/work-pause", form, b.site.URL); code != http.StatusSeeOther {
				t.Fatal("cannot lift", code)
			}
			if strings.Contains(mustPage(t, b, path+"?lang=en"), "work-pause") {
				t.Fatal("continued pause still visible")
			}
			b.client = customer
			if strings.Contains(mustPage(t, b, "/portal/?lang=en"), "Work is on hold.") {
				t.Fatal("customer hold survived")
			}
		})
	}
}

func TestOperatorSupportSeesTheSamePause(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	op := b.client
	flags := agentHistoryFlags()
	flags["portal-support"] = flags["portal-identity"]
	setEligibilityFlags(t, b, flags)
	r.setPause(t, proposalRequestID, "customer", true)
	customer := triageSignIn(t, b, customerSubject, "private-client-key", "client")
	b.client = op
	form := url.Values{"subject": {customerSubject}, "workspace": {"private-client-key"}, "case": {"CASE-3925"}, "confirmed": {"yes"}, "csrf_token": {b.csrf("/portal/")}}
	for lang, hold := range map[string]string{"en": "Work is on hold.", "da": "Arbejdet er sat på pause."} {
		if lang == "da" {
			setEligibilityFlags(t, b, without(flags, "portal-agent-activity"))
		} else {
			setEligibilityFlags(t, b, flags)
		}
		b.client = customer
		expectText(t, mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang="+lang), hold)
		b.client = op
		code, body, _ := b.request(http.MethodPost, "/portal/operator/support?lang="+lang, form, b.site.URL)
		if code != http.StatusOK || strings.Count(body, hold) != 1 || strings.Contains(body, "work-pause") {
			t.Errorf("support missed hold in %s, status %d", lang, code)
		}
		checkSupportLayout(t, body)
	}
	r.setPause(t, proposalRequestID, "customer", false)
	if code, body, _ := b.request(http.MethodPost, "/portal/operator/support?lang=en", form, b.site.URL); code != http.StatusOK || strings.Contains(body, "Work is on hold.") {
		t.Fatal("support kept lifted pause", code)
	}
}

func TestAnEmptyOverviewCanLiftAGlobalPause(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_work_pauses(paused,operator_incarnation,submission_key)
 SELECT true,incarnation,$1 FROM portal_memberships WHERE role='operator'`, secret())
	setEligibilityFlags(t, b, agentHistoryFlags())
	expectText(t, mustPage(t, b, overviewPath+"da"), "Arbejdet er sat på pause.", "Alle kunder", "Fjern denne pause")
	setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-work-queue"))
	home := mustPage(t, b, overviewPath+"en")
	expectText(t, home, "Work is on hold.", "All customers", "Lift this pause")
	form := workNativeForm(t, home, "work-pause")
	form.Set("decision", "continue")
	post := func(want int) {
		t.Helper()
		if code, _, _ := b.request(http.MethodPost, "/portal/operator/work-pause", form, b.site.URL); code != want {
			t.Fatalf("global pause status %d, want %d", code, want)
		}
	}
	form.Set("scope", "customer")
	post(http.StatusBadRequest)
	form.Set("scope", "all")
	post(http.StatusSeeOther)
	post(http.StatusConflict)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Lift this pause") {
		t.Fatal("pause survived")
	}
}

func TestWorkLeasePausePreservesThreePlaces(t *testing.T) {
	q := newQueueFixture(t)
	q.project(t, otherFixtureRequest, "bakery", otherSent)
	q.project(t, thirdFixtureRequest, "coach", otherSent.Add(time.Hour))
	q.admit(t, thirdFixtureRequest)
	q.admit(t, otherFixtureRequest)
	read := func(want int) []workItem {
		t.Helper()
		var got []workItem
		var err error
		trial(t, q.pool, func(tx pgx.Tx) { got, _, err = q.svc.readWorkQueue(t.Context(), tx) })
		if err != nil || len(got) != want {
			t.Fatalf("queue length %d, want %d: %v", len(got), want, err)
		}
		return got
	}
	before := read(3)
	// The coach sent later but qualified first. At exactly seven days
	// the older approval takes priority over ordinary submission order.
	coach := before[1]
	boundary := coach.waitingSince().Add(workWait)
	if coach.Request != thirdFixtureRequest || placeWork(coach, boundary.Add(-time.Nanosecond), workSettings{}).rank != rankProject ||
		placeWork(coach, boundary, workSettings{}).rank != rankWaited {
		t.Fatal("unexpected seven day boundary")
	}
	check := func(items []workItem) {
		t.Helper()
		for i, item := range items {
			if item.Request != before[i].Request || !item.waitingSince().Equal(before[i].waitingSince()) {
				t.Errorf("pause changed place %d or restarted its wait", i)
			}
		}
		ordered, err := orderWork(items[:2], boundary, workSettings{})
		if err != nil || ordered[0].Request != thirdFixtureRequest {
			t.Errorf("lost priority at seven days: %v", err)
		}
	}
	q.setPause(t, proposalRequestID, "project", true)
	check(read(2))
	q.setPause(t, proposalRequestID, "project", false)
	check(read(3))
	q.setPause(t, proposalRequestID, "all", true)
	read(0)
	q.setPause(t, proposalRequestID, "all", false)
	check(read(3))
}
