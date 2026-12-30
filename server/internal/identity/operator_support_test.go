package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func TestOperatorSupportViewKeepsOperatorAndCustomerBoundaries(t *testing.T) {
	const selectedRequestTime = "2026-10-18T12:00:00Z"
	const otherRequestTime = "2026-09-01T09:00:00Z"
	b := newOperatorBrowserFixture(t)
	other := customeridentity.DexSubject("other-account", customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'fixture-client','client'), ($1,$3,'other-client','client')`, b.f.issuer, customerSubject, other); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at) VALUES
 ('AAAAAAAAAAAAAAAAAAAAAAAAAA','fixture-client','AAAAAAAAAAAAAAAAAAAAAAAAAA','other','Private title','Private brief',$1::timestamptz),
 ('BBBBBBBBBBBBBBBBBBBBBBBBBB','other-client','BBBBBBBBBBBBBBBBBBBBBBBBBB','app','Other title','Other brief',$2::timestamptz)`, selectedRequestTime, otherRequestTime); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"subject": {customerSubject}, "workspace": {"fixture-client"}, "case": {"CASE-1234"}, "confirmed": {"yes"}, "csrf_token": {b.csrf("/portal/")}}
	openSupport := func() (int, string) {
		status, body, _ := b.request("POST", "/portal/operator/support?lang=en", form, b.site.URL)
		return status, body
	}
	if status, _ := openSupport(); status != http.StatusNotFound {
		t.Fatalf("the optional support route was not closed by default: %d", status)
	}
	supportFlags := map[string]memprovider.InMemoryFlag{}
	for _, key := range []string{"portal-identity", "portal-requests", "portal-support"} {
		supportFlags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	if err := b.flags.SetProviderAndWait(t.Context(), memprovider.NewInMemoryProvider(supportFlags)); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := b.request("GET", "/portal/operator/customers?lang=en&workspace=fixture-client", nil, ""); status != http.StatusOK ||
		!strings.Contains(body, "View as customer") || !strings.Contains(body, "view=support") {
		t.Fatalf("the real customer workspace did not offer documented support access: %d", status)
	}
	form.Del("confirmed")
	if status, body := openSupport(); status < 400 || strings.Contains(body, selectedRequestTime) {
		t.Fatal("support was granted without recording the client's request")
	}
	form.Set("confirmed", "yes")
	status, body := openSupport()
	if status != http.StatusOK || !strings.Contains(body, "Read-only support view") || !strings.Contains(body, selectedRequestTime) ||
		!strings.Contains(body, "<h1>Your client portal</h1>") || !strings.Contains(body, `class="client-workspace"`) ||
		!strings.Contains(body, `class="request-list"`) ||
		!strings.Contains(body, `href="/portal/operator/customers?lang=en&amp;workspace=fixture-client"`) {
		t.Fatalf("support did not show the selected workspace state: %d %s", status, body)
	}
	checkSupportLayout(t, body)
	if !strings.Contains(body, "<strong>Other requests</strong>") {
		t.Errorf("support did not show the English label for an other request")
	}
	for _, value := range []string{"Private title", "Private brief", otherRequestTime, `action="/portal/requests`, `class="operator-sidebar"`, `href="/portal/requests`} {
		if strings.Contains(body, value) {
			t.Errorf("support disclosed unrelated data or a customer action: %q", value)
		}
	}
	var actor, target string
	if err := b.pool.QueryRow(t.Context(), `SELECT actor_subject,target FROM portal_operator_audit
 WHERE action='support.view' AND outcome='allowed'`).Scan(&actor, &target); err != nil || actor != operatorSubject || !strings.HasPrefix(target, "CASE-1234/") {
		t.Fatalf("the operator and case were not bound to the audit: %v", err)
	}
	var recordedBeforeDisclosure bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (
 SELECT 1 FROM portal_operator_audit recorded JOIN portal_operator_audit disclosed ON disclosed.target=recorded.target
 WHERE recorded.action='support.request-recorded' AND recorded.actor_subject=$1
   AND disclosed.action='support.view' AND disclosed.outcome='allowed' AND recorded.at<disclosed.at)`,
		operatorSubject).Scan(&recordedBeforeDisclosure); err != nil || !recordedBeforeDisclosure {
		t.Fatalf("documented request was not recorded before disclosure: %v", err)
	}
	status, body, _ = b.request("POST", "/portal/operator/support?lang=da", form, b.site.URL)
	if status != http.StatusOK || !strings.Contains(body, "<strong>Andre opgaver</strong>") {
		t.Errorf("support did not show the Danish label for an other request: %d", status)
	}
	checkSupportLayout(t, body)
	if status, body, _ := b.request("GET", "/portal/", nil, ""); status != http.StatusOK || !strings.Contains(body, "Operator workspace") {
		t.Fatal("support changed the operator session")
	}
	form.Set("workspace", "other-client")
	if status, body := openSupport(); status < 400 || strings.Contains(body, otherRequestTime) {
		t.Fatalf("a mismatched workspace reached another customer: %d", status)
	}
	form.Set("workspace", "fixture-client")
	form.Set("case", "private.email@example.test")
	if status, _ := openSupport(); status < 400 {
		t.Fatal("a free-text case reference was accepted")
	}
	form.Set("case", "CASE-1234")
	restoreAudit := pauseOperatorAudit(t)
	if status, body := openSupport(); status != http.StatusServiceUnavailable || strings.Contains(body, selectedRequestTime) {
		t.Fatalf("support disclosed data when its audit log could not be written: %d", status)
	}
	restoreAudit()
	b.signOut()
	b.as(customerSubject)
	b.finish(b.start())
	form.Set("csrf_token", b.csrf("/portal/"))
	if status, body := openSupport(); status < 400 || strings.Contains(body, selectedRequestTime) {
		t.Fatalf("an ordinary customer entered operator support: %d", status)
	}
	b.signOut()
	b.as(operatorSubject)
	b.finish(b.startAt(operatorLink))
	form.Set("csrf_token", b.csrf("/portal/"))
	migrator := migrationDB(t)
	if _, err := migrator.Exec(t.Context(), `CREATE FUNCTION fixture_revoke_support_member() RETURNS trigger
 LANGUAGE plpgsql AS $$
 BEGIN
   IF NEW.action='support.view' AND NEW.outcome='allowed' THEN
     UPDATE portal_memberships SET revoked=true WHERE client_id='fixture-client' AND role='client';
   END IF;
   RETURN NEW;
 END;
 $$;
 CREATE TRIGGER fixture_revoke_support_member AFTER INSERT ON portal_operator_audit
 FOR EACH ROW EXECUTE FUNCTION fixture_revoke_support_member()`); err != nil {
		t.Fatal(err)
	}
	cleanupFixtureDDL(t, migrator, `DROP TRIGGER fixture_revoke_support_member ON portal_operator_audit;
 DROP FUNCTION fixture_revoke_support_member()`)
	if status, body := openSupport(); status != http.StatusServiceUnavailable || strings.Contains(body, selectedRequestTime) {
		t.Fatalf("support disclosed data after the target membership was revoked: %d", status)
	}
}

// checkSupportLayout: the read-only view looks like the customer's portal. It has
// no operator menu, no customer actions and nothing to submit.
func checkSupportLayout(t *testing.T, body string) {
	t.Helper()
	for _, value := range []string{"operator-page", "operator-navigation", "client-task-navigation", "workspace-menu", "<form"} {
		if strings.Contains(body, value) {
			t.Errorf("the read-only support view contains %q", value)
		}
	}
}
