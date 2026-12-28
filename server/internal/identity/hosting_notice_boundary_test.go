package identity

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const otherHostingWorkspace = "other-client-key"

// Deciding a case, emailing its outcome and emailing the customer's reasons are
// human acts. No verified machine may start them: a page takes no action from a
// machine token, and no grant names these actions.
func TestHostingNoticeActionsRefuseMachines(t *testing.T) {
	for _, machine := range []struct {
		name, allowed string
		grants        []string
	}{
		{"operator API machine", "openapi.read", nil},
		{"page viewer", agentPortalView, []string{agentPortalView}},
	} {
		t.Run(machine.name, func(t *testing.T) { checkHostingNoticeMachine(t, machine.allowed, machine.grants) })
	}
}

func checkHostingNoticeMachine(t *testing.T, allowed string, grants []string) {
	t.Helper()
	b, id, _, statement := hostingStatementFixture(t)
	token := statement.Get("csrf_token")
	outcome := url.Values{"csrf_token": {token}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	decision := hostingDecisionForm(token, id)
	decision.Set("revision", "1")
	told, complaint := hostingFollowUpForm(token, id, reporterTold), hostingFollowUpForm(token, id, hostingComplaint)
	actions := []struct {
		path, action string
		form         url.Values
	}{
		{hostingNoticeStatementPath, hostingStatementAction, statement},
		{hostingNoticeOutcomePath, hostingOutcomeAction, outcome},
		{hostingToldPath, hostingToldAction, told},
		{hostingComplaintPath, hostingComplaintAction, complaint},
		{hostingNoticeInbox, hostingDecisionAction, decision},
	}
	subject := linkFixtureAgent(t, b, grants)
	raw := fixtureAgentToken(t, b, subject)
	principal, err := b.svc.agents.verifyMachine(t.Context(), raw)
	if err != nil || !b.svc.agentAllowed(t.Context(), principal, allowed, "") {
		t.Fatalf("the machine lacks its own %s access: %v", allowed, err)
	}
	for _, act := range actions {
		// Even an in-memory policy defect cannot turn these names into powers.
		b.svc.agents.subjects[subject].grants[act.action] = true
		if b.svc.agentAllowed(t.Context(), principal, act.action, "") {
			t.Errorf("a machine can be granted %s", act.action)
		}
	}
	stored := func() (counts [5]int) {
		t.Helper()
		if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_hosting_notice_statements WHERE report_id=$1),
 (SELECT count(*) FROM portal_hosting_notice_outcomes WHERE report_id=$1),
 (SELECT count(*) FROM portal_hosting_notice_follow_ups WHERE report_id=$1 AND kind='reporter-told'),
 (SELECT count(*) FROM portal_hosting_notice_follow_ups WHERE report_id=$1 AND kind='complaint'),
 (SELECT count(*) FROM portal_hosting_notice_decisions WHERE report_id=$1)`, id).Scan(&counts[0], &counts[1], &counts[2], &counts[3], &counts[4]); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	// Only a verified machine is audited, so the row shows who was refused.
	refusals := func() (count int) {
		for _, row := range b.auditRows() {
			if row == "agent "+agentPortalView+" refused" {
				count++
			}
		}
		return count
	}
	before := stored()
	for _, act := range actions {
		// The second client also carries the signed-in operator's session, which
		// a refused machine token must not fall back to.
		for _, caller := range []struct {
			name   string
			client *http.Client
			want   int
		}{
			{"the token alone", agentClient(b), http.StatusForbidden},
			{"the token and an operator session", b.client, http.StatusUnauthorized},
		} {
			audited := refusals()
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+act.path, strings.NewReader(act.form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+raw)
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("Origin", b.site.URL)
			response, err := caller.client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				t.Error(err)
			}
			if response.StatusCode != caller.want {
				t.Errorf("%s with %s returned %d, not %d", act.path, caller.name, response.StatusCode, caller.want)
			}
			if refusals() != audited+1 {
				t.Errorf("%s with %s was not refused as a verified machine", act.path, caller.name)
			}
		}
	}
	if after := stored(); after != before {
		t.Fatalf("a machine changed the case: %v became %v", before, after)
	}
	// The same forms work for the operator, so the refusals came from the token.
	for i, act := range actions {
		if act.action == hostingToldAction {
			failHostingFixtureOutcome(t, id)
		}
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
	sender := mailFixture(t, b)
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
	var workspace string
	var reviewed bool
	if err := b.pool.QueryRow(t.Context(), `SELECT workspace_id,recipient_sha256=sha256(convert_to('client@example.invalid','UTF8'))
 FROM portal_hosting_notice_statements WHERE report_id=$1`, id).Scan(&workspace, &reviewed); err != nil || workspace != "private-client-key" || !reviewed {
		t.Fatalf("the statement was queued for %q, reviewed recipient %t: %v", workspace, reviewed, err)
	}
	sendFixtureMailTwice(t, b)
	var recipients []string
	for _, message := range sender.messages() {
		if strings.HasPrefix(message.ID, "hosting-statement-") {
			recipients = append(recipients, message.To)
		} else if message.To == "florist@example.invalid" {
			t.Error("the other customer received mail about this case")
		}
	}
	if !slices.Equal(recipients, []string{"client@example.invalid"}) {
		t.Fatalf("the statement went to %q", recipients)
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
