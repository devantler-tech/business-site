package identity

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fundedPaceReview is a paid feature that the operator has released.
func fundedPaceReview(t *testing.T, operator string) (*queueFixture, string) {
	t.Helper()
	q, feature := unreleasedPaceFeature(t, operator)
	q.releaseFeature(t, "recorded", feature, 0)
	return q, feature
}

func unreleasedPaceFeature(t *testing.T, operator string) (*queueFixture, string) {
	t.Helper()
	b, feature, _ := paidPaceFixture(t)
	triageSignIn(t, b, operator, "operator-workspace", "operator")
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, operator),
	}
	seedPaceSponsor(t, q, secret(), "private-client-key", time.Now())
	q.target(t, proposalRequestID, fixtureRepository)
	flags := append(acceptanceFlagNames(), "portal-pace-work")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true})
	return q, feature
}

func claimPaceReviewWork(t *testing.T, b *browserFixture, workerName, feature string) string {
	t.Helper()
	worker, err := workActor(fixtureWorker(b, workerName))
	if err != nil {
		t.Fatal(err)
	}
	var result string
	if err := b.pool.QueryRow(t.Context(), `SELECT public.portal_claim_work($1,$2,'pace',$3,NULL,NULL,NULL,
 queue_revision,issued_fence) FROM public.portal_work_candidates(ARRAY['pace']) WHERE request_id=$3`,
		worker, secret(), feature).Scan(&result); err != nil || result != "recorded" {
		t.Fatalf("the funded feature did not have a lease: %q, %v", result, err)
	}
	return worker
}

func TestWorkReviewPaceHoldControlsTheFundedQueue(t *testing.T) {
	q, feature := fundedPaceReview(t, "pace-review-operator")
	b := q.browserFixture
	const workspace = "private-client-key"
	path := "/portal/operator/requests/" + feature
	action := path + "/pace-review"
	assertPaceQueueCandidate(t, b, feature, 1)
	worker := claimPaceReviewWork(t, b, "pace-review-worker", feature)
	var result string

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
	pause.Set("key", secret())
	for _, loc := range []struct{ lang, message string }{
		{"en", "The review decision could not be saved"},
		{"da", "Vurderingen kunne ikke gemmes"},
	} {
		pause.Set("lang", loc.lang)
		status, body, _ := b.request(http.MethodPost, action, pause, b.site.URL)
		if status != http.StatusConflict || !strings.Contains(body, loc.message) ||
			!strings.Contains(body, path+"?lang="+loc.lang) || strings.Contains(body, "Sign-in could not be completed") {
			t.Fatalf("stale review did not offer to reopen the request in %s: %d", loc.lang, status)
		}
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

func TestWorkReviewPaceHoldSurvivesLeaseExpiryDuringRelease(t *testing.T) {
	q, feature := fundedPaceReview(t, "pace-expiry-operator")
	b := q.browserFixture
	path := "/portal/operator/requests/" + feature
	pause := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "pace-review")
	pause.Set("reason", "legal")

	// Give the synthetic claim a short window and cross its deadline inside
	// the UPDATE, before PostgreSQL's actual release guard runs. The sequence
	// proves the update was attempted even when the statement rolls back.
	fixtureExec(t, q.owner, `
 CREATE SEQUENCE public.fixture_pace_release_attempt;
 CREATE FUNCTION public.fixture_pace_lease_window() RETURNS trigger
 LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
 BEGIN
   IF TG_OP='INSERT' THEN
     NEW.expires_at := least(NEW.expires_at,clock_timestamp()+interval '2 seconds');
   ELSE
     PERFORM nextval('public.fixture_pace_release_attempt'::regclass);
     PERFORM pg_sleep_until(OLD.expires_at);
   END IF;
   RETURN NEW;
 END; $$;
 CREATE TRIGGER zzz_fixture_pace_expiry BEFORE INSERT ON portal_work_leases
 FOR EACH ROW EXECUTE FUNCTION public.fixture_pace_lease_window();
 CREATE TRIGGER aaa_fixture_pace_expiry BEFORE UPDATE ON portal_work_leases
 FOR EACH ROW EXECUTE FUNCTION public.fixture_pace_lease_window()`)
	defer fixtureExec(t, q.owner, `
 DROP TRIGGER aaa_fixture_pace_expiry ON portal_work_leases;
 DROP TRIGGER zzz_fixture_pace_expiry ON portal_work_leases;
 DROP FUNCTION public.fixture_pace_lease_window();
 DROP SEQUENCE public.fixture_pace_release_attempt`)

	claimPaceReviewWork(t, b, "pace-expiry-worker", feature)

	status, _, _ := b.request(http.MethodPost, path+"/pace-review", pause, b.site.URL)
	var attempted, expiredNaturally bool
	if err := q.owner.QueryRow(t.Context(), `SELECT
 (SELECT is_called FROM public.fixture_pace_release_attempt),
 (SELECT expires_at<=clock_timestamp() AND released_at IS NULL FROM portal_work_leases WHERE request_id=$1)`,
		feature).Scan(&attempted, &expiredNaturally); err != nil || !attempted || !expiredNaturally {
		t.Fatalf("the fixture did not cross the lease deadline during release: %t, %t, %v", attempted, expiredNaturally, err)
	}
	if status != http.StatusSeeOther {
		t.Fatalf("natural lease expiry discarded the review hold: %d", status)
	}
	assertPaceQueueCandidate(t, b, feature, 0)
	if page := mustPage(t, b, path+"?lang=en"); !strings.Contains(page, "On hold") {
		t.Fatal("the recorded hold was missing after the lease expired")
	}
}
