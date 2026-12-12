package identity

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const handoffReference = "https://github.com/devantler-tech/fictional-project/pull/42"
const handoffNote = "private fictional readiness note"

func projectHandoffFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	b.signOut()
	triageSignIn(t, b, "handoff-operator", "operator-workspace", "operator")
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, true})
	return b
}

func seedProjectHandoffReady(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT id,client_id,'devantler-tech/fictional-project','fixture','operator' FROM portal_requests WHERE id=$1`, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind,note,reference)
 SELECT id,client_id,1,$2,'ready',$3,$4 FROM portal_requests WHERE id=$1`, proposalRequestID, secret(), handoffNote, handoffReference)
}

func projectHandoffForm(t *testing.T, b *browserFixture, path, body string) url.Values {
	t.Helper()
	form := url.Values{"csrf_token": {b.csrf(path)}, "lang": {"en"}, "outcome": {"complete"}}
	for _, field := range []string{"handoff_key", "ready_event", "seen_event"} {
		value := regexp.MustCompile(`name="` + field + `" value="([^"]+)"`).FindStringSubmatch(body)
		if len(value) != 2 {
			t.Fatalf("handoff form did not bind %s", field)
		}
		form.Set(field, value[1])
	}
	return form
}

func recordProjectHandoffAndRetry(t *testing.T, b *browserFixture, path string, form url.Values) {
	t.Helper()
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("handoff or its identical retry failed", status)
		}
	}
}

func TestOperatorConfirmsCustomerHandoffFromTheCurrentReadyEvent(t *testing.T) {
	b := projectHandoffFixture(t)

	operatorPath := "/portal/operator/requests/" + proposalRequestID
	clientPath := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || strings.Contains(body, "Confirm customer handoff") {
		t.Fatal("an operator could confirm a handoff without a reviewed candidate", status)
	}

	owner := migrationDB(t)
	seedProjectHandoffReady(t, owner)
	var canWrite, exposesReference bool
	if err := b.pool.QueryRow(t.Context(), `SELECT has_table_privilege(current_user,'portal_project_handoffs','INSERT'),
 EXISTS(SELECT 1 FROM public.portal_project_handoff_candidate(
   $1,'private-client-key','https://foreign.example.test','forged','00000000-0000-0000-0000-000000000001'))`,
		proposalRequestID).Scan(&canWrite, &exposesReference); err != nil || canWrite || exposesReference {
		t.Fatal("the runtime could bypass verification or read a private reference for a forged operator", err)
	}
	status, body, _ = b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Confirm customer handoff") || !strings.Contains(body, handoffReference) {
		t.Fatal("operator could not review the current handoff candidate", status)
	}
	form := projectHandoffForm(t, b, operatorPath, body)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,note,operator_issuer,operator_subject)
 SELECT id,client_id,$2,'note','Private note recorded after opening the form','fixture','operator'
 FROM portal_requests WHERE id=$1`, proposalRequestID, secret())
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("handoff accepted a stale queue event", status)
	}
	status, body, _ = b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK {
		t.Fatal("operator could not refresh the handoff form", status)
	}
	form = projectHandoffForm(t, b, operatorPath, body)
	recordProjectHandoffAndRetry(t, b, operatorPath, form)
	var finished int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_work_events WHERE request_id=$1 AND kind='finished'`, proposalRequestID).Scan(&finished); err != nil || finished != 1 {
		t.Fatalf("expected one finished event, got %d: %v", finished, err)
	}
	changed := make(url.Values)
	copyForm(changed, form)
	changed.Set("outcome", "partial")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", changed, b.site.URL); status != http.StatusConflict {
		t.Fatal("handoff retry changed the verified outcome", status)
	}
	if strings.Contains(mustPage(t, b, operatorPath), `id="work-start-to-handoff"`) {
		t.Fatal("delivery timing appeared despite missing work start evidence")
	}

	status, body = signedInProjectCustomerView(b, clientPath)
	if status != http.StatusOK || !strings.Contains(body, "Leveret til dig") ||
		strings.Contains(body, handoffReference) || strings.Contains(body, handoffNote) || strings.Contains(body, "/handoff") {
		t.Fatal("customer could not see the handoff status without private evidence", status)
	}
	progress, original := strings.Index(body, "Leveret til dig"), strings.Index(body, `<details class="offer-original-request">`)
	if original >= 0 && progress > original {
		t.Fatal("the customer had to expand the original request to see the handoff")
	}
	form.Set("csrf_token", b.csrf(clientPath))
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusForbidden {
		t.Fatal("customer could confirm a handoff", status)
	}
	b.signOut()
	triageSignIn(t, b, "other-handoff-customer", "other-handoff-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusNotFound {
		t.Fatal("a different customer could see the handoff", status)
	}
}

func TestOperatorCanConfirmOnlyPartialDeliveryAfterWithdrawal(t *testing.T) {
	b := projectHandoffFixture(t)
	seedProjectHandoffReady(t, migrationDB(t))
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	withdraw(t, b)

	b.signOut()
	b.as("handoff-operator")
	b.finish(b.start())
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || !strings.Contains(body, `value="partial"`) || strings.Contains(body, `value="complete"`) {
		t.Fatal("a withdrawn order did not present only the partial delivery option", status)
	}
	form := projectHandoffForm(t, b, operatorPath, body)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("a withdrawn order accepted a full handoff", status)
	}
	form.Set("outcome", "partial")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("a verified partial handoff was refused", status)
	}

	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Part of the work was delivered") || strings.Contains(body, handoffReference) {
		t.Fatal("customer could not distinguish a verified partial handoff from a full delivery", status)
	}
}

func TestOperatorSeesTimeFromRecordedStartToVerifiedDelivery(t *testing.T) {
	for _, outcome := range []string{"complete", "partial"} {
		t.Run(outcome, func(t *testing.T) {
			b := projectHandoffFixture(t)
			owner := migrationDB(t)
			fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,recorded_at,operator_issuer,operator_subject)
 SELECT request_id,client_id,1,$2,'in-progress',placed_at,'fixture','operator' FROM portal_orders WHERE request_id=$1`, proposalRequestID, secret())
			seedProjectHandoffReady(t, owner)
			operatorPath := "/portal/operator/requests/" + proposalRequestID
			const durationID = `id="work-start-to-handoff"`
			before := mustPage(t, b, operatorPath+"?lang=en")
			if !strings.Contains(before, `id="order-to-work-start"`) || strings.Contains(before, durationID) {
				t.Fatal("an unconfirmed handoff must leave delivery timing absent")
			}
			form := projectHandoffForm(t, b, operatorPath, before)
			form.Set("outcome", outcome)
			recordProjectHandoffAndRetry(t, b, operatorPath, form)
			for _, labels := range []struct{ lang, complete, partial string }{
				{"en", "Work start to delivery", "Work start to partial delivery"},
				{"da", "Fra opstart til levering", "Fra opstart til delvis levering"},
			} {
				label := labels.complete
				if outcome == "partial" {
					label = labels.partial
				}
				body := mustPage(t, b, operatorPath+"?lang="+labels.lang)
				_, delivery, found := strings.Cut(body, durationID)
				delivery, _, _ = strings.Cut(delivery, "</div>")
				if !found || !strings.Contains(delivery, "<dt>"+label+"</dt>") || !strings.Contains(delivery, " min</dd>") {
					t.Fatalf("%s operator page did not show the %s delivery duration", labels.lang, outcome)
				}
			}
			status, body := signedInProjectCustomerView(b, "/portal/requests/"+proposalRequestID)
			if status != http.StatusOK || strings.Contains(body, durationID) {
				t.Fatal("operator delivery timing leaked into the customer view", status)
			}
		})
	}
}
