package identity

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestCustomerHomeShowsRecentRequestsForTheCurrentWorkspace(t *testing.T) {
	b := acceptanceFixture(t)
	requestPath := "/portal/requests/" + proposalRequestID
	for _, trial := range []struct {
		lang, heading, stage, requests string
	}{
		{"en", "Recent requests", "Proposal ready for review", "Your project requests"},
		{"da", "Seneste forespørgsler", "Tilbud klar til gennemgang", "Dine projektforespørgsler"},
	} {
		status, body, _ := b.request(http.MethodGet, "/portal/?lang="+trial.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, trial.heading) ||
			!strings.Contains(body, trial.stage) || !strings.Contains(body, requestPath+"?lang="+trial.lang) ||
			!strings.Contains(body, "/portal/requests/new?lang="+trial.lang) ||
			!strings.Contains(body, `href="/portal/requests?lang=`+trial.lang+`">`+trial.requests+`</a>`) ||
			strings.Contains(body, "A fictional first iteration") {
			t.Fatalf("the overview did not give the workspace's request status and actions in %s: %d", trial.lang, status)
		}
		linkStart := `<a class="request-history-row" href="` + requestPath + "?lang=" + trial.lang + `">`
		_, afterLink, linked := strings.Cut(body, linkStart)
		row, _, closed := strings.Cut(afterLink, "</a>")
		if !linked || !closed || !strings.Contains(row, "Fictional proposal request") || !strings.Contains(row, trial.stage) {
			t.Fatalf("the recent request link did not contain both its title and status in %s", trial.lang)
		}
	}

	requestFlag(t, b, false)
	status, body, _ := b.request(http.MethodGet, "/portal/?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, requestPath) || strings.Contains(body, "Recent requests") {
		t.Fatal("the overview exposed a request while requests were unavailable", status)
	}
	requestFlag(t, b, true)
	b.signOut()
	triageSignIn(t, b, "other-overview-customer", "other-overview-workspace", "client")
	status, body, _ = b.request(http.MethodGet, "/portal/?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, requestPath) || strings.Contains(body, "Fictional proposal request") {
		t.Fatal("the overview exposed another workspace's request", status)
	}
}

func TestCustomerHomeLimitsTheSummaryToRecentOpenRequests(t *testing.T) {
	b := cancellationFixture(t)
	titles := []string{"Older request", "First recent request", "Second recent request", "Third recent request", "Closed request"}
	var receiptPath string
	for _, title := range titles {
		form := requestForm(t, b)
		form.Set("title", title)
		status, _, headers := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
		receipt, err := url.Parse(headers.Get("Location"))
		if status != http.StatusSeeOther || err != nil || !strings.HasPrefix(receipt.Path, "/portal/requests/") {
			t.Fatalf("the request did not produce a receipt: %d", status)
		}
		receiptPath = receipt.Path
	}
	cancelPath := receiptPath + "/cancellation"
	status, body, _ := b.request(http.MethodGet, cancelPath+"?lang=en", nil, "")
	if status != http.StatusOK {
		t.Fatal("cancellation was unavailable", status)
	}
	if status, _, _ := b.request(http.MethodPost, cancelPath, cancellationForm(t, body), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("the customer could not cancel the newest request", status)
	}
	fixtureExec(t, b.pool, `WITH new_closed AS (
  INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
  SELECT request_id,'private-client-key',request_id,'app','Newer closed work','Fictional request',
    clock_timestamp() + interval '1 minute'
  FROM (
    SELECT repeat('G',24) || substr('ABCDEFGHIJKLMNOPQRSTUVWXYZ234567',1+i/32,1) ||
      substr('ABCDEFGHIJKLMNOPQRSTUVWXYZ234567',1+i%32,1) AS request_id
    FROM generate_series(0,51) i
  ) ids
  RETURNING id,client_id
 )
 INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture-issuer','fixture-operator' FROM new_closed`)
	status, body, _ = b.request(http.MethodGet, "/portal/?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, titles[0]) || strings.Contains(body, titles[4]) ||
		strings.Contains(body, "Newer closed work") {
		t.Fatal("the overview exposed an older or cancelled request", status)
	}
	first, second, third := strings.Index(body, titles[1]), strings.Index(body, titles[2]), strings.Index(body, titles[3])
	if third < 0 || second < third || first < second {
		t.Fatal("the overview did not list the three newest open requests first")
	}
}

func TestCustomerHomeShowsTheCurrentOfferToReview(t *testing.T) {
	b := acceptanceFixture(t)
	requestPath := "/portal/requests/" + proposalRequestID
	link := `href="` + requestPath + `?lang=da"`
	status, body, _ := b.request(http.MethodGet, "/portal/?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, link) ||
		!strings.Contains(body, "Gennemgå dit tilbud") ||
		strings.Contains(body, "A fictional first iteration") {
		t.Fatal("home did not link safely to the shared offer", status)
	}

	acceptanceFlags(t, b, true, true, true, true, false, false)
	status, body, _ = b.request(http.MethodGet, "/portal/?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, link) || strings.Contains(body, "Gennemgå dit tilbud") ||
		strings.Contains(body, "Tilbud klar til gennemgang") {
		t.Fatal("home showed an offer with sharing disabled", status)
	}
	acceptanceFlags(t, b, true, true, true, true, true, true)

	b.signOut()
	triageSignIn(t, b, "another-offer-customer", "another-offer-workspace", "client")
	status, body, _ = b.request(http.MethodGet, "/portal/?lang=da", nil, "")
	if status != http.StatusOK || strings.Contains(body, link) ||
		strings.Contains(body, "Fictional proposal request") {
		t.Fatal("home exposed another workspace's offer", status)
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	form := acceptanceForm(t, b)
	if status, _, _ := b.request(http.MethodPost, requestPath+"/proposal-decline", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("the customer could not decline the offer", status)
	}
	status, body, _ = b.request(http.MethodGet, "/portal/?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, link) || strings.Contains(body, "Gennemgå dit tilbud") ||
		!strings.Contains(body, "Tilbud afvist") {
		t.Fatal("home continued to show a declined offer", status)
	}
}

func TestCustomerPagesKeepTheSharedOfferReviewableDuringPrivateEdits(t *testing.T) {
	b := acceptanceFixture(t)
	path := "/portal/requests/" + proposalRequestID
	changeAccount := func(subject string) {
		b.signOut()
		b.as(subject)
		b.finish(b.start())
	}
	review := `action="` + path + `/proposal-review"`
	if body := mustPage(t, b, path+"?lang=en"); !strings.Contains(body, review) {
		t.Fatal("the customer could not review the original shared offer")
	}

	changeAccount("proposal-operator")
	draft := proposalForm(t, b)
	draft.Set("scope", "A replacement scope that is still private")
	saveFixtureProposal(t, b, draft)
	if body := mustPage(t, b, "/portal/operator/requests?lang=en"); !strings.Contains(body, "Waiting for customer") ||
		strings.Contains(body, "Draft offer") {
		t.Fatal("the operator inbox lost the pending customer decision")
	}

	changeAccount("consent-client")
	for _, locale := range []struct {
		lang, unavailable, ready, action string
	}{
		{"en", "Offer unavailable for review", "Proposal ready for review", "Review your proposal"},
		{"da", "Tilbud kan ikke gennemgås", "Tilbud klar til gennemgang", "Gennemgå dit tilbud"},
	} {
		for _, route := range []string{"/portal/", "/portal/requests", path} {
			body := mustPage(t, b, route+"?lang="+locale.lang)
			if strings.Contains(body, locale.unavailable) || !strings.Contains(body, locale.ready) ||
				strings.Contains(body, draft.Get("scope")) {
				t.Fatalf("%s %s did not keep the shared offer available without exposing the replacement", locale.lang, route)
			}
			if route == "/portal/" {
				action := `<li class="workspace-primary-action"><a href="` + path + "?lang=" + locale.lang + `">`
				_, content, found := strings.Cut(body, action)
				link, _, closed := strings.Cut(content, "</a>")
				if !found || !closed || !strings.Contains(link, locale.action) {
					t.Fatalf("%s overview lost the review action for the last shared offer", locale.lang)
				}
			}
		}
		if body := mustPage(t, b, path+"?lang="+locale.lang); !strings.Contains(body, "A fictional first iteration") || !strings.Contains(body, review) {
			t.Fatalf("%s detail stopped showing the review action for the last shared offer", locale.lang)
		}
	}
	if status, _, _ := b.request(http.MethodGet, path+"/edit", nil, ""); status != http.StatusConflict {
		t.Fatalf("a shared offer allowed request editing: %d", status)
	}

	changeAccount("proposal-operator")
	saveVisibility(t, b, visibilityForm(t, b, "1", "2", "2", "share"))
	changeAccount("consent-client")
	for _, route := range []string{"/portal/", "/portal/requests", path} {
		if body := mustPage(t, b, route+"?lang=en"); !strings.Contains(body, "Proposal ready for review") ||
			strings.Contains(body, "Offer unavailable for review") {
			t.Fatalf("%s did not stay reviewable after the operator shared the replacement", route)
		}
	}
	if body := mustPage(t, b, path+"?lang=en"); !strings.Contains(body, review) || !strings.Contains(body, draft.Get("scope")) {
		t.Fatal("the customer could not review the newly shared offer")
	}
}

func TestCustomerHomeOfferFollowsWorkspaceSwitch(t *testing.T) {
	b := acceptanceFixture(t)
	b.signOut()
	subject := customeridentity.DexSubject("offer-customer", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "private-client-key", "client"))
	const secondWorkspace = "second-offer-workspace"
	if err := b.svc.Invite(t.Context(), Invitation{
		Issuer: b.f.issuer, Subject: subject, ClientID: secondWorkspace,
		Role: "client", Expires: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		workspace string
		showOffer bool
	}{{secondWorkspace, false}, {"private-client-key", true}} {
		form := url.Values{
			"workspace": {step.workspace}, "csrf_token": {b.csrf("/portal/workspaces?lang=en")},
		}
		if status, _, _ := b.request(http.MethodPost, "/portal/workspaces/open?lang=en", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("could not switch workspaces", status)
		}
		status, body, _ := b.request(http.MethodGet, "/portal/?lang=en", nil, "")
		if status != http.StatusOK || strings.Contains(body, "Review your proposal") != step.showOffer {
			t.Fatal("home did not show the offer for the selected workspace only", status)
		}
	}
}

func TestCustomerHomeRechecksMembershipBeforeRevealingAnOffer(t *testing.T) {
	b := acceptanceFixture(t)
	provider := installReadProvider(t, b, "portal-proposal-acceptance", 2, "portal-proposal-acceptance")
	var once sync.Once
	release := func() { once.Do(func() { close(provider.release) }) }
	t.Cleanup(release)

	type result struct {
		status int
		body   string
	}
	response := make(chan result, 1)
	go func() {
		status, body, _ := b.request(http.MethodGet, "/portal/?lang=en", nil, "")
		response <- result{status, body}
	}()
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("home did not reach its final offer check")
	}
	if err := b.svc.Revoke(t.Context(), b.f.issuer, "consent-client"); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case got := <-response:
		if got.status != http.StatusForbidden || strings.Contains(got.body, "Review your proposal") ||
			strings.Contains(got.body, "Fictional proposal request") {
			t.Fatal("home exposed an offer after access was removed", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("home did not finish its final offer check")
	}
}
