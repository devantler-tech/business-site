package identity

import (
	"mime"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"

	portalMail "github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

func TestOrderAndWithdrawalKeepOriginalBodiesOverSMTP(t *testing.T) {
	for _, trial := range []struct {
		lang, other, confirmation, withdrawal string
	}{
		{"en", "da", "Order confirmation from Devantler Tech", "Receipt for your withdrawal"},
		{"da", "en", "Ordrebekræftelse fra Devantler Tech", "Kvittering for din fortrydelse"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := billingFixture(t)
			receiver := fixture.Start(t, true, "250 queued")
			sender, err := portalMail.New(receiver.Addr, fixture.Username, fixture.Password, portalMail.DefaultFrom, receiver.Roots)
			if err != nil {
				t.Fatal(err)
			}
			if err := b.svc.EnableMail(sender); err != nil {
				t.Fatal(err)
			}

			// A line containing only a dot must survive SMTP DATA transparency.
			danish := fixtureTermsDA + "\n.\nBeløb: 3750 DKK — inkl. moms"
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, danish, false)); err != nil {
				t.Fatal(err)
			}
			order := placeConfirmationOrder(t, b, trial.lang)
			path := "/portal/requests/" + proposalRequestID
			status, original, _ := b.request(http.MethodGet, path+"/agreement?lang="+trial.other, nil, "")
			hasEnglish := strings.Contains(original, fixtureTermsEN)
			if status != http.StatusOK || !strings.Contains(original, danish) || hasEnglish != (trial.lang == "en") {
				t.Fatalf("the agreement download did not contain the accepted terms: %d", status)
			}

			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms("Later English terms", "Later Danish terms", false)); err != nil {
				t.Fatal(err)
			}
			orderIntakeFixture(t, b, true)
			if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("order retry was refused during the pause: %d", status)
			}
			sendFixtureMailTwice(t, b)
			messages := receiver.Messages()
			if len(messages) != 1 {
				t.Fatalf("SMTP received %d messages after retrying the order, want 1", len(messages))
			}
			orderKey := orderID(t, b)
			if got := checkOrderMailDelivery(t, b, messages[0], orderKey, "order-confirmation", trial.confirmation); got != original {
				t.Error("SMTP confirmation differs from the original agreement download")
			}

			withdrawal := withdrawalForm(t, b, trial.lang)
			_, withdrawalPage, _ := b.request(http.MethodGet, path+"?lang="+trial.lang, nil, "")
			channel := map[string]string{"en": "Sent by email", "da": "Sendes på e-mail"}[trial.lang]
			if !strings.Contains(withdrawalPage, `id="withdrawal-name" name="name" value="Fictional Client"`) ||
				!strings.Contains(withdrawalPage, "<dd>"+channel+"</dd>") ||
				!strings.Contains(withdrawalPage, "<code>"+orderKey+"</code></dd>") {
				t.Fatal("the withdrawal form does not show the customer, order and receipt channel")
			}
			withdrawal.Set("name", "Fictional Client\nInvalid line")
			if status, _, _ := b.request(http.MethodPost, withdrawalPath, withdrawal, b.site.URL); status != http.StatusBadRequest {
				t.Fatalf("a multiline withdrawal name was accepted: %d", status)
			}
			const signedName = "Fictional Customer"
			for _, name := range []string{signedName, "Fictional Retry"} {
				withdrawal.Set("name", name)
				if status, _, _ := b.request(http.MethodPost, withdrawalPath, withdrawal, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("withdrawal or its retry was refused during the pause: %d", status)
				}
			}
			sendFixtureMailTwice(t, b)
			messages = receiver.Messages()
			if len(messages) != 2 {
				t.Fatalf("SMTP received %d messages after retrying the withdrawal, want 2", len(messages))
			}
			var ordered, withdrawn time.Time
			if err := b.pool.QueryRow(t.Context(), `SELECT o.placed_at,w.withdrawn_at FROM portal_orders o JOIN portal_order_withdrawals w ON w.order_id=o.id`).Scan(&ordered, &withdrawn); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(original, danishTime(ordered, trial.lang)) {
				t.Error("the confirmation does not state the recorded time of the order as Danish time")
			}
			label := map[string]string{"en": "Name: ", "da": "Navn: "}[trial.lang]
			if got := checkOrderMailDelivery(t, b, messages[1], orderKey, "withdrawal-receipt", trial.withdrawal); !strings.Contains(got, orderKey) ||
				!strings.Contains(got, label+signedName+"\n") || strings.Contains(got, "Fictional Retry") || !strings.Contains(got, danishTime(withdrawn, trial.lang)) {
				t.Error("SMTP withdrawal receipt does not identify the withdrawn order, its time and the original declaration")
			}
			if status, body, _ := b.request(http.MethodGet, path+"/agreement?lang="+trial.lang, nil, ""); status != http.StatusOK || body != original {
				t.Fatalf("the original agreement changed after terms publication, retries or withdrawal: %d", status)
			}
		})
	}
}

func sendFixtureMailTwice(t *testing.T, b *browserFixture) {
	t.Helper()
	for range 2 {
		if err := b.svc.SendQueuedMail(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func checkOrderMailDelivery(t *testing.T, b *browserFixture, message fixture.Message, order, kind, expectedSubject string) string {
	t.Helper()
	const recipient = "client@example.invalid"
	if message.From != "MAIL FROM:<"+portalMail.DefaultFrom+">" || message.To != "RCPT TO:<"+recipient+">" {
		t.Fatal("SMTP received an unexpected envelope")
	}

	var id, subject, body string
	err := b.pool.QueryRow(t.Context(), `SELECT m.id,m.subject,m.body
FROM portal_mail_outbox m JOIN portal_mail_deliveries d ON d.outbox_id=m.id
WHERE m.order_id=$1 AND m.kind=$2`, order, kind).Scan(&id, &subject, &body)
	if err != nil {
		t.Fatalf("read durable %s delivery: %v", kind, err)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(message.Data))
	if err != nil {
		t.Fatal(err)
	}
	decodedSubject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || decodedSubject != subject || subject != expectedSubject {
		t.Fatalf("%s subject did not preserve the order language: %v", kind, err)
	}
	if parsed.Header.Get("Message-ID") != "<"+id+"@devantler.tech>" ||
		parsed.Header.Get("To") != "<"+recipient+">" ||
		!strings.HasPrefix(parsed.Header.Get("Content-Type"), "multipart/alternative; ") {
		t.Fatalf("%s MIME headers differ from the original delivery", kind)
	}
	received, designed, _, err := message.Bodies()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(designed, "<h1") {
		t.Fatalf("%s has no designed view", kind)
	}
	if received != body {
		t.Fatalf("%s MIME body differs from the durable outbox body", kind)
	}
	return received
}
