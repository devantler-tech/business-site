package identity

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestOperatorWorkspacePaceUsage(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	const workspace = "usage-workspace"
	seedPaceUsageHistory(t, workspace, "fictional-order")

	detail := customerWorkspacePath + "?workspace=" + workspace
	path := detail + "&view=pace-usage"
	status, page, _ := b.request(http.MethodGet, detail, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Pace usage") || !strings.Contains(page, "view=pace-usage") {
		t.Errorf("workspace did not offer Pace usage: status %d", status)
	}
	for _, report := range []struct {
		query, title, time string
	}{
		{"&month=2026-03&lang=en", "Pace usage", "<dd>25 min</dd>"},
		{"&month=2026-04&lang=da", "Pace-forbrug", "<dd>1 t 20 min</dd>"},
		{"&month=2026-05&lang=en", "Pace usage", "&lt;1 min"},
		{"&month=2026-02&lang=en", "Pace usage", "No Pace work recorded for this month."},
		{"&lang=en", "Pace usage", "No Pace work recorded for this month."},
	} {
		status, page, _ = b.request(http.MethodGet, path+report.query, nil, "")
		if status != http.StatusOK || !strings.Contains(page, report.title) || !strings.Contains(page, "East Studio") || !strings.Contains(page, report.time) {
			t.Errorf("the Pace report for %s did not show the expected workspace and time: status %d", report.query, status)
		}
		if strings.Contains(page, "West Studio") || strings.Contains(page, "<dd>38 min</dd>") {
			t.Error("the report included another workspace's usage")
		}
	}
	for _, query := range []string{"&month=2026-13", "&month=2026-03&month=2026-04", "&month="} {
		status, _, _ = b.request(http.MethodGet, path+query, nil, "")
		if status != http.StatusBadRequest {
			t.Errorf("invalid month returned %d for %s", status, query)
		}
	}
	triageSignIn(t, b, "usage-customer", workspace, "client")
	status, page, _ = b.request(http.MethodGet, path+"&month=2026-03", nil, "")
	if status != http.StatusForbidden || strings.Contains(page, "<dd>25 min</dd>") || strings.Contains(page, "East Studio") {
		t.Errorf("customer could open operator Pace usage: status %d", status)
	}
}

func TestOperatorPaceUsageShowsSettledPaceWithoutVAT(t *testing.T) {
	b, _, order := paidPaceFixture(t)
	seedPaceUsageHistory(t, "private-client-key", order)
	paid := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	seedPaceSettlement(t, b, order, "2026-03", paid, 59_900)
	seedPaceSettlement(t, b, order, "2026-04", paid.AddDate(0, 1, 0), 59_900)
	seedPaceSettlement(t, b, order, "2026-05", paid.AddDate(0, 2, 0), 60_000)
	seedPaceSettlement(t, b, order, "2026-06", paid.AddDate(0, 3, 0), 59_900)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 VALUES($1,'2026-04','refunded','ch_fixture')`, order)
	fixtureExec(t, owner, `INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject)
 VALUES($1,'pace-slow','2026-05-01','https://fixture.invalid','fixture-customer')`, order)
	b.signOut()
	configureOperatorBrowser(t, b)
	path := customerWorkspacePath + "?workspace=private-client-key&view=pace-usage"
	// March funds 90 minutes across midnight and another 10 that start in
	// April. The separate five-minute March lease has no matching settlement.
	for _, report := range []struct{ lang, occupied, funded string }{
		{"en", "<dt>Recorded agent time this month</dt> <dd>25 min</dd>", "<dt>Agent time funded by this month's Pace</dt> <dd>1 h 40 min</dd>"},
		{"da", "<dt>Tid registreret af agenter i måneden</dt> <dd>25 min</dd>", "<dt>Tid dækket af månedens Pace</dt> <dd>1 t 40 min</dd>"},
	} {
		status, body, _ := b.request(http.MethodGet, path+"&month=2026-03&lang="+report.lang, nil, "")
		html := strings.Join(strings.Fields(body), " ")
		if status != http.StatusOK || !strings.Contains(html, "Slow Pace · 400 DKK") ||
			!strings.Contains(html, report.occupied) || !strings.Contains(html, report.funded) ||
			!strings.Contains(html, "<dd>240 DKK</dd>") {
			t.Fatalf("%s report did not distinguish time worked from the hourly rate's funded time: %d", report.lang, status)
		}
	}
	for _, period := range []string{"2026-02", "2026-04", "2026-05", "2026-06"} {
		status, body, _ := b.request(http.MethodGet, path+"&month="+period+"&lang=en", nil, "")
		if status != http.StatusOK || !strings.Contains(body, "No settled Pace payments for this month.") ||
			strings.Contains(body, "400 DKK") || strings.Contains(body, "Slow Pace") ||
			strings.Contains(body, "Agent time funded by this month") {
			t.Fatalf("report included absent, reversed, mismatched or ended Pace for %s: %d", period, status)
		}
	}
	other := customerWorkspacePath + "?workspace=other-workspace&view=pace-usage&month=2026-03&lang=en"
	if status, body, _ := b.request(http.MethodGet, other, nil, ""); status != http.StatusOK ||
		strings.Contains(body, "400 DKK") || strings.Contains(body, "Slow Pace") {
		t.Fatalf("another workspace's report included this payment: %d", status)
	}
}

func TestOperatorPaceUsageShowsSettledChanges(t *testing.T) {
	b, _, order := paidPaceFixture(t)
	seedPaceUsageHistory(t, "private-client-key", order)
	owner := migrationDB(t)
	for _, change := range []struct {
		addon, effective, accepted, review string
		price, monthly                     int64
	}{
		{"pace-medium", "2026-04-01", "2026-03-10T12:00:00Z", "a", 150_000, 159_900},
		{"pace-none", "2026-06-01", "2026-05-10T12:00:00Z", "c", 0, 9_900},
	} {
		id := secret()
		paid := change.addon != endPaceID
		fixtureExec(t, owner, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES ($1,$2,$3,$4,$5,$6,$7,'https://fixture.invalid','fixture-customer','en',
 repeat($8,64),repeat('b',64),'customer@example.invalid','Fixture','Fixture',$9)`,
			id, order, change.addon, change.price, change.monthly, change.effective, change.accepted, change.review, paid)
		if paid {
			fixtureExec(t, owner, `INSERT INTO portal_pace_notice_receipts(change_id,acknowledged_at,withdrawal_ends_at,effective_month)
 VALUES($1,$2::timestamptz+interval '1 hour',$2::timestamptz+interval '15 days',$3)`, id, change.accepted, change.effective)
		}
	}

	paid := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	// May's charge incorrectly uses the previous tier. June bills only hosting.
	for month, gross := range []int64{59_900, 159_900, 59_900, 9_900} {
		at := paid.AddDate(0, month, 0)
		seedPaceSettlement(t, b, order, monthPeriod(at), at, gross)
	}
	b.signOut()
	configureOperatorBrowser(t, b)

	for _, report := range []struct{ month, want string }{
		{"2026-03", "Slow Pace · 400 DKK"},
		{"2026-04", "Medium Pace · 1,200 DKK"},
		{"2026-05", "No settled Pace payments for this month."},
		{"2026-06", "No settled Pace payments for this month."},
	} {
		status, body, _ := b.request(http.MethodGet,
			customerWorkspacePath+"?workspace=private-client-key&view=pace-usage&lang=en&month="+report.month, nil, "")
		if status != http.StatusOK || !strings.Contains(body, report.want) {
			t.Errorf("%s report did not show %q: status %d", report.month, report.want, status)
		}
	}
}

func TestOperatorPaceUsageCountsFeatureActivityInCopenhagenMonth(t *testing.T) {
	b, earlierFeature, order := paidPaceFixture(t)
	const workspace = "private-client-key"
	seedPaceUsageHistory(t, workspace, order)
	owner := migrationDB(t)
	march := copenhagenAt(t, "2026-03-01 00:00:00")
	april := copenhagenAt(t, "2026-04-01 00:00:00")
	operator := enroll(t, b.svc, b.f, "pace-report-operator", "operator-workspace", "operator")
	if err := b.svc.closeRequest(t.Context(), operator, earlierFeature); err != nil {
		t.Fatal("mark the older feature finished", err)
	}
	fixtureExec(t, owner, `UPDATE portal_request_closures SET closed_at=$2 WHERE request_id=$1`, earlierFeature, march.Add(-time.Second))
	for _, row := range []struct {
		submitted, finished, cancelled time.Time
		paced                          bool
	}{
		{submitted: march.AddDate(0, -1, 0), finished: march, paced: true},
		{submitted: march, finished: april, paced: true},
		{submitted: march, cancelled: april.Add(-time.Second), paced: true},
		{submitted: march, cancelled: april.Add(time.Second), paced: true},
		{submitted: april, paced: true},
		{submitted: march, finished: march.Add(time.Hour)},
	} {
		id := secret()
		var sponsor any
		if row.paced {
			sponsor = order
		}
		fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at,project_order_id)
 VALUES($1,$2,$1,'website','Fictional detail','Fictional request',$3,$4)`, id, workspace, row.submitted, sponsor)
		if !row.finished.IsZero() {
			if err := b.svc.closeRequest(t.Context(), operator, id); err != nil {
				t.Fatal("mark the fictional request finished", err)
			}
			fixtureExec(t, owner, `UPDATE portal_request_closures SET closed_at=$2 WHERE request_id=$1`, id, row.finished)
		}
		if !row.cancelled.IsZero() {
			fixtureExec(t, owner, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice,closed_at)
 VALUES($1,$2,'https://fixture.invalid','fixture-customer','Fictional request cancellation',$3)`, id, workspace, row.cancelled)
		}
	}
	b.signOut()
	configureOperatorBrowser(t, b)

	for _, report := range []struct{ workspace, month, lang, finished, open string }{
		{workspace, "2026-03", "en", "<dt>Features finished</dt> <dd>1</dd>", "<dt>Open at month end</dt> <dd>2</dd>"},
		{workspace, "2026-04", "da", "<dt>Afsluttede funktioner</dt> <dd>1</dd>", "<dt>Åbne ved månedens udgang</dt> <dd>1</dd>"},
		{"other-workspace", "2026-03", "en", "<dt>Features finished</dt> <dd>0</dd>", "<dt>Open at month end</dt> <dd>0</dd>"},
	} {
		path := customerWorkspacePath + "?workspace=" + report.workspace + "&view=pace-usage&month=" + report.month + "&lang=" + report.lang
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		html := strings.Join(strings.Fields(body), " ")
		if status != http.StatusOK || !strings.Contains(html, report.finished) || !strings.Contains(html, report.open) ||
			strings.Contains(html, "Fictional detail") {
			counts := regexp.MustCompile(`<dt>[^<]+</dt> <dd>[0-9]+</dd>`).FindAllString(html, -1)
			t.Errorf("%s %s did not show only its expected finished and open feature totals: %d, %v", report.workspace, report.month, status, counts)
		}
	}
}

func seedPaceUsageHistory(t *testing.T, workspace, sponsor string) {
	t.Helper()
	tx := beginFixtureTransaction(t.Context(), t, migrationDB(t))
	fixtureExec(t, tx, `INSERT INTO portal_workspaces(id) VALUES($1),('other-workspace') ON CONFLICT DO NOTHING`, workspace)
	fixtureExec(t, tx, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES($1,'East Studio'),('other-workspace','West Studio')`, workspace)
	fixtureExec(t, tx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','East site','Fictional request',$4),($3,'other-workspace',$3,'website','West site','Fictional request',$4)
 ON CONFLICT(id) DO NOTHING`,
		proposalRequestID, workspace, otherFixtureRequest, otherSent)
	// Historical Pace windows are fictional. Leave the live admission triggers enabled.
	fixtureExec(t, tx, withoutSelection+`, DISABLE TRIGGER portal_assign_work_lease_fence,
 DISABLE TRIGGER portal_admit_active_work_lease`)
	insert := `INSERT INTO portal_work_leases(fence,turn,class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at,released_at)
 VALUES($1,$1,'pace',$2,$3,$4,'pace-slow',$5,0,repeat('a',64),$6,$7,$8,$9)`
	midnight := copenhagenAt(t, "2026-04-01 00:00:00")
	started := midnight.Add(-20 * time.Minute)
	fixtureExec(t, tx, insert, 1, proposalRequestID, workspace, sponsor, "2026-03", secret(), started, midnight.Add(70*time.Minute), nil)
	fixtureExec(t, tx, insert, 2, otherFixtureRequest, "other-workspace", "fictional-order", "2026-03", secret(), started.Add(-30*time.Minute), started, started.Add(-17*time.Minute))
	released := started.Add(-time.Hour)
	fixtureExec(t, tx, insert, 3, proposalRequestID, workspace, "fictional-order", "2026-03", secret(), released, released.Add(30*time.Minute), released.Add(5*time.Minute))
	short := midnight.AddDate(0, 1, 0)
	fixtureExec(t, tx, insert, 4, proposalRequestID, workspace, sponsor, "2026-05", secret(), short, short.Add(time.Minute), short.Add(30*time.Second))
	grace := midnight.AddDate(0, 0, 2)
	fixtureExec(t, tx, insert, 5, proposalRequestID, workspace, sponsor, "2026-03", secret(), grace, grace.Add(10*time.Minute), nil)
	fixtureExec(t, tx, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_validate_work_lease_selection,
 ENABLE TRIGGER portal_validate_work_lease_window, ENABLE TRIGGER portal_assign_work_lease_fence,
 ENABLE TRIGGER portal_admit_active_work_lease`)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}
