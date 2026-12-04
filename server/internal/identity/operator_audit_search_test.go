package identity

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestOperatorAuditFiltersAndPages(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	if _, err := b.pool.Exec(t.Context(), `
 WITH workspaces AS (
   INSERT INTO portal_workspaces(id)
   SELECT 'a0000000-0000-4000-8000-'||lpad(n::text,12,'0') FROM generate_series(1,33) n
   RETURNING id
 ), named AS (
   INSERT INTO portal_workspace_settings(workspace_id,display_name)
   SELECT id,'North '||right(id,2) FROM workspaces RETURNING workspace_id
 )
 INSERT INTO portal_operator_audit(id,at,actor_issuer,actor_subject,actor_kind,action,target,outcome)
 SELECT ('f'||substring(workspace_id from 2))::uuid,
   CASE WHEN right(workspace_id,2)='33' THEN '2026-03-05 00:00Z'::timestamptz ELSE '2026-03-04 09:00Z'::timestamptz END,
   $1, CASE WHEN right(workspace_id,2)='32' THEN 'fixture-operator' ELSE 'fixture-agent' END,
   CASE WHEN right(workspace_id,2)='32' THEN 'operator' ELSE 'agent' END, 'workspaces.rename',workspace_id,
   CASE WHEN right(workspace_id,2)='32' THEN 'allowed' ELSE 'refused' END
 FROM named`, b.f.issuer); err != nil {
		t.Fatal(err)
	}
	path := "/portal/operator/audit?lang=en&q=north&actor=agent&outcome=refused&from=2026-03-04&to=2026-03-04"
	status, first, _ := b.request("GET", path, nil, "")
	if status != http.StatusOK || !strings.Contains(first, "North 31") || strings.Contains(first, "North 01") ||
		strings.Contains(first, "North 32") || strings.Contains(first, "North 33") ||
		strings.Contains(first, "a0000000-0000-4000-8000") || strings.Contains(first, "fixture-agent") {
		t.Fatalf("first filtered audit page is incorrect: %d", status)
	}
	older := auditPageLink(t, first, "Older events")
	status, second, _ := b.request("GET", older, nil, "")
	if status != http.StatusOK || !strings.Contains(second, "North 01") || strings.Contains(second, "North 31") {
		t.Fatalf("second audit page repeated or lost tied events: %d", status)
	}
	status, returned, _ := b.request("GET", auditPageLink(t, second, "Newer events"), nil, "")
	if status != http.StatusOK || !strings.Contains(returned, "North 31") || strings.Contains(returned, "North 01") {
		t.Fatalf("returning to newer events lost the filters: %d", status)
	}
	for _, invalid := range []string{"?before=bad", "?actor=admin", "?to=2026-02-30", "?q=x&q=y"} {
		if status, _, _ := b.request("GET", "/portal/operator/audit"+invalid, nil, ""); status != http.StatusBadRequest {
			t.Errorf("invalid search returned %d for %s", status, invalid)
		}
	}
	b.signOut()
	status, body, _ := b.request("GET", path, nil, "")
	if status != http.StatusForbidden || strings.Contains(body, "North 31") {
		t.Fatalf("signed-out request disclosed audit data: %d", status)
	}
}

func TestOperatorAuditShowsPeopleAndUnavailableTargets(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	subject := customeridentity.DexSubject("fixture-customer", customeridentity.ZitadelConnectorID)
	if err := b.svc.LinkCustomerDirectory(&managementDirectory{profiles: func(ids []string) map[string]customeridentity.Profile {
		if len(ids) != 1 || ids[0] != "fixture-customer" {
			t.Errorf("unexpected audit directory query %v", ids)
		}
		return map[string]customeridentity.Profile{
			"fixture-customer": {Name: "Nora Example", Email: "nora@example.test"},
		}
	}}); err != nil {
		t.Fatal(err)
	}
	purged := "a0000000-0000-4000-8000-000000000099"
	if _, err := b.pool.Exec(t.Context(), `
 INSERT INTO portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,$2,'operator','members.remove',$3,'allowed'),
        ($1,$2,'operator','workspaces.purge',$4,'allowed'),
        ('https://unrelated.example.test',$2,'other','members.remove',$3,'refused')`,
		b.f.issuer, operatorSubject, subject, purged); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", "/portal/operator/audit?lang=en", nil, "")
	for _, label := range []string{"Nora Example", "Remove workspace access", "Workspace unavailable", "You", "Other actor"} {
		if !strings.Contains(body, label) {
			t.Errorf("audit event missing %q (%d)", label, status)
		}
	}
	for _, identifier := range []string{subject, purged, operatorSubject, "nora@example.test"} {
		if strings.Contains(body, identifier) {
			t.Error("audit rendered an internal identifier or unnecessary email")
		}
	}
	status, body, _ = b.request("GET", "/portal/operator/audit?lang=en&q=remove+workspace+access", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Nora Example") || strings.Contains(body, "Workspace unavailable") {
		t.Error("search using the displayed action name did not filter audit entries")
	}
}

func TestOperatorAuditSearchFindsAttemptsWithoutACompletion(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	if _, err := b.pool.Exec(t.Context(), `
 INSERT INTO portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,$2,'operator','workspaces.rename.attempt','','allowed'),
        ($1,$2,'operator','workspaces.rename','','allowed'),
        ($1,$2,'operator','invitations.revoke.attempt','','allowed')`, b.f.issuer, operatorSubject); err != nil {
		t.Fatal(err)
	}
	for _, loc := range []struct{ lang, attempt, completed, other string }{
		{"en", "Rename workspace (attempt)", "Rename workspace", "Revoke invitation (attempt)"},
		{"da", "Omdøb arbejdsområde (forsøg)", "Omdøb arbejdsområde", "Træk invitation tilbage (forsøg)"},
	} {
		t.Run(loc.lang, func(t *testing.T) {
			params := url.Values{"lang": {loc.lang}, "q": {loc.attempt}}
			status, body, _ := b.request("GET", "/portal/operator/audit?"+params.Encode(), nil, "")
			if status != http.StatusOK || !strings.Contains(body, "<strong>"+loc.attempt+"</strong>") ||
				strings.Contains(body, "<strong>"+loc.completed+"</strong>") || strings.Contains(body, "<strong>"+loc.other+"</strong>") {
				t.Fatalf("the localized attempt filter did not isolate the recorded rename attempt (%d)", status)
			}
		})
	}
}

func auditPageLink(t *testing.T, body, label string) string {
	t.Helper()
	pattern := regexp.MustCompile(fmt.Sprintf(`href="([^"]+)">%s</a>`, regexp.QuoteMeta(label)))
	match := pattern.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("missing audit page link %q", label)
	}
	return html.UnescapeString(match[1])
}
