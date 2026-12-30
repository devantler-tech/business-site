package identity

// cspell:words bageri godkend kunde

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const approveFixtureCustomer = "/portal/operator/requests/" + proposalRequestID + "/approve-customer"

func customerApprovalFlags(t *testing.T, b *browserFixture, approval any) {
	t.Helper()
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-customer-approval"},
		[]any{true, true, true, true, true, approval})
}

func fixtureCustomerApprovals(t *testing.T) int {
	t.Helper()
	var approvals int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_customer_approvals`).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	return approvals
}

// sharedFixtureOffers says how many offers the customer has been shown.
func sharedFixtureOffers(t *testing.T) int {
	t.Helper()
	var shared int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_visibility WHERE action='share'`).Scan(&shared); err != nil {
		t.Fatal(err)
	}
	return shared
}

func TestAnOfferWaitsForTheCustomersApproval(t *testing.T) {
	b := sharingFixture(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_contacts(client_id,name,email,company,revision,billing_country,cvr,street,zip,city)
 VALUES('private-client-key','Ada <b>Example</b>','ada@example.invalid','Et bageri',1,'DK','12345678','Testvej 1','1000','Testby')`)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`)
	const detail = "/portal/operator/requests/" + proposalRequestID
	stale := visibilityForm(t, b, "0", "1", "1", "share") // opened before the setting was on
	customerApprovalFlags(t, b, true)

	page := mustPage(t, b, detail+"?lang=en")
	for _, shown := range []string{"New customer: approve first?", "Name: Ada &lt;b&gt;Example&lt;/b&gt;", "Company: Et bageri", "CVR: 12345678", "Email: ada@example.invalid", "Approve the customer before you share the offer."} {
		if !strings.Contains(page, shown) {
			t.Errorf("the project page does not show %q", shown)
		}
	}
	if strings.Contains(page, `value="share"`) {
		t.Error("the page offers to share before the approval")
	}
	if !strings.Contains(mustPage(t, b, detail+"?lang=da"), "Ny kunde: godkend først?") {
		t.Error("the Danish page does not ask")
	}
	status, _, header := b.request(http.MethodPost, detail+"/proposal-visibility", stale, b.site.URL)
	if status != http.StatusSeeOther || !strings.HasSuffix(header.Get("Location"), "#approve-customer") || sharedFixtureOffers(t) != 0 {
		t.Fatalf("sharing without an approval returned %d to %q with %d shared", status, header.Get("Location"), sharedFixtureOffers(t))
	}

	// A second press changes nothing, and is recorded once.
	form := workNativeForm(t, page, "approve-customer")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, approveFixtureCustomer, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("approving returned %d", status)
		}
	}
	var recorded int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit WHERE action=$1 AND target=$2`, customerApproveAction, proposalRequestID).Scan(&recorded); err != nil || recorded != 1 {
		t.Fatalf("the approval was recorded %d times: %v", recorded, err)
	}
	if strings.Contains(mustPage(t, b, detail+"?lang=en"), "approve-customer") {
		t.Error("the question returned after the approval")
	}
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	if sharedFixtureOffers(t) != 1 {
		t.Fatal("the offer was not shared after the approval")
	}
}

func TestTheApprovalSettingOffChangesNothing(t *testing.T) {
	b := sharingFixture(t)
	page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en")
	if strings.Contains(page, "approve-customer") {
		t.Error("the page asks while the setting is off")
	}
	form := workNativeForm(t, page, "proposal-visibility")
	if status, _, _ := b.request(http.MethodPost, approveFixtureCustomer, url.Values{"csrf_token": form["csrf_token"], "lang": {"en"}}, b.site.URL); status != http.StatusForbidden || fixtureCustomerApprovals(t) != 0 {
		t.Errorf("approving with the setting off returned %d", status)
	}
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	if sharedFixtureOffers(t) != 1 {
		t.Error("the setting blocks an offer while it is off")
	}
}

// The setting can change while a share is under way. The last check before the commit then refuses it.
func TestTheApprovalSettingIsReadAgainBeforeSharing(t *testing.T) {
	b := sharingFixture(t)
	tx := beginFixtureTransaction(t.Context(), t, b.pool)
	last, err := b.svc.approvedCustomerGate(t.Context(), tx, "private-client-key", func(context.Context) bool { return true })
	if err != nil || !last(t.Context()) {
		t.Fatalf("the setting is off, but an offer can't be shared: %v", err)
	}
	for _, changed := range []any{true, "not a boolean"} {
		customerApprovalFlags(t, b, changed)
		if last(t.Context()) {
			t.Errorf("an offer is still shared when the setting becomes %v", changed)
		}
	}
}

func TestAnUnreadableApprovalSettingSharesNothing(t *testing.T) {
	b := sharingFixture(t)
	form := visibilityForm(t, b, "0", "1", "1", "share")
	customerApprovalFlags(t, b, "not a boolean")
	if status, _, _ := b.request(http.MethodPost, "/portal/operator/requests/"+proposalRequestID+"/proposal-visibility", form, b.site.URL); status != http.StatusForbidden || sharedFixtureOffers(t) != 0 {
		t.Fatalf("sharing with an unreadable setting returned %d", status)
	}
}

func TestOnlyAnOperatorApprovesACustomer(t *testing.T) {
	b := sharingFixture(t)
	customerApprovalFlags(t, b, true)
	triageSignIn(t, b, "waiting-customer", "private-client-key", "client")
	form := url.Values{"csrf_token": {b.csrf(codeTokenPath)}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, approveFixtureCustomer, form, b.site.URL); status == http.StatusSeeOther || fixtureCustomerApprovals(t) != 0 {
		t.Fatalf("a customer approved themselves (%d)", status)
	}
	client := enroll(t, b.svc, b.f, "other-customer", "private-client-key", "client")
	if err := b.svc.approveCustomer(t.Context(), client, proposalRequestID, nil); !errors.Is(err, ErrDenied) || fixtureCustomerApprovals(t) != 0 {
		t.Fatalf("a customer's own call gave %v", err)
	}
}

func TestACustomerWhoOrderedCountsAsApproved(t *testing.T) {
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	for workspace, waits := range map[string]bool{"private-client-key": false, previewWorkspace: false, "somebody-new": true} {
		var got bool
		if err := b.pool.QueryRow(t.Context(), customerAwaitsApproval, workspace, previewWorkspace).Scan(&got); err != nil || got != waits {
			t.Errorf("%s awaits approval = %t, want %t: %v", workspace, got, waits, err)
		}
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, operatorWorkspace)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, operatorWorkspace)
	var waits bool
	if err := b.pool.QueryRow(t.Context(), customerAwaitsApproval, operatorWorkspace, previewWorkspace).Scan(&waits); err != nil || waits {
		t.Errorf("our own workspace awaits approval: %v", err)
	}
}

func TestTheRequestListBeginsWithTheCustomersWhoWait(t *testing.T) {
	b := sharingFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_contacts(client_id,name,email,company,revision,billing_country,cvr,street,zip,city)
 VALUES('private-client-key','Ada Example','ada@example.invalid','Et <b>bageri</b>',1,'DK','12345678','Testvej 1','1000','Testby')`)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`)
	const list = "/portal/operator/requests"
	const link = list + "/" + proposalRequestID + "?lang=en#approve-customer"
	if strings.Contains(mustPage(t, b, list+"?lang=en"), "waiting-customers") {
		t.Error("the list asks while the setting is off")
	}
	customerApprovalFlags(t, b, true)
	page := mustPage(t, b, list+"?lang=en")
	_, waiting, _ := strings.Cut(page, `id="waiting-customers"`)
	waiting, _, _ = strings.Cut(waiting, "</section>")
	if strings.Count(waiting, "<li>") != 1 || !strings.Contains(waiting, link) || !strings.Contains(waiting, "Et &lt;b&gt;bageri&lt;/b&gt;") {
		t.Errorf("the list does not begin with the waiting customer: %s", waiting)
	}
	if !strings.Contains(mustPage(t, b, list+"?lang=da"), "Nye kunder, der skal godkendes") {
		t.Error("the Danish list does not ask")
	}

	// A second request from the same customer adds no second question, and a closed one asks nothing.
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 SELECT 'BBBBBBBBBBBBBBBBBBBBBBBBBB',client_id,'CCCCCCCCCCCCCCCCCCCCCCCCCC',product,'A later request',brief,submitted_at+interval '1 second' FROM portal_requests WHERE id=$1`, proposalRequestID)
	operator := b.svc
	p := enroll(t, b.svc, b.f, "list-operator", operatorWorkspace, "operator")
	if got, err := operator.readWaitingCustomers(t.Context(), p); err != nil || len(got) != 1 || got[0].Request != proposalRequestID {
		t.Fatalf("one customer with two requests gave %v: %v", got, err)
	}
	fixtureExec(t, owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'private-client-key','i','s')`, proposalRequestID)
	if got, err := operator.readWaitingCustomers(t.Context(), p); err != nil || len(got) != 1 || got[0].Title != "A later request" {
		t.Fatalf("the open request is not shown after the first was closed: %v: %v", got, err)
	}
	fixtureExec(t, owner, `INSERT INTO portal_customer_approvals(client_id,operator_issuer,operator_subject) VALUES('private-client-key','i','s')`)
	if got, err := operator.readWaitingCustomers(t.Context(), p); err != nil || len(got) != 0 {
		t.Fatalf("an approved customer still waits: %v: %v", got, err)
	}
	client := enroll(t, b.svc, b.f, "waiting-reader", "private-client-key", "client")
	if got, err := operator.readWaitingCustomers(t.Context(), client); !errors.Is(err, ErrDenied) || got != nil {
		t.Fatalf("a customer read the list: %v: %v", got, err)
	}
}

func rewindCustomerApprovalsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `DROP TABLE public.portal_customer_introductions;
 DROP TABLE public.portal_customer_approvals;
 DELETE FROM portal_schema_version WHERE version>=157;`)
}
