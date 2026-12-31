package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestOperatorRecordsDeliveredWorkAtCloseout(t *testing.T) {
	b := projectHandoffFixture(t)
	setReviewQueueFixtureFlags(t, b, true, true)
	owner := migrationDB(t)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	clientPath := "/portal/requests/" + proposalRequestID

	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Mark as delivered") {
		t.Fatalf("the operator could not record delivery outside the work queue: %d", status)
	}
	if strings.Contains(body, `class="button" href="#review-delivery"`) {
		t.Fatal("a manual closeout was presented as a pending delivery review")
	}
	form := workNativeForm(t, mustPage(t, b, operatorPath+"?lang=en&tab=delivery&part=1"), "closeout")
	if form.Get("outcome") != "partial" || form.Has("order") || form.Has("final_decision") {
		t.Fatal("partial delivery asks to complete the order")
	}
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/closeout", form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("closeout without a record of what was delivered returned %d", status)
	}
	const evidence = "Delivered the fictional configuration guide."
	form.Set("delivery_evidence", evidence)
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, operatorPath+"/closeout", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the closeout or its identical retry returned %d", status)
		}
	}
	form.Set("delivery_evidence", "A different fictional delivery.")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/closeout", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the retry could change the delivery evidence: %d", status)
	}
	var recorded bool
	if err := owner.QueryRow(t.Context(), `SELECT count(*) = 1 AND bool_and(h.ready_event IS NULL
   AND h.outcome='partial' AND e.kind='finished' AND e.note=$2
   AND q.verified_at=h.verified_at AND (q.issuer,q.subject)=(o.client_issuer,o.client_subject))
 FROM portal_project_handoffs h JOIN portal_work_events e ON e.seq=h.finished_event
 JOIN portal_review_invitation_queue q ON q.handoff_event=h.finished_event
 JOIN portal_orders o ON (o.request_id,o.client_id)=(h.request_id,h.client_id)
 WHERE h.request_id=$1`, proposalRequestID, evidence).Scan(&recorded); err != nil || !recorded {
		t.Fatalf("the recorded delivery did not bind exactly one invitation to the ordering account: %t, %v", recorded, err)
	}
	if body := mustPage(t, b, operatorPath); !strings.Contains(body, evidence) {
		t.Fatal("the operator could not read the delivery record")
	} else if strings.Contains(body, `id="work-start-to-review"`) || strings.Contains(body, `id="review-to-handoff"`) {
		t.Fatal("a manual closeout displayed timing for a review that did not occur")
	}

	status, body = signedInProjectCustomerView(b, clientPath)
	if status != http.StatusOK || !strings.Contains(body, "En del af arbejdet er leveret") ||
		strings.Contains(body, evidence) || strings.Contains(body, "/closeout") {
		t.Fatalf("the customer could not read the delivery outcome privately: %d", status)
	}
	form.Set("csrf_token", b.csrf(clientPath))
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/closeout", form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a customer could record delivery on the operator's behalf: %d", status)
	}
	b.signOut()
	triageSignIn(t, b, "other-closeout-customer", "other-closeout-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusNotFound {
		t.Fatalf("the closeout was visible in a different workspace: %d", status)
	}
}

func TestOperatorCloseoutUsesCurrentWithdrawalAndEvent(t *testing.T) {
	b := projectHandoffFixture(t)
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	withdraw(t, b)

	b.signOut()
	b.as("handoff-operator")
	b.finish(b.start())
	path := "/portal/operator/requests/" + proposalRequestID
	body := mustPage(t, b, path+"?lang=da")
	if !strings.Contains(body, "Registrer delvis levering") || strings.Contains(body, `value="complete"`) {
		t.Fatal("the Danish closeout did not limit delivery to a partial outcome")
	}
	form := workNativeForm(t, body, "closeout")
	form.Set("delivery_evidence", "Delivered part of the fictional service.")
	form.Set("outcome", "complete")
	if status, _, _ := b.request(http.MethodPost, path+"/closeout", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a withdrawn order accepted full closeout: %d", status)
	}
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,note,operator_issuer,operator_subject)
 SELECT id,client_id,$2,'note','Fictional later record','fixture','operator' FROM portal_requests WHERE id=$1`,
		proposalRequestID, secret())
	form.Set("outcome", "partial")
	if status, _, _ := b.request(http.MethodPost, path+"/closeout", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("an older closeout replaced the current work history: %d", status)
	}
	current := workNativeForm(t, mustPage(t, b, path), "closeout")
	current.Set("outcome", "partial")
	current.Set("delivery_evidence", form.Get("delivery_evidence"))
	if status, _, _ := b.request(http.MethodPost, path+"/closeout", current, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the current and verified partial delivery returned %d", status)
	}
	var invitations int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&invitations); err != nil || invitations != 0 {
		t.Fatalf("the disabled invitation setting queued a delivery: %d, %v", invitations, err)
	}
}
