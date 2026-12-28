package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOperatorMonthlyDeliveryTimingUsesCompletedWorkspaceMilestones(t *testing.T) {
	b := monthlyDeliveryFixture(t)
	path := customerWorkspacePath + "?workspace=private-client-key&view=pace-usage"
	detail := mustPage(t, b, path+"&month=2026-03&lang=en")
	section, ok := monthlyDeliverySection(detail)
	if !ok {
		t.Fatal("the selected month's Pace view has no delivery timing report")
	}
	if !strings.Contains(detail, "lang=da&amp;workspace=private-client-key&amp;view=pace-usage&amp;month=2026-03") {
		t.Fatal("the language switch lost the selected workspace or month")
	}
	for _, row := range []string{
		"<th scope=\"row\">Request to first shared offer</th> <td>4 h 00 min</td> <td>2</td>",
		"<th scope=\"row\">Shared offer to order</th> <td>4 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Order to work start</th> <td>2 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Work start to ready for review</th> <td>3 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Ready for review to verified handoff</th> <td>1 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Wait for customer input</th> <td>1 h 00 min</td> <td>2</td>",
	} {
		if !strings.Contains(section, row) {
			t.Errorf("monthly report is missing %q", row)
		}
	}
	danish, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-03&lang=da"))
	if !strings.Contains(danish, "Fra opstart til klar til gennemgang") ||
		!strings.Contains(danish, "<td>3 t 00 min</td>") ||
		!strings.Contains(danish, "<th scope=\"row\">Ventetid på svar fra kunden</th> <td>1 t 00 min</td> <td>2</td>") {
		t.Fatal("the Danish view is missing the localized work timing")
	}
	other, _ := monthlyDeliverySection(mustPage(t, b, customerWorkspacePath+"?workspace=other-workspace&view=pace-usage&month=2026-03&lang=en"))
	if !strings.Contains(other, "<td>20 h 00 min</td> <td>1</td>") || strings.Contains(other, "<td>4 h 00 min</td>") ||
		strings.Contains(other, "Wait for customer input") {
		t.Fatal("the report did not isolate the selected workspace's delivery timings")
	}
	empty, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-04&lang=en"))
	if !strings.Contains(empty, "No measured stages ended this month.") || strings.Contains(empty, "<td>4 h 00 min</td>") {
		t.Fatal("a month without completion showed the previous month's times")
	}

	requestPath := "/portal/operator/requests/" + proposalRequestID
	for _, localized := range []struct{ lang, label, total string }{
		{"en", "Total recorded wait for customer input", "2 h 00 min"},
		{"da", "Samlet ventetid på svar fra kunden", "2 t 00 min"},
	} {
		page := strings.Join(strings.Fields(mustPage(t, b, requestPath+"?lang="+localized.lang)), " ")
		if !strings.Contains(page, `id="customer-input-wait"> <dt>`+localized.label+`</dt> <dd>`+localized.total+`</dd>`) {
			t.Fatalf("the %s request view did not total the two completed waits", localized.lang)
		}
	}

	// Pausing project progress stops those reads without affecting sharing
	// already authorized by the separate quote capability.
	billingFlags(t, b, true)
	limited, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-03&lang=en"))
	if !strings.Contains(limited, "Shared offer to order") || strings.Contains(limited, "Work start to ready for review") ||
		strings.Contains(limited, "Wait for customer input") {
		t.Fatal("pausing progress did not close the corresponding timing stages")
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	if status, html, _ := b.request(http.MethodGet, path+"&month=2026-03", nil, ""); status != http.StatusForbidden ||
		strings.Contains(html, `id="monthly-delivery-timing"`) {
		t.Fatalf("the customer could read the operator report: %d", status)
	}
}

func monthlyDeliveryFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	owner := migrationDB(t)
	march := copenhagenAt(t, "2026-03-01 00:00:00")

	// March starts in February UTC. The original request started before the
	// period and its first share belongs to March in Copenhagen.
	fixtureExec(t, owner, `UPDATE portal_requests SET submitted_at=$2 WHERE id=$1`, proposalRequestID, march.Add(-3*time.Hour))
	fixtureExec(t, owner, `UPDATE portal_proposal_visibility SET recorded_at=$2 WHERE request_id=$1 AND action='share'`, proposalRequestID, march)
	fixtureExec(t, owner, `UPDATE portal_proposal_acceptances SET recorded_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(2*time.Hour))
	insertLegacyOfferDraft(t, owner, 1, "Newer fictional offer")
	fixtureExec(t, owner, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
 action,submission_key,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,2,1,2,2,'share',$3,'fixture','operator',$2 FROM portal_requests WHERE id=$1`,
		proposalRequestID, march.Add(3*time.Hour), secret())
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(4*time.Hour))
	fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,1,$3,'in-progress','fixture','operator',$2 FROM portal_requests WHERE id=$1`, proposalRequestID, march.Add(6*time.Hour), secret())
	for i, entry := range []struct {
		stage projectProgressStage
		at    time.Duration
	}{
		{progressAwaitInput, 6*time.Hour + 30*time.Minute},
		{progressInProgress, 7 * time.Hour},
		{progressAwaitInput, 7*time.Hour + 15*time.Minute},
		{progressInProgress, 8*time.Hour + 45*time.Minute},
		{progressAwaitInput, 8*time.Hour + 50*time.Minute},
	} {
		fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,$3,$4,$5,'fixture','operator',$2 FROM portal_requests WHERE id=$1`,
			proposalRequestID, march.Add(entry.at), i+2, secret(), entry.stage)
	}
	seedVerifiedDelivery(t, owner, proposalRequestID)
	fixtureExec(t, owner, `UPDATE portal_work_events SET recorded_at=$2 WHERE request_id=$1 AND kind='ready'`, proposalRequestID, march.Add(9*time.Hour))
	fixtureExec(t, owner, `UPDATE portal_project_handoffs SET verified_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(10*time.Hour))

	seedSharedOffer(t, owner, "private-client-key", march.Add(24*time.Hour), 5*time.Hour)
	seedSharedOffer(t, owner, "private-client-key", march.Add(-time.Second), 50*time.Hour)
	seedSharedOffer(t, owner, "other-workspace", march.Add(time.Hour), 20*time.Hour)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES('private-client-key','Fictional Bakery')`)

	b.signOut()
	configureOperatorBrowser(t, b)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, true})
	return b
}

func monthlyDeliverySection(html string) (string, bool) {
	_, section, ok := strings.Cut(html, `aria-labelledby="monthly-delivery-timing"`)
	section, _, _ = strings.Cut(section, "</section>")
	return strings.Join(strings.Fields(section), " "), ok
}

func seedSharedOffer(t *testing.T, owner *pgxpool.Pool, workspace string, shared time.Time, duration time.Duration) {
	t.Helper()
	id := secret()
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','Fictional request','Fictional brief',$3)`, id, workspace, shared.Add(-duration))
	fixtureExec(t, owner, `INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,
 operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,prepared_at)
 VALUES($1,$2,1,0,$3,'fixture','operator','Fictional scope','Fictional work','DKK',10000,0,'One payment','None',$4)`,
		id, workspace, secret(), shared)
	fixtureExec(t, owner, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
 action,submission_key,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,1,0,1,1,'share',$3,'fixture','operator',$4)`, id, workspace, secret(), shared)
}
