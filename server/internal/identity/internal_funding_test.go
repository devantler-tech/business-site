package identity

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestInternalFundingBindsTheOriginalWorkspace(t *testing.T) {
	ctx := t.Context()
	runtime := fixtureDB(t)
	migrator := migrationDB(t)

	if _, err := runtime.Exec(ctx, "INSERT INTO portal_workspaces(id) VALUES ('devantler-tech'), ('customer-workspace')"); err != nil {
		t.Fatal(err)
	}
	expectGrant := func(workspace string, want bool) {
		t.Helper()
		var allowed bool
		err := runtime.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM portal_internal_funding_workspaces WHERE workspace_id=$1)", workspace).Scan(&allowed)
		if err != nil || allowed != want {
			t.Fatalf("internal funding for %s = %v, want %v: %v", workspace, allowed, want, err)
		}
	}
	expectGrant("devantler-tech", false)

	if _, err := migrator.Exec(ctx, "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')"); err != nil {
		t.Fatal(err)
	}
	expectGrant("devantler-tech", true)
	expectGrant("customer-workspace", false)

	for _, statement := range []string{
		"INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('customer-workspace')",
		"UPDATE portal_internal_funding_workspaces SET workspace_id='customer-workspace'",
		"DELETE FROM portal_internal_funding_workspaces",
	} {
		var denied *pgconn.PgError
		if _, err := runtime.Exec(ctx, statement); !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("the web role can change workspace funding: %v", err)
		}
	}
	var invalid *pgconn.PgError
	if _, err := migrator.Exec(ctx, "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('customer-workspace')"); !errors.As(err, &invalid) || invalid.Code != "23514" {
		t.Fatalf("the entitlement admitted an ordinary workspace: %v", err)
	}

	if _, err := migrator.Exec(ctx, "DELETE FROM portal_workspaces WHERE id='devantler-tech'"); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Exec(ctx, "INSERT INTO portal_workspaces(id) VALUES ('devantler-tech')"); err != nil {
		t.Fatal(err)
	}
	expectGrant("devantler-tech", false)
}

func TestInternalOrderWithBillingDisabled(t *testing.T) {
	b := internalOrderFixture(t, "devantler-tech")
	migrator := migrationDB(t)
	if _, err := migrator.Exec(t.Context(), "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')"); err != nil {
		t.Fatal(err)
	}
	path := "/portal/requests/" + proposalRequestID
	for lang, price := range map[string]string{"en": "0 DKK to pay", "da": "0 DKK at betale"} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, price) || !strings.Contains(body, "2995 DKK") || !strings.Contains(body, "99 DKK") ||
			strings.Contains(body, `name="collection" value="invoice"`) || strings.Contains(body, `name="collection" value="card"`) {
			t.Fatalf("%s internal checkout status %d did not show catalogue and zero payable prices alone", lang, status)
		}
	}
	form, _ := orderFormFields(t, b, "en")
	form.Set("collection", "invoice")
	internalOrderFlags(t, b, true)
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("the approved workspace could submit a paid order: %d", status)
	}
	internalOrderFlags(t, b, false)
	form.Set("collection", "internal")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("internal order or its retry failed: %d", status)
		}
	}
	var orders, checkoutEffects int
	if err := b.pool.QueryRow(t.Context(), `SELECT
    (SELECT count(*) FROM portal_orders WHERE client_id='devantler-tech' AND collection='internal' AND one_time_minor=299500 AND monthly_minor=9900),
    (SELECT count(*) FROM portal_order_charges) + (SELECT count(*) FROM portal_card_checkouts) +
    (SELECT count(*) FROM portal_numina_contacts) + (SELECT count(*) FROM portal_launch_places)`).Scan(&orders, &checkoutEffects); err != nil || orders != 1 || checkoutEffects != 0 {
		t.Fatalf("internal order did not retain the agreed price independently of billing: orders=%d effects=%d err=%v", orders, checkoutEffects, err)
	}
	status, body, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "End monthly services") ||
		!strings.Contains(body, "One-time list price") || !strings.Contains(body, "Monthly list price") ||
		strings.Contains(body, "Monthly services end") {
		t.Fatalf("internal monthly order could not be ended from the receipt: %d", status)
	}
	var order string
	if err := b.pool.QueryRow(t.Context(), "SELECT id FROM portal_orders WHERE request_id=$1", proposalRequestID).Scan(&order); err != nil {
		t.Fatal(err)
	}
	end := workNativeForm(t, body, "requests/"+proposalRequestID+"/order-end")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path+"/order-end", end, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("internal monthly end or retry returned %d", status)
		}
	}
	status, body, _ = b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Monthly services end") || strings.Contains(body, "End monthly services") {
		t.Fatalf("internal monthly end was not reflected on the receipt: %d", status)
	}
	var ends int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_order_ends
 WHERE order_id=$1 AND source='client' AND NOT EXISTS (SELECT 1 FROM portal_order_charges WHERE order_id=$1)`, order).Scan(&ends); err != nil || ends != 1 {
		t.Fatalf("internal ending should record one service end without a charge: count=%d err=%v", ends, err)
	}
}

func TestCustomerCannotChooseInternalFunding(t *testing.T) {
	b := internalOrderFixture(t, "customer-workspace")
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "0 DKK to pay") {
		t.Fatalf("ordinary customer was offered internal ordering: %d", status)
	}
	_, termsHash := b.svc.termsFor("en", false)
	var acceptance string
	if err := b.pool.QueryRow(t.Context(), "SELECT id FROM portal_proposal_acceptances WHERE request_id=$1", proposalRequestID).Scan(&acceptance); err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"csrf_token": {b.csrf("/portal/contact")},
		"lang":       {"en"},
		"acceptance": {acceptance},
		"collection": {"internal"},
		"terms_hash": {termsHash},
	}
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("ordinary customer could submit internal order: %d", status)
	}
	var invalid *pgconn.PgError
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_orders(
    id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,
    one_time_minor,monthly_minor,monthly_from)
 SELECT $1,request_id,client_id,id,client_issuer,client_subject,'internal',299500,9900,DATE '2027-01-01'
 FROM portal_proposal_acceptances WHERE id=$2`, secret(), acceptance); !errors.As(err, &invalid) ||
		invalid.Code != "23503" || invalid.ConstraintName != "portal_orders_internal_funding_workspace_fkey" {
		t.Fatalf("the database did not enforce internal order funding: %v", err)
	}
}

func TestInternalOrderCanRecordAcceptedHostingWithoutCharges(t *testing.T) {
	b := internalOrderWithProposal(t, "devantler-tech", func(t *testing.T, b *browserFixture) url.Values {
		return serviceProposalForm(t, b, proposalServiceSoftware)
	})
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')`)
	form, _ := orderFormFields(t, b, "en")
	form.Set("collection", "internal")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("internal hosting order returned %d", status)
	}
	b.signOut()
	b.as("internal-test-operator")
	b.finish(b.start())
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-hosting-periods", "portal-internal-ordering"), []any{true, true, true, true, true, true, true, true})
	detail := "/portal/operator/requests/" + proposalRequestID
	status, page, _ := b.request(http.MethodGet, detail+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Record hosting period") {
		t.Fatalf("operator did not see the hosting action: %d", status)
	}
	var acceptance string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_proposal_acceptances WHERE request_id=$1`, proposalRequestID).Scan(&acceptance); err != nil {
		t.Fatal(err)
	}
	start, end := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
	period := url.Values{"csrf_token": {hostingFormField(t, page, "csrf_token")}, "period_id": {hostingFormField(t, page, "period_id")}, "acceptance_id": {acceptance},
		"start_date": {start.Format(time.DateOnly)}, "start_time": {start.Format("15:04")},
		"end_date": {end.Format(time.DateOnly)}, "end_time": {end.Format("15:04")}, "confirm": {"yes"}, "lang": {"en"}}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, detail+"/hosting-periods", period, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("internal hosting period or identical retry returned %d", status)
		}
	}
	var coverage int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_hosting_period_revisions h
 JOIN portal_orders o ON o.acceptance_id=h.acceptance_id AND o.client_id=h.client_id
 WHERE h.request_id=$1 AND h.scope='Hosting and routine maintenance' AND o.collection='internal'
 AND NOT EXISTS (SELECT 1 FROM portal_order_charges c WHERE c.order_id=o.id)`, proposalRequestID).Scan(&coverage); err != nil || coverage != 1 {
		t.Fatalf("expected one accepted internal hosting period without charges, got %d: %v", coverage, err)
	}
}

func TestInternalOrderWithdrawalNeverOwesMoney(t *testing.T) {
	b := internalOrderFixture(t, "devantler-tech")
	if _, err := migrationDB(t).Exec(t.Context(), "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')"); err != nil {
		t.Fatal(err)
	}
	path := "/portal/requests/" + proposalRequestID
	order, _ := orderFormFields(t, b, "en")
	order.Set("collection", "internal")
	order.Set("early_start", "yes")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("internal order failed: %d", status)
	}
	var id string
	if err := b.pool.QueryRow(t.Context(), "SELECT id FROM portal_orders WHERE request_id=$1", proposalRequestID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"lang": {"en"}, "csrf_token": {b.csrf("/portal/contact")}, "order": {id}}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path+"/withdrawal", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("internal withdrawal or retry failed: %d", status)
		}
	}
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "0 DKK to pay") || strings.Contains(body, "you pay for the work") {
		t.Fatalf("internal withdrawal did not show the actual amount payable: %d", status)
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), "SELECT body FROM portal_mail_outbox WHERE order_id=$1 AND kind='withdrawal-receipt'", id).Scan(&mail); err != nil ||
		!strings.Contains(mail, "0 DKK to pay") || strings.Contains(mail, "You pay for the work") {
		t.Fatalf("withdrawal confirmation did not record zero payable: %v", err)
	}
	internalOrderFlags(t, b, true)
	triageSignIn(t, b, "withdrawal-test-operator", "operator-workspace", "operator")
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	settlement := url.Values{
		"csrf_token": {b.csrf(operatorPath)}, "lang": {"en"}, "order": {id}, "owed_dkk": {"100"},
	}
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/withdrawal-settlement", settlement, b.site.URL); status != http.StatusConflict {
		t.Fatalf("operator could assign an amount owed to an internal order: %d", status)
	}
}

func TestInternalOrderUsesNormalProjectQueue(t *testing.T) {
	b := internalOrderFixture(t, "devantler-tech")
	owner := migrationDB(t)
	fixtureExec(t, owner, "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')")
	clientPath := "/portal/requests/" + proposalRequestID
	order, _ := orderFormFields(t, b, "en")
	order.Set("collection", "internal")
	if status, _, _ := b.request(http.MethodPost, clientPath+"/orders", order, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("internal order failed: %d", status)
	}

	setEligibilityFlags(t, b, queueFlags())
	op := authenticateExistingMember(t, b, "internal-test-operator")
	q := &queueFixture{b, owner, op, fixtureWorker(b, "fictional-worker")}
	ctx := t.Context()
	if _, err := q.svc.prepareWorkApproval(ctx, op, proposalRequestID); !errors.Is(err, errProposalConflict) {
		t.Fatalf("internal funding bypassed the withdrawal period: %v", err)
	}
	// 30 days ends the withdrawal period whatever the day: it lasts 14 days, and
	// withdrawalDeadline moves its end past weekends and holidays, by up to five
	// days at Easter. A fixed 16 days still fell inside it on Mondays.
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=clock_timestamp()-interval '30 days' WHERE request_id=$1`, proposalRequestID)
	b.signOut()
	b.as("internal-test-operator")
	b.finish(b.start())
	status, body, _ := b.request(http.MethodGet, workReviewPath+"?review=funding&lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, `data-work-funding="internal"`) ||
		!strings.Contains(body, "Amount due from the customer") || strings.Contains(body, "Payment reference") {
		t.Fatalf("the operator review did not describe internal funding: %d", status)
	}

	q.target(t, proposalRequestID, fixtureRepository)
	q.idle(t, "an internal project without human approval")
	q.approve(t, proposalRequestID)
	q.idle(t, "an internal project without a delivered order confirmation")
	fixtureExec(t, owner, `INSERT INTO portal_mail_deliveries(outbox_id)
 SELECT m.id FROM portal_mail_outbox m JOIN portal_orders o ON o.id=m.order_id
 WHERE o.request_id=$1 AND m.kind='order-confirmation'`, proposalRequestID)

	q.project(t, otherFixtureRequest, "fictional-paying-customer", otherSent)
	q.admit(t, otherFixtureRequest)
	var invalid *pgconn.PgError
	if _, err := owner.Exec(ctx, `UPDATE portal_work_approvals SET charge_period=NULL,amount_minor=0,net_minor=0,vat_minor=0 WHERE request_id=$1`,
		otherFixtureRequest); !errors.As(err, &invalid) || invalid.ConstraintName != "portal_work_approval_internal_order" {
		t.Fatalf("the database allowed a paid order to use the internal approval binding: %v", err)
	}
	paid := q.claims(t, otherFixtureRequest, "")
	q.release(t, paid, "customer")
	internal := q.claims(t, proposalRequestID, "")
	if internal.Class != workProject || internal.Client != "devantler-tech" {
		t.Fatalf("unexpected internal lease: %+v", internal)
	}
	q.release(t, internal, "ready")

	var payable int64
	var noCharge bool
	var evidence []byte
	if err := b.pool.QueryRow(ctx, `SELECT a.amount_minor, a.evidence, NOT EXISTS (
 SELECT 1 FROM portal_order_charges c WHERE c.order_id=a.order_id)
 FROM portal_work_approvals a WHERE a.request_id=$1`, proposalRequestID).Scan(&payable, &evidence, &noCharge); err != nil || payable != 0 || !noCharge {
		t.Fatalf("internal approval recorded a payment: payable=%d noCharge=%v err=%v", payable, noCharge, err)
	}
	var proof struct {
		Format  int
		Funding internalWorkFundingEvidence
	}
	if err := json.Unmarshal(evidence, &proof); err != nil || proof.Format != 4 ||
		proof.Funding != (internalWorkFundingEvidence{Workspace: "devantler-tech", PayableMinor: 0}) {
		t.Fatalf("internal approval has the wrong funding evidence: %+v, %v", proof, err)
	}
	fixtureExec(t, owner, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders WHERE request_id=$1`, proposalRequestID)
	q.idle(t, "a withdrawn internal project")
}

func internalOrderFixture(t *testing.T, workspace string) *browserFixture {
	t.Helper()
	return internalOrderWithProposal(t, workspace, proposalForm)
}

func internalOrderWithProposal(t *testing.T, workspace string, form func(*testing.T, *browserFixture) url.Values) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	internalOrderFlags(t, b, false)
	triageSignIn(t, b, "internal-test-operator", "operator-workspace", "operator")
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id) VALUES ($1)`, workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
    VALUES($1,$2,$1,'app','Fictional order','A fictional project brief')`, proposalRequestID, workspace); err != nil {
		t.Fatal(err)
	}
	saveFixtureProposal(t, b, form(t, b))
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	triageSignIn(t, b, "internal-test-client", workspace, "client")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("acceptance fixture did not complete: %d", status)
	}
	confirmationFixture(t, b)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_contacts(client_id,name,email,revision)
    VALUES($1,'Fictional Client','client@example.invalid',1)`, workspace); err != nil {
		t.Fatal(err)
	}
	return b
}

func internalOrderFlags(t *testing.T, b *browserFixture, invoice bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing"),
		[]any{true, true, true, true, true, true, true, invoice})
}
