package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const otherHostingWorkspace = "other-client-key"

// Deciding a case, emailing its outcome and emailing the customer's reasons are
// human acts. A verified machine may not start any of them, whatever it is granted.
func TestHostingNoticeActionsRefuseMachines(t *testing.T) {
	b, id, _, statement := hostingStatementFixture(t)
	token := statement.Get("csrf_token")
	outcome := url.Values{"csrf_token": {token}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	decision := hostingDecisionForm(token, id)
	decision.Set("revision", "1")
	actions := []struct {
		path, action string
		form         url.Values
	}{
		{hostingNoticeStatementPath, hostingStatementAction, statement},
		{hostingNoticeOutcomePath, hostingOutcomeAction, outcome},
		{hostingNoticeInbox, hostingDecisionAction, decision},
	}
	subject := linkFixtureAgent(t, b, nil)
	for _, act := range actions {
		// Even an in-memory policy defect cannot turn these names into powers.
		b.svc.agents.subjects[subject].grants[act.action] = true
	}
	raw := fixtureAgentToken(t, b, subject)
	stored := func() (counts [3]int) {
		t.Helper()
		if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_hosting_notice_statements WHERE report_id=$1),
 (SELECT count(*) FROM portal_hosting_notice_outcomes WHERE report_id=$1),
 (SELECT count(*) FROM portal_hosting_notice_decisions WHERE report_id=$1)`, id).Scan(&counts[0], &counts[1], &counts[2]); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := stored()
	for _, act := range actions {
		// The second client also carries the signed-in operator's session, which
		// a refused machine token must not fall back to.
		for name, client := range map[string]*http.Client{"token alone": agentClient(b), "token with an operator session": b.client} {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+act.path, strings.NewReader(act.form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+raw)
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("Origin", b.site.URL)
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				t.Error(err)
			}
			if response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden {
				t.Errorf("%s with %s returned %d", act.path, name, response.StatusCode)
			}
		}
	}
	if after := stored(); after != before {
		t.Fatalf("a machine changed the case: %v became %v", before, after)
	}
	// The same forms work for the operator, so the refusals came from the token.
	for i, act := range actions {
		if status, _, _ := b.request(http.MethodPost, act.path, act.form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the operator's own request to %s returned %d", act.path, status)
		}
		if after := stored(); after[i] != before[i]+1 {
			t.Fatalf("the operator's own request to %s was not recorded", act.path)
		}
	}
}

// Two customers with hosting must never receive each other's notices.
func TestHostingNoticeStatementKeepsCustomersApart(t *testing.T) {
	b, id, _, approval := hostingStatementFixture(t)
	seedOtherHostingCustomer(t, b)
	contacts := map[string]string{"Fictional Bakery": "client@example.invalid", "Fictional Florist": "florist@example.invalid"}
	for workspace := range contacts {
		form := url.Values{"csrf_token": {approval.Get("csrf_token")}, "lang": {"en"}, "notice_lang": {"da"}, "report": {id}, "workspace": {workspace}}
		status, page, _ := b.request(http.MethodPost, hostingNoticeRecipientPath, form, b.site.URL)
		if status != http.StatusOK {
			t.Fatalf("looking up %s returned %d", workspace, status)
		}
		for name, email := range contacts {
			if strings.Contains(page, email) != (name == workspace) {
				t.Fatalf("looking up %s showed the wrong customer's contact", workspace)
			}
		}
	}
	approval.Set("workspace", otherHostingWorkspace)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the workspace could change after preview: %d", status)
	}
	var statements int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_hosting_notice_statements`).Scan(&statements); err != nil || statements != 0 {
		t.Fatalf("a swapped workspace queued %d statements: %v", statements, err)
	}
	approval.Set("workspace", "private-client-key")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the reviewed workspace was refused: %d", status)
	}
}

// seedOtherHostingCustomer copies the accepted project and its hosting period to
// a second customer, so both qualify for a notice in every other respect.
func seedOtherHostingCustomer(t *testing.T, b *browserFixture) {
	t.Helper()
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, otherHostingWorkspace)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES($1,'Fictional Florist')`, otherHostingWorkspace)
	fixtureExec(t, owner, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,'other-hosting-client',$2,'client')`, b.f.issuer, otherHostingWorkspace)
	fixtureExec(t, owner, `INSERT INTO portal_contacts(client_id,name,email,company,revision,email_verified,email_verified_at)
 VALUES($1,'Fictional Florist','florist@example.invalid','Fictional Florist ApS',1,true,now())`, otherHostingWorkspace)
	var incarnation string
	if err := owner.QueryRow(t.Context(), `SELECT incarnation::text FROM portal_memberships WHERE client_id=$1`, otherHostingWorkspace).Scan(&incarnation); err != nil {
		t.Fatal(err)
	}
	project, acceptance := secret(), secret()
	for _, row := range []struct{ table, key, id string }{
		{"portal_requests", "id", project},
		{"portal_proposals", "request_id", ""},
		{"portal_proposal_visibility", "request_id", ""},
		{"portal_proposal_acceptances", "request_id", acceptance},
		{"portal_hosting_entitlements", "request_id", ""},
		{"portal_hosting_period_revisions", "request_id", ""},
		{"portal_hosting_period_heads", "request_id", ""},
	} {
		// Names a table does not have are ignored.
		change := map[string]string{"request_id": project, "client_id": otherHostingWorkspace, "acceptance_id": acceptance,
			"client_subject": "other-hosting-client", "client_incarnation": incarnation}
		if row.id != "" {
			change["id"] = row.id
		}
		fixtureExec(t, owner, `INSERT INTO `+row.table+` SELECT (jsonb_populate_record(source,$2::jsonb)).* FROM `+row.table+` source WHERE `+row.key+`=$1`, proposalRequestID, change)
	}
}
