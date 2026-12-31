package identity

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestOperatorAuditRecordsCommittedOfferChanges(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	const title = "Fictional offer request"
	seedTriageRequest(t, b, proposalRequestID, title, time.Now())

	draft := proposalForm(t, b)
	addFixtureProcessingSchedule(draft)
	saveFixtureProposal(t, b, draft)
	saveFixtureProposal(t, b, draft)
	share := visibilityForm(t, b, "0", "1", "1", "share")
	restoreAudit := pauseOperatorAudit(t)
	status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposal-visibility", share, b.site.URL)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("share without an audit record returned %d", status)
	}
	assertFixtureVisibilityCount(b.f.ctx, t, b, 0)
	restoreAudit()
	saveVisibility(t, b, share)
	saveVisibility(t, b, share)

	revision := proposalForm(t, b)
	addFixtureProcessingSchedule(revision)
	saveFixtureProposal(t, b, revision)
	withdraw := visibilityForm(t, b, "1", "2", "1", "withdraw")
	saveVisibility(t, b, withdraw)
	saveVisibility(t, b, withdraw)

	for _, localized := range []struct {
		lang, draft, share, withdraw string
	}{
		{"en", "Save private offer draft", "Share offer", "Withdraw offer"},
		{"da", "Gem privat udkast", "Del tilbud", "Træk tilbud tilbage"},
	} {
		page := mustPage(t, b, "/portal/operator/audit?lang="+localized.lang+"&actor=me&q="+url.QueryEscape(title))
		if strings.Count(page, "<strong>"+localized.draft+"</strong>") != 2 ||
			strings.Count(page, "<strong>"+localized.share+"</strong>") != 1 ||
			strings.Count(page, "<strong>"+localized.withdraw+"</strong>") != 1 ||
			strings.Count(page, "<strong>"+title+" · Version 1</strong>") != 3 ||
			strings.Count(page, "<strong>"+title+" · Version 2</strong>") != 1 ||
			strings.Contains(page, proposalRequestID) {
			t.Fatalf("%s audit did not show only committed offer changes and their versions", localized.lang)
		}
	}
}

func TestOperatorAuditKeepsTheTitleForEachOfferVersion(t *testing.T) {
	b := withdrawnProposalFixture(t)

	const originalTitle = "Fictional proposal request"
	const revisedTitle = "Revised appointment tools"
	triageSignIn(t, b, "audit-title-customer", "private-client-key", "client")
	editPath := "/portal/requests/" + proposalRequestID + "/edit"
	revision := revisionForm(t, b, editPath)
	revision.Set("title", revisedTitle)
	if status, _, _ := b.request("POST", editPath, revision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("editing after withdrawal returned %d", status)
	}

	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	draft := proposalForm(t, b)
	draft.Set("request_revision", "1")
	addFixtureProcessingSchedule(draft)
	saveFixtureProposal(t, b, draft)
	saveVisibility(t, b, visibilityForm(t, b, "2", "2", "2", "share"))
	// Retained audit events can outlive their underlying offer data.
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,'proposal-operator','operator',$2,$3,'allowed')`, b.f.issuer, auditOfferShare, proposalRequestID+"/50")

	for _, locale := range []struct{ lang, unavailable string }{
		{"en", "Request unavailable"}, {"da", "Anmodning ikke tilgængelig"},
	} {
		base := "/portal/operator/audit?actor=me&lang=" + locale.lang
		original := mustPage(t, b, base+"&q="+url.QueryEscape(originalTitle))
		revised := mustPage(t, b, base+"&q="+url.QueryEscape(revisedTitle))
		all := mustPage(t, b, base)
		if strings.Count(original, "<strong>"+originalTitle+" · Version 1</strong>") != 3 ||
			strings.Contains(original, revisedTitle) ||
			strings.Count(revised, "<strong>"+revisedTitle+" · Version 2</strong>") != 2 ||
			strings.Contains(revised, originalTitle) || strings.Contains(all, proposalRequestID) ||
			!strings.Contains(all, "<strong>"+locale.unavailable+" · Version 50</strong>") ||
			strings.Contains(revised, "Version 50") {
			t.Errorf("%s audit search mixed the titles of separate offer versions or mislabelled missing history", locale.lang)
		}
	}
}

type auditNameDirectory struct {
	managementDirectory
	search func(context.Context, string, uint64) ([]customeridentity.Account, bool, error)
}

func (d *auditNameDirectory) SearchAccounts(ctx context.Context, term string, offset uint64) ([]customeridentity.Account, bool, error) {
	return d.search(ctx, term, offset)
}

func TestOperatorAuditFiltersByDisplayedPersonName(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	const personID = "fixture-nora"
	const emailOnlyID = "fixture-email-only"
	const name = "Nora Example"
	profile := customeridentity.Profile{Name: name, Email: "nora@example.test"}
	subject := customeridentity.DexSubject(personID, customeridentity.ZitadelConnectorID)
	emailOnly := customeridentity.DexSubject(emailOnlyID, customeridentity.ZitadelConnectorID)
	queries := 0
	directory := &auditNameDirectory{
		managementDirectory: managementDirectory{profiles: func([]string) map[string]customeridentity.Profile {
			return map[string]customeridentity.Profile{personID: profile}
		}},
		search: func(_ context.Context, term string, offset uint64) ([]customeridentity.Account, bool, error) {
			queries++
			if term != "nora ex" || offset != 0 {
				t.Errorf("unexpected directory query %q at offset %d", term, offset)
				return nil, false, ErrDenied
			}
			return []customeridentity.Account{
				{ID: personID, Profile: profile},
				{ID: emailOnlyID, Profile: customeridentity.Profile{Name: "Someone Else", Email: "nora ex"}},
			}, false, nil
		},
	}
	if err := b.svc.LinkCustomerDirectory(directory); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, b.pool, `
 INSERT INTO portal_operator_audit(at,actor_issuer,actor_subject,actor_kind,action,target,outcome)
 SELECT '2026-03-04 09:00Z'::timestamptz + n * interval '1 minute', $1::text, $2::text, 'operator',
  'members.remove', $3::text, 'allowed' FROM generate_series(1,26) n
 UNION ALL VALUES
  ('2026-03-04 08:00Z'::timestamptz,$1,$3,'operator','workspaces.list','','allowed'),
  ('2026-03-04 08:00Z'::timestamptz,$1,$3,'operator','company.leave','','refused'),
  ('2026-03-04 08:00Z'::timestamptz,$1,$2,'operator','members.reactivate',$3,'refused'),
  ('2026-03-04 08:00Z'::timestamptz,'https://unrelated.example.test',$3,'operator','company.enter','','allowed'),
  ('2026-03-04 08:00Z'::timestamptz,$1,$2,'operator','invitations.revoke',$4,'allowed')`, b.f.issuer, operatorSubject, subject, emailOnly)
	path := "/portal/operator/audit?lang=en&by=person&q=nora+ex&actor=operator&from=2026-03-04&to=2026-03-04"
	status, first, _ := b.request("GET", path, nil, "")
	if status != http.StatusOK || strings.Count(first, ">"+name+"<") != 25 || !strings.Contains(first, "Remove workspace access") ||
		strings.Contains(first, subject) || strings.Contains(first, profile.Email) {
		t.Fatalf("first page did not contain only readable matching events: %d", status)
	}
	older := auditPaginationLink(t, first, "Older events")
	if !strings.Contains(older, "by=person") || !strings.Contains(older, "q=nora+ex") {
		t.Fatalf("older page lost the name search: %s", older)
	}
	status, second, _ := b.request("GET", older, nil, "")
	if status != http.StatusOK || !strings.Contains(second, "List workspaces") || !strings.Contains(second, "Remove workspace access") ||
		strings.Contains(second, "Restore workspace access") || strings.Contains(second, "Return from company workspace") ||
		strings.Contains(second, "Open company workspace") || strings.Contains(second, "Revoke invitation") {
		t.Fatalf("second page omitted a matching event or revealed a private target: %d", status)
	}
	status, danish, _ := b.request("GET", strings.Replace(path, "lang=en", "lang=da", 1), nil, "")
	if status != http.StatusOK || !strings.Contains(danish, `value="person" selected>Navn`) || !strings.Contains(danish, "Fjern adgang til arbejdsområde") || queries != 3 {
		t.Fatalf("Danish person search did not preserve its selected search mode: %d", status)
	}
	if older := auditPaginationLink(t, danish, "Ældre hændelser"); !strings.Contains(older, "lang=da") || !strings.Contains(older, "by=person") {
		t.Fatal("Danish pagination lost its language or name filter")
	}
	b.signOut()
	status, _, _ = b.request("GET", path, nil, "")
	if status != http.StatusForbidden || queries != 3 {
		t.Fatalf("unauthorized request reached the directory: %d", status)
	}
}

func TestOperatorAuditReportsIncompletePersonSearch(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	lookups := 0
	if err := b.svc.LinkCustomerDirectory(&auditNameDirectory{search: func(_ context.Context, term string, _ uint64) ([]customeridentity.Account, bool, error) {
		lookups++
		if term == "too broad" {
			return []customeridentity.Account{{ID: "one", Profile: customeridentity.Profile{Name: "Too Broad"}}}, true, nil
		}
		return nil, false, ErrDenied
	}}); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []struct{ query, notice string }{
		{"by=person&q=too+broad", "Enter more of the name"},
		{"by=person&q=down", "Name search is temporarily unavailable"},
	} {
		status, body, _ := b.request("GET", "/portal/operator/audit?lang=en&"+variant.query, nil, "")
		if status != http.StatusOK || !strings.Contains(body, variant.notice) || strings.Contains(body, "No events match these filters") {
			t.Errorf("incomplete search was presented as an empty result: %d", status)
		}
	}
	status, _, _ := b.request("GET", "/portal/operator/audit?lang=en&q=company", nil, "")
	if status != http.StatusOK || lookups != 2 {
		t.Fatalf("ordinary audit search used the directory: %d", status)
	}
}

func TestOperatorAuditRechecksAccessAfterPersonSearch(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	const personID = "fixture-nora"
	const name = "Nora Example"
	subject := customeridentity.DexSubject(personID, customeridentity.ZitadelConnectorID)
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_audit
 (actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,$2,'operator','members.remove',$3,'allowed')`, b.f.issuer, operatorSubject, subject)
	if err := b.svc.LinkCustomerDirectory(&auditNameDirectory{
		search: func(ctx context.Context, _ string, _ uint64) ([]customeridentity.Account, bool, error) {
			if err := b.svc.Revoke(ctx, b.f.issuer, operatorSubject); err != nil {
				t.Errorf("revoke operator: %v", err)
				return nil, false, err
			}
			return []customeridentity.Account{{ID: personID, Profile: customeridentity.Profile{Name: name}}}, false, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", "/portal/operator/audit?by=person&q=nora", nil, "")
	if status != http.StatusServiceUnavailable || strings.Contains(body, name) || strings.Contains(body, "Remove workspace access") {
		t.Fatalf("revoked operator received audit search results: %d", status)
	}
}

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
	if !strings.Contains(first, `action="/portal/operator/audit#audit-events"`) {
		t.Fatal("an audit search must open at its results")
	}
	older := auditPaginationLink(t, first, "Older events")
	if !strings.HasSuffix(older, "#audit-events") {
		t.Fatal("older audit events must open at the results")
	}
	status, second, _ := b.request("GET", older, nil, "")
	if status != http.StatusOK || !strings.Contains(second, "North 01") || strings.Contains(second, "North 31") {
		t.Fatalf("second audit page repeated or lost tied events: %d", status)
	}
	danish := auditLanguageLink(t, second)
	if page := mustPage(t, b, danish); !strings.Contains(page, `<html lang="da"`) || !strings.Contains(page, "North 01") || strings.Contains(page, "North 31") {
		t.Fatal("changing the language left the second audit page")
	} else if back := mustPage(t, b, auditLanguageLink(t, page)); !strings.Contains(back, "North 01") || strings.Contains(back, "North 31") {
		t.Fatal("changing the language back left the second audit page")
	}
	newer := auditPaginationLink(t, second, "Newer events")
	if !strings.HasSuffix(newer, "#audit-events") {
		t.Fatal("newer audit events must open at the results")
	}
	status, returned, _ := b.request("GET", newer, nil, "")
	if status != http.StatusOK || !strings.Contains(returned, "North 31") || strings.Contains(returned, "North 01") {
		t.Fatalf("returning to newer events lost the filters: %d", status)
	}
	if page := mustPage(t, b, auditLanguageLink(t, returned)); !strings.Contains(page, "North 31") || strings.Contains(page, "North 01") {
		t.Fatal("changing the language lost the newer audit events")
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

func TestOperatorAuditFiltersToCurrentOperator(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	fixtureExec(t, b.pool, `
 INSERT INTO portal_operator_audit(at,actor_issuer,actor_subject,actor_kind,action,target,outcome)
 SELECT '2026-03-04 09:00Z'::timestamptz + n * interval '1 minute', $1::text, $2::text, 'operator',
  'company.enter', '', 'allowed' FROM generate_series(1,25) n
 UNION ALL VALUES
  ('2026-03-04 08:00Z'::timestamptz,$1,$2,'operator','company.leave','','allowed'),
  ('2026-03-04 10:00Z'::timestamptz,$1,$2,'operator','workspaces.list','','refused'),
  ('2026-03-04 10:00Z'::timestamptz,$1,'different-operator','operator','workspaces.list','','allowed'),
  ('2026-03-04 10:00Z'::timestamptz,'https://unrelated.example.test',$2,'operator','workspaces.list','','allowed'),
  ('2026-03-04 10:00Z'::timestamptz,$1,$2,'agent','workspaces.list','','allowed')`, b.f.issuer, operatorSubject)

	path := "/portal/operator/audit?lang=en&actor=me&outcome=allowed&from=2026-03-04&to=2026-03-04"
	status, first, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK || !strings.Contains(first, `value="me" selected>My activity`) ||
		strings.Count(first, ">You</p>") != auditPageSize || strings.Contains(first, "List workspaces") ||
		strings.Contains(first, "Return from company workspace") {
		t.Fatalf("the first page did not contain just the current operator's recent actions: %d", status)
	}
	older := auditPaginationLink(t, first, "Older events")
	status, second, _ := b.request(http.MethodGet, older, nil, "")
	if status != http.StatusOK || !strings.Contains(older, "actor=me") || !strings.Contains(older, "outcome=allowed") ||
		!strings.Contains(second, "Return from company workspace") || strings.Contains(second, "Open company workspace") {
		t.Fatalf("paging lost the current operator's filters or repeated events: %d", status)
	}
	danish := mustPage(t, b, strings.Replace(path, "lang=en", "lang=da", 1))
	if !strings.Contains(danish, `value="me" selected>Mine handlinger`) || strings.Count(danish, ">Dig</p>") != auditPageSize {
		t.Fatal("the Danish results did not retain the current operator filter")
	}
}

func TestOperatorAuditUsesCopenhagenDatesAndTimes(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	fixtureExec(t, b.pool, `
 INSERT INTO portal_operator_audit(at,actor_issuer,actor_subject,actor_kind,action,target,outcome)
 SELECT event_at,$1,'fixture-operator','operator','workspaces.rename','calendar-fixture','allowed'
 FROM (VALUES
   ('2026-03-28 22:59Z'::timestamptz), ('2026-03-28 23:00Z'::timestamptz),
   ('2026-03-29 21:59Z'::timestamptz), ('2026-03-29 22:00Z'::timestamptz),
   ('2026-10-24 21:59Z'::timestamptz), ('2026-10-25 00:30Z'::timestamptz),
   ('2026-10-25 01:30Z'::timestamptz), ('2026-10-25 23:00Z'::timestamptz)
 ) changes(event_at)`, b.f.issuer)

	for _, day := range []struct {
		lang, date, help string
		expected         []string
		excluded         []string
	}{
		{"en", "2026-03-29", "Dates use Copenhagen time.",
			[]string{
				`datetime="2026-03-28T23:00:00Z">2026-03-29 00:00 CET</time>`,
				`datetime="2026-03-29T21:59:00Z">2026-03-29 23:59 CEST</time>`,
			}, []string{"2026-03-28T22:59:00Z", "2026-03-29T22:00:00Z"}},
		{"da", "2026-10-25", "Datoer følger dansk tid.",
			[]string{
				`datetime="2026-10-25T00:30:00Z">2026-10-25 02:30 CEST</time>`,
				`datetime="2026-10-25T01:30:00Z">2026-10-25 02:30 CET</time>`,
			}, []string{"2026-10-24T21:59:00Z", "2026-10-25T23:00:00Z"}},
	} {
		page := mustPage(t, b, "/portal/operator/audit?q=calendar-fixture&lang="+day.lang+"&from="+day.date+"&to="+day.date)
		if !strings.Contains(page, day.help) || strings.Count(page, `aria-describedby="audit-date-zone"`) != 2 {
			t.Errorf("%s date filters did not explain their time zone", day.lang)
		}
		for _, event := range day.expected {
			if !strings.Contains(page, event) {
				t.Errorf("%s audit page is missing %q", day.lang, event)
			}
		}
		for _, timestamp := range day.excluded {
			if strings.Contains(page, timestamp) {
				t.Errorf("%s date filter included %s from a neighboring Copenhagen date", day.lang, timestamp)
			}
		}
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

func TestOperatorAuditSearchesCurrentRequestTitles(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	const request = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	const refused = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	const removed = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
	const title = "Harbor & Maps"
	fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES ($1,'audit-project',$1,'app','Original project title','Private project brief'),
        ($2,'other-project',$2,'app','Unrelated project title','Private project brief')`, request, refused)
	fixtureExec(t, b.pool, `INSERT INTO portal_request_revisions
 (request_id,client_id,revision,submission_key,client_incarnation,product,title,brief,request_hosting,request_pace,request_addons)
 VALUES ($1,'audit-project',1,'DDDDDDDDDDDDDDDDDDDDDDDDDD','10000000-0000-4000-8000-000000000001',
         'app',$2,'Private revised brief','','',ARRAY[]::text[])`, request, title)
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,'fixture-agent','agent','offers.draft.read',$2,'allowed'),
        ($1,'fixture-agent','agent','offers.draft.save',$2,'allowed'),
        ($1,'fixture-agent','agent','offers.draft.feedback',$2,'allowed'),
        ($1,'fixture-agent','agent','projects.feedback.read',$2,'allowed'),
        ($1,'fixture-agent','agent','offers.draft.read',$3,'refused'),
        ($1,'fixture-agent','agent','projects.feedback.read',$4,'allowed'),
        ($1,'fixture-agent','agent','work.eligibility.list',$3,'allowed')`, b.f.issuer, request, refused, removed)

	for _, loc := range []struct {
		lang, draft, save, feedback, delivery, unavailable string
	}{
		{"en", "Read offer draft brief", "Save private offer draft", "Read offer feedback", "Read delivery feedback", "Request unavailable"},
		{"da", "Læs grundlag for tilbud", "Gem privat udkast til tilbud", "Læs feedback på tilbud", "Læs feedback på leveringen", "Anmodning ikke tilgængelig"},
	} {
		t.Run(loc.lang, func(t *testing.T) {
			path := "/portal/operator/audit?" + url.Values{"lang": {loc.lang}, "q": {strings.ToLower(title)}}.Encode()
			status, body, _ := b.request("GET", path, nil, "")
			if status != http.StatusOK || strings.Count(body, html.EscapeString(title)) != 4 {
				t.Fatalf("the audit search did not return all four events for the revised title (%d)", status)
			}
			for _, label := range []string{loc.draft, loc.save, loc.feedback, loc.delivery} {
				if !strings.Contains(body, label) {
					t.Errorf("missing readable action %q", label)
				}
			}
			status, body, _ = b.request("GET", "/portal/operator/audit?lang="+loc.lang, nil, "")
			if status != http.StatusOK || strings.Count(body, loc.unavailable) != 1 {
				t.Fatalf("a removed request did not have one unavailable label (%d)", status)
			}
			for _, private := range []string{request, refused, removed, "Original project title", "Unrelated project title", "Private revised brief"} {
				if strings.Contains(body, private) {
					t.Error("audit displayed an internal identifier, old title, unrelated title, or brief")
				}
			}
			action := "/portal/operator/audit?" + url.Values{"lang": {loc.lang}, "q": {loc.save}}.Encode()
			status, body, _ = b.request("GET", action, nil, "")
			if status != http.StatusOK || !strings.Contains(body, html.EscapeString(title)) || strings.Contains(body, loc.draft) {
				t.Errorf("search using the localized action name did not isolate the saved draft (%d)", status)
			}
		})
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

func auditLanguageLink(t *testing.T, body string) string {
	t.Helper()
	link := regexp.MustCompile(`href="(/portal/operator/audit\?[^"]*)" lang="`).FindStringSubmatch(body)
	if len(link) != 2 {
		t.Fatal("the audit page has no language link")
	}
	return html.UnescapeString(link[1])
}

func auditPaginationLink(t *testing.T, body, label string) string {
	t.Helper()
	top, results, found := strings.Cut(body, `<ol class="operator-events">`)
	_, bottom, closed := strings.Cut(results, "</ol>")
	if !found || !closed {
		t.Fatal("missing audit results list")
	}
	target := auditPageLink(t, top, label)
	if target != auditPageLink(t, bottom, label) {
		t.Fatalf("audit page links %q do not preserve the same filters", label)
	}
	return target
}

func TestOperatorAuditKeepsEarlierSupportEntries(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	const membership = "a0000000-0000-4000-8000-000000000099"
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
 VALUES ($1,$2,'operator','support.request-recorded',$3,'allowed'),
        ($1,$2,'operator','support.view',$3,'allowed')`, b.f.issuer, operatorSubject, "CASE-1234/"+membership)
	for lang, labels := range map[string][]string{
		"en": {"Record support request", "View customer portal for support"},
		"da": {"Registrer supportanmodning", "Se kundeportal for support"},
	} {
		body := mustPage(t, b, "/portal/operator/audit?lang="+lang)
		expectText(t, body, labels...)
		if strings.Count(body, "CASE-1234") != 2 || strings.Contains(body, membership) {
			t.Fatal("the log must show the case reference alone for both entries")
		}
	}
}

func TestOperatorAuditHidesRoutineViewsWithoutLosingEvents(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	if _, err := b.pool.Exec(t.Context(), `
 INSERT INTO portal_operator_audit(at,actor_issuer,actor_subject,actor_kind,action,outcome)
 SELECT '2026-03-04 09:00Z'::timestamptz, $1, $2, 'operator', 'workspaces.rename', 'allowed'
 FROM generate_series(1,26)
 UNION ALL SELECT '2026-03-04 10:00Z'::timestamptz, $1, $2, 'operator', 'customers.view', 'allowed'
 UNION ALL SELECT '2026-03-04 11:00Z'::timestamptz, $1, $2, 'operator', 'customers.accounts.view', 'refused'
 UNION ALL SELECT '2026-03-04 12:00Z'::timestamptz, $1, $2, 'operator', 'audit.view', 'failed'
 UNION ALL SELECT '2026-03-04 13:00Z'::timestamptz, $1, $2, 'operator', 'support.view', 'allowed'`,
		b.f.issuer, operatorSubject); err != nil {
		t.Fatal(err)
	}
	status, overview, _ := b.request("GET", "/portal/operator?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(overview, `/portal/operator/audit?lang=en" aria-current="false"`) {
		t.Fatal("the operator navigation did not open the focused audit view")
	}
	path := "/portal/operator/audit?lang=en&actor=operator&from=2026-03-04&to=2026-03-04"
	status, focused, _ := b.request("GET", path, nil, "")
	if status != http.StatusOK || strings.Contains(focused, "<strong>View workspaces</strong>") ||
		!strings.Contains(focused, "<strong>Rename workspace</strong>") ||
		!strings.Contains(focused, "<strong>View customer accounts</strong>") ||
		!strings.Contains(focused, "<strong>View audit log</strong>") ||
		!strings.Contains(focused, "<strong>View customer portal for support</strong>") {
		t.Fatalf("focused audit did not preserve changes, problems and support access: %d", status)
	}
	older, err := url.Parse(auditPaginationLink(t, focused, "Older events"))
	if err != nil || older.Query().Has("activity") || older.Query().Get("actor") != "operator" {
		t.Fatal("paging lost the audit view or actor filter")
	}
	all, err := url.Parse(auditPageLink(t, focused, "Show all activity"))
	if err != nil || all.Query().Get("activity") != "all" || all.Query().Get("from") != "2026-03-04" {
		t.Fatal("the full audit link did not preserve the date filter")
	}
	status, complete, _ := b.request("GET", all.String(), nil, "")
	if status != http.StatusOK || !strings.Contains(complete, "<strong>View workspaces</strong>") {
		t.Fatalf("the full audit did not include routine reads: %d", status)
	}
	if status, _, _ := b.request("GET", "/portal/operator/audit?activity=unexpected", nil, ""); status != http.StatusBadRequest {
		t.Fatalf("an unsupported audit view returned %d", status)
	}
}
