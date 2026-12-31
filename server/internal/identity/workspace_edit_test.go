package identity

// cspell:words kontaktperson hvem

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const editWorkspacePath = operatorAPIRoot + "/workspaces/rename?lang=en&focus=workspace"
const editWorkspacePage = customerWorkspacePath + "?lang=en&workspace=fixture-workspace"

func TestAnOperatorEditsCustomerDetailsOnOnePage(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	inviteDirectory(t, b, true, false, nil)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_contacts(client_id,name,email,revision,email_verified,email_verified_at,invoice_emails,invoice_email)
 VALUES('fixture-workspace','Fictional Customer','team@example.test',2,true,now(),false,'billing@example.test');
 INSERT INTO portal_returned_emails(client_id,kind,returned_on) VALUES('fixture-workspace','invoice',current_date)`)
	for lang, labels := range map[string][]string{
		"en": {"Edit customer", "Contact person", "Invoice email", "Who has access", "Invite customer", "Close or delete", "Closed customers"},
		"da": {"Ret kunde", "Kontaktperson", "Mail til fakturaer", "Hvem har adgang", "Inviter kunde", "Luk eller slet", "Lukkede kunder"},
	} {
		page := mustPage(t, b, customerWorkspacePath+"?workspace=fixture-workspace&lang="+lang)
		for _, label := range labels {
			if !strings.Contains(page, label) {
				t.Errorf("%s is missing %q", lang, label)
			}
		}
		if !strings.Contains(page, "view=remove") || !strings.Contains(page, `id="invite-email"`) || strings.Count(page, `id="detail-name"`) != 1 {
			t.Errorf("%s access controls and contact form are not together", lang)
		}
	}
	page := mustPage(t, b, customerWorkspacePath+"?lang=en")
	for _, selection := range []string{"view=new", "workspace=fixture-workspace"} {
		view := mustPage(t, b, customerWorkspacePath+"?lang=en&"+selection)
		if !strings.Contains(view, `href="/portal/operator/customers?lang=da&amp;`+selection+`" lang="da"`) {
			t.Errorf("switching languages lost %s", selection)
		}
	}
	if !strings.Contains(page, "New customer") || !strings.Contains(page, "Sign-in accounts") ||
		!strings.Contains(page, `href="/portal/operator/customers?lang=en" aria-current="page"`) {
		t.Fatal("the customer list has no creation or sign-in account path")
	}
	form := editCustomerForm(t, b)
	if form.Get("revision") != "2" || form.Get("invoice_email") != "billing@example.test" || form.Get("email") != "team@example.test" {
		t.Fatal("the form did not show the current contact")
	}
	form.Set("name", "Fictional Studio")
	form.Set("contact_name", "Fictional Team")
	form.Set("email", "contact@example.test")
	form.Set("invoice_email", "accounts@example.test")
	status, h := managementNativeRequest(b, editWorkspacePath, form)
	if status != http.StatusSeeOther || h.Get("Location") != editWorkspacePage {
		t.Fatalf("editing did not return to the same customer: %d", status)
	}
	var saved bool
	err := owner.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_contacts c JOIN portal_workspace_settings s
 ON s.workspace_id=c.client_id WHERE c.client_id='fixture-workspace' AND s.display_name='Fictional Studio'
 AND c.name='Fictional Team' AND email='contact@example.test' AND invoice_email='accounts@example.test'
 AND revision=3 AND NOT invoice_emails AND NOT email_verified AND email_verified_at IS NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_returned_emails)
 AND (SELECT count(DISTINCT action)=3 FROM portal_operator_audit WHERE action IN ('workspaces.rename','workspaces.contact','workspaces.invoice-email')
 AND actor_subject=$1 AND actor_kind='operator' AND target='fixture-workspace' AND outcome='allowed')`, operatorSubject).Scan(&saved)
	if err != nil || !saved || b.memberships(customerSubject, "client") != 1 {
		t.Fatalf("the edit missed a field, altered access or lost attribution: %v", err)
	}
}

func editCustomerForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	return workNativeForm(t, mustPage(t, b, editWorkspacePage), "rename[?]lang=en&amp;focus=workspace")
}

func TestAnOperatorCannotOverwriteNewCustomerDetails(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	form := editCustomerForm(t, b)
	form.Set("contact_name", "Fictional Customer")
	form.Set("email", "studio@example.test")
	form.Set("invoice_email", "invalid")
	if status, _ := managementNativeRequest(b, editWorkspacePath, form); status != http.StatusBadRequest {
		t.Fatalf("invalid invoice email: %d", status)
	}
	form.Set("invoice_email", "")
	if status, _ := managementNativeRequest(b, editWorkspacePath, form); status != http.StatusSeeOther {
		t.Fatalf("first contact: %d", status)
	}
	newer := editCustomerForm(t, b)
	newer.Set("contact_name", "Fictional Team")
	if status, _ := managementNativeRequest(b, editWorkspacePath, newer); status != http.StatusSeeOther {
		t.Fatalf("newer form: %d", status)
	}
	newer.Set("name", "Obsolete name")
	newer.Set("contact_name", "Obsolete contact")
	if status, body, _ := managementNativeResponse(b, editWorkspacePath, newer); status != http.StatusBadRequest ||
		!strings.Contains(body, "Changes were not saved") || !strings.Contains(body, `href="/portal/operator/customers?lang=da" lang="da"`) {
		t.Fatalf("stale revision: %d", status)
	}
	fresh := editCustomerForm(t, b)
	if fresh.Get("name") != "fixture-workspace" || fresh.Get("contact_name") != "Fictional Team" {
		t.Fatal("a stale contact form overwrote newer data")
	}
	fresh.Set("name", "Fictional Workspace")
	if status, _ := managementNativeRequest(b, editWorkspacePath, fresh); status != http.StatusSeeOther {
		t.Fatalf("name change: %d", status)
	}
	fresh.Set("name", "Obsolete name")
	if status, _ := managementNativeRequest(b, editWorkspacePath, fresh); status != http.StatusBadRequest {
		t.Fatalf("stale workspace name: %d", status)
	}
}

func TestAnOperatorMustBeCurrentToEditAContact(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	form := editCustomerForm(t, b)
	form.Set("name", "Forbidden")
	form.Set("email", "other@example.test")
	form.Set("contact_name", "Fictional Team")
	var edited bool
	err := b.pool.QueryRow(t.Context(), `SELECT public.portal_edit_workspace(issuer,subject,gen_random_uuid(),
 'fixture-workspace','fixture-workspace','Forbidden',0,'Fictional Team','other@example.test','')
 FROM portal_memberships WHERE role='operator'`).Scan(&edited)
	if err != nil || edited {
		t.Fatalf("a stale operator membership could edit the contact: %v", err)
	}
	b.signOut()
	b.as(customerSubject)
	b.finish(b.start())
	form.Set("csrf_token", b.csrf("/portal/"))
	if status, _ := managementNativeRequest(b, editWorkspacePath, form); status != http.StatusForbidden {
		t.Fatalf("customer submitted the operator form: %d", status)
	}
	token := fixtureAgentToken(t, b, linkFixtureAgent(t, b, []string{"workspaces.create"}))
	if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodPost, editWorkspacePath, token); status != http.StatusForbidden && status != http.StatusUnauthorized {
		t.Fatalf("agent status: %d", status)
	}
}
