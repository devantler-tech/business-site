package identity

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type hostingRevisionFixture struct {
	*browserFixture
	workspace, acceptance, operator string
}

func newHostingRevisionFixture(t *testing.T) *hostingRevisionFixture {
	t.Helper()
	b := &hostingRevisionFixture{browserFixture: acceptedServiceQuoteFixture(t, proposalServiceSoftware), workspace: "private-client-key"}
	if err := b.pool.QueryRow(t.Context(), `SELECT a.id,m.incarnation::text FROM portal_proposal_acceptances a
 CROSS JOIN portal_memberships m WHERE a.request_id=$1 AND m.subject='proposal-operator'`, proposalRequestID).Scan(&b.acceptance, &b.operator); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *hostingRevisionFixture) record(t *testing.T, period string, start, end time.Time) {
	t.Helper()
	var result string
	if err := b.pool.QueryRow(t.Context(), `SELECT public.portal_record_hosting_period($1,$2,'proposal-operator',$3::uuid,$4,$5,$6,$7)`,
		proposalRequestID, b.f.issuer, b.operator, period, b.acceptance, start, end).Scan(&result); err != nil || result != "recorded" {
		t.Fatalf("record fixture period: %q, %v", result, err)
	}
}

func (b *hostingRevisionFixture) revise(ctx context.Context, db queryRower, actor, period string, expected int, state string, start, end time.Time) (string, error) {
	var result string
	err := db.QueryRow(ctx, `SELECT public.portal_revise_hosting_period($1,$2,'proposal-operator',$3::uuid,$4,$5,$6,$7,$8)`,
		proposalRequestID, b.f.issuer, actor, period, expected, state, start, end).Scan(&result)
	return result, err
}

func (b *hostingRevisionFixture) want(t *testing.T, expected string, actor, period string, revision int, state string, start, end time.Time) {
	t.Helper()
	if result, err := b.revise(t.Context(), b.pool, actor, period, revision, state, start, end); err != nil || result != expected {
		t.Fatalf("revise %s from revision %d to %s returned %q, want %q: %v", period, revision, state, result, expected, err)
	}
}

func (b *hostingRevisionFixture) coverage(t *testing.T, expected string) {
	t.Helper()
	var state string
	if err := b.pool.QueryRow(t.Context(), `SELECT state FROM public.portal_operator_hosting_coverage($1,$2,$3,'proposal-operator',$4::uuid)`,
		proposalRequestID, b.workspace, b.f.issuer, b.operator).Scan(&state); err != nil || state != expected {
		t.Fatalf("hosting coverage is %q, want %q: %v", state, expected, err)
	}
}

func TestHostingPeriodRevisionsReplaceOnlyTheirOwnHead(t *testing.T) {
	b := newHostingRevisionFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	start, end := now.Add(-24*time.Hour), now.Add(24*time.Hour)
	later := end.Add(24 * time.Hour)
	period, renewal := secret(), secret()
	b.record(t, period, start, end)
	b.record(t, renewal, end, later)

	b.want(t, "conflict", b.operator, period, 1, "agreed", start, end.Add(time.Microsecond))
	b.want(t, "conflict", b.operator, period, 1, "cancelled", start, end.Add(time.Microsecond))
	b.want(t, "conflict", b.operator, period, 1, "agreed", start, end)
	b.want(t, "conflict", b.operator, period, 2, "disputed", start, end)
	b.want(t, "conflict", b.operator, period, 0, "disputed", start, end)
	b.want(t, "conflict", b.operator, period, 1, "paused", start, end)
	b.want(t, "conflict", b.operator, period, 1, "disputed", end, start)
	b.want(t, "conflict", b.operator, secret(), 1, "disputed", start, end)
	b.want(t, "denied", "00000000-0000-0000-0000-000000000000", period, 1, "disputed", start, end)
	var customer string
	if err := b.pool.QueryRow(t.Context(), `SELECT client_incarnation::text FROM portal_proposal_acceptances WHERE id=$1`, b.acceptance).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	b.want(t, "denied", customer, period, 1, "disputed", start, end)
	b.coverage(t, "active")

	b.want(t, "recorded", b.operator, period, 1, "disputed", start, end)
	b.coverage(t, "disputed")
	b.want(t, "recorded", b.operator, period, 1, "disputed", start, end) // an exact repeat
	b.want(t, "conflict", b.operator, period, 1, "cancelled", start, end)
	b.want(t, "recorded", b.operator, period, 2, "cancelled", start, end)
	b.coverage(t, "cancelled")
	b.want(t, "recorded", b.operator, period, 3, "agreed", start, end)
	b.coverage(t, "active")
	// A shorter period leaves a gap; its superseded longer revision never governs.
	b.want(t, "recorded", b.operator, period, 4, "agreed", start, now.Add(-time.Hour))
	b.coverage(t, "future")
	b.want(t, "recorded", b.operator, renewal, 1, "disputed", end, later)
	b.coverage(t, "unavailable")

	var history string
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT string_agg(r.state,',' ORDER BY r.revision)
 FROM portal_hosting_period_revisions r WHERE r.period_id=$1 AND r.acceptance_id=$2
 AND r.scope='Hosting and routine maintenance' AND r.operator_incarnation=$3::uuid`, period, b.acceptance, b.operator).Scan(&history); err != nil ||
		history != "agreed,disputed,cancelled,agreed,agreed" {
		t.Fatalf("the period history is %q: %v", history, err)
	}
	var other string
	if err := b.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(period_id,','),'') FROM public.portal_operator_hosting_periods($1,'another-workspace',$2,'proposal-operator',$3::uuid,10)`,
		proposalRequestID, b.f.issuer, b.operator).Scan(&other); err != nil || other != "" {
		t.Fatalf("the period list crossed workspaces: %q, %v", other, err)
	}
	if err := b.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(period_id,','),'') FROM public.portal_operator_hosting_periods($1,$2,$3,'proposal-operator','00000000-0000-0000-0000-000000000000',10)`,
		proposalRequestID, b.workspace, b.f.issuer).Scan(&other); err != nil || other != "" {
		t.Fatalf("the period list served a stale membership: %q, %v", other, err)
	}

	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, b.workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES($1,clock_timestamp())
 ON CONFLICT (workspace_id) DO UPDATE SET closed_at=EXCLUDED.closed_at`, b.workspace); err != nil {
		t.Fatal(err)
	}
	b.want(t, "missing", b.operator, renewal, 2, "agreed", end, later)
	if err := b.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(period_id,','),'') FROM public.portal_operator_hosting_periods($1,$2,$3,'proposal-operator',$4::uuid,10)`,
		proposalRequestID, b.workspace, b.f.issuer, b.operator).Scan(&other); err != nil || other != "" {
		t.Fatalf("the period list served a closed workspace: %q, %v", other, err)
	}
}

// A renewal recorded while a correction waits must be seen by that correction:
// both would otherwise commit overlapping current periods.
func TestHostingPeriodRevisionRechecksOverlapAfterWaiting(t *testing.T) {
	b := newHostingRevisionFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	start := time.Now().UTC().Truncate(time.Microsecond)
	end := start.Add(time.Hour)
	period := secret()
	b.record(t, period, start, end)
	first := beginFixtureTransaction(ctx, t, b.pool)
	var result string
	if err := first.QueryRow(ctx, `SELECT public.portal_record_hosting_period($1,$2,'proposal-operator',$3::uuid,$4,$5,$6,$7)`,
		proposalRequestID, b.f.issuer, b.operator, secret(), b.acceptance, end, end.Add(time.Hour)).Scan(&result); err != nil || result != "recorded" {
		t.Fatalf("renewal returned %q: %v", result, err)
	}
	type outcome struct {
		result string
		err    error
	}
	second := make(chan outcome, 1)
	go func() {
		result, err := b.revise(ctx, b.pool, b.operator, period, 1, "agreed", start, end.Add(time.Microsecond))
		second <- outcome{result, err}
	}()
	waitForFixtureDatabaseLock(ctx, t, b.pool, `SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND classid=$1::oid AND objid=hashtext($2)::oid AND objsubid=2 AND NOT granted)`, workspaceLock, b.workspace)
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-second; got.err != nil || got.result != "conflict" {
		t.Fatalf("the waiting correction returned %q: %v", got.result, got.err)
	}
}

func TestOperatorCorrectsHostingPeriodFromItsPage(t *testing.T) {
	b := newHostingRevisionFixture(t)
	flags := []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-proposal-acceptance", "portal-hosting-periods"}
	enabled := func(acceptance, hosting bool) {
		t.Helper()
		setFixturePortalFlags(t, b.browserFixture, flags, []any{true, true, true, true, true, acceptance, hosting})
	}
	start := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour + 123456*time.Microsecond)
	end := start.Add(2 * time.Hour)
	period := secret()
	b.record(t, period, start, end)
	enabled(true, true)

	detail := "/portal/operator/requests/" + proposalRequestID
	target := detail + "/hosting-period-revisions"
	const clock = "15:04:05.999999"
	form := url.Values{"period_id": {period}, "revision": {"1"}, "state": {"disputed"}, "confirm": {"yes"}, "lang": {"en"},
		"start_date": {start.Format(time.DateOnly)}, "start_time": {start.Format(clock)},
		"end_date": {end.Format(time.DateOnly)}, "end_time": {end.Format(clock)}}
	post := func(want int) {
		t.Helper()
		status, page, _ := b.request(http.MethodPost, target, form, b.site.URL)
		if status != want {
			t.Fatalf("correct period returned %d, want %d", status, want)
		}
		if (status == http.StatusBadRequest || status == http.StatusConflict) && !strings.Contains(page, "The period could not be saved") {
			t.Fatal("the refused correction did not explain itself")
		}
	}
	var page string
	load := func(lang string) {
		t.Helper()
		var status int
		status, page, _ = b.request(http.MethodGet, detail+"?lang="+lang, nil, "")
		if status != http.StatusOK {
			t.Fatalf("operator request page returned %d", status)
		}
	}
	field := func(name string) string { return hostingFormField(t, page, name) }

	// The signed-in customer is refused before any period changes.
	form.Set("csrf_token", b.csrf("/portal/?lang=en"))
	post(http.StatusForbidden)
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())

	load("en")
	form.Set("csrf_token", field("csrf_token"))
	if !strings.Contains(page, "Save correction") || !strings.Contains(page, `value="`+period+`"`) ||
		!strings.Contains(page, `value="`+start.Format(clock)+`"`) || !strings.Contains(page, `<option value="agreed" selected>`) {
		t.Fatal("the correction form does not carry the exact current period")
	}
	for name, bad := range map[string]string{"confirm": "no", "state": "paused", "revision": "01", "period_id": "short", "end_time": "25:00"} {
		good := form.Get(name)
		form.Set(name, bad)
		post(http.StatusBadRequest)
		form.Set(name, good)
	}
	form.Set("acceptance_id", b.acceptance)
	post(http.StatusBadRequest)
	form.Del("acceptance_id")
	form.Add("state", "agreed")
	post(http.StatusBadRequest)
	form.Set("state", "disputed")
	form.Set("revision", "7")
	post(http.StatusConflict)
	form.Set("revision", "1")
	post(http.StatusSeeOther)
	post(http.StatusSeeOther)
	b.coverage(t, "disputed")
	load("da")
	if !strings.Contains(page, "Gem rettelse") || !strings.Contains(page, `<option value="disputed" selected>`) || field("revision") != "2" {
		t.Fatal("the Danish page does not carry the corrected period")
	}

	// Recording a cancellation stays available while agreement capture is off;
	// stating agreed coverage does not.
	enabled(false, true)
	form.Set("revision", "2")
	form.Set("state", "agreed")
	post(http.StatusForbidden)
	b.coverage(t, "disputed")
	load("en")
	if strings.Contains(page, `<option value="agreed"`) || !strings.Contains(page, `<option value="cancelled"`) {
		t.Fatal("the page offers agreed coverage while agreement capture is off")
	}
	form.Set("state", "cancelled")
	post(http.StatusSeeOther)
	b.coverage(t, "cancelled")
	enabled(true, false)
	form.Set("revision", "3")
	form.Set("state", "agreed")
	post(http.StatusNotFound)
	b.coverage(t, "cancelled")
	load("en")
	if strings.Contains(page, "Save correction") {
		t.Fatal("the page ignored the disabled hosting release")
	}

	enabled(true, true)
	load("en")
	form.Set("csrf_token", field("csrf_token"))
	status, page := requestAfterReadRevocation(t, b.browserFixture, "LATERAL public.portal_operator_hosting_periods", detail, "proposal-operator")
	if status != http.StatusForbidden || strings.Contains(page, "Save correction") {
		t.Fatalf("the period list survived operator revocation after the read: %d", status)
	}
	post(http.StatusForbidden)
	b.coverage(t, "unavailable")
}

func TestHostingPeriodListSaysWhenItIsShortened(t *testing.T) {
	b := newHostingRevisionFixture(t)
	setFixturePortalFlags(t, b.browserFixture, []string{"portal-identity", "portal-requests", "portal-triage", "portal-hosting-periods"}, []any{true, true, true, true})
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	start := time.Now().UTC().Truncate(time.Microsecond)
	for i := range hostingPeriodListed + 1 {
		b.record(t, secret(), start.Add(time.Duration(i)*time.Hour), start.Add(time.Duration(i+1)*time.Hour))
		if i < hostingPeriodListed-1 {
			continue
		}
		_, page, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
		if forms := strings.Count(page, "Save correction"); forms != hostingPeriodListed || strings.Contains(page, "Only the "+strconv.Itoa(hostingPeriodListed)+" latest") != (i == hostingPeriodListed) {
			t.Fatalf("%d periods produced %d forms or the wrong notice", i+1, forms)
		}
	}
}

// Repeats are judged per membership incarnation: an operator whose access was
// withdrawn and restored cannot claim the earlier incarnation's correction.
func TestHostingPeriodRevisionRepeatBindsItsOperator(t *testing.T) {
	b := newHostingRevisionFixture(t)
	start := time.Now().UTC().Truncate(time.Microsecond)
	end := start.Add(time.Hour)
	period := secret()
	b.record(t, period, start, end)
	b.want(t, "recorded", b.operator, period, 1, "disputed", start, end)
	for _, revoked := range []bool{true, false} {
		if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_memberships SET revoked=$1 WHERE subject='proposal-operator'`, revoked); err != nil {
			t.Fatal(err)
		}
	}
	var restored string
	if err := b.pool.QueryRow(t.Context(), `SELECT incarnation::text FROM portal_memberships WHERE subject='proposal-operator'`).Scan(&restored); err != nil || restored == b.operator {
		t.Fatalf("the restored membership kept its incarnation: %v", err)
	}
	b.want(t, "denied", b.operator, period, 1, "disputed", start, end)
	b.want(t, "conflict", restored, period, 1, "disputed", start, end)
	b.want(t, "recorded", restored, period, 2, "agreed", start, end)
}

// A session or release that ends while a hosting write waits for the workspace
// lock must leave the periods unchanged: only the checks inside the write see it.
func TestOperatorHostingWritesRecheckAuthorityAfterWaiting(t *testing.T) {
	flags := []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-proposal-acceptance", "portal-hosting-periods"}
	for _, control := range []struct {
		name, path, state string
		session           bool
		acceptance        bool
		hosting           bool
	}{
		{"correction after the session ended", "/hosting-period-revisions", "cancelled", false, true, true},
		{"cancellation after the hosting release closed", "/hosting-period-revisions", "cancelled", true, true, false},
		{"agreed correction after acceptance closed", "/hosting-period-revisions", "agreed", true, false, true},
		{"recording after the session ended", "/hosting-periods", "", false, true, true},
		{"recording after the hosting release closed", "/hosting-periods", "", true, true, false},
	} {
		t.Run(control.name, func(t *testing.T) {
			b := newHostingRevisionFixture(t)
			setFixturePortalFlags(t, b.browserFixture, flags, []any{true, true, true, true, true, true, true})
			start := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
			end := start.Add(2 * time.Hour)
			period := secret()
			b.record(t, period, start, end)
			b.signOut()
			b.as("proposal-operator")
			b.finish(b.start())
			detail := "/portal/operator/requests/" + proposalRequestID
			form := url.Values{"csrf_token": {b.csrf(detail + "?lang=en")}, "period_id": {period}, "confirm": {"yes"}, "lang": {"en"}}
			if control.state == "" {
				form.Set("period_id", secret())
				form.Set("acceptance_id", b.acceptance)
				start, end = end, end.Add(time.Hour)
			} else {
				form.Set("revision", "1")
				form.Set("state", control.state)
				end = end.Add(time.Minute)
			}
			form.Set("start_date", start.Format(time.DateOnly))
			form.Set("start_time", start.Format("15:04:05.999999"))
			form.Set("end_date", end.Format(time.DateOnly))
			form.Set("end_time", end.Format("15:04:05.999999"))

			ctx, held := b.holdWorkspace(t)
			answered := make(chan int, 1)
			go func() {
				status, _, _ := b.request(http.MethodPost, detail+control.path, form, b.site.URL)
				answered <- status
			}()
			waitForFixtureDatabaseLock(ctx, t, b.pool, `SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND classid=$1::oid AND objid=hashtext($2)::oid AND objsubid=2 AND NOT granted)`, workspaceLock, b.workspace)
			if !control.session {
				if _, err := b.pool.Exec(ctx, `DELETE FROM portal_sessions`); err != nil {
					t.Fatal(err)
				}
			}
			setFixturePortalFlags(t, b.browserFixture, flags, []any{true, true, true, true, true, control.acceptance, control.hosting})
			if err := held.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if status := <-answered; status != http.StatusForbidden {
				t.Fatalf("the late write returned %d", status)
			}
			var revisions int
			if err := migrationDB(t).QueryRow(ctx, `SELECT count(*) FROM portal_hosting_period_revisions`).Scan(&revisions); err != nil || revisions != 1 {
				t.Fatalf("the late write left %d revisions: %v", revisions, err)
			}
		})
	}
}

// holdWorkspace takes the workspace lock that every hosting write waits for.
func (b *hostingRevisionFixture) holdWorkspace(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	t.Cleanup(cancel)
	held := beginFixtureTransaction(ctx, t, b.pool)
	if _, err := held.Exec(ctx, `SELECT pg_advisory_xact_lock($1,hashtext($2))`, workspaceLock, b.workspace); err != nil {
		t.Fatal(err)
	}
	return ctx, held
}
