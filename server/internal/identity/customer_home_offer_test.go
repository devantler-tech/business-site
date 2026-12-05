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
	if status != http.StatusOK || strings.Contains(body, link) {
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
	if status != http.StatusOK || strings.Contains(body, link) {
		t.Fatal("home continued to show a declined offer", status)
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
		if status != http.StatusOK || strings.Contains(body, "Review your offer") != step.showOffer {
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
		if got.status != http.StatusForbidden || strings.Contains(got.body, "Review your offer") ||
			strings.Contains(got.body, "Fictional proposal request") {
			t.Fatal("home exposed an offer after access was removed", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("home did not finish its final offer check")
	}
}
