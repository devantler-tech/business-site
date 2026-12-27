package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkFundingPaceRequiresTheAcceptedMonthlyPayment(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	asOf := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "", "")
	seedPaceSettlement(t, b, order, "2026-03", asOf.Add(-time.Hour), 60_000)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "", "")
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_charges
 SET gross_minor=59900,net_minor=47920,vat_minor=11980`)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")
	assertPaceFunding(t, b, request, "another-workspace", asOf, "", "")
	seedPaceSettlement(t, b, order, "2026-02", asOf.AddDate(0, -1, 0), 59_900)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture' FROM portal_order_charges WHERE period='2026-03'`)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "", "")
}

func TestWorkFundingPaceShowsConfirmedPaymentInTriage(t *testing.T) {
	b, request := paidPaceTriageFixture(t)
	assertPaceTriageLabel(t, b, request, map[string]string{"en": "Pace payment confirmed", "da": "Pace-betaling bekræftet"})
}

func assertPaceTriageLabel(t *testing.T, b *browserFixture, request string, labels map[string]string) {
	t.Helper()
	for lang, label := range labels {
		status, body, _ := b.request(http.MethodGet, "/portal/operator/requests/"+request+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, label) {
			t.Fatalf("the %s triage page did not show the expected Pace funding: %d", lang, status)
		}
	}
}

func TestWorkFundingPaceTriageRefusesAfterSignOut(t *testing.T) {
	b, request := paidPaceTriageFixture(t)
	provider := installReadProvider(t, b, "portal-pace-work", 2, "portal-pace-work")
	release := onceRelease(provider.release)
	result, _ := startBrowserRequest(t, b, http.MethodGet, "/portal/operator/requests/"+request, nil, "", release)
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("triage did not reach the final Pace flag evaluation")
	}
	fixtureExec(t, b.pool, `DELETE FROM portal_sessions`)
	release()
	select {
	case got := <-result:
		if got.status != http.StatusForbidden || strings.Contains(got.body, "Pace payment") || strings.Contains(got.body, "Fictional proposal request") {
			t.Fatalf("triage returned private evidence after sign-out: %d", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("triage did not respond after sign-out")
	}
}

func TestWorkFundingPaceGraceEndsInCopenhagenAndNeverExtendsAnEndedOrder(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	cutoff := time.Date(2026, 3, 14, 23, 0, 0, 0, time.UTC)
	seedPaceSettlement(t, b, order, "2026-02", cutoff.AddDate(0, -1, 0), 59_900)
	assertPaceFunding(t, b, request, "private-client-key", cutoff.Add(-time.Second), "slow", "2026-02")
	assertPaceFunding(t, b, request, "private-client-key", cutoff, "", "")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,'2026-02-01','operator','https://fixture.invalid','fixture-operator' FROM portal_orders`)
	assertPaceFunding(t, b, request, "private-client-key", cutoff.Add(-time.Second), "", "")
}

func TestWorkFundingPaceEndsWhenCardCancellationTakesEffect(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	cancellation := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET collection='card';
 INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,'2026-03-01','stripe' FROM portal_orders;
 INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at)
 SELECT 'sub_fixture',id,'2026-03-10T12:00:00Z' FROM portal_orders`)
	seedPaceSettlement(t, b, order, "2026-03", cancellation.Add(-time.Hour), 59_900)
	assertPaceFunding(t, b, request, "private-client-key", cancellation.Add(-time.Second), "slow", "2026-03")
	assertPaceFunding(t, b, request, "private-client-key", cancellation, "", "")
}

func TestWorkFundingPaceCanComeFromAnotherProjectInTheSameWorkspace(t *testing.T) {
	b, request, _ := paidPaceFixture(t)
	triageSignIn(t, b, "pace-sponsor-operator", "operator-workspace", "operator")
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-sponsor-operator"),
	}
	asOf := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	seedPaceSponsor(t, q, thirdFixtureRequest, "other-pace-workspace", asOf)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "", "")
	sponsor := seedPaceSponsor(t, q, secret(), "private-client-key", asOf)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")
	var gotOrder string
	if err := b.pool.QueryRow(t.Context(), `SELECT payment_order FROM portal_pace_funding($1,$2,$3)`,
		request, "private-client-key", asOf).Scan(&gotOrder); err != nil || gotOrder != sponsor {
		t.Fatal("the Pace funding did not bind the workspace's actual sponsoring order", err)
	}
}

func TestWorkQueuePaceCandidateUsesItsLinkedProjectsRepository(t *testing.T) {
	b, feature, projectOrder := paidPaceFixture(t)
	triageSignIn(t, b, "pace-queue-operator", "operator-workspace", "operator")
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-queue-operator"),
	}
	now := time.Now()
	const workspace = "private-client-key"
	const linkedRepository = "devantler-tech/fictional-linked-project"
	foreignProject, sponsoringProject := secret(), secret()
	seedPaceSponsor(t, q, foreignProject, "other-pace-workspace", now)
	q.target(t, foreignProject, "devantler-tech/fictional-foreign-project")
	q.target(t, feature, "devantler-tech/fictional-feature-override")
	assertPaceQueueCandidate(t, b, feature, 0)

	sponsor := seedPaceSponsor(t, q, sponsoringProject, workspace, now)
	q.target(t, sponsoringProject, "devantler-tech/fictional-sponsoring-project")
	assertPaceQueueCandidate(t, b, feature, 0)

	q.releaseFeature(t, "recorded", feature, 0)
	assertPaceQueueCandidate(t, b, feature, 0)
	setEligibilityFlags(t, b, paceQueueFlags())
	q.worker = fixtureWorker(b, "fictional-worker")
	q.idle(t, "a released feature with only the sponsor's repository")
	q.target(t, proposalRequestID, linkedRepository)
	assertPaceQueueCandidate(t, b, feature, 1)
	var repository, payment, tier, period string
	if err := q.owner.QueryRow(t.Context(), `SELECT repository,payment_order,tier,period
	FROM public.portal_pace_work_candidate($1,$2,$3)`, feature, workspace, now).Scan(&repository, &payment, &tier, &period); err != nil {
		t.Fatal("read the feature's bound repository and funding", err)
	}
	if repository != linkedRepository || payment != sponsor || tier != "slow" || period != monthPeriod(currentMonth(now)) {
		t.Fatalf("the queue changed the linked project or sponsor: %q, %q, %q, %q", repository, payment, tier, period)
	}
	lease := q.claims(t, feature, "")
	if lease.Repository != linkedRepository {
		t.Fatal("the worker was sent to a different project")
	}
	q.decide(t, "recorded", feature, nil, "held", "hosting-price", nil)
	assertPaceQueueCandidate(t, b, feature, 0)
	q.decide(t, "recorded", feature, nil, "resumed", nil, nil)
	assertPaceQueueCandidate(t, b, feature, 0)
	q.releaseFeature(t, "conflict", feature, 0)
	lease.Event = q.latest(t, feature, nil)
	q.refuses(t, "a hosting price hold followed by a generic resume", workStopped, lease)
	report := workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: "ready", Note: "Fictional review"}
	if err := q.svc.releaseWork(t.Context(), q.worker, report, admitted); !errors.Is(err, workStopped) {
		t.Fatalf("a readiness report bypassed a price hold: %v", err)
	}
	q.release(t, lease, "paused")
	q.idle(t, "a generic resume without customer acceptance")

	// Another feature keeps its original project and sponsor. A dispute
	// must independently stop this one, even though its hosting price fits.
	next := q.feature(t, projectOrder, now)
	q.releaseFeature(t, "recorded", next, 0)
	assertPaceQueueCandidate(t, b, next, 1)
	q.release(t, q.claims(t, next, ""), "paused")
	fixtureExec(t, q.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
	VALUES($1,$2,'disputed','du_fixture_queue')`, sponsor, period)
	assertPaceQueueCandidate(t, b, next, 0)
}

func assertPaceQueueCandidate(t *testing.T, b *browserFixture, feature string, want int) {
	t.Helper()
	var got int
	err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM public.portal_work_candidates(ARRAY['pace'])
	WHERE request_id=$1 AND class='pace' AND state='valid' AND authorization_id IS NULL`, feature).Scan(&got)
	if err != nil || got != want {
		t.Fatalf("the work queue returned %d eligible Pace candidates, want %d: %v", got, want, err)
	}
}

func seedPaceSponsor(t *testing.T, q *queueFixture, request, workspace string, asOf time.Time) string {
	t.Helper()
	q.project(t, request, workspace, asOf.AddDate(0, -2, 0))
	var order string
	if err := q.owner.QueryRow(t.Context(), `UPDATE portal_orders
 SET monthly_minor=monthly_minor+50000,monthly_from='2026-02-01',placed_at='2026-01-15T12:00:00Z'
 WHERE request_id=$1 RETURNING id`, request).Scan(&order); err != nil {
		t.Fatal("prepare the fictional sponsor", err)
	}
	fixtureExec(t, q.owner, `INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor)
 VALUES($1,'pace-slow','monthly',1,50000)`, order)
	seedPaceSettlement(t, q.browserFixture, order, monthPeriod(currentMonth(asOf)), asOf.Add(-time.Hour), 59_900)
	return order
}

func paidPaceFixture(t *testing.T) (*browserFixture, string, string) {
	t.Helper()
	b := billingFixture(t)
	request, order := placePaceOrder(t, b, "invoice")
	return b, request, order
}

func TestWorkFundingPaceForAnInternalOrder(t *testing.T) {
	b := internalOrderFixture(t, "devantler-tech")
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')`)
	request, order := placePaceOrder(t, b, "internal")
	renewal := time.Date(2026, 3, 31, 22, 0, 0, 0, time.UTC)
	assertPaceFunding(t, b, request, "devantler-tech", renewal, "slow", "2026-04")
	assertPaceFunding(t, b, request, "another-workspace", renewal, "", "")
	var charges int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_order_charges WHERE order_id=$1`, order).Scan(&charges); err != nil || charges != 0 {
		t.Fatalf("internal Pace created charges: %d, %v", charges, err)
	}
	triageSignIn(t, b, "pace-funding-operator", "operator-workspace", "operator")
	assertPaceTriageLabel(t, b, request, map[string]string{"en": "Pace funded by Devantler Tech", "da": "Devantler Tech betaler for Pace"})
	assertInternalPaceCannotFundAPaidProject(t, b, renewal)
	fixtureExec(t, owner, `INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject)
 VALUES($1,'pace-slow','2026-03-01','https://fixture.invalid','internal-test-client')`, order)
	assertPaceFunding(t, b, request, "devantler-tech", renewal.Add(-time.Second), "slow", "2026-03")
	assertPaceFunding(t, b, request, "devantler-tech", renewal, "", "")
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,client_issuer,client_subject)
 VALUES($1,'2026-03-01','client','https://fixture.invalid','internal-test-client')`, order)
	assertProjectRenewal(t, b, "devantler-tech", order, renewal)
}

func assertInternalPaceCannotFundAPaidProject(t *testing.T, b *browserFixture, at time.Time) {
	t.Helper()
	const workspace = "devantler-tech"
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-funding-operator"),
	}
	project, feature := secret(), secret()
	q.project(t, project, workspace, at.AddDate(0, -2, 0))
	fixtureExec(t, q.owner, `WITH paid AS (
 UPDATE portal_orders SET placed_at=$2,monthly_from='2026-03-01' WHERE request_id=$1
 RETURNING id,client_id
 ) INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at,project_order_id)
 SELECT $3,client_id,$3,'website','Fictional request','Fictional feature',$2,id FROM paid`, project, at.AddDate(0, -1, 0), feature)
	assertPaceFunding(t, b, feature, workspace, at, "", "")
}

func placePaceOrder(t *testing.T, b *browserFixture, collection string) (string, string) {
	t.Helper()
	form, _ := orderFormFields(t, b, "en")
	form.Set("collection", collection)
	orderPace(t, b, form, "pace-slow")
	var order string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, proposalRequestID).Scan(&order); err != nil {
		t.Fatal("read the fictional order", err)
	}
	enablePaceRequestFixture(t, b)
	_, receipt := submitPaceRequest(t, b, order)
	location, err := url.Parse(receipt)
	if err != nil || !strings.HasPrefix(location.Path, "/portal/requests/") {
		t.Fatal("invalid fictional feature receipt", err)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders
 SET monthly_from='2026-02-01',placed_at='2026-01-15T12:00:00Z' WHERE monthly_minor > 0;
 UPDATE portal_requests SET submitted_at='2026-02-01T12:00:00Z' WHERE project_order_id IS NOT NULL`)
	return strings.TrimPrefix(location.Path, "/portal/requests/"), order
}

func paidPaceTriageFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	b, request, order := paidPaceFixture(t)
	now := time.Now()
	seedPaceSettlement(t, b, order, monthPeriod(currentMonth(now)), now.Add(-time.Hour), 59_900)
	triageSignIn(t, b, "pace-funding-operator", "operator-workspace", "operator")
	return b, request
}

func seedPaceSettlement(t *testing.T, b *browserFixture, order, period string, settled time.Time, gross int64) {
	t.Helper()
	net := gross * 4 / 5
	_, err := b.pool.Exec(t.Context(), `
		INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
		VALUES($1,$2,'portal-'||$1||'-'||$2,$3,$4,$3::bigint-$4::bigint,'settled','fictional-invoice',$5)`,
		order, period, gross, net, settled)
	if err != nil {
		t.Fatal("seed fictional monthly settlement", err)
	}
}

func assertPaceFunding(t *testing.T, b *browserFixture, request, workspace string, asOf time.Time, tier, period string) {
	t.Helper()
	var gotTier, gotPeriod string
	err := b.pool.QueryRow(t.Context(), `SELECT tier,period FROM portal_pace_funding($1,$2,$3)`,
		request, workspace, asOf).Scan(&gotTier, &gotPeriod)
	if tier == "" && errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil || gotTier != tier || gotPeriod != period {
		t.Fatalf("Pace funding = %q in %q, want %q in %q: %v", gotTier, gotPeriod, tier, period, err)
	}
}

// Exercise the condition shared by the picker, request intake and operator
// controls. Bind the transaction clock so the test can straddle the renewal.
func assertProjectRenewal(t *testing.T, b *browserFixture, client, order string, renewal time.Time) {
	t.Helper()
	condition := strings.Replace(billsMonthly, "now()", "$3::timestamptz", 1)
	for _, at := range []time.Time{renewal.Add(-time.Microsecond), renewal} {
		var active bool
		if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (
 SELECT 1 FROM portal_orders o WHERE o.id=$2 AND `+condition+`)`, client, order, at).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != at.Before(renewal) {
			t.Errorf("monthly project active=%v at %s, renewal %s", active, at, renewal)
		}
	}
}

func TestWorkFundingPaceEndsAtThePaymentMethodsRenewal(t *testing.T) {
	renewal := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	for _, collection := range []string{"card", "invoice"} {
		t.Run(collection, func(t *testing.T) {
			b, request, order := paidPaceFixture(t)
			owner := migrationDB(t)
			fixtureExec(t, owner, `UPDATE portal_orders SET collection=$1 WHERE id=$2`, collection, order)
			fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,client_issuer,client_subject)
 VALUES($1,'2026-03-01','client','https://fixture.invalid','fixture-customer')`, order)
			seedPaceSettlement(t, b, order, "2026-03", renewal.AddDate(0, -1, 0), 59_900)
			assertPaceFunding(t, b, request, "private-client-key", renewal.Add(-3*time.Hour), "slow", "2026-03")
			beforeUTC := renewal.Add(-30 * time.Minute)
			if collection == "card" {
				assertProjectRenewal(t, b, "private-client-key", order, renewal)
				assertPaceFunding(t, b, request, "private-client-key", beforeUTC, "slow", "2026-03")
			} else {
				assertProjectRenewal(t, b, "private-client-key", order, time.Date(2026, time.April, 1, 0, 0, 0, 0, copenhagen))
				assertPaceFunding(t, b, request, "private-client-key", beforeUTC, "", "")
			}
			assertPaceFunding(t, b, request, "private-client-key", renewal, "", "")
		})
	}
}

func TestWorkFundingPaceChangeRequiresMatchingPaidTier(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	owner := migrationDB(t)
	renewal := time.Date(2026, 4, 1, 0, 0, 0, 0, copenhagen)
	change := secret()
	fixtureExec(t, owner, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES ($1,$2,'pace-medium',150000,159900,'2026-04-01','2026-03-10T12:00:00Z',
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture',true)`, change, order)
	fixtureExec(t, owner, `INSERT INTO portal_pace_notice_receipts(change_id,acknowledged_at,withdrawal_ends_at,effective_month)
 VALUES($1,'2026-03-10T13:00:00Z','2026-03-25T00:00:00Z','2026-04-01')`, change)
	seedPaceSettlement(t, b, order, "2026-03", renewal.AddDate(0, -1, 0), 59900)
	assertPaceFunding(t, b, request, "private-client-key", renewal.Add(-time.Second), "slow", "2026-03")
	assertPaceFunding(t, b, request, "private-client-key", renewal, "", "")
	seedPaceSettlement(t, b, order, "2026-04", renewal.Add(time.Hour), 159900)
	assertPaceFunding(t, b, request, "private-client-key", renewal.Add(2*time.Hour), "medium", "2026-04")
}
