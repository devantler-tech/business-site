package identity

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

func TestOperatorCustomerDirectoryKeepsNavigationWhenUnavailable(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	assertUnavailable := func(lang, heading, message, retry string) {
		t.Helper()
		status, body, headers := b.request(http.MethodGet, customerAccountsPath+"?lang="+lang, nil, "")
		if status != http.StatusServiceUnavailable || !strings.Contains(headers.Get("Cache-Control"), "no-store") {
			t.Fatalf("the directory failure returned the wrong response: %d", status)
		}
		for _, required := range []string{
			"<h1>" + heading + "</h1>", message, retry, `class="operator-navigation"`,
			`href="` + customerAccountsPath + "?lang=" + lang + `" aria-current="page"`,
		} {
			if !strings.Contains(body, required) {
				t.Fatalf("the directory failure is missing %q in %s", required, lang)
			}
		}
		if strings.Contains(body, "private fixture directory failure") || strings.Contains(body, `name="q"`) {
			t.Fatal("the outage exposed provider details or presented a working search")
		}
	}
	assertUnavailable("en", "Customers", "The customer directory is temporarily unavailable.", "Try again")

	var recovered atomic.Bool
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !recovered.Load() {
			http.Error(w, "private fixture directory failure", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"result":[]}`)
	}))
	defer provider.Close()
	directory, err := zitadel.New(provider.URL, "customers", func() (string, error) { return "fixture-token", nil }, provider.Client())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkCustomerDirectory(directory); err != nil {
		t.Fatal(err)
	}
	assertUnavailable("da", "Kunder", "Kundelisten er midlertidigt utilgængelig.", "Prøv igen")
	if !slices.Equal(b.auditRows(), []string{"operator customers.accounts.view failed", "operator customers.accounts.view failed"}) {
		t.Fatal("unavailable directory reads were not recorded as failed operator actions")
	}

	recovered.Store(true)
	status, body, _ := b.request(http.MethodGet, customerAccountsPath+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, `name="q"`) || !strings.Contains(body, "No customers on this page.") {
		t.Fatalf("the directory did not recover its normal empty state: %d", status)
	}
}

func TestOperatorCustomerDirectoryWithholdsUnauditedOrRevokedOutagePages(t *testing.T) {
	assertWithheld := func(t *testing.T, status int, body string) {
		t.Helper()
		if status != http.StatusServiceUnavailable || strings.Contains(body, `class="operator-navigation"`) ||
			strings.Contains(body, "The customer directory is temporarily unavailable.") {
			t.Fatalf("the directory's outage page was released without final authority: %d", status)
		}
	}
	t.Run("revoked after audit", func(t *testing.T) {
		b := newOperatorBrowserFixture(t)
		status, body := requestAfterReadRevocation(t, b, operatorAuditInsert, customerAccountsPath, operatorSubject)
		assertWithheld(t, status, body)
	})
	t.Run("audit failed", func(t *testing.T) {
		b := newOperatorBrowserFixture(t)
		pauseOperatorAudit(t)
		status, body, _ := b.request(http.MethodGet, customerAccountsPath, nil, "")
		assertWithheld(t, status, body)
	})
}

func TestCustomerAccountsShowsCustomersAfterWorkspaceAccessEnds(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	current := customeridentity.DexSubject("north-customer", customeridentity.ZitadelConnectorID)
	former := customeridentity.DexSubject("retired-customer", customeridentity.ZitadelConnectorID)
	unresolved := customeridentity.DexSubject("unresolved-customer", customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships (issuer,subject,client_id,role)
 VALUES ($1,$2,'client-a','client'),($1,$3,'client-b','client'),($1,$4,'client-a','client')`, b.f.issuer, current, former, unresolved); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_workspaces (id) VALUES ('client-a') ON CONFLICT DO NOTHING`)
	fixtureExec(t, b.pool, `INSERT INTO portal_workspace_settings (workspace_id, display_name) VALUES ('client-a','North & Co')`)
	const activeAccount = `{"userId":"north-customer","state":"USER_STATE_ACTIVE","details":{"resourceOwner":"customers"},"human":{"profile":{"displayName":"North Customer"},"email":{"email":"north@example.test","isVerified":true}}}`
	const formerAccount = `{"userId":"retired-customer","state":"USER_STATE_INACTIVE","details":{"resourceOwner":"customers"},"human":{"profile":{"displayName":"Retired Customer"},"email":{"email":"retired@example.test"}}}`
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-zitadel-orgid") != "customers" {
			t.Error("customer organization was not bound")
			http.Error(w, "", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v2/users":
			var query json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
				t.Error(err)
			}
			if strings.Contains(string(query), "inUserIdsQuery") {
				_, _ = fmt.Fprintf(w, `{"result":[%s]}`, activeAccount)
				return
			}
			if strings.Contains(string(query), "retired@example.test") {
				_, _ = fmt.Fprintf(w, `{"result":[%s]}`, formerAccount)
				return
			}
			_, _ = fmt.Fprintf(w, `{"result":[%s,%s]}`, activeAccount, formerAccount)
		case "/v2/users/retired-customer":
			_, _ = fmt.Fprintf(w, `{"user":%s}`, formerAccount)
		case "/v2/users/north-customer":
			_, _ = fmt.Fprintf(w, `{"user":%s}`, activeAccount)
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	client, err := zitadel.New(provider.URL, "customers", func() (string, error) { return "fixture-token", nil }, provider.Client())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkCustomerDirectory(client); err != nil {
		t.Fatal(err)
	}
	const directory = "/portal/operator/customer-accounts"
	for _, trial := range []struct{ lang, unknown, removeLabel string }{
		{"en", "Name unavailable", "Remove from workspace"},
		{"da", "Navn mangler", "Fjern fra arbejdsområdet"},
	} {
		accountURL := directory + "?" + url.Values{"lang": {trial.lang}, "account": {current}}.Encode()
		unresolvedURL := directory + "?" + url.Values{"lang": {trial.lang}, "account": {unresolved}}.Encode()
		status, workspacePage, _ := b.request("GET", "/portal/operator/customers?workspace=client-a&lang="+trial.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(workspacePage, `href="`+html.EscapeString(accountURL)+`"><strong>North Customer</strong>`) ||
			!strings.Contains(workspacePage, trial.unknown) || strings.Contains(workspacePage, html.EscapeString(unresolvedURL)) {
			t.Errorf("%s workspace did not distinguish a linked customer from an unresolved member: %d", trial.lang, status)
		}
		if !strings.Contains(workspacePage, `aria-label="`+trial.removeLabel+` – North Customer, north@example.test"`) {
			t.Errorf("%s workspace removal link did not name its member", trial.lang)
		}
		status, accountPage, _ := b.request("GET", accountURL, nil, "")
		if status != http.StatusOK || !strings.Contains(accountPage, "<h1>North Customer</h1>") || !strings.Contains(accountPage, "client-a") {
			t.Errorf("%s workspace link did not open the right account and workspace: %d", trial.lang, status)
		}
		if !strings.Contains(accountPage, `aria-label="`+trial.removeLabel+` – North &amp; Co"`) {
			t.Errorf("%s customer removal link did not name its workspace", trial.lang)
		}
	}
	t.Run("members with the same missing name", func(t *testing.T) {
		other := customeridentity.DexSubject("second-unresolved-customer", customeridentity.ZitadelConnectorID)
		fixtureExec(t, b.pool, "INSERT INTO portal_memberships (issuer,subject,client_id,role) VALUES ($1,$2,'client-a','client')", b.f.issuer, other)
		for _, trial := range []struct{ lang, unknown, removeLabel, reference string }{
			{"en", "Name unavailable", "Remove from workspace", "account reference"},
			{"da", "Navn mangler", "Fjern fra arbejdsområdet", "kontoens reference"},
		} {
			path := "/portal/operator/customers?workspace=client-a&lang=" + trial.lang
			page := mustPage(t, b, path)
			for _, reference := range []string{"unresolved-customer", "second-unresolved-customer"} {
				label := trial.unknown + " (" + trial.reference + " " + reference + ")"
				if !strings.Contains(page, "aria-label=\""+trial.removeLabel+" – "+label+"\"") {
					t.Errorf("%s removal did not identify %s", trial.lang, reference)
				}
			}
			confirm := mustPage(t, b, path+"&view=remove&member="+url.QueryEscape(other))
			if !strings.Contains(confirm, "<strong>"+trial.unknown+" ("+trial.reference+" second-unresolved-customer)</strong>") ||
				strings.Contains(confirm, " "+trial.reference+" unresolved-customer") {
				t.Error("confirmation did not identify only the selected account")
			}
		}
	})
	t.Run("workspaces with the same name", func(t *testing.T) {
		fixtureExec(t, migrationDB(t), `UPDATE portal_workspaces SET created_at='2026-02-01T10:00:00Z' WHERE id='client-a';
 INSERT INTO portal_workspaces (id, created_at) VALUES ('client-c','2026-02-02T10:00:00Z');
 INSERT INTO portal_workspace_settings (workspace_id, display_name) VALUES ('client-c','North & Co')`)
		fixtureExec(t, b.pool, `INSERT INTO portal_memberships (issuer,subject,client_id,role)
 VALUES ($1,$2,'client-c','client')`, b.f.issuer, current)
		accountURL := directory + "?" + url.Values{"lang": {"en"}, "account": {current}}.Encode()
		page := mustPage(t, b, accountURL)
		for _, created := range []string{"2026-02-01 11:00:00", "2026-02-02 11:00:00"} {
			if !strings.Contains(page, `aria-label="Remove from workspace – North &amp; Co (created `+created+`)"`) {
				t.Errorf("the removal action did not distinguish the workspace created at %s", created)
			}
		}
		confirm := mustPage(t, b, accountURL+"&view=remove&workspace=client-c")
		if !strings.Contains(confirm, "<strong>North &amp; Co (created 2026-02-02 11:00:00)</strong>") ||
			strings.Contains(confirm, "2026-02-01 11:00:00") {
			t.Error("confirmation did not identify only the selected workspace")
		}
		fixtureExec(t, migrationDB(t), `UPDATE portal_workspaces SET created_at='2026-02-01T10:00:00Z' WHERE id='client-c'`)
		page = mustPage(t, b, strings.Replace(accountURL, "lang=en", "lang=da", 1))
		for _, reference := range []string{"client-a", "client-c"} {
			if !strings.Contains(page, `aria-label="Fjern fra arbejdsområdet – North &amp; Co (arbejdsområdets reference `+reference+`)"`) {
				t.Error("matching creation times did not get distinct workspace references")
			}
		}
		submitCustomerAccountAction(t, b, "remove", accountURL+"&view=remove&workspace=client-c", "client-c", current, accountURL)
	})
	form := url.Values{"subject": {former}, "workspace": {"client-b"}, "csrf_token": {b.csrf("/portal/operator/customers")}}
	if status, _, _ := b.request("POST", operatorAPIRoot+"/members/remove", form, b.site.URL); status != http.StatusOK {
		t.Fatalf("closing the fixture customer's access returned %d", status)
	}

	status, page, _ := b.request("GET", directory+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "North Customer") || !strings.Contains(page, "Retired Customer") ||
		!strings.Contains(page, "Former customer") || !strings.Contains(page, "north@example.test") {
		t.Fatalf("customer directory did not show both accounts: %d", status)
	}
	status, page, _ = b.request("GET", directory+"?lang=en&q=retired%40example.test", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Retired Customer") || strings.Contains(page, "North Customer") {
		t.Fatalf("email search returned the wrong customers: %d", status)
	}
	status, page, _ = b.request("GET", directory+"?lang=en&account="+former, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Account retention deadline") || strings.Contains(page, "/members/reactivate") {
		t.Fatalf("former account exposed the wrong management actions: %d", status)
	}

	b.signOut()
	b.as(current)
	b.finish(b.start())
	status, page, _ = b.request("GET", directory, nil, "")
	if status != http.StatusForbidden || strings.Contains(page, "retired@example.test") {
		t.Fatalf("client could read the customer directory: %d", status)
	}
	if status, _, _ := b.request("GET", directory+"?account="+current, nil, ""); status != http.StatusForbidden {
		t.Fatalf("a direct account link bypassed the operator role: %d", status)
	}
	b.signOut()
	b.as(operatorSubject)
	b.finish(b.startAt(operatorLink))

	detail := directory + "?account=" + current + "&lang=en"
	status, page, _ = b.request("GET", detail, nil, "")
	if status != http.StatusOK || strings.Contains(page, "/members/deactivate") || strings.Contains(page, "Restore sign-in") ||
		!strings.Contains(page, "Remove from workspace") {
		t.Fatalf("current account should offer only workspace removal: %d", status)
	}
	confirmation := detail + "&view=remove"
	status, page, _ = b.request("GET", confirmation, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Remove from workspace") || !strings.Contains(page, "client-a") ||
		!strings.Contains(page, "need a new invitation to return") {
		t.Fatalf("account removal did not confirm the exact workspace: %d", status)
	}
	submitCustomerAccountAction(t, b, "remove", confirmation, "client-a", current, detail)
	status, page, _ = b.request("GET", detail, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Former customer") || strings.Contains(page, "Remove from workspace") {
		t.Fatalf("removed customer still shows live workspace access: %d", status)
	}
}

func submitCustomerAccountAction(t *testing.T, b *browserFixture, action, from, workspace, subject, wantLocation string) {
	t.Helper()
	form := url.Values{"subject": {subject}, "workspace": {workspace}, "csrf_token": {b.csrf(from)}}
	request, err := http.NewRequestWithContext(t.Context(), "POST", b.site.URL+operatorAPIRoot+"/members/"+action+"?lang=en&focus=customer", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Origin", b.site.URL)
	response, err := b.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != wantLocation {
		t.Fatalf("%s did not return to the account: %d", action, response.StatusCode)
	}
}
