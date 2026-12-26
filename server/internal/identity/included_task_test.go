package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

var includedTaskFlags = []string{"portal-identity", "portal-requests", "portal-triage", "portal-hosting-periods", "portal-included-tasks"}

type includedTaskFixture struct {
	*maintenanceFixture
	detail, tasks string
}

func newIncludedTaskFixture(t *testing.T) *includedTaskFixture {
	t.Helper()
	detail := "/portal/operator/requests/" + proposalRequestID
	b := &includedTaskFixture{newMaintenanceFixture(t), detail, detail + "/included-tasks"}
	b.enable(t, true, true)
	return b
}

func (b *includedTaskFixture) enable(t *testing.T, hosting, included any) {
	t.Helper()
	setFixturePortalFlags(t, b.browserFixture, includedTaskFlags, []any{true, true, true, hosting, included})
}

func (b *includedTaskFixture) signInOperator() {
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.browserFixture.start())
}

func (b *includedTaskFixture) load(t *testing.T, lang string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodGet, b.tasks+"?lang="+lang, nil, "")
	if status != http.StatusOK {
		t.Fatalf("the included-task page returned %d", status)
	}
	return page
}

func (b *includedTaskFixture) post(t *testing.T, path string, form url.Values, want int) {
	t.Helper()
	status, page, _ := b.request(http.MethodPost, path, form, b.site.URL)
	if status != want {
		t.Fatalf("posting to %s returned %d, want %d", path, status, want)
	}
	if (status == http.StatusBadRequest || status == http.StatusConflict) && !strings.Contains(page, "The task could not be saved") {
		t.Fatal("the refused task did not explain itself")
	}
}

func (b *includedTaskFixture) form(t *testing.T, page string) url.Values {
	t.Helper()
	form := url.Values{"kind": {"bug-fix"}, "task": {includedTask}, "confirm": {"yes"}, "lang": {"en"}}
	for _, name := range []string{"csrf_token", "task_id", "period_id", "revision"} {
		form.Set(name, hostingFormField(t, page, name))
	}
	return form
}

func (b *includedTaskFixture) counts(t *testing.T, tasks, revocations int) {
	t.Helper()
	var gotTasks, gotRevocations int
	if err := b.owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_maintenance_authorizations),(SELECT count(*) FROM portal_maintenance_revocations)`).Scan(&gotTasks, &gotRevocations); err != nil ||
		gotTasks != tasks || gotRevocations != revocations {
		t.Fatalf("stored %d tasks and %d revocations, want %d and %d: %v", gotTasks, gotRevocations, tasks, revocations, err)
	}
}

func TestWorkApprovalIncludedTaskPage(t *testing.T) {
	b := newIncludedTaskFixture(t)
	revocations := b.detail + "/included-task-revocations"

	// The signed-in customer neither reads nor writes.
	if status, _, _ := b.request(http.MethodGet, b.tasks, nil, ""); status != http.StatusForbidden {
		t.Fatalf("a customer read the page: %d", status)
	}
	customer := url.Values{"csrf_token": {b.csrf("/portal/?lang=en")}, "task_id": {secret()}, "period_id": {b.period}, "revision": {"1"},
		"kind": {"bug-fix"}, "task": {includedTask}, "confirm": {"yes"}, "lang": {"en"}}
	b.post(t, b.tasks, customer, http.StatusForbidden)
	b.post(t, revocations, url.Values{"csrf_token": customer["csrf_token"], "task_id": {secret()}, "lang": {"en"}}, http.StatusForbidden)
	b.signInOperator()

	if _, page, _ := b.request(http.MethodGet, b.detail+"?lang=en", nil, ""); !strings.Contains(page, "/included-tasks?lang=en") {
		t.Fatal("the request page does not link to its included tasks")
	}
	page := b.load(t, "en")
	if !strings.Contains(page, "Hosting and routine maintenance") || !strings.Contains(page, "No tasks are recorded") {
		t.Fatal("the page does not show the agreed scope it asks the operator to judge")
	}
	form := b.form(t, page)
	if form.Get("period_id") != b.period || form.Get("revision") != "1" {
		t.Fatal("the form does not bind the governing revision")
	}
	for _, bad := range []struct{ name, value string }{
		{"confirm", "no"}, {"kind", "feature"}, {"revision", "01"}, {"revision", "0"}, {"period_id", "short"}, {"task_id", "short"},
		{"task", "   \n"}, {"task", "a\x00b"}, {"task", "a\x1bb"}, {"task", "\xff"}, {"task", strings.Repeat("ø", 1201)},
	} {
		good := form.Get(bad.name)
		form.Set(bad.name, bad.value)
		b.post(t, b.tasks, form, http.StatusBadRequest)
		form.Set(bad.name, good)
	}
	form.Set("extra", "1")
	b.post(t, b.tasks, form, http.StatusBadRequest)
	form.Del("extra")
	form.Add("kind", "upkeep")
	b.post(t, b.tasks, form, http.StatusBadRequest)
	form.Set("kind", "bug-fix")
	form.Set("revision", "2")
	b.post(t, b.tasks, form, http.StatusConflict)
	form.Set("revision", "1")
	b.counts(t, 0, 0)

	// A line break sent by a form and Unicode spaces around the task store
	// exactly the text the operator wrote, and a repeat records nothing.
	form.Set("task", " First line\r\nsecond <b>line</b> ")
	b.post(t, b.tasks, form, http.StatusSeeOther)
	b.post(t, b.tasks, form, http.StatusSeeOther)
	b.counts(t, 1, 0)
	var stored string
	if err := b.owner.QueryRow(t.Context(), `SELECT task FROM portal_maintenance_authorizations`).Scan(&stored); err != nil || stored != "First line\nsecond <b>line</b>" {
		t.Fatalf("stored the task as %q: %v", stored, err)
	}
	if page = b.load(t, "da"); !strings.Contains(page, "Fejlrettelse") || !strings.Contains(page, `data-included-state="valid"`) ||
		!strings.Contains(page, "Dækket") || !strings.Contains(page, "&lt;b&gt;line") || !strings.Contains(page, "Tilbagekald opgaven") {
		t.Fatal("the Danish page does not list the recorded task")
	}
	// The longest task survives form encoding; no other form takes that much.
	long := strings.Repeat("\U0001d11e", 1200)
	form.Set("task", long)
	form.Set("task_id", secret())
	b.post(t, b.tasks, form, http.StatusSeeOther)
	b.counts(t, 2, 0)
	if status, _, _ := b.request(http.MethodPost, revocations, url.Values{"csrf_token": form["csrf_token"], "task_id": form["task_id"], "lang": {long}}, b.site.URL); status == http.StatusSeeOther {
		t.Fatal("the revocation form takes an oversized body")
	}
	b.counts(t, 2, 0)
	form.Set("task", "Changed")
	b.post(t, b.tasks, form, http.StatusConflict)

	// Without the hosting release nothing new is recorded, and revoking works.
	b.enable(t, false, true)
	b.post(t, b.tasks, form, http.StatusNotFound)
	if page = b.load(t, "en"); strings.Contains(page, "Record the task") || !strings.Contains(page, "Revoke the task") {
		t.Fatal("the page without the hosting release is wrong")
	}
	revoke := url.Values{"csrf_token": form["csrf_token"], "task_id": form["task_id"], "lang": {"en"}}
	for name, bad := range map[string]string{"task_id": "short", "revision": "1"} {
		kept := revoke.Get(name)
		revoke.Set(name, bad)
		b.post(t, revocations, revoke, http.StatusBadRequest)
		if revoke.Set(name, kept); kept == "" {
			revoke.Del(name)
		}
	}
	revoke.Set("task_id", secret())
	b.post(t, revocations, revoke, http.StatusConflict)
	revoke.Set("task_id", form.Get("task_id"))
	b.post(t, revocations, revoke, http.StatusSeeOther)
	b.post(t, revocations, revoke, http.StatusSeeOther)
	b.counts(t, 2, 1)
	if page = b.load(t, "en"); strings.Count(page, "Revoke the task") != 1 || !strings.Contains(page, "Revoked") {
		t.Fatal("the page does not show the revocation")
	}

	// A disputed period and one that has not begun offer no form.
	b.enable(t, true, true)
	b.want(t, "recorded", b.operator, b.period, 1, "disputed", b.start, b.end)
	if page = b.load(t, "en"); strings.Contains(page, "Record the task") {
		t.Fatal("the page offers a disputed period")
	}
	b.want(t, "recorded", b.operator, b.period, 2, "agreed", b.end, b.end.Add(time.Hour))
	if page = b.load(t, "en"); strings.Contains(page, "Record the task") {
		t.Fatal("the page offers a period that has not begun")
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/operator/requests/"+secret()+"/included-tasks", nil, ""); status != http.StatusNotFound {
		t.Fatalf("an unknown request returned %d", status)
	}
	for _, off := range []any{false, nil, "true"} {
		b.enable(t, true, off)
		if status, _, _ := b.request(http.MethodGet, b.tasks, nil, ""); status != http.StatusNotFound {
			t.Fatalf("the page with release value %v returned %d", off, status)
		}
		b.post(t, b.tasks, form, http.StatusNotFound)
		b.post(t, revocations, revoke, http.StatusNotFound)
		if _, page, _ := b.request(http.MethodGet, b.detail+"?lang=en", nil, ""); strings.Contains(page, "included-tasks") {
			t.Fatal("the request page links to a closed release")
		}
	}
}

// The scope shown must belong to the very period the form binds.
func TestWorkApprovalIncludedTaskScopeBelongsToItsPeriod(t *testing.T) {
	start, version := time.Now(), 1
	end := start.Add(time.Hour)
	coverage := &hostingCoverage{ProposalVersion: &version, StartsAt: &start, EndsAt: &end}
	period := hostingPeriod{State: "agreed", ProposalVersion: 1, StartsAt: start, EndsAt: end}
	if !governs(coverage, period) {
		t.Fatal("the covering period was refused")
	}
	for name, change := range map[string]func(*hostingPeriod){
		"state": func(p *hostingPeriod) { p.State = "disputed" }, "start": func(p *hostingPeriod) { p.StartsAt = end },
		"end": func(p *hostingPeriod) { p.EndsAt = start }, "proposal": func(p *hostingPeriod) { p.ProposalVersion = 2 },
	} {
		other := period
		if change(&other); governs(coverage, other) {
			t.Fatalf("a period with another %s was shown under this scope", name)
		}
	}
}

// A task must stay revocable after its workspace closed and its customers left.
func TestWorkApprovalIncludedTaskRevocationOutlivesClosure(t *testing.T) {
	b := newIncludedTaskFixture(t)
	task := secret()
	b.authorize(t, "recorded", b.operator, task, b.period, 1, "upkeep", includedTask)
	b.signInOperator()
	b.exec(t, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, b.workspace)
	b.exec(t, `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES($1,clock_timestamp())
 ON CONFLICT (workspace_id) DO UPDATE SET closed_at=EXCLUDED.closed_at`, b.workspace)
	page := b.load(t, "en")
	if strings.Contains(page, "Record the task") || !strings.Contains(page, `data-included-state="paused"`) {
		t.Fatal("the closed workspace page is wrong")
	}
	b.exec(t, `DELETE FROM portal_memberships WHERE client_id=$1`, b.workspace)
	b.post(t, b.detail+"/included-task-revocations", url.Values{"csrf_token": {hostingFormField(t, page, "csrf_token")}, "task_id": {task}, "lang": {"en"}}, http.StatusSeeOther)
	b.counts(t, 1, 1)
}

func TestWorkApprovalIncludedTaskListSaysWhenItIsShortened(t *testing.T) {
	b := newIncludedTaskFixture(t)
	b.signInOperator()
	b.exec(t, `INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 SELECT $1,$2,upper(substr(translate(md5($3||n::text),'0189','AAAA'),1,26)),$3,1,'upkeep','Fictional upkeep',$4::uuid FROM generate_series(1,$5::int) n`,
		proposalRequestID, b.workspace, b.period, b.operator, includedTasksListed)
	for _, shortened := range []bool{false, true} {
		if shortened {
			b.want(t, "recorded", b.operator, b.period, 1, "agreed", b.start, b.end.Add(time.Microsecond))
			b.authorize(t, "recorded", b.operator, secret(), b.period, 2, "bug-fix", includedTask)
		}
		page := b.load(t, "en")
		if n := strings.Count(page, "Revoke the task"); n != includedTasksListed || strings.Contains(page, "Only "+strconv.Itoa(includedTasksListed)+" tasks") != shortened {
			t.Fatalf("shortened %t: %d tasks or the wrong notice", shortened, n)
		}
		valid, ended := strings.Index(page, `data-included-state="valid"`), strings.Index(page, `data-included-state="absent"`)
		if shortened && (valid < 0 || valid > ended) {
			t.Fatal("ended tasks hide the one that still counts")
		}
	}
}

// Access that ends, or a task that changes, after the page read its tasks must
// never reach the operator as current.
func TestWorkApprovalIncludedTaskPageRechecksAfterReading(t *testing.T) {
	for _, change := range []string{"operator revoked", "period disputed", "task release closed", "hosting release closed", "both releases closed"} {
		t.Run(change, func(t *testing.T) {
			b := newIncludedTaskFixture(t)
			b.authorize(t, "recorded", b.operator, secret(), b.period, 1, "upkeep", includedTask)
			b.signInOperator()
			b.enable(t, change != "both releases closed", true)
			const read = "LATERAL public.portal_operator_maintenance_authorizations"
			want, status, page := http.StatusForbidden, 0, ""
			if change == "operator revoked" {
				status, page = requestAfterReadRevocation(t, b.browserFixture, read, b.tasks, "proposal-operator")
			} else {
				pause := installCompletedRead(t, b.browserFixture, read)
				resume := onceRelease(pause.release)
				defer resume()
				done := make(chan struct{})
				go func() {
					defer close(done)
					status, page, _ = b.request(http.MethodGet, b.tasks, nil, "")
				}()
				<-pause.blocked
				if change == "period disputed" {
					want = http.StatusServiceUnavailable
					if got, err := b.revise(t.Context(), b.owner, b.operator, b.period, 1, "disputed", b.start, b.end); err != nil || got != "recorded" {
						t.Fatalf("dispute returned %q: %v", got, err)
					}
				} else {
					b.enable(t, change == "task release closed", change == "hosting release closed")
				}
				resume()
				<-done
			}
			if status != want || strings.Contains(page, "Revoke the task") {
				t.Fatalf("the late page returned %d, want %d", status, want)
			}
		})
	}
}

// A write that waits for the workspace lock must see a session, a release or a
// period that ended meanwhile.
func TestWorkApprovalIncludedTaskWritesRecheckAfterWaiting(t *testing.T) {
	for _, control := range []struct {
		name              string
		revoke            bool
		session           bool
		hosting, included bool
		want              int
	}{
		{"record after the session ended", false, false, true, true, http.StatusForbidden},
		{"record after the hosting release closed", false, true, false, true, http.StatusForbidden},
		{"record after the task release closed", false, true, true, false, http.StatusForbidden},
		{"revoke after the session ended", true, false, true, true, http.StatusForbidden},
		{"revoke after the task release closed", true, true, true, false, http.StatusForbidden},
		{"revoke after the hosting release closed", true, true, false, true, http.StatusSeeOther},
	} {
		t.Run(control.name, func(t *testing.T) {
			b := newIncludedTaskFixture(t)
			task := secret()
			b.authorize(t, "recorded", b.operator, task, b.period, 1, "upkeep", includedTask)
			b.signInOperator()
			path, form := b.tasks, b.form(t, b.load(t, "en"))
			if control.revoke {
				path, form = b.detail+"/included-task-revocations", url.Values{"csrf_token": form["csrf_token"], "task_id": {task}, "lang": {"en"}}
			}
			ctx, held := b.holdWorkspace(t)
			answered := make(chan int, 1)
			go func() {
				status, _, _ := b.request(http.MethodPost, path, form, b.site.URL)
				answered <- status
			}()
			b.waitForWriter(ctx, t)
			if !control.session {
				b.exec(t, `DELETE FROM portal_sessions`)
			}
			b.enable(t, control.hosting, control.included)
			if err := held.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if status := <-answered; status != control.want {
				t.Fatalf("the late write returned %d, want %d", status, control.want)
			}
			revocations := 0
			if control.want == http.StatusSeeOther {
				revocations = 1
			}
			b.counts(t, 1, revocations)
		})
	}
}

// A service period that ends while the last release check waits must undo the
// decision the same transaction just recorded.
func TestWorkApprovalIncludedTaskIsJudgedAgainBeforeCommit(t *testing.T) {
	b := newIncludedTaskFixture(t)
	end := time.Now().UTC().Truncate(time.Microsecond).Add(700 * time.Millisecond)
	b.want(t, "recorded", b.operator, b.period, 1, "agreed", b.start, end)
	p := Principal{issuer: b.f.issuer, subject: "proposal-operator", membershipIncarnation: b.operator, expires: b.end}
	checked := false
	err := b.svc.recordIncludedTask(t.Context(), p, proposalRequestID, includedTaskInput{secret(), b.period, "bug-fix", includedTask, 2},
		func(ctx context.Context, tx pgx.Tx) bool {
			_, err := tx.Exec(ctx, `SELECT pg_sleep_until($1::timestamptz+interval '5 milliseconds')`, end)
			checked = err == nil
			return checked
		})
	if !errors.Is(err, ErrDenied) || !checked {
		t.Fatalf("a task outlived its period before commit: %v (checked %t)", err, checked)
	}
	b.counts(t, 0, 0)
}

// An unreadable history must look like a fault. A page without it would tell the
// operator or the customer that no hosting period or task was ever recorded.
func TestWorkApprovalIncludedTaskHistoryFailureIsNotAnEmptyList(t *testing.T) {
	b := newClientHostingFixture(t)
	b.authorize(t, "recorded", b.operator, secret(), b.period, 1, "bug-fix", includedTask)
	const period = "Hosting and routine maintenance"
	for _, reader := range []struct {
		name, path, function, recorded string
		signIn                         func()
	}{
		{"customer's tasks", b.path, "portal_client_maintenance_authorizations", includedTask, func() {}},
		{"customer's periods", b.path, "portal_client_hosting_periods", period, func() {}},
		{"operator's tasks", b.tasks, "portal_operator_maintenance_authorizations", includedTask, b.signInOperator},
		{"operator's periods", b.detail, "portal_operator_hosting_periods", b.period, func() {}},
		{"operator's coverage", b.detail, "portal_operator_hosting_coverage", period, func() {}},
	} {
		reader.signIn()
		if status, page, _ := b.request(http.MethodGet, reader.path+"?lang=en", nil, ""); status != http.StatusOK || !strings.Contains(page, reader.recorded) {
			t.Fatalf("the page with the %s did not show what is recorded: %d", reader.name, status)
		}
		fixtureExec(t, b.owner, `REVOKE EXECUTE ON FUNCTION public.`+reader.function+` FROM portal_runtime`)
		status, page, _ := b.request(http.MethodGet, reader.path+"?lang=en", nil, "")
		fixtureExec(t, b.owner, `GRANT EXECUTE ON FUNCTION public.`+reader.function+` TO portal_runtime`)
		if status != http.StatusServiceUnavailable {
			t.Errorf("the page answered %d while the %s were unreadable", status, reader.name)
		}
		for _, misleading := range []string{"No tasks are recorded", period, includedTask, reader.recorded} {
			if strings.Contains(page, misleading) {
				t.Errorf("the page showed %q while the %s were unreadable", misleading, reader.name)
			}
		}
	}
}
