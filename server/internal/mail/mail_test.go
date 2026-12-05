package mail

import (
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail/testserver"
)

func TestSendRequiresTLSAndAuthentication(t *testing.T) {
	f := testserver.Start(t, true, "250 queued")
	s, err := New(f.Addr, "user", "secret", DefaultFrom, f.Roots)
	if err != nil {
		t.Fatal(err)
	}
	body := "Tak for din ordre.\nBeløb: 3750 DKK — inkl. moms\n" + strings.Repeat("x", 100)
	if err := s.Send(t.Context(), Message{ID: "order-1", To: "client@example.invalid", Subject: "Ordrebekræftelse", Body: body}); err != nil {
		t.Fatal(err)
	}
	messages := f.Messages()
	if len(messages) != 1 {
		t.Fatal("receiver did not capture one message")
	}
	msg := messages[0]
	if msg.From != "MAIL FROM:<no-reply@devantler.tech>" || msg.To != "RCPT TO:<client@example.invalid>" {
		t.Fatalf("envelope differs: %q %q", msg.From, msg.To)
	}
	head, encoded, _ := strings.Cut(msg.Data, "\r\n\r\n")
	subject := ""
	for _, line := range strings.Split(head, "\r\n") {
		if value, ok := strings.CutPrefix(line, "Subject: "); ok {
			subject, _ = new(mime.WordDecoder).DecodeHeader(value)
		}
	}
	if subject != "Ordrebekræftelse" {
		t.Errorf("subject decodes to %q", subject)
	}
	for _, want := range []string{"From: \"Devantler Tech\" <no-reply@devantler.tech>", "To: <client@example.invalid>", "Message-ID: <order-1@devantler.tech>", "Content-Type: text/plain; charset=UTF-8"} {
		if !strings.Contains(head, want) {
			t.Errorf("header %q missing from %q", want, head)
		}
	}
	decoded := new(strings.Builder)
	if _, err := decodeQP(decoded, encoded); err != nil || strings.TrimRight(decoded.String(), "\r\n") != strings.ReplaceAll(body, "\n", "\r\n") {
		t.Fatalf("body differs: %q %v", decoded.String(), err)
	}
}

func TestSendDistinguishesUnconfirmedDeliveryFromRefusal(t *testing.T) {
	for _, tt := range []struct {
		name, reply, wantError string
		unconfirmed            bool
	}{
		{"connection closed", "", "mail: delivery unconfirmed", true},
		{"temporary refusal", "451 provider diagnostic", "mail: message refused", false},
		{"permanent refusal", "554 provider diagnostic", "mail: message refused", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := testserver.Start(t, true, tt.reply)
			sender, err := New(f.Addr, "user", "secret", DefaultFrom, f.Roots)
			if err != nil {
				t.Fatal(err)
			}
			message := Message{ID: "test-delivery", To: "client@example.invalid", Subject: "Test", Body: "Delivered content"}
			err = sender.Send(t.Context(), message)
			if err == nil || err.Error() != tt.wantError {
				t.Fatalf("Send returned %v, want %q", err, tt.wantError)
			}
			if errors.Is(err, ErrDeliveryUnconfirmed) != tt.unconfirmed {
				t.Fatalf("Send returned %v, want unconfirmed delivery to be %t", err, tt.unconfirmed)
			}
			messages := f.Messages()
			if len(messages) != 1 || !strings.HasSuffix(messages[0].Data, "\r\n\r\nDelivered content\r\n") {
				t.Fatal("SMTP server did not receive the complete message")
			}
		})
	}
}

func decodeQP(dst *strings.Builder, s string) (int64, error) {
	return io.Copy(dst, quotedprintable.NewReader(strings.NewReader(s)))
}

func TestSendRefusesWithoutTLSOrWithAWrongCredential(t *testing.T) {
	plain := testserver.Start(t, false, "250 queued")
	s, _ := New(plain.Addr, "user", "secret", DefaultFrom, plain.Roots)
	if err := s.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "s", Body: "b"}); err == nil || plain.AuthenticationAttempted() {
		t.Fatal("a server without STARTTLS received the credential")
	}
	secure := testserver.Start(t, true, "250 queued")
	wrong, _ := New(secure.Addr, "user", "wrong", DefaultFrom, secure.Roots)
	if err := wrong.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "s", Body: "b"}); err == nil || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("a refused credential was not reported cleanly: %v", err)
	}
	other, _ := New(secure.Addr, "user", "secret", DefaultFrom, x509.NewCertPool())
	if err := other.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "s", Body: "b"}); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("an untrusted certificate was accepted: %v", err)
	}
	for name, m := range map[string]Message{
		"named recipient":  {ID: "x", To: "Client <client@example.invalid>", Subject: "s", Body: "b"},
		"header injection": {ID: "x", To: "client@example.invalid", Subject: "s\r\nBcc: a@example.invalid", Body: "b"},
		"no body":          {ID: "x", To: "client@example.invalid", Subject: "s"},
	} {
		if err := s.Send(t.Context(), m); err == nil {
			t.Errorf("%s was sent", name)
		}
	}
	for name, bad := range map[string][4]string{
		"no port":       {"localhost", "user", "secret", DefaultFrom},
		"no credential": {DefaultAddr, "", "", DefaultFrom},
		"named sender":  {DefaultAddr, "user", "secret", "Me <no-reply@devantler.tech>"},
	} {
		if _, err := New(bad[0], bad[1], bad[2], bad[3], nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
