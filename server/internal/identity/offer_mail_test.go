package identity

// cspell:words besked klar opdateret

import (
	"context"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
)

// offerMailFixture has a saved offer, a sender and a customer whose sign-in
// address the directory knows. The customer has saved no contact details.
func offerMailFixture(t *testing.T) (*browserFixture, *fakeMailer) {
	t.Helper()
	b := sharingFixture(t)
	enroll(t, b.svc, b.f, customeridentity.DexSubject("offer-customer", customeridentity.ZitadelConnectorID), "private-client-key", "client")
	linkOfferDirectory(t, b)
	return b, mailFixture(t, b)
}

// linkOfferDirectory knows only the account "offer-customer".
func linkOfferDirectory(t *testing.T, b *browserFixture) {
	t.Helper()
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		if id != "offer-customer" {
			return customeridentity.Account{}, ErrDenied
		}
		return customeridentity.Account{ID: id, Profile: customeridentity.Profile{Email: "sign-in@example.invalid", EmailVerified: true}}, nil
	})
}

func shareFixtureOffer(t *testing.T, b *browserFixture, event, version string) {
	t.Helper()
	saveVisibility(t, b, visibilityForm(t, b, event, version, version, "share"))
}

func assertOfferMailPage(t *testing.T, b *browserFixture, want string) {
	t.Helper()
	if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en"); !strings.Contains(page, want) {
		t.Errorf("the operator's page lacks %q", want)
	}
}

func TestSharingAnOfferEmailsTheCustomerOnce(t *testing.T) {
	b, m := offerMailFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	assertOfferMailPage(t, b, "The email to the customer is on its way.")
	for range 2 { // The second run finds nothing left to send.
		deliverFixtureMail(t, b, m)
	}
	sent := m.messages()
	if len(sent) != 1 || sent[0].To != "sign-in@example.invalid" || sent[0].Subject != "Dit tilbud er klar" {
		t.Fatalf("a request without a language gave %d emails: %+v", len(sent), sent)
	}
	if !strings.Contains(sent[0].Body, "/requests/"+proposalRequestID+"?lang=da\n") {
		t.Error("the email does not link to the request")
	}
	// Nothing from the offer or the request may be in the email. The link holds a random test port.
	text := sent[0].Subject
	for line := range strings.Lines(sent[0].Body) {
		if !strings.HasPrefix(line, "http") {
			text += line
		}
	}
	for _, private := range []string{"Fictional", "fictional", "2995", "99"} {
		if strings.Contains(text, private) {
			t.Errorf("the email contains %q", private)
		}
	}
	assertOfferMailPage(t, b, "The customer has been emailed about the offer.")
}

func TestANewVersionIsAnnouncedInTheLanguageOfTheRequest(t *testing.T) {
	b, m := offerMailFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_requests SET language='en'`)
	fixtureExec(t, owner, `INSERT INTO portal_contacts(client_id,name,email,revision) VALUES('private-client-key','Fictional Customer','contact@example.invalid',1)`)
	shareFixtureOffer(t, b, "0", "1")
	deliverFixtureMail(t, b, m)
	saveFixtureProposal(t, b, proposalForm(t, b))
	shareFixtureOffer(t, b, "1", "2")
	sent := deliverFixtureMail(t, b, m)
	if len(sent) != 2 || sent[0].Subject != "Your proposal is ready" || sent[1].Subject != "Your proposal has been updated" || sent[0].ID == sent[1].ID {
		t.Fatalf("unexpected emails: %+v", sent)
	}
	for _, message := range sent {
		if message.To != "contact@example.invalid" || !strings.Contains(message.Body, "?lang=en\n") {
			t.Errorf("unexpected email to %q", message.To)
		}
	}
}

func TestOfferMailThatNoLongerHelpsIsNotSent(t *testing.T) {
	for name, change := range map[string]string{
		"withdrawn": "",
		"declined": `INSERT INTO portal_proposal_declines(request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation)
 SELECT request_id,client_id,1,1,repeat('a',64),repeat('A',26),gen_random_uuid() FROM portal_proposals`,
		"accepted": `INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash)
 SELECT repeat('A',26),request_id,client_id,'https://fixture.invalid','fixture-customer',repeat('A',26),1,1,repeat('a',64) FROM portal_proposals`,
		"closed workspace": `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',clock_timestamp())
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`,
		"closed request": `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'https://fixture.invalid','fixture-operator' FROM portal_requests`,
		"no access": `UPDATE portal_memberships SET revoked=true WHERE role='client'`,
		"too late":  `UPDATE portal_offer_mails SET queued_at=clock_timestamp()-interval '4 days'`,
	} {
		t.Run(name, func(t *testing.T) {
			b, m := offerMailFixture(t)
			shareFixtureOffer(t, b, "0", "1")
			if change == "" {
				saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
			} else {
				fixtureExec(t, migrationDB(t), change)
			}
			if sent := deliverFixtureMail(t, b, m); len(sent) != 0 {
				t.Fatalf("%d emails were sent", len(sent))
			}
			if state := offerMailState(t, b); state != "declined" {
				t.Fatalf("the email is %s", state)
			}
		})
	}
}

// The portal can be switched off while the address is being read. The email then
// waits in the queue and goes out once sharing is on again.
func TestOfferMailWaitsWhenSharingIsSwitchedOffDuringTheLookup(t *testing.T) {
	b, m := offerMailFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	off, lookups := true, 0
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		lookups++
		if off {
			sharingFlags(t, b, true, true, true, true, false)
		}
		return customeridentity.Account{ID: id, Profile: customeridentity.Profile{Email: "sign-in@example.invalid", EmailVerified: true}}, nil
	})
	if sent := deliverFixtureMail(t, b, m); len(sent) != 0 || lookups != 1 {
		t.Fatalf("%d emails were sent after %d lookups", len(sent), lookups)
	}
	if state := offerMailState(t, b); state != "queued" {
		t.Fatalf("the email is %s", state)
	}
	off = false
	sharingFlags(t, b, true, true, true, true, true)
	if sent := deliverFixtureMail(t, b, m); len(sent) != 1 {
		t.Fatalf("%d emails were sent once sharing was on again", len(sent))
	}
}

func offerMailState(t *testing.T, b *browserFixture) string {
	t.Helper()
	var state string
	if err := b.pool.QueryRow(t.Context(), `SELECT state FROM portal_offer_mails`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

// unconfirmedMailer loses the relay's reply after it may have accepted the email.
type unconfirmedMailer struct{ attempts int }

func (u *unconfirmedMailer) Send(context.Context, mail.Message) error {
	u.attempts++
	return mail.ErrDeliveryUnconfirmed
}

func TestOfferMailRetriesOnlyADefiniteFailure(t *testing.T) {
	b, m := offerMailFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	if state := offerMailState(t, b); state != "queued" {
		t.Fatalf("a refused email is %s", state)
	}
	assertOfferMailPage(t, b, "The email to the customer could not be sent. The portal will try again.")
	fixtureExec(t, migrationDB(t), `UPDATE portal_offer_mails SET retry_at=clock_timestamp()-interval '1 second'`)
	lost := sendUncertainMail(t, b)
	if state := offerMailState(t, b); state != "unconfirmed" || lost.attempts != 1 {
		t.Fatalf("an uncertain email is %s after %d attempts", state, lost.attempts)
	}
	assertOfferMailPage(t, b, "It is uncertain whether the email reached the customer.")
}

// refuseMailThreeTimes tries the email in table three times. The operator is not told
// before the third attempt has failed.
func refuseMailThreeTimes(t *testing.T, b *browserFixture, table string) {
	t.Helper()
	owner := migrationDB(t)
	for attempt := 1; attempt <= 3; attempt++ {
		if strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
			t.Fatalf("the operator is told before attempt %d", attempt)
		}
		if err := b.svc.SendQueuedMail(t.Context()); err == nil {
			t.Fatal("a refused email was not reported")
		}
		fixtureExec(t, owner, `UPDATE `+table+` SET retry_at=clock_timestamp()-interval '1 second'`)
	}
}

// TestOperatorSeesAnOfferEmailThatKeepsFailing: the request list says so after the
// third attempt, until the email is sent.
func TestOperatorSeesAnOfferEmailThatKeepsFailing(t *testing.T) {
	b, m := offerMailFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	m.fail = true
	refuseMailThreeTimes(t, b, "portal_offer_mails")
	mustTellOperator(t, b, map[string]string{"en": "</a>: email about the offer</li>", "da": "</a>: besked om tilbuddet</li>"})
	m.fail = false
	deliverFixtureMail(t, b, m)
	if strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
		t.Error("the line stays after the email was sent")
	}
}

func TestOfferMailReachesAnotherMemberWhenOneAccountIsGone(t *testing.T) {
	b := sharingFixture(t)
	for _, id := range []string{"deleted-customer", "offer-customer"} {
		enroll(t, b.svc, b.f, customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID), "private-client-key", "client")
	}
	linkOfferDirectory(t, b)
	m := mailFixture(t, b)
	shareFixtureOffer(t, b, "0", "1")
	if sent := deliverFixtureMail(t, b, m); len(sent) != 1 || sent[0].To != "sign-in@example.invalid" {
		t.Fatalf("unexpected emails: %+v", sent)
	}
}

func TestOfferMailWithoutAnAddressAsksTheOperatorToWrite(t *testing.T) {
	b := sharingFixture(t)
	enroll(t, b.svc, b.f, "customer-without-directory", "private-client-key", "client")
	m := mailFixture(t, b)
	shareFixtureOffer(t, b, "0", "1")
	if sent := deliverFixtureMail(t, b, m); len(sent) != 0 {
		t.Fatalf("%d emails were sent", len(sent))
	}
	assertOfferMailPage(t, b, "The customer was not emailed about the offer. Write to them yourself")
}

func TestAPortalWithoutASenderQueuesNoOfferMail(t *testing.T) {
	b := sharingFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	var queued int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_offer_mails`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("%d emails were queued: %v", queued, err)
	}
}

// sendUncertainMail runs the mail worker twice with a sender whose reply is lost. The
// second run must not send the email again.
func sendUncertainMail(t *testing.T, b *browserFixture) *unconfirmedMailer {
	t.Helper()
	lost := &unconfirmedMailer{}
	if err := b.svc.EnableMail(lost); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("an uncertain email was not reported")
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	return lost
}
