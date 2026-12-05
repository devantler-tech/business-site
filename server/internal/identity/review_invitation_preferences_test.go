package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestCustomerCanDeclineReviewInvitationsAcrossWorkspaces(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("review-customer", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "review-workspace", "client"))

	const preferences = "/portal/email-preferences?lang=da"
	if status, _, _ := b.request("GET", preferences, nil, ""); status != http.StatusNotFound {
		t.Fatalf("disabled preferences returned %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-review-preferences"}, []any{true, true})
	status, body, _ := b.request("GET", preferences, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Fravælg e-mails om anmeldelser") {
		t.Fatalf("the Danish account did not get an opt-out control: %d", status)
	}
	if status, _, _ := b.request("POST", preferences, url.Values{"lang": {"da"}}, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a request without CSRF changed a preference: %d", status)
	}
	form := url.Values{"lang": {"da"}, "csrf_token": {b.csrf(preferences)}}
	for range 2 {
		if status, _, h := b.request("POST", preferences, form, b.site.URL); status != http.StatusSeeOther || h.Get("Location") != preferences {
			t.Fatalf("the opt-out or its retry failed: %d", status)
		}
	}
	if err := b.svc.Invite(t.Context(), Invitation{Issuer: b.f.issuer, Subject: subject, ClientID: "another-workspace", Role: "client", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	switchWorkspace := url.Values{"workspace": {"another-workspace"}, "csrf_token": {b.csrf("/portal/workspaces?lang=da")}}
	if status, _, _ := b.request("POST", "/portal/workspaces/open?lang=da", switchWorkspace, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the customer could not open the other workspace: %d", status)
	}
	if status, page, _ := b.request("GET", preferences, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Du har fravalgt e-mails om anmeldelser.") || strings.Contains(page, "<button type=\"submit\">Fravælg e-mails om anmeldelser") {
		t.Fatalf("switching workspace did not retain the opt-out: %d", status)
	}
	b.signOut()
	other := customeridentity.DexSubject("other-review-customer", customeridentity.ZitadelConnectorID)
	b.as(other)
	b.finish(b.startInvited(other, "unrelated-workspace", "client"))
	if status, page, _ := b.request("GET", "/portal/email-preferences?lang=en", nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Opt out of review emails") || strings.Contains(page, "You have opted out of review emails.") {
		t.Fatalf("a second account inherited the first account's preference: %d", status)
	}
}

func TestCustomerWithoutWorkspaceCanDeclineReviewInvitations(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("review-customer-without-workspace", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.start())
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-review-preferences"}, []any{true, true})

	const preferences = "/portal/email-preferences?lang=en"
	status, page, _ := b.request("GET", "/portal/?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "No workspaces yet") || !strings.Contains(page, preferences) {
		t.Fatalf("the account without a workspace cannot reach email preferences: %d", status)
	}
	form := url.Values{"lang": {"en"}, "csrf_token": {b.csrf(preferences)}, "subject": {"another-account"}}
	if status, _, _ := b.request("POST", preferences, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the opt-out accepted a target account in the request: %d", status)
	}
	delete(form, "subject")
	if status, _, _ := b.request("POST", preferences, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the account without a workspace could not opt out: %d", status)
	}
	b.signOut()
	b.finish(b.start())
	if status, page, _ := b.request("GET", preferences, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "You have opted out of review emails.") {
		t.Fatalf("the opt-out did not survive a fresh sign-in: %d", status)
	}
}
