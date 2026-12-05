package mail

import (
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"reflect"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail/testserver"
)

func TestSendReviewInvitationUsesDedicatedTrustpilotEnvelope(t *testing.T) {
	fixture := testserver.Start(t, true, "250 queued")
	sender, err := New(fixture.Addr, "user", "secret", DefaultFrom, fixture.Roots)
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
	if len(fixture.Messages()) != 0 {
		t.Fatal("a refused review invitation sent an SMTP message")
	}
	if err := sender.SendReviewInvitation(t.Context(), destination, recipient, reference, "da-DK"); err != nil {
		t.Fatal(err)
	}
	messages := fixture.Messages()
	if len(messages) != 1 || messages[0].To != "RCPT TO:<"+destination+">" {
		t.Fatal("Trustpilot is the only allowed SMTP recipient")
	}
	message, err := mail.ReadMessage(strings.NewReader(messages[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Get("Content-Type") != "text/html; charset=UTF-8" ||
		message.Header.Get("To") != "<"+destination+">" ||
		message.Header.Get("Message-ID") != "<review-"+reference+"@devantler.tech>" {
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
	want := map[string]string{"recipientEmail": recipient, "referenceId": reference, "locale": "da-DK"}
	if !reflect.DeepEqual(fields, want) {
		t.Fatal("the trigger did not contain exactly the approved recipient, reference and language")
	}
}
