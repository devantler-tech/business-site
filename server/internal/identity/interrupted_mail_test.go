package identity

import (
	"context"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// stoppingMailer stops the portal while the mail server is accepting an email.
type stoppingMailer struct {
	fakeMailer
	stop context.CancelFunc
}

func (m *stoppingMailer) Send(ctx context.Context, message mail.Message) error {
	if err := ctx.Err(); err != nil {
		return err // Stopped before the email was handed over.
	}
	m.stop()
	if ctx.Err() != nil {
		return mail.ErrDeliveryUnconfirmed // The stop cut off the answer.
	}
	return m.fakeMailer.Send(ctx, message)
}

// orderMailsToSend queues the four emails that sendOrderMail delivers.
func orderMailsToSend(t *testing.T) *browserFixture {
	t.Helper()
	b := openOrderMailFixture(t)
	withdraw(t, b)
	owner := migrationDB(t)
	change := strings.Repeat("B", 26)
	fixtureExec(t, owner, `INSERT INTO portal_pace_agreements(id,order_id,addon_id,addon_minor,monthly_minor,
 effective_month,accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES($1,$2,'pace-slow',50000,59900,'2027-01-01',clock_timestamp(),'https://fixture.invalid','fixture-customer','en',
 repeat('b',64),repeat('a',64),'client@example.invalid','Pace confirmation','Fixture agreement',true)`, change, orderID(t, b))
	fixtureExec(t, owner, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES(repeat('W',26),$1,clock_timestamp(),'https://fixture.invalid','fixture-customer','client@example.invalid','Pace withdrawal','Fixture receipt')`, change)
	return b
}

// TestEveryEmailIsSentOnceAcrossRestarts stops the portal during every single
// email. Each start must send the next one, and none may arrive twice or be
// left for the operator to look into.
func TestEveryEmailIsSentOnceAcrossRestarts(t *testing.T) {
	for name, trial := range map[string]struct {
		queue func(*testing.T) *browserFixture
		want  int
	}{
		"order":         {orderMailsToSend, 4},
		"card invoices": {twoInvoiceMails, 2},
		"hosting notice": {func(t *testing.T) *browserFixture {
			b := newBrowserFixture(t)
			submitHostingReceiptNotice(t, b, hostingReceiptForm(t, b, "en"))
			return b
		}, 1},
		"workspace invitation": {func(t *testing.T) *browserFixture {
			return queueReturningCustomerNotice(t, func(context.Context, mail.Message) error { return nil })
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := trial.queue(t)
			sender := &stoppingMailer{}
			if err := b.svc.EnableMail(sender); err != nil {
				t.Fatal(err)
			}
			for start := range trial.want {
				running, stop := context.WithCancel(t.Context())
				sender.stop = stop
				if err := b.svc.SendQueuedMail(running); err != nil {
					t.Logf("start %d: %v", start+1, err)
				}
				stop()
				if sent := len(sender.messages()); sent != start+1 {
					t.Fatalf("%d emails were sent after start %d", sent, start+1)
				}
			}
			ids := map[string]bool{}
			for _, message := range sender.messages() {
				ids[message.ID] = true
			}
			if len(ids) != trial.want {
				t.Fatalf("%d different emails arrived, want %d", len(ids), trial.want)
			}
			sender.stop = func() {}
			if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != trial.want {
				t.Fatalf("a later run sent %d more emails: %v", len(sender.messages())-trial.want, err)
			}
			var open int
			if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_invoice_mails WHERE state='unconfirmed')+
 (SELECT count(*) FROM portal_hosting_notice_receipts WHERE submission_unconfirmed)+
 (SELECT count(*) FROM portal_workspace_invitation_notices WHERE submission_unconfirmed)`).Scan(&open); err != nil || open != 0 {
				t.Fatalf("%d emails are left for the operator: %v", open, err)
			}
		})
	}
}

func twoInvoiceMails(t *testing.T) *browserFixture {
	t.Helper()
	b, fake := subscribedCardOrder(t)
	mailFixture(t, b)
	// Everything that isn't an invoice goes out first.
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	month := nextMonth()
	renewal(t, b, fake, "in_first", month)
	renewal(t, b, fake, "in_second", month.AddDate(0, 1, 0))
	return b
}
