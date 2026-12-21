package mail

import (
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"reflect"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

func TestSendReviewInvitationUsesDedicatedTrustpilotEnvelope(t *testing.T) {
	receiver := fixture.Start(t, true, "250 queued")
	sender, err := New(receiver.Addr, "user", "secret", DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	const recipient = "fixture-customer@example.invalid"
	const reference = "87c1c948-017c-4c79-b903-a18f6fa9181c"
	const destination = "fixture+business@invite.trustpilot.com"
	for _, invalid := range []string{"fixture@invite.trustpilot.com.example.invalid", "Fixture <" + destination + ">", recipient} {
		if err := sender.SendReviewInvitation(t.Context(), invalid, recipient, reference, "da-DK"); err == nil {
			t.Fatal("the review invitation accepted a destination outside the configured Trustpilot inbox")
		}
	}
	if err := sender.SendReviewInvitation(t.Context(), destination, recipient, reference, "fr-FR"); err == nil {
		t.Fatal("the review invitation accepted an unsupported language")
	}
	if len(receiver.Messages()) != 0 {
		t.Fatal("a refused review invitation sent an SMTP message")
	}
	templates := []struct {
		locale, reference, templateID string
	}{
		{locale: "da-DK", reference: reference, templateID: "59ce4b6c47b6c302701f7070"},
		{locale: "en-GB", reference: "40ed89d1-7fbe-4c62-a110-d759fb49177d", templateID: "59b5216816d43907c47445e2"},
	}
	for index, template := range templates {
		t.Run(template.locale, func(t *testing.T) {
			if err := sender.SendReviewInvitation(t.Context(), destination, recipient, template.reference, template.locale); err != nil {
				t.Fatal(err)
			}
			messages := receiver.Messages()
			if len(messages) != index+1 || messages[index].To != "RCPT TO:<"+destination+">" {
				t.Fatal("Trustpilot is the only allowed SMTP recipient")
			}
			message, err := mail.ReadMessage(strings.NewReader(messages[index].Data))
			if err != nil {
				t.Fatal(err)
			}
			if message.Header.Get("Content-Type") != "text/html; charset=UTF-8" ||
				message.Header.Get("To") != "<"+destination+">" ||
				message.Header.Get("Message-ID") != "<review-"+template.reference+"@devantler.tech>" {
				t.Fatal("review trigger did not bind its content type, address and stable identity")
			}
			decoded, err := io.ReadAll(quotedprintable.NewReader(message.Body))
			if err != nil {
				t.Fatal(err)
			}
			script, ok := strings.CutPrefix(strings.TrimSpace(string(decoded)), `<script type="application/json+trustpilot">`)
			if !ok {
				t.Fatal("the trigger did not contain the Trustpilot snippet")
			}
			payload, ok := strings.CutSuffix(script, "</script>")
			if !ok {
				t.Fatal("the trigger contained extra content")
			}
			fields := map[string]string{}
			if err := json.Unmarshal([]byte(payload), &fields); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{
				"recipientEmail": recipient, "referenceId": template.reference,
				"locale": template.locale, "templateId": template.templateID,
			}
			if !reflect.DeepEqual(fields, want) {
				t.Fatal("the trigger did not contain exactly the recipient, reference, locale and matching template")
			}
		})
	}
}
