package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestOperatorCanRecordRequestedReviewEmailOptOut(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	subject := customeridentity.DexSubject("review-objection-customer", customeridentity.ZitadelConnectorID)
	if err := b.svc.LinkCustomerDirectory(&fixtureAccountDeletion{CustomerDirectory: &managementDirectory{}}); err != nil {
		t.Fatal(err)
	}
	detail := customerAccountsPath + "?" + url.Values{"lang": {"en"}, "account": {subject}}.Encode()
	const path = "/portal/operator/customer-accounts/review-email-opt-out"
	if status, page, _ := b.request(http.MethodGet, detail, nil, ""); status != http.StatusOK || strings.Contains(page, path) {
		t.Fatalf("the disabled preference was exposed on the account: %d", status)
	}
	form := url.Values{"lang": {"en"}, "subject": {subject}, "requested": {"yes"}, "csrf_token": {b.csrf(detail)}}
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("a disabled action reached the account: %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-review-preferences"}, []any{true, true})
	if status, page, _ := b.request(http.MethodGet, detail, nil, ""); status != http.StatusOK || !strings.Contains(page, path) ||
		!strings.Contains(page, "The customer asked to stop review emails.") {
		t.Fatalf("the account has no control for a requested opt-out: %d", status)
	}
	noCSRF := url.Values{"lang": {"en"}, "subject": {subject}, "requested": {"yes"}}
	if status, _, _ := b.request(http.MethodPost, path, noCSRF, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("support recorded a preference without a CSRF token: %d", status)
	}
	noConfirmation := url.Values{"lang": {"en"}, "subject": {subject}, "csrf_token": form["csrf_token"]}
	if status, _, _ := b.request(http.MethodPost, path, noConfirmation, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("support recorded a preference without confirming the request: %d", status)
	}
	protected := customeridentity.DexSubject("fixture-protected-user", customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'client-b','operator')`, b.f.issuer, protected); err != nil {
		t.Fatal(err)
	}
	form.Set("subject", protected)
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status < 400 {
		t.Fatalf("the customer control reached another operator account: %d", status)
	}
	form.Set("subject", subject)
	for range 2 {
		if status, _, headers := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther ||
			headers.Get("Location") != detail {
			t.Fatalf("the opt-out did not return to the exact customer account: %d", status)
		}
	}
	if status, page, _ := b.request(http.MethodGet, detail, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "This customer has opted out of review emails.") || strings.Contains(page, path) {
		t.Fatalf("the account did not show the recorded opt-out: %d", status)
	}
	var checked bool
	if err := b.pool.QueryRow(t.Context(), `SELECT
 EXISTS(SELECT 1 FROM portal_review_invitation_opt_outs WHERE issuer=$1 AND subject=$2)
 AND (SELECT count(*) FROM portal_review_invitation_opt_outs)=1
 AND EXISTS(SELECT 1 FROM portal_operator_audit
 WHERE actor_subject=$3 AND target=$2 AND action='customers.review-emails.opt-out' AND outcome='allowed')`,
		b.f.issuer, subject, operatorSubject).Scan(&checked); err != nil || !checked {
		t.Fatalf("the correct customer's suppression and operator audit were not recorded: %t, %v", checked, err)
	}
	b.signOut()
	b.as(subject)
	b.finish(b.start())
	const preference = "/portal/email-preferences?lang=en"
	if status, page, _ := b.request(http.MethodGet, preference, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "You have opted out of review emails.") {
		t.Fatalf("the customer could not read their own choice: %d", status)
	}
	form.Set("csrf_token", b.csrf("/portal/?lang=en"))
	form.Set("subject", customeridentity.DexSubject("another-review-customer", customeridentity.ZitadelConnectorID))
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status < 400 {
		t.Fatalf("a customer used the operator's opt-out action: %d", status)
	}
}
