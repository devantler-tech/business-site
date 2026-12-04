package identity

import (
	"net/http"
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
	for _, report := range []struct{ lang, label, rate string }{
		{"en", "Pace paid excluding VAT", "240 DKK"},
		{"da", "Betalt Pace uden moms", "240 DKK"},
	} {
		status, body, _ := b.request(http.MethodGet, path+"&month=2026-03&lang="+report.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, report.label) || !strings.Contains(body, "400 DKK") ||
			!strings.Contains(body, "25 min") || !strings.Contains(body, report.rate) {
			t.Fatalf("%s report did not match the settled Pace price with the work it financed: %d", report.lang, status)
		}
	}
	for _, period := range []string{"2026-02", "2026-04", "2026-05", "2026-06"} {
		status, body, _ := b.request(http.MethodGet, path+"&month="+period+"&lang=en", nil, "")
		if status != http.StatusOK || !strings.Contains(body, "No settled Pace payments for this month.") || strings.Contains(body, "400 DKK") {
			t.Fatalf("report included absent, reversed, mismatched or ended Pace for %s: %d", period, status)
		}
	}
	other := customerWorkspacePath + "?workspace=other-workspace&view=pace-usage&month=2026-03&lang=en"
	if status, body, _ := b.request(http.MethodGet, other, nil, ""); status != http.StatusOK || strings.Contains(body, "400 DKK") {
		t.Fatalf("another workspace's report included this payment: %d", status)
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
