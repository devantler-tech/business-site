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
	seedPaceSettlement(t, q.browserFixture, order, "2026-03", asOf.Add(-time.Hour), 59_900)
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
	form.Set("addon", "pace-slow:1:500")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("fictional Pace order returned %d", status)
	}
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
				assertPaceFunding(t, b, request, "private-client-key", beforeUTC, "slow", "2026-03")
			} else {
				assertPaceFunding(t, b, request, "private-client-key", beforeUTC, "", "")
			}
			assertPaceFunding(t, b, request, "private-client-key", renewal, "", "")
		})
	}
}
