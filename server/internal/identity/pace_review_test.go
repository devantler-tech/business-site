package identity

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWorkReviewPaceHoldControlsTheFundedQueue(t *testing.T) {
	b, feature, _ := paidPaceFixture(t)
	triageSignIn(t, b, "pace-review-operator", "operator-workspace", "operator")
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-review-operator"),
	}
	const workspace = "private-client-key"
	seedPaceSponsor(t, q, secret(), workspace, time.Now())
	q.target(t, proposalRequestID, fixtureRepository)
	flags := append(acceptanceFlagNames(), "portal-pace-work")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true})
	path := "/portal/operator/requests/" + feature
	action := path + "/pace-review"
	assertPaceQueueCandidate(t, b, feature, 1)
	worker, err := workActor(fixtureWorker(b, "pace-review-worker"))
	if err != nil {
		t.Fatal(err)
	}
	var result string
	if err := b.pool.QueryRow(t.Context(), `SELECT public.portal_claim_work($1,$2,'pace',$3,NULL,NULL,NULL,
 queue_revision,issued_fence) FROM public.portal_work_candidates(ARRAY['pace']) WHERE request_id=$3`,
		worker, secret(), feature).Scan(&result); err != nil || result != "recorded" {
		t.Fatalf("the funded feature did not have a lease to stop: %q, %v", result, err)
	}

	pause := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "pace-review")
	pause.Set("reason", "legal")
	if status, _, _ := b.request(http.MethodPost, action, pause, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not put a funded feature on hold: %d", status)
	}
	assertPaceQueueCandidate(t, b, feature, 0)
	var active int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM public.portal_current_work($1)`, worker).Scan(&active); err != nil || active != 0 {
		t.Fatalf("the held feature retained its worker lease: %d, %v", active, err)
	}
	if status, _, _ := b.request(http.MethodPost, action, pause, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("repeating the same hold did not return its recorded decision: %d", status)
	}
	page := mustPage(t, b, path+"?lang=da")
	if !strings.Contains(page, "Sat på pause") || !strings.Contains(page, "Juridisk vurdering") {
		t.Fatal("the Danish operator page did not explain the recorded review hold")
	}
	resume := workNativeForm(t, page, "pace-review")
	if status, _, _ := b.request(http.MethodPost, action, resume, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not resume a reviewed feature: %d", status)
	}
	assertPaceQueueCandidate(t, b, feature, 1)

	var seen int64
	if err := q.owner.QueryRow(t.Context(), `INSERT INTO portal_work_events
 (request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject)
 VALUES($1,$2,$3,'held','hosting-price','https://fixture.invalid','fixture-operator') RETURNING seq`,
		feature, workspace, secret()).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	page = mustPage(t, b, path+"?lang=en")
	if !strings.Contains(page, "Waiting for the customer to approve the hosting price") || strings.Contains(page, ">Resume work<") {
		t.Fatal("the operator page did not explain the hosting-price hold without offering a resume")
	}
	resume.Set("seen", strconv.FormatInt(seen, 10))
	resume.Set("key", secret())
	if status, _, _ := b.request(http.MethodPost, action, resume, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a submitted resume bypassed the hosting-price hold: %d", status)
	}
	assertPaceQueueCandidate(t, b, feature, 0)

	triageSignIn(t, b, "pace-review-customer", workspace, "client")
	customer := authenticateExistingMember(t, b, "pace-review-customer")
	var incarnation string
	if err := q.owner.QueryRow(t.Context(), `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='client' AND NOT revoked`,
		customer.issuer, customer.subject, workspace).Scan(&incarnation); err != nil {
		t.Fatal(err)
	}
	if err := b.pool.QueryRow(t.Context(), `SELECT public.portal_record_pace_review($1,$2,$3,$4::uuid,$5,$6,'resumed',NULL)`,
		feature, customer.issuer, customer.subject, incarnation, seen, secret()).Scan(&result); err != nil || result != "denied" {
		t.Fatalf("the customer could mutate the operator review: %q, %v", result, err)
	}
	var visible int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM public.portal_pace_review_state($1,$2,$3,$4::uuid)`,
		feature, customer.issuer, customer.subject, incarnation).Scan(&visible); err != nil || visible != 0 {
		t.Fatalf("the customer could read the operator review: %d, %v", visible, err)
	}
}
