package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

type refusingOrderMailer struct {
	fakeMailer
	refuse    func(mail.Message) bool
	attempted []string
}

func (m *refusingOrderMailer) Send(ctx context.Context, message mail.Message) error {
	m.attempted = append(m.attempted, message.ID)
	if m.refuse(message) {
		return errors.New("mail: recipient refused")
	}
	return m.fakeMailer.Send(ctx, message)
}

func openOrderMailFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", orderForm(t, b, "en"), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("order returned %d", status)
	}
	return b
}

func makeOrderConfirmationRetryDue(t *testing.T) {
	t.Helper()
	result, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_order_mail_retries r
 SET retry_at=clock_timestamp()-interval '1 second'
 FROM portal_mail_outbox o WHERE o.id=r.outbox_id AND o.kind='order-confirmation'`)
	if err != nil || result.RowsAffected() != 1 {
		t.Fatal("expected exactly one queued order confirmation retry", err)
	}
}

func TestOrderMailFailureDoesNotHoldTheWithdrawalReceipt(t *testing.T) {
	b := openOrderMailFixture(t)
	if status, _, _ := b.request(http.MethodPost, withdrawalPath, withdrawalForm(t, b, "en"), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("withdrawal returned %d", status)
	}

	var confirmationID string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_mail_outbox WHERE kind='order-confirmation'`).Scan(&confirmationID); err != nil {
		t.Fatal(err)
	}
	sender := &refusingOrderMailer{refuse: func(message mail.Message) bool { return message.ID == confirmationID }}
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errOrderMailRetry) {
		t.Fatal("the failed confirmation was not reported")
	}
	var confirmed, withdrawn bool
	if err := b.pool.QueryRow(t.Context(), `SELECT
  count(*) FILTER(WHERE o.kind='order-confirmation')=1,
  count(*) FILTER(WHERE o.kind='withdrawal-receipt')=1
 FROM portal_mail_deliveries d JOIN portal_mail_outbox o ON o.id=d.outbox_id`).Scan(&confirmed, &withdrawn); err != nil {
		t.Fatal(err)
	}
	if confirmed || !withdrawn {
		t.Fatalf("submission records after a refused confirmation: confirmation=%v withdrawal=%v", confirmed, withdrawn)
	}
	_, page, _ := operatorOrderForm(t, b, "order-mail-operator")
	if !strings.Contains(page, "Order confirmation: retry scheduled") || !strings.Contains(page, "Withdrawal receipt: sent") {
		t.Fatal("the operator could not tell the failed confirmation from the submitted receipt")
	}
}

func TestOrderMailRestartsWithoutOlderFailedMessagesBlockingNewMail(t *testing.T) {
	b := openOrderMailFixture(t)
	owner := migrationDB(t)
	firstChange := strings.Repeat("B", 25) + "A"
	withdrawalID := strings.Repeat("W", 26)
	fixtureExec(t, owner, `INSERT INTO portal_pace_agreements(id,order_id,addon_id,addon_minor,monthly_minor,
 effective_month,accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 SELECT repeat('B',25)||chr(64+number),$1,'pace-slow',50000,59900,'2027-01-01',
 statement_timestamp()-interval '1 minute'+number*interval '1 millisecond',
 'https://fixture.invalid','fixture-customer','en',lpad(to_hex(number),64,'0'),repeat('a',64),
 'client@example.invalid',CASE WHEN number<=20 THEN 'Refused Pace confirmation' ELSE 'Regular Pace confirmation' END,'Fixture agreement',true
 FROM generate_series(1,21) number`, orderID(t, b))
	fixtureExec(t, owner, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES($1,$2,clock_timestamp(),'https://fixture.invalid','fixture-customer','client@example.invalid','Fixture withdrawal','Fixture receipt')`,
		withdrawalID, firstChange)

	sender := &refusingOrderMailer{refuse: func(message mail.Message) bool {
		return message.Subject == "Refused Pace confirmation" || message.ID == withdrawalID
	}}
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errOrderMailRetry) || len(sender.attempted) != 20 || len(sender.messages()) != 0 {
		t.Fatalf("the worker did not defer the first batch of failed messages: %v", err)
	}
	restarted := New(b.pool, b.svc.broker, b.svc.flags)
	if err := restarted.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	if err := restarted.SendQueuedMail(t.Context()); !errors.Is(err, errOrderMailRetry) || len(sender.attempted) != 23 || len(sender.messages()) != 2 {
		t.Fatalf("the restarted worker did not send the newer mail and schedule the failed Pace withdrawal: %v", err)
	}
	if err := restarted.SendQueuedMail(t.Context()); err != nil || len(sender.attempted) != 23 {
		t.Fatalf("the worker repeated a successful or deferred submission: %v", err)
	}

	fixtureExec(t, owner, `UPDATE portal_order_mail_retries SET retry_at=clock_timestamp()-interval '1 second'
 WHERE pace_change_id=$1 OR pace_withdrawal_id=$2`, firstChange, withdrawalID)
	sender.refuse = func(mail.Message) bool { return false }
	if err := restarted.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := sender.messages()
	if len(sent) != 4 {
		t.Fatalf("the retry submitted %d messages, want two new submissions", len(sent)-2)
	}
	retried := map[string]string{sent[2].ID: sent[2].Body, sent[3].ID: sent[3].Body}
	if retried[firstChange] != "Fixture agreement" || retried[withdrawalID] != "Fixture receipt" {
		t.Fatal("the retry did not reuse the original Pace confirmation and withdrawal messages")
	}
	if err := restarted.SendQueuedMail(t.Context()); err != nil || len(sender.attempted) != 25 {
		t.Fatalf("a successful retry was sent a second time: %v", err)
	}
}
