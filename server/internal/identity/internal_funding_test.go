package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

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
}

func TestCustomerCannotChooseInternalFunding(t *testing.T) {
	b := internalOrderFixture(t, "customer-workspace")
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "0 DKK to pay") {
		t.Fatalf("ordinary customer was offered internal ordering: %d", status)
	}
	_, termsHash := b.svc.termsFor("en")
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

func internalOrderFixture(t *testing.T, workspace string) *browserFixture {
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
	saveFixtureProposal(t, b, proposalForm(t, b))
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
