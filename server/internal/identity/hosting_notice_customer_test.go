package identity

// cspell:words begrænsning

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestHostingNoticePreviewsOnlyTheSelectedVerifiedCustomer(t *testing.T) {
	b := acceptedServiceQuoteFixture(t, proposalServiceSoftware)
	report := hostingReceiptForm(t, b, "en")
	submitHostingReceiptNotice(t, b, report)
	id := report.Get("submission_key")
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	inbox := hostingNoticeInbox + "?report=" + id
	decision := saveHostingFixtureRestriction(t, b, id)
	seedHostingNoticeCustomer(t)
	const notice = "hosting-customer-review"
	const lookupPath = "/portal/operator/hosting-reports/find-customer"
	lookup := func(lang, workspace string) string {
		t.Helper()
		form := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "notice_lang": {lang}, "report": {id}, "workspace": {workspace}}
		status, body, _ := b.request(http.MethodPost, lookupPath, form, b.site.URL)
		if status != http.StatusOK {
			t.Fatalf("the workspace lookup returned %d", status)
		}
		return body
	}
	if body := mustPage(t, b, inbox); strings.Contains(body, "client@example.invalid") || !strings.Contains(body, notice) {
		t.Fatal("the case did not require a separate workspace selection")
	}
	if status, _, _ := b.request(http.MethodPost, lookupPath, url.Values{"report": {id}, "workspace": {"Fictional Bakery"}}, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("the lookup without CSRF returned %d", status)
	}
	invalid := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "notice_lang": {"de"}, "report": {id}, "workspace": {"Fictional Bakery"}}
	if status, body, _ := b.request(http.MethodPost, lookupPath, invalid, b.site.URL); status != http.StatusBadRequest || strings.Contains(body, "client@example.invalid") {
		t.Fatalf("an unsupported notice language was accepted: %d", status)
	}
	for _, lang := range []string{"en", "da"} {
		page := lookup(lang, "Fictional Bakery")
		section, ok := hostingCustomerPreviewSection(page)
		if !ok || !strings.Contains(page, notice) || !strings.Contains(section, "client@example.invalid") || !strings.Contains(section, "Fictional Bakery") {
			t.Fatalf("%s did not show the verified recipient on the selected workspace", lang)
		}
		subject := map[string]string{"en": "Reasons for a hosting restriction", "da": "Begrundelse for en begrænsning af hosting"}[lang]
		for _, required := range []string{subject, `lang="` + lang + `"`, id, decision.Get("facts"), decision.Get("basis"), decision.Get("measure"), decision.Get("redress")} {
			if !strings.Contains(section, required) {
				t.Fatalf("%s customer preview is missing an approved detail", lang)
			}
		}
		for _, private := range []string{report.Get("location"), report.Get("reason"), report.Get("reporter_name"), report.Get("reporter_email")} {
			if private != "" && strings.Contains(section, private) {
				t.Fatalf("%s customer preview contains private reporter information", lang)
			}
		}
	}
	if page := lookup("en", "Other workspace"); strings.Contains(page, "client@example.invalid") {
		t.Fatal("the lookup exposed a contact for a different workspace")
	}
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('ambiguous-workspace')`)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('ambiguous-workspace','Fictional Bakery')`)
	if page := lookup("en", "Fictional Bakery"); strings.Contains(page, "client@example.invalid") {
		t.Fatal("a duplicate workspace name resolved to a recipient")
	}
	fixtureExec(t, owner, `DELETE FROM portal_workspace_settings WHERE workspace_id='ambiguous-workspace'`)
	fixtureExec(t, owner, `UPDATE portal_contacts SET email_verified=false,email_verified_at=NULL WHERE client_id='private-client-key'`)
	if page := lookup("en", "Fictional Bakery"); strings.Contains(page, "client@example.invalid") {
		t.Fatal("the lookup disclosed the contact after verification was removed")
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	form := url.Values{"csrf_token": {b.csrf(hostingNoticePath)}, "report": {id}, "workspace": {"Fictional Bakery"}}
	if status, page, _ := b.request(http.MethodPost, lookupPath, form, b.site.URL); status != http.StatusForbidden || strings.Contains(page, notice) {
		t.Fatalf("the customer could access the operator lookup, status %d", status)
	}
}

func hostingCustomerPreviewSection(page string) (string, bool) {
	_, tail, found := strings.Cut(page, `id="hosting-customer-message"`)
	if !found {
		return "", false
	}
	section, _, closed := strings.Cut(tail, "</section>")
	return section, closed
}

func saveHostingFixtureRestriction(t *testing.T, b *browserFixture, id string) url.Values {
	t.Helper()
	decision := hostingDecisionForm(b.csrf(hostingNoticeInbox+"?report="+id), id)
	decision.Set("outcome", "restriction")
	decision.Set("basis", "The recorded hosting agreement requires removal of this material.")
	decision.Set("measure", "Access to the identified page is restricted until review.")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, decision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("recording the restriction returned %d", status)
	}
	return decision
}

func seedHostingNoticeCustomer(t *testing.T) {
	t.Helper()
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('private-client-key','Fictional Bakery')`)
	fixtureExec(t, owner, `UPDATE portal_contacts SET email_verified=true,email_verified_at=now() WHERE client_id='private-client-key'`)
	fixtureExec(t, owner, `INSERT INTO portal_hosting_entitlements(request_id,client_id) VALUES($1,'private-client-key')`, proposalRequestID)
	fixtureExec(t, owner, `WITH saved AS (
 INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,
 proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation)
 SELECT a.request_id,a.client_id,$2,1,a.id,a.proposal_version,a.content_hash,
 now()-interval '1 day',now()+interval '1 day','Fictional application hosting',m.incarnation
 FROM portal_proposal_acceptances a JOIN portal_memberships m ON m.subject='proposal-operator' AND m.role='operator'
 WHERE a.request_id=$1 RETURNING request_id,client_id,period_id,revision
 ) INSERT INTO portal_hosting_period_heads SELECT * FROM saved`, proposalRequestID, secret())
}
