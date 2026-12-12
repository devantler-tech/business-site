package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

func TestHostingNoticeEmailsOnePrivateReceiptAfterRetry(t *testing.T) {
	b := newBrowserFixture(t)
	sender := mailFixture(t, b)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	const path = "/portal/hosting/report"
	const reference = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	const recipient = "reporter@example.invalid"
	const location = "https://hosting.example.invalid/view"
	const reason = "A fictional allegation supplies the reason for this notice."
	form := url.Values{
		"submission_key": {reference}, "lang": {"da"}, "category": {"other"},
		"location": {location}, "reason": {reason}, "reporter_name": {"Fictional Reporter"},
		"reporter_email": {recipient}, "confirmed": {"yes"}, "csrf_token": {b.csrf(path)},
	}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusCreated {
			t.Fatalf("notice and identical retry returned %d", status)
		}
	}
	if sent := sender.messages(); len(sent) != 0 {
		t.Fatal("submission waited for an email instead of recording a receipt")
	}
	sender.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("the dispatcher did not attempt the pending hosting receipt")
	}
	sender.fail = false
	for range 2 {
		if err := b.svc.SendQueuedMail(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	sent := sender.messages()
	if len(sent) != 1 || sent[0].To != recipient || !strings.Contains(sent[0].Body, reference) ||
		!strings.Contains(sent[0].Subject, "indberetning") {
		t.Fatalf("expected one Danish receipt to the supplied address, got %d", len(sent))
	}
	for _, value := range []string{location, reason, form.Get("reporter_name")} {
		if strings.Contains(sent[0].Body, value) || strings.Contains(sent[0].Subject, value) {
			t.Fatal("the acknowledgement included a detail from the report")
		}
	}
}

func TestHostingNoticeDoesNotResendUnconfirmedMail(t *testing.T) {
	b := newBrowserFixture(t)
	receiver := fixture.Start(t, true, "")
	sender, err := mail.New(receiver.Addr, fixture.Username, fixture.Password, mail.DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	const path = "/portal/hosting/report"
	const reference = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	form := url.Values{
		"submission_key": {reference}, "lang": {"en"}, "category": {"other"},
		"location": {"https://hosting.example.invalid/item"}, "reason": {"A fictional report."},
		"reporter_name": {"Fictional Reporter"}, "reporter_email": {"reporter@example.invalid"},
		"confirmed": {"yes"}, "csrf_token": {b.csrf(path)},
	}
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusCreated {
		t.Fatalf("notice returned %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, false})
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(receiver.Messages()) != 0 {
		t.Fatal("the paused feature sent a receipt")
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatal("the SMTP result did not leave the receipt unconfirmed")
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(receiver.Messages()) != 1 {
		t.Fatal("the dispatcher resubmitted an unconfirmed receipt")
	}
	if data := receiver.Messages()[0].Data; !strings.Contains(data, "Message-ID: <hosting-notice-"+reference+"@devantler.tech>") ||
		strings.Contains(data, form.Get("location")) || strings.Contains(data, form.Get("reason")) {
		t.Fatal("the SMTP receipt did not preserve its reference or privacy boundary")
	}
	triageSignIn(t, b, "fixture-receipt-operator", "operator-workspace", "operator")
	status, body, _ := b.request(http.MethodGet, "/portal/operator/hosting-reports?lang=en&report="+reference, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Check email delivery") {
		t.Fatalf("the operator cannot see that the receipt needs follow-up: %d", status)
	}
}

func TestHostingNoticeEmailLimitKeepsAnonymousReportingAvailable(t *testing.T) {
	b := newBrowserFixture(t)
	sender := mailFixture(t, b)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	const path = "/portal/hosting/report"
	form := url.Values{
		"lang": {"en"}, "category": {"other"}, "location": {"https://hosting.example.invalid/item"},
		"reason": {"A fictional report."}, "reporter_name": {"Fictional Reporter"},
		"reporter_email": {"reporter@example.invalid"}, "confirmed": {"yes"}, "csrf_token": {b.csrf(path)},
	}
	for range 3 {
		form.Set("submission_key", secret())
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusCreated {
			t.Fatalf("individual notice returned %d", status)
		}
	}
	form.Set("submission_key", secret())
	form.Set("reporter_email", "REPORTER@example.invalid")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusCreated {
		t.Fatalf("delivery activity changed the public receipt: %d", status)
	}
	form.Set("submission_key", secret())
	form.Set("category", "child-safety")
	form.Del("reporter_name")
	form.Del("reporter_email")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusCreated {
		t.Fatalf("the receipt limit stopped an anonymous notice: %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != 3 {
		t.Fatal("same-address email exceeded its delivery limit or included the anonymous notice")
	}
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_hosting_notice_receipts
 SET sent_at=sent_at-interval '2 minutes',last_attempt_at=last_attempt_at-interval '2 minutes' WHERE sent_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != 4 {
		t.Fatal("the queued receipt did not send after the address allowance returned")
	}
}

func TestHostingNoticeReceiptMigrationPreservesEarlierReportsWithoutQueuingMail(t *testing.T) {
	runtime := fixtureDB(t)
	owner := migrationDB(t)
	ctx := t.Context()
	fixtureExec(t, owner, `DROP TABLE public.portal_hosting_notice_receipts;
 DELETE FROM portal_schema_version WHERE version=98;
 INSERT INTO portal_issue_reports(id,kind,locale,category,location,reason,reporter_name,reporter_email,input_hash)
 VALUES('AAAAAAAAAAAAAAAAAAAAAAAAAA','hosting','en','other','https://hosting.example.invalid/item',
 'An earlier fictional notice.','Fictional Reporter','reporter@example.invalid',decode(repeat('00',32),'hex'));`)
	if err := MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err := runtime.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_issue_reports WHERE id='AAAAAAAAAAAAAAAAAAAAAAAAAA')
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_receipts)`).Scan(&preserved); err != nil || !preserved {
		t.Fatal("migrating an earlier notice did not preserve it without queuing a retrospective email")
	}
}
