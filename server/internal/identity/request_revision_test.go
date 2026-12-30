package identity

// cspell:words rettes

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func revisionForm(t *testing.T, b *browserFixture, path string) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", path+"?lang=en", nil, "")
	key := requestKeyInput.FindStringSubmatch(body)
	token := csrfInput.FindStringSubmatch(body)
	revision := regexp.MustCompile(`name="request_revision" value="([0-9]+)"`).FindStringSubmatch(body)
	if status != http.StatusOK || len(key) != 2 || len(token) != 2 || len(revision) != 2 {
		t.Fatalf("editable request form returned %d or missed a bound field", status)
	}
	return url.Values{"request_revision": {revision[1]}, "submission_key": {key[1]}, "csrf_token": {html.UnescapeString(token[1])},
		"lang": {"en"}, "product": {"app"}, "title": {"Updated booking tools"}, "brief": {"Visitors need to change a booked time."}}
}

func TestCustomerRevisesBriefWithoutReplacingOriginalReceipt(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	original := requestForm(t, b)
	status, _, reply := b.request("POST", "/portal/requests", original, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatal("original request was refused", status)
	}
	receipt, _, _ := strings.Cut(reply.Get("Location"), "?")
	path := receipt + "/edit"
	first := revisionForm(t, b, path)
	first.Set("brief", strings.Repeat("🌿", 1200))
	stale := revisionForm(t, b, path)
	for range 2 {
		if status, _, _ = b.request("POST", path, first, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("edit or its exact retry was refused", status)
		}
	}
	stale.Set("title", "An outdated change")
	if status, refused, _ := b.request("POST", path, stale, b.site.URL); status != http.StatusConflict || !strings.Contains(refused, "Changes were not saved") {
		t.Fatal("an outdated revision overwrote the latest, or the customer wasn't told", status)
	}
	if status, _, _ = b.request("POST", "/portal/requests", original, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("editing changed how the original submission key retries", status)
	}
	status, body, _ := b.request("GET", receipt+"?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, first.Get("title")) || !strings.Contains(body, first.Get("brief")) ||
		!strings.Contains(body, "Rediger forespørgsel") || !strings.Contains(body, "Forespørgsel ændret") {
		t.Fatal("the customer could not read and edit the latest brief", status)
	}
	status, body, _ = b.request("GET", "/portal/requests?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, first.Get("title")) || !strings.Contains(body, "Request updated") {
		t.Fatal("the customer request list did not reflect the revision", status)
	}
	b.signOut()
	b.as("client-b")
	b.finish(b.startInvited("client-b", "client-b", "client"))
	if status, _, _ = b.request("GET", path+"?lang=en", nil, ""); status != http.StatusNotFound {
		t.Fatal("a different workspace could open the editor", status)
	}
}

func TestProposalDecisionControlsCustomerRequestRevision(t *testing.T) {
	for _, trial := range []struct {
		decision string
		status   int
	}{
		{"proposal-decline", http.StatusOK},
		{"proposal-acceptance", http.StatusConflict},
	} {
		t.Run(trial.decision, func(t *testing.T) {
			b := acceptanceFixture(t)
			path := "/portal/requests/" + proposalRequestID
			for lang, want := range map[string][2]string{
				"en": {"This request can’t be edited right now.", "Changes were not saved"},
				"da": {"Forespørgslen kan ikke rettes lige nu.", "Ændringerne blev ikke gemt"},
			} {
				status, body, _ := b.request("GET", path+"/edit?lang="+lang, nil, "")
				if status != http.StatusConflict || !strings.Contains(body, want[0]) || strings.Contains(body, want[1]) || strings.Contains(body, "Update the brief") {
					t.Fatal("a pending shared offer allowed the editor to open, or the page says something was lost", lang, status)
				}
			}
			form := acceptanceForm(t, b)
			if status, _, _ := b.request("POST", path+"/"+trial.decision, form, b.site.URL); status != http.StatusSeeOther {
				t.Fatal("the offer decision did not commit", status)
			}
			if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != trial.status {
				t.Fatal("the editor did not reflect the recorded decision", status)
			}
			if trial.decision == "proposal-acceptance" {
				b.signOut()
				b.as("proposal-operator")
				b.finish(b.start())
				saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
				b.signOut()
				b.as("consent-client")
				b.finish(b.start())
				if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != http.StatusConflict {
					t.Fatal("withdrawing an accepted offer reopened the request", status)
				}
			}
		})
	}
}

func TestProposalDecisionRemainsAvailableWhileReplacementIsPrivate(t *testing.T) {
	for _, trial := range []struct {
		decision string
		edit     int
	}{
		{"proposal-decline", http.StatusOK},
		{"proposal-acceptance", http.StatusConflict},
	} {
		t.Run(trial.decision, func(t *testing.T) {
			b := sharingFixture(t)
			operator := b.client
			saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
			acceptanceFlags(t, b, true, true, true, true, true, true)
			customer := triageSignIn(t, b, "private-replacement-client", "private-client-key", "client")
			decision := acceptanceForm(t, b)

			b.client = operator
			draft := proposalForm(t, b)
			const privateScope = "Fictional replacement still in preparation"
			draft.Set("scope", privateScope)
			draft.Set("one_time_dkk", "4200")
			saveFixtureProposal(t, b, draft)
			b.client = customer

			path := "/portal/requests/" + proposalRequestID
			for _, localized := range []struct{ lang, ready string }{
				{"en", "Proposal ready for review"}, {"da", "Tilbud klar til gennemgang"},
			} {
				for _, view := range []string{"/portal/requests", path} {
					body := mustPage(t, b, view+"?lang="+localized.lang)
					if !strings.Contains(body, localized.ready) || strings.Contains(body, privateScope) {
						t.Errorf("the shared offer is no longer ready for %s on %s", localized.lang, view)
					}
				}
			}
			if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != http.StatusConflict {
				t.Errorf("pending shared offer allowed request editing: %d", status)
			}
			if status, _, _ := b.request("POST", path+"/"+trial.decision, decision, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("existing decision for the shared version returned %d", status)
			}
			if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != trial.edit {
				t.Fatalf("request revision after the decision returned %d, want %d", status, trial.edit)
			}
		})
	}
}

func TestOperatorCannotShareAnOfferForAnEarlierRequestRevision(t *testing.T) {
	b := sharingFixture(t)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	customerPath := "/portal/requests/" + proposalRequestID + "/edit"
	triageSignIn(t, b, "revision-customer", "private-client-key", "client")
	revision := revisionForm(t, b, customerPath)
	revision.Set("product", "website")
	if status, _, _ := b.request("POST", customerPath, revision, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("request before sharing was not editable", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	status, body, _ := b.request("GET", operatorPath+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Updated booking tools") ||
		!strings.Contains(body, `name="request_revision" value="1"`) ||
		strings.Contains(body, "Share version 1 for review") {
		t.Fatal("operator did not see the current brief or was offered a stale share", status)
	}
	stale := visibilityForm(t, b, "0", "1", "1", "share")
	if status, _, _ = b.request("POST", operatorPath+"/proposal-visibility", stale, b.site.URL); status != http.StatusConflict {
		t.Fatal("server allowed a stale share", status)
	}
	newOffer := proposalForm(t, b)
	newOffer.Set("request_revision", "1")
	newOffer.Set("deliverables", "A public website with booking tools")
	addFixtureProcessingSchedule(newOffer)
	if status, _, _ = b.request("POST", operatorPath+"/proposals", newOffer, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("operator could not prepare an offer for the revised brief", status)
	}
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))

	billingFlags(t, b, true)
	confirmationFixture(t, b)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_contacts(client_id,name,email,revision,billing_country,street,zip,city)
 VALUES('private-client-key','Fictional Client','client@example.invalid',1,'DK','Testvej 1','1000','Testby')`); err != nil {
		t.Fatal(err)
	}
	b.signOut()
	b.as("revision-customer")
	b.finish(b.start())
	receipt := "/portal/requests/" + proposalRequestID
	if status, _, _ := b.request("POST", receipt+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("the customer could not accept the revised offer", status)
	}
	status, body, _ = b.request("GET", receipt+"?lang=en&addon=news", nil, "")
	addon := regexp.MustCompile(`name="addon" value="(news:1:2500)"`).FindStringSubmatch(body)
	if len(addon) != 2 || !strings.Contains(body, "5,495 DKK") {
		t.Fatal("checkout did not show the revised offering and its total")
	}
	form := checkoutFormFields(t, status, body, "en")
	form.Set("collection", "invoice")
	form.Set("addon", "accounts:1:4000")
	if status, _, _ := b.request("POST", receipt+"/orders", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("checkout accepted an add-on from the original offering", status)
	}
	form.Set("addon", addon[1])
	for range 2 {
		if status, _, _ := b.request("POST", receipt+"/orders", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("checkout or its retry refused the revised offering", status)
		}
	}
	var total int64
	if err := b.pool.QueryRow(t.Context(), `SELECT o.one_time_minor FROM portal_orders o
 JOIN portal_order_addons a ON a.order_id=o.id
 WHERE o.request_id=$1 AND a.addon_id='news'`, proposalRequestID).Scan(&total); err != nil || total != 549500 {
		t.Fatal("the stored order did not retain the reviewed add-on total", err)
	}
	setWebsiteMaterialsFlags(t, b, true)
	if page := mustPage(t, b, receipt+"?lang=en"); !strings.Contains(page, `href="`+websiteMaterialsPath+`?lang=en"`) {
		t.Fatal("the ordered website's receipt does not link to materials after the product revision")
	}
	websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
}

func TestProposalSharingSerializesWithCustomerRevision(t *testing.T) {
	b := sharingFixture(t)
	client := enroll(t, b.svc, b.f, "revision-racing-customer", "private-client-key", "client")
	operator := enroll(t, b.svc, b.f, "revision-racing-operator", "operator-workspace", "operator")
	var calls sync.WaitGroup
	var edit, share error
	calls.Go(func() {
		d := projectRequest{ID: proposalRequestID, Key: secret(), Product: "website", Title: "A revised website", Brief: "A new homepage."}
		edit = b.svc.persistRequestRevision(t.Context(), client, d, nil)
	})
	calls.Go(func() {
		d := visibilityDecision{Key: secret(), Proposal: 1, ExpectedProposal: 1, Action: "share"}
		share = b.svc.persistVisibilityChecked(t.Context(), operator, proposalRequestID, d, nil)
	})
	calls.Wait()
	if (edit != nil || !errors.Is(share, errProposalConflict)) && (share != nil || !errors.Is(edit, errRequestConflict)) {
		t.Fatalf("edit and share did not serialize: edit=%v share=%v", edit, share)
	}
}

func TestProposalWithdrawalReopensTheCustomerRequestEditor(t *testing.T) {
	b := withdrawnProposalFixture(t)
	triageSignIn(t, b, "revision-withdrawn-customer", "private-client-key", "client")
	path := "/portal/requests/" + proposalRequestID + "/edit"
	if status, _, _ := b.request("POST", path, revisionForm(t, b, path), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("withdrawal did not allow a revised brief", status)
	}
}

func TestRequestRevisionKeepsMembershipLockedUntilCommit(t *testing.T) {
	b := sharingFixture(t)
	client := enroll(t, b.svc, b.f, "revision-membership-customer", "private-client-key", "client")
	owner := migrationDB(t)
	draft := projectRequest{ID: proposalRequestID, Key: secret(), Product: "website", Title: "A revised website", Brief: "A new homepage."}
	var checked bool
	err := b.svc.persistRequestRevision(t.Context(), client, draft, func(ctx context.Context, _ pgx.Tx, workspace string) error {
		checked = true
		var saved string
		err := owner.QueryRow(ctx, `SELECT subject FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 FOR UPDATE NOWAIT`, client.issuer, client.subject, workspace).Scan(&saved)
		var busy *pgconn.PgError
		if !errors.As(err, &busy) || busy.Code != "55P03" {
			t.Errorf("membership was available for another writer before commit: %v", err)
		}
		return nil
	})
	if err != nil || !checked {
		t.Fatalf("the revision did not reach a successful commit: %v", err)
	}
}

func TestWorkLeaseReceivesLatestSavedRequestBrief(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	q.release(t, q.claims(t, proposalRequestID, ""), "paused")
	const workspace = "revision-workspace"
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','Original title','Original brief',$3)`, otherFixtureRequest, workspace, otherSent)
	client := enroll(t, q.svc, q.f, "revision-work-customer", workspace, "client")
	before := fixtureQueueRevision(ctx, t, q.pool)
	draft := projectRequest{ID: otherFixtureRequest, Key: secret(), Product: "website", Title: "Revised title", Brief: "Earlier change."}
	if err := q.svc.persistRequestRevision(ctx, client, draft, nil); err != nil {
		t.Fatal(err)
	}
	draft.Key, draft.Revision, draft.Brief = secret(), 1, "The latest brief goes to the assigned worker."
	if err := q.svc.persistRequestRevision(ctx, client, draft, nil); err != nil {
		t.Fatal(err)
	}
	if after := fixtureQueueRevision(ctx, t, q.pool); after != before+2 {
		t.Fatalf("the two brief edits advanced the work queue revision from %d to %d", before, after)
	}
	proposal := projectProposal{Key: secret(), RequestRevision: draft.Revision + 1, Scope: "Agreed scope", Deliverables: "Agreed deliverables", Currency: "DKK",
		OneTimeMinor: 299500, MonthlyMinor: 9900, OneTimeTerms: "One agreed iteration", MonthlyTerms: "Hosting and routine maintenance", Processing: fixtureProcessingSchedule}
	if err := q.svc.persistProposal(ctx, q.operator, draft.ID, proposal); err != nil {
		t.Fatal(err)
	}
	if err := q.svc.persistVisibilityChecked(ctx, q.operator, draft.ID, visibilityDecision{ExpectedProposal: 1, Proposal: 1, Action: "share", Key: secret()}, nil); err != nil {
		t.Fatal(err)
	}
	review, err := q.svc.prepareProposalReview(ctx, client, draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.svc.acceptProposalChecked(ctx, client, draft.ID, review.Key, nil); err != nil {
		t.Fatal(err)
	}
	fundFixtureRequest(t, draft.ID)
	q.admit(t, draft.ID)
	lease := q.claims(t, draft.ID, "")
	if lease.Title != draft.Title || lease.Brief != draft.Brief || lease.Scope != proposal.Scope {
		t.Fatalf("the worker received a stale or unrelated brief: %+v", lease)
	}
}
