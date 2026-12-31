package identity

// cspell:words butik udvalg

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const editProjectPath = archiveProjectPage + "/edit"

func TestProjectEditMigrationPreservesCustomerRevisions(t *testing.T) {
	b := proposalFixture(t)
	triageSignIn(t, b, "revision-customer", "private-client-key", "client")
	path := "/portal/requests/" + proposalRequestID + "/edit"
	form := revisionForm(t, b, path)
	retry := func() {
		t.Helper()
		if code, _, _ := b.request(http.MethodPost, path, form, b.site.URL); code != http.StatusSeeOther {
			t.Fatalf("customer revision or replay: %d", code)
		}
	}
	retry()
	ctx, owner := t.Context(), migrationDB(t)
	rewindSuggestionsFixture(t, owner)
	rewindArchives(t, owner)
	before := len(beforeArchives())
	snapshot := func() string {
		t.Helper()
		var saved string
		err := owner.QueryRow(ctx, `SELECT jsonb_build_array(to_jsonb(r)-'operator_incarnation',
 (SELECT array_agg(checksum ORDER BY version) FROM portal_schema_version WHERE version<=$1))::text
 FROM portal_request_revisions r WHERE request_id=$2 AND revision=1`, before, proposalRequestID).Scan(&saved)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	original := snapshot()
	// Refuse a grant after all three migrations have run. The whole job rolls back.
	if err := MigrateWithRuntimeRole(ctx, owner, "portal_migrator"); !errors.Is(err, errRuntimeRole) {
		t.Fatal("expected a refused runtime grant", err)
	}
	var rolledBack bool
	if err := owner.QueryRow(ctx, `SELECT max(version)=$1 AND to_regclass('public.portal_project_titles') IS NULL
 FROM portal_schema_version`, before).Scan(&rolledBack); err != nil || !rolledBack || snapshot() != original {
		t.Fatal("a failed upgrade left changes", err)
	}
	for range 2 {
		if err := MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
			t.Fatal(err)
		}
		if err := CheckRuntimeRole(ctx, b.pool); err != nil || snapshot() != original {
			t.Fatal("the runtime role, revision or old checksums changed", err)
		}
		retry()
	}
}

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
 '00000000-0000-0000-0000-000000000000'::uuid,0,0,1,'New title','New description','website',$2,'{}','Fictional proposal request')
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
	form.Set("product", "app\x00")
	postProjectEdit(t, b, form, http.StatusBadRequest)
	form.Set("product", "app")
	triageFlags(t, b, true, true, false)
	if code, _, _ := b.request(http.MethodPost, editProjectPath, form, b.site.URL); code < 400 {
		t.Fatal("the paused project inbox allowed changes", code)
	}
}

func TestWorkReviewProjectEditDoubleClick(t *testing.T) {
	b := proposalFixture(t)
	form := editProjectFields(t, b, "en")
	form.Set("brief", "The same edit sent twice.")
	a, c := concurrentPortalPosts(b, editProjectPath, form, form)
	if min(a, c) != http.StatusSeeOther || max(a, c) != http.StatusConflict {
		t.Errorf("two submissions: %d and %d", a, c)
	}
	code, page, _ := b.request(http.MethodPost, editProjectPath, form, b.site.URL)
	if code != http.StatusConflict || !strings.Contains(page, `href="/portal/operator/requests?lang=da" lang="da"`) {
		t.Fatalf("replayed edit has no working recovery link in Danish (%d)", code)
	}
}

func TestWorkReviewProjectEditKeepsRequestLimits(t *testing.T) {
	b := proposalFixture(t)
	page := mustPage(t, b, archiveProjectPage+"?edit=project")
	for _, control := range []string{`maxlength="240" data-character-limit="120"`, `maxlength="2400" data-character-limit="1200"`} {
		if !strings.Contains(page, control) {
			t.Errorf("the project editor does not use the request form's %s", control)
		}
	}
	form := editProjectFields(t, b, "en")
	form.Set("title", strings.Repeat("🎨", 120))
	form.Set("brief", strings.Repeat("🌿", 1200))
	postProjectEdit(t, b, form, http.StatusSeeOther)
	expectText(t, mustPage(t, b, archiveProjectPage), form.Get("title"), form.Get("brief"))
}

func TestWorkReviewProjectEditChecksTheSessionAfterSharing(t *testing.T) {
	b := sharingFixture(t)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	form := editProjectFields(t, b, "en")
	form.Set("brief", "This change needs the editor to stay signed in.")
	pause := installReadProvider(t, b, "portal-proposal-sharing", 1)
	resume := onceRelease(pause.release)
	done, _ := startBrowserRequest(t, b, http.MethodPost, editProjectPath, form, b.site.URL, resume)
	select {
	case <-pause.blocked:
		fixtureExec(t, b.pool, "DELETE FROM portal_sessions")
	case <-time.After(5 * time.Second):
		t.Fatal("the edit did not check sharing")
	}
	resume()
	if reply := <-done; reply.status < 400 {
		t.Fatal("signed-out edit succeeded")
	}
	var unchanged bool
	err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM portal_request_revisions)
 AND NOT EXISTS(SELECT FROM portal_proposal_visibility WHERE action='withdraw')`).Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatal("the operator signed out before the sharing decision, but the edit was committed", err)
	}
}

func TestWorkReviewProjectEditAfterAcceptance(t *testing.T) {
	b := acceptedProposalFixture(t)
	form := editProjectFields(t, b, "en")
	form.Set("title", "New studio")
	postProjectEdit(t, b, form, http.StatusSeeOther)
	draft := proposalForm(t, b)
	draft.Set("scope", "Revised design")
	saveFixtureProposal(t, b, draft)
	saveVisibility(t, b, visibilityForm(t, b, "1", "2", "2", "share"))
	operator := b.client
	triageSignIn(t, b, "studio-client", "private-client-key", "client")
	seedTriageRequest(t, b, otherFixtureRequest, "Another project", time.Now())
	page := mustPage(t, b, "/portal/?lang=en")
	if !strings.Contains(page, "New studio") || strings.Contains(page, "Fictional proposal request") {
		t.Error("the proposal on the customer home page still uses the original title")
	}
	if strings.Contains(mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en"), "Your original request") {
		t.Error("the changed title is presented to the customer as their original request")
	}
	review := acceptanceForm(t, b)
	customer := b.client
	b.client = operator
	form = editProjectFields(t, b, "en")
	form.Set("title", "Studio gallery")
	postProjectEdit(t, b, form, http.StatusSeeOther)
	b.client = customer
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", review, b.site.URL); status != http.StatusConflict {
		t.Errorf("the replacement proposal stayed open after a title change: %d", status)
	}
	assertAcceptanceCount(t, b, 1)
	// A new submission with the original words must not land on a renamed project.
	fresh := requestForm(t, b)
	var title, brief, product string
	if err := b.pool.QueryRow(t.Context(), `SELECT title,brief,product FROM portal_requests WHERE id=$1`,
		proposalRequestID).Scan(&title, &brief, &product); err != nil {
		t.Fatal(err)
	}
	fresh.Set("title", title)
	fresh.Set("brief", brief)
	fresh.Set("product", product)
	code, _, headers := b.request(http.MethodPost, "/portal/requests", fresh, b.site.URL)
	if code != http.StatusSeeOther || strings.Contains(headers.Get("Location"), proposalRequestID) {
		t.Errorf("the original words went back to a renamed project: %d %q", code, headers.Get("Location"))
	}
}

func TestWorkReviewProjectEditAfterDecline(t *testing.T) {
	b := sharingFixture(t)
	operator := b.client
	acceptanceFixtureForDraft(t, b)
	code, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-decline", acceptanceForm(t, b), b.site.URL)
	if code != http.StatusSeeOther {
		t.Fatal("decline proposal", code)
	}
	b.client = operator
	form := editProjectFields(t, b, "en")
	form.Set("brief", "The customer wants another design.")
	acceptanceFlags(t, b, true, true, true, true, false, true)
	postProjectEdit(t, b, form, http.StatusSeeOther)
	assertFixtureVisibilityCount(t.Context(), t, b, 1)
}

func TestWorkReviewProjectEditMatchesOptionsToTheNewKind(t *testing.T) {
	b := proposalFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET request_hosting='include',request_pace='pace-slow',request_addons='{accounts,language}' WHERE id=$1`, proposalRequestID)
	for _, product := range []string{"website", "other"} {
		form := editProjectFields(t, b, "da")
		form.Set("brief", "Fictional request")
		form.Set("product", product)
		postProjectEdit(t, b, form, http.StatusSeeOther)
		var options requestPreferences
		if err := b.pool.QueryRow(t.Context(), `SELECT request_hosting,request_pace,request_addons
 FROM portal_request_revisions WHERE request_id=$1 AND product=$2`, proposalRequestID, product).Scan(&options.Hosting, &options.Pace, &options.Addons); err != nil {
			t.Fatal(err)
		}
		want := requestPreferences{}
		if product == "website" {
			want = requestPreferences{Hosting: "include", Pace: "pace-slow", Addons: []string{"language"}}
		}
		if !options.Equal(want) {
			t.Errorf("%s kept incompatible options: %+v", product, options)
		}
	}
}

func TestWorkReviewProjectEditShowsWhoChangedTheDescription(t *testing.T) {
	b := sharingFixture(t)
	form := editProjectFields(t, b, "en")
	form.Set("brief", "Our revised description")
	postProjectEdit(t, b, form, http.StatusSeeOther)
	draft := proposalForm(t, b)
	draft.Set("request_revision", "1")
	saveFixtureProposal(t, b, draft)
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))
	creditFixtureFlags(t, b)
	triageSignIn(t, b, "description-client", "private-client-key", "client")
	page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en")
	expectText(t, page, "Our revised description", "Project description")
	if strings.Contains(page, "Your original request") {
		t.Error("the customer was said to have written the operator's changes")
	}
}
