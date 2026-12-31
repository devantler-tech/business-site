package identity

// cspell:words projektet gemmer gemte koden undersøger

import (
	"database/sql"
	"html"
	"net/http"
	"strings"
	"testing"
	"time"
)

const recordsAnswer = `id="project-records"`

func TestCustomerRequestPageSaysWhatTheProjectStores(t *testing.T) {
	stopped := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	until := stopped.AddDate(0, 0, 30)
	for _, tc := range []struct {
		status string
		hosted bool
		en, da string
	}{
		{"none", true, "stores nothing besides the code", "gemmer ikke andet end koden"},
		{"none", false, "stores nothing besides the code", "gemmer ikke andet end koden"},
		{"records", true, "before the hosting ends", "inden hostingen stopper"},
		{"records", false, "also stored records", "gemte også data"},
		{"undecided", true, "", ""},
		{"undecided", false, "still checking", "undersøger stadig"},
		{"", false, "", ""},
	} {
		for lang, want := range map[string]string{"en": tc.en, "da": tc.da} {
			page := requestPageData{
				pageData: pageData{Lang: lang, RequestsEnabled: true}, View: "receipt",
				Request:     projectRequest{ID: proposalRequestID, Ordered: true},
				CodeOffered: true,
			}
			page.Progress.ContentStatus = tc.status
			page.Progress.CodeHandoff = &projectCodeHandoff{State: "ready", Hosting: tc.hosted, Until: &until}
			var out strings.Builder
			if err := browserPage.ExecuteTemplate(&out, "requests.html", page); err != nil {
				t.Fatal(err)
			}
			body := html.UnescapeString(out.String())
			if strings.Contains(body, recordsAnswer) != (want != "") || !strings.Contains(body, want) {
				t.Errorf("%s %q hosted=%t: want %q", lang, tc.status, tc.hosted, want)
			}
			if tc.status != "none" && (strings.Contains(body, "nothing besides") || strings.Contains(body, "ikke andet end")) {
				t.Errorf("%s: %q reads as an empty project", lang, tc.status)
			}
		}
	}
}

func TestCustomerReadsOnlyTheirOwnContentInventory(t *testing.T) {
	b, _ := projectCodeFixture(t, true)
	owner := migrationDB(t)
	flags := func(on bool) {
		setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code", "portal-project-content-inventory"),
			[]any{true, true, true, true, true, true, true, true, true, on})
	}
	shows := func(want string) {
		t.Helper()
		page := mustPage(t, b, codeCustomerPath+"?lang=en")
		if strings.Contains(page, recordsAnswer) != (want != "") || !strings.Contains(page, want) {
			t.Fatalf("the customer's page did not match %q", want)
		}
	}
	flags(true)
	shows("")
	fixtureExec(t, owner, `INSERT INTO portal_hosting_entitlements(request_id,client_id)
	 SELECT id,client_id FROM portal_requests WHERE id=$1`, proposalRequestID)
	record := func(status string) {
		fixtureExec(t, owner, `INSERT INTO portal_project_content_inventory(request_id,client_id,status,operator_issuer,operator_subject)
		 SELECT id,client_id,$2,'fixture','operator' FROM portal_requests WHERE id=$1`, proposalRequestID, status)
	}
	record("none")
	shows("stores nothing besides the code")
	record("records")
	shows("They are not in the zip file")
	flags(false)
	shows("")
	flags(true)

	read := func(workspace string) sql.NullString {
		t.Helper()
		var status sql.NullString
		if err := owner.QueryRow(t.Context(), `SELECT public.portal_customer_project_content(r.id::text,coalesce(NULLIF($2,''),r.client_id),m.issuer,m.subject,m.incarnation)
		 FROM portal_requests r JOIN portal_memberships m ON m.client_id=r.client_id AND m.role='client' WHERE r.id=$1 LIMIT 1`,
			proposalRequestID, workspace).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	if got := read(""); got.String != "records" {
		t.Fatalf("the customer's own answer was %q", got.String)
	}
	if got := read("another-workspace"); got.Valid {
		t.Fatalf("another workspace was told %q", got.String)
	}
	fixtureExec(t, owner, `UPDATE portal_memberships SET revoked=true WHERE role='client'`)
	if got := read(""); got.Valid {
		t.Fatalf("a removed customer was told %q", got.String)
	}
	if status, body, _ := b.request(http.MethodGet, codeCustomerPath+"?lang=en", nil, ""); strings.Contains(body, recordsAnswer) {
		t.Fatalf("a removed customer's page returned %d with the answer", status)
	}
}
