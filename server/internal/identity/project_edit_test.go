package identity

// cspell:words butik udvalg

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

const editProjectPath = archiveProjectPage + "/edit"

func editProjectFields(t *testing.T, b *browserFixture, lang string) url.Values {
	t.Helper()
	page := mustPage(t, b, archiveProjectPage+"?lang="+lang+"&edit=project")
	return workNativeForm(t, page, "requests/"+proposalRequestID+"/edit")
}

func postProjectEdit(t *testing.T, b *browserFixture, form url.Values, want int) {
	t.Helper()
	code, _, headers := b.request(http.MethodPost, editProjectPath, form, b.site.URL)
	if code != want || code == http.StatusSeeOther && headers.Get("Location") != archiveProjectPage+"?lang="+form.Get("lang") {
		t.Fatalf("edit project: got %d and %q, want %d", code, headers.Get("Location"), want)
	}
}

func TestWorkReviewProjectEditInvalidatesDeletion(t *testing.T) {
	b := sharingFixture(t)
	journal := &testProjectJournal{}
	b.svc.customerDeletionJournal = journal
	csrf := b.csrf(archiveProjectPage)
	changeArchive(t, b, csrf, "close", proposalRequestID)
	v := url.Values{"lang": {"en"}, "project": {proposalRequestID}, "csrf_token": {csrf}, "action": {"review"}}
	status, body, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
	match := regexp.MustCompile(`name="confirm" value="([a-f0-9]{64})"`).FindStringSubmatch(body)
	if status != 200 || len(match) != 2 {
		t.Fatal("missing confirmation", status)
	}
	form := editProjectFields(t, b, "en")
	form.Set("title", "Updated garden")
	form.Set("brief", "A larger garden.")
	postProjectEdit(t, b, form, http.StatusSeeOther)
	v.Set("action", "delete")
	v.Set("confirm", match[1])
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL); status != 400 || len(journal.intents) != 0 {
		t.Fatal("deleted an edited project", status)
	}
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=en"), "Updated garden")
}

func TestWorkReviewProjectEditReplacesPendingOffer(t *testing.T) {
	b := sharingFixture(t)
	operator := b.client
	form := editProjectFields(t, b, "en")
	form.Set("brief", "An old description.")
	customer := acceptanceFixtureForDraft(t, b).client
	review := acceptanceForm(t, b)
	b.client = operator
	postProjectEdit(t, b, form, http.StatusConflict)
	form = editProjectFields(t, b, "da")
	form.Set("title", "Lille butik")
	form.Set("brief", "Vis vores udvalg.\r\nVis priserne.")
	form.Set("product", "website")
	// While sharing is paused, nobody withdraws the offer through an edit either.
	acceptanceFlags(t, b, true, true, true, true, false, true)
	postProjectEdit(t, b, form, http.StatusServiceUnavailable)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	// Nothing was saved, so the same form still fits.
	postProjectEdit(t, b, form, http.StatusSeeOther)
	changed := cloneValues(form)
	changed.Set("title", "Stale title")
	postProjectEdit(t, b, changed, http.StatusConflict)
	operatorPage := mustPage(t, b, archiveProjectPage+"?lang=en")
	expectText(t, operatorPage, "The project has changed.")
	if strings.Contains(operatorPage, "The customer revised the request") {
		t.Fatal("the operator's change was attributed to the customer")
	}
	var logged bool
	if err := b.pool.QueryRow(t.Context(), `SELECT
 EXISTS(SELECT 1 FROM portal_request_revisions r JOIN portal_memberships m ON m.incarnation=r.operator_incarnation
  WHERE r.request_id=$1 AND r.client_incarnation IS NULL AND m.role='operator' AND m.subject='proposal-operator'
   AND r.product='website' AND r.revision=1)
 AND (SELECT count(DISTINCT action)=4 FROM portal_operator_audit WHERE actor_subject='proposal-operator'
  AND target=$1 AND outcome='allowed' AND action IN ('projects.title','projects.description','projects.kind','projects.withdraw'))`,
		proposalRequestID).Scan(&logged); err != nil || !logged {
		t.Fatal("the operator changes were not attributed", err)
	}
	b.client = customer
	path := "/portal/requests/" + proposalRequestID
	if code, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", review, b.site.URL); code != http.StatusConflict {
		t.Fatal("the original review was still usable", code)
	}
	assertAcceptanceCount(t, b, 0)
	page := mustPage(t, b, path+"?lang=en")
	expectText(t, page, "Lille butik", "Vis vores udvalg.\nVis priserne.")
	if strings.Contains(page, "A fictional first iteration") {
		t.Fatal("the old offer is still visible")
	}
}

func TestWorkReviewProjectEditKeepsAcceptedWork(t *testing.T) {
	b := acceptanceFixture(t)
	customer := b.client
	operator := triageSignIn(t, b, "project-editor", "operator-workspace", "operator")
	stale := editProjectFields(t, b, "en")
	stale.Set("brief", "Replace the accepted project.")
	b.client = customer
	acceptFixtureForBilling(t, b)
	b.client = operator
	postProjectEdit(t, b, stale, http.StatusConflict)
	form := editProjectFields(t, b, "en")
	if form.Has("product") {
		t.Error("the accepted project still offers to change its type")
	}
	form.Set("title", "Garden shop")
	postProjectEdit(t, b, form, http.StatusSeeOther)
	order := fundFixtureOrder(t)
	snapshot := func() string {
		t.Helper()
		var saved string
		err := b.pool.QueryRow(t.Context(), `SELECT jsonb_build_array(q,p,a,o,c)::text FROM portal_orders o
 JOIN portal_requests q ON q.id=o.request_id JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id
 JOIN portal_proposals p ON (p.request_id,p.version)=(a.request_id,a.proposal_version)
 JOIN portal_order_charges c ON c.order_id=o.id WHERE o.id=$1`, order).Scan(&saved)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	before := snapshot()
	form.Set("title", "Old editor")
	postProjectEdit(t, b, form, http.StatusConflict)
	fresh := editProjectFields(t, b, "da")
	fresh.Set("title", "North Garden")
	forged := cloneValues(fresh)
	forged.Set("product", "service")
	forged.Set("brief", "Other terms")
	postProjectEdit(t, b, forged, http.StatusConflict)
	postProjectEdit(t, b, fresh, http.StatusSeeOther)
	if snapshot() != before {
		t.Error("a title change modified a request, offer, acceptance, order or payment")
	}
	var retained bool
	if err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_request_revisions)
 AND (SELECT count(*)=2 FROM public.portal_project_titles)
 AND NOT has_table_privilege(current_user,'public.portal_project_titles','INSERT,UPDATE,DELETE')`).Scan(&retained); err != nil || !retained {
		t.Fatal("the accepted request's revision or title history changed", err)
	}
	b.client = customer
	for _, path := range []string{"/portal/requests", "/portal/requests/" + proposalRequestID} {
		expectText(t, mustPage(t, b, path+"?lang=en"), "North Garden")
	}
}

func TestWorkReviewProjectEditAuthorityAndCustomerChoice(t *testing.T) {
	b := startProjectFixture(t)
	const newPath = "/portal/operator/projects/new?lang="
	for lang, label := range map[string]string{"en": "New project", "da": "Nyt projekt"} {
		expectText(t, mustPage(t, b, "/portal/operator/requests?lang="+lang), newPath+lang+`">`+label)
		expectText(t, mustPage(t, b, newPath+lang), `value="start-project"`, `value="private-client-key"`)
	}
	b = acceptanceFixture(t)
	form := url.Values{"csrf_token": {b.csrf("/portal/")}, "title": {"New title"}, "brief": {"About us"},
		"product": {"website"}, "revision": {"0"}, "offer_event": {"1"}, "title_version": {"0"}}
	postProjectEdit(t, b, form, http.StatusForbidden)
	machine := linkFixtureAgent(t, b, nil)
	code, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, editProjectPath, fixtureAgentToken(t, b, machine))
	if code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatal("an agent could edit a project", code)
	}
	triageSignIn(t, b, "edit-check", "operator-workspace", "operator")
	// The old table grant is for customer revisions only.
	_, direct := b.pool.Exec(t.Context(), `INSERT INTO portal_request_revisions
 (request_id,client_id,revision,submission_key,operator_incarnation,product,title,brief,request_hosting,request_pace,request_addons)
 SELECT q.id,q.client_id,1,$2,m.incarnation,q.product,q.title,q.brief,q.request_hosting,q.request_pace,q.request_addons
 FROM portal_requests q CROSS JOIN portal_memberships m WHERE q.id=$1 AND m.subject='edit-check' AND m.role='operator'`, proposalRequestID, secret())
	var pg *pgconn.PgError
	if !errors.As(direct, &pg) || pg.Code != "42501" {
		t.Fatal("web role could name an operator on a direct revision", direct)
	}
	var refused string
	err := b.pool.QueryRow(t.Context(), `SELECT public.portal_edit_project($1,m.issuer,m.subject,
 '00000000-0000-0000-0000-000000000000'::uuid,0,0,1,'New title','New description','website',$2)
 FROM portal_memberships m WHERE m.subject='edit-check' AND m.role='operator'`, proposalRequestID, secret()).Scan(&refused)
	if err != nil || refused != "missing" {
		t.Fatal("an old operator membership could change a project", err, refused)
	}
	form = editProjectFields(t, b, "en")
	form.Set("brief", "The shop")
	for field, value := range map[string]string{"title": strings.Repeat("x", 121), "brief": " ", "product": "plan", "workspace": "other"} {
		bad := cloneValues(form)
		bad.Set(field, value)
		postProjectEdit(t, b, bad, http.StatusBadRequest)
	}
	triageFlags(t, b, true, true, false)
	if code, _, _ := b.request(http.MethodPost, editProjectPath, form, b.site.URL); code < 400 {
		t.Fatal("the paused project inbox allowed changes", code)
	}
}
