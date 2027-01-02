package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestOperatorFindsOlderClosedWorkspaces(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	db := migrationDB(t)
	if _, err := db.Exec(t.Context(), `INSERT INTO portal_workspaces(id)
 SELECT 'archive-' || i FROM generate_series(1,104) AS i
 UNION ALL SELECT 'old-archive'
 UNION ALL SELECT 'active-archive';
 INSERT INTO portal_workspace_settings(workspace_id,display_name,closed_at)
 SELECT 'archive-' || i, 'More recent archive ' || i, '2026-03-20T12:00:00Z'::timestamptz
 FROM generate_series(1,104) AS i;
 INSERT INTO portal_workspace_settings(workspace_id,display_name,closed_at)
 VALUES ('old-archive', 'North & South archive', '2026-01-03T12:00:00Z'),
        ('active-archive', 'North & South active', NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "da"} {
		status, active, _ := b.request(http.MethodGet, "/portal/operator/customers?lang="+lang, nil, "")
		results := strings.Index(active, `class="operator-workspace-index"`)
		for _, view := range []string{"closed", "cleanup"} {
			link := `href="/portal/operator/customers?lang=` + lang + `&amp;view=` + view + `"`
			if status != http.StatusOK || results < 0 || strings.Count(active, link) != 1 || strings.Index(active, link) >= results {
				t.Fatalf("%s workspace links for %s should appear once above the active list: %d", lang, view, status)
			}
		}
		if lang == "da" && !strings.Contains(active, ">1 medlem</span>") {
			t.Fatal("the Danish directory should show the singular label for one member")
		}
	}
	const directory = "/portal/operator/customers?view=closed"
	status, page, _ := b.request(http.MethodGet, directory+"&lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(page, "North &amp; South archive") ||
		strings.Count(page, "More recent archive ") < 25 || !strings.Contains(page, "Next page") {
		t.Fatalf("the first page did not show newer workspaces with a way to continue: %d", status)
	}
	status, page, _ = b.request(http.MethodGet, directory+"&lang=en&page=5", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "North &amp; South archive") ||
		!strings.Contains(page, "2029-01-03") || !strings.Contains(page, "Previous page") ||
		strings.Contains(page, "Next page") || !strings.Contains(page, "workspace=old-archive&amp;page=5") {
		t.Fatalf("the last page did not show the old workspace, retention date and eligible deletion action: %d", status)
	}
	status, page, _ = b.request(http.MethodGet, "/portal/operator/customers?view=purge-confirm&lang=en&workspace=old-archive&page=5", nil, "")
	if status != http.StatusOK || !strings.Contains(page, `href="/portal/operator/customers?lang=en&amp;page=5&amp;view=closed"`) {
		t.Fatalf("cancelling the confirmation would lose the archived workspace page: %d", status)
	}
	status, page, _ = b.request(http.MethodGet, directory+"&lang=da&q=north+%26+south", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "North &amp; South archive") ||
		strings.Contains(page, "North &amp; South active") || strings.Contains(page, "More recent archive ") ||
		!strings.Contains(page, "Slet permanent") {
		t.Fatalf("the localized search did not return only matching closed workspaces: %d", status)
	}
}

func TestOperatorPermanentlyDeletesExactClosedWorkspace(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	triageFlags(t, b, true, true, true)
	ctx := t.Context()
	db := migrationDB(t)
	if _, err := db.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES('closed-sibling');
 INSERT INTO portal_workspace_settings(workspace_id,display_name,closed_at)
 VALUES('closed-sibling','North Lab','2026-11-30 10:00:00+01');
 INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','AAAAAAAAAAAAAAAAAAAAAAAAAA','other','Fictional app','Fictional'),
       ('BBBBBBBBBBBBBBBBBBBBBBBBBB','closed-sibling','BBBBBBBBBBBBBBBBBBBBBBBBBB','other','Fictional sibling app','Fictional');
 INSERT INTO portal_asked_kinds(id,client_id,kind) VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','phone-app');
 INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace',1,'AAAAAAAAAAAAAAAAAAAAAAAAAA','ready-for-review','fixture','operator');
 INSERT INTO portal_project_progress_answers(request_id,client_id,revision,note_version,outcome,details)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace',1,0,'change','Fictional answer');
 INSERT INTO portal_news_sites(request_id,client_id,address,languages)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','AAAAAAAAAAAAAAAAAAAAAAAAAA','da');
 INSERT INTO portal_hosted_websites(request_id,client_id,address)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','https://fictional.example.invalid');
 INSERT INTO portal_hosted_domains(request_id,client_id,domain)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','fictional.example.invalid'),
       ('BBBBBBBBBBBBBBBBBBBBBBBBBB','closed-sibling','sibling.example.invalid');
 INSERT INTO portal_news_posts(request_id,client_id,post,submission_key,version,day,texts)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-workspace','fictional','AAAAAAAAAAAAAAAAAAAAAAAAAA','AAAAAAAAAAAAAAAAAAAAAAAAAA','2026-01-05','{}')`); err != nil {
		t.Fatal(err)
	}
	token := b.csrf("/portal/operator/customers")
	b.invite("old-subject", "fixture-workspace", "client")
	closeForm := url.Values{"workspace": {"fixture-workspace"}, "confirm": {"fixture-workspace"}, "csrf_token": {token}}
	if status, _, _ := b.request("POST", operatorAPIRoot+"/workspaces/delete", closeForm, b.site.URL); status != http.StatusOK {
		t.Fatalf("close fixture workspace: %d", status)
	}
	status, page, _ := b.request("GET", "/portal/operator/customers?view=closed&lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Retention ends") || !strings.Contains(page, "2029-11-30") ||
		!strings.Contains(page, "Delete permanently") {
		t.Fatalf("Closed workspaces did not show the retention date and deletion action: %d", status)
	}

	confirmPath := "/portal/operator/customers?view=purge-confirm&workspace=fixture-workspace&lang=en"
	if status, page, _ := b.request("GET", confirmPath, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Approved customer deletion request") || !strings.Contains(page, "Sign-in accounts") {
		t.Fatalf("deletion review did not show the scope and reason: %d", status)
	}
	var closed string
	if err := b.pool.QueryRow(ctx, `SELECT to_char(closed_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
 FROM portal_workspace_settings WHERE workspace_id='fixture-workspace'`).Scan(&closed); err != nil {
		t.Fatal(err)
	}
	path := "/portal/operator/customers/purge?lang=en"
	form := url.Values{"workspace": {"fixture-workspace"}, "closed": {closed}, "confirm": {"fixture-workspace"},
		"reason": {"request"}, "csrf_token": {token}}
	form.Set("projects", workNativeForm(t, mustPage(t, b, confirmPath), "purge[?]lang=en").Get("projects"))
	for field, bad := range map[string]string{"closed": "2020-01-01T00:00:00Z", "confirm": "other", "reason": "other"} {
		valid := form.Get(field)
		form.Set(field, bad)
		if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusBadRequest {
			t.Fatalf("invalid %s returned %d", field, status)
		}
		form.Set(field, valid)
	}
	if status, _, _ := b.request("POST", path, form, ""); status != http.StatusForbidden {
		t.Fatalf("request without same-origin proof returned %d", status)
	}
	status, header := managementNativeRequest(b, path, form)
	if status != http.StatusSeeOther || !strings.Contains(header.Get("Location"), "view=closed") {
		t.Fatalf("confirmed deletion did not return to Closed workspaces: %d", status)
	}
	var deleted, sibling, deadline, audit bool
	if err := db.QueryRow(ctx, `SELECT
 NOT EXISTS (SELECT 1 FROM portal_workspaces WHERE id='fixture-workspace')
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings WHERE workspace_id='fixture-workspace')
 AND NOT EXISTS (SELECT 1 FROM portal_invitations WHERE client_id='fixture-workspace')
 AND NOT EXISTS (SELECT 1 FROM portal_asked_kinds)
 AND NOT EXISTS (SELECT 1 FROM portal_project_progress_answers)
 AND NOT EXISTS (SELECT 1 FROM portal_hosted_websites)
 AND NOT EXISTS (SELECT 1 FROM portal_hosted_domains WHERE client_id='fixture-workspace')
 AND NOT EXISTS (SELECT 1 FROM portal_news_sites) AND NOT EXISTS (SELECT 1 FROM portal_news_posts),
 EXISTS (SELECT 1 FROM portal_workspaces WHERE id='closed-sibling')
 AND EXISTS (SELECT 1 FROM portal_hosted_domains WHERE client_id='closed-sibling'),
 EXISTS (SELECT 1 FROM portal_customer_account_closures c JOIN portal_membership_transitions h
 ON h.incarnation=c.membership_event WHERE h.client_id='fixture-workspace'),
 EXISTS (SELECT 1 FROM portal_operator_audit WHERE action='workspaces.purge-request'
 AND target='fixture-workspace' AND outcome='allowed')`).Scan(&deleted, &sibling, &deadline, &audit); err != nil ||
		!deleted || !sibling || !deadline || !audit {
		t.Fatalf("scope or durable deletion incorrect (%v %v %v %v): %v", deleted, sibling, deadline, audit, err)
	}
	if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("replay did not stop at the deleted workspace: %d", status)
	}
}

func TestEarlyWorkspaceDeletionRefusesExistingAccess(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	ctx := t.Context()
	db := migrationDB(t)
	b.invite("current-contact", "still-has-access", "client")
	if _, err := db.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES('still-has-access');
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('still-has-access','2026-10-31 12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	status, page, _ := b.request("GET", "/portal/operator/customers?view=closed&lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Access is still open") || strings.Contains(page, "view=purge-confirm") {
		t.Fatalf("the directory advertised early deletion of a workspace with access: %d", status)
	}
	form := url.Values{"workspace": {"still-has-access"}, "closed": {"2026-10-31T12:00:00Z"}, "confirm": {"still-has-access"},
		"reason": {"test"}, "csrf_token": {b.csrf("/portal/operator/customers")}}
	if status, _, _ := b.request("POST", "/portal/operator/customers/purge", form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("early deletion with existing access returned %d", status)
	}
	if _, err := db.Exec(ctx, `UPDATE portal_invitations SET revoked=true WHERE client_id='still-has-access';
 INSERT INTO portal_numina_contacts VALUES('still-has-access','bookkeeping-fixture')`); err != nil {
		t.Fatal(err)
	}
	status, page, _ = b.request("GET", "/portal/operator/customers?view=closed&lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Records require retention") || strings.Contains(page, "view=purge-confirm") {
		t.Fatalf("the directory advertised early deletion of a workspace with accounting records: %d", status)
	}
	if status, _, _ := b.request("POST", "/portal/operator/customers/purge", form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("early deletion with accounting records returned %d", status)
	}
	var retained bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_numina_contacts WHERE client_id='still-has-access')`).Scan(&retained); err != nil || !retained {
		t.Fatalf("accounting records were lost: %v", err)
	}
}
