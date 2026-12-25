package mail

// cspell:words abærga blåbærgård blbrgrd fxadh kontakt søren

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	danishDomain      = "kontakt@blåbærgård.example"
	danishDomainASCII = "kontakt@xn--blbrgrd-fxadh.example"
)

func TestDeliveryAddress(t *testing.T) {
	for address, want := range map[string]string{
		"ned@example.com":                        "ned@example.com",
		"First.Last+tag@Example.com":             "First.Last+tag@Example.com",
		"a_b@under_score.example":                "a_b@under_score.example",
		danishDomain:                             danishDomainASCII,
		"kontakt@BLÅBÆRGÅRD.example":             danishDomainASCII,
		"kontakt@bla\u030abærga\u030ard.example": danishDomainASCII, // letters typed as two characters, as macOS can do
		danishDomainASCII:                        danishDomainASCII,
	} {
		if got, err := DeliveryAddress(address); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", address, got, err, want)
		}
	}
	for _, address := range []string{"søren@example.com", "søren@blåbærgård.example"} {
		if got, err := DeliveryAddress(address); !errors.Is(err, ErrAddressLetters) || got != "" {
			t.Errorf("%q: got %q, %v", address, got, err)
		}
	}
	for _, address := range []string{"", "ned", "@example.com", "ned@", "Ned <ned@example.com>", "ned@-å-.example", "ned@" + strings.Repeat("å", 80) + ".example"} {
		if got, err := DeliveryAddress(address); err == nil || errors.Is(err, ErrAddressLetters) || got != "" {
			t.Errorf("%q: got %q, %v", address, got, err)
		}
	}
}

func TestReadableAddress(t *testing.T) {
	for address, want := range map[string]string{
		danishDomainASCII: danishDomain,
		"ned@example.com": "ned@example.com", "Ned@Example.com": "Ned@Example.com",
		"ned@xn--a.example": "ned@xn--a.example", "": "", "xn--no-at": "xn--no-at",
	} {
		if got := ReadableAddress(address); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
}

func TestSameAddress(t *testing.T) {
	for _, same := range [][2]string{{danishDomain, danishDomainASCII}, {" Ned@Example.com", "ned@example.com"}, {"SØREN@example.com", "søren@example.com"}} {
		if !SameAddress(same[0], same[1]) {
			t.Errorf("%q and %q differ", same[0], same[1])
		}
	}
	for _, other := range [][2]string{{danishDomain, "kontakt@blabaergard.example"}, {"søren@example.com", "soren@example.com"}} {
		if SameAddress(other[0], other[1]) {
			t.Errorf("%q and %q are the same", other[0], other[1])
		}
	}
}

// TestSendUsesTheDeliveryAddress checks both ways of sending: the envelope and the To
// header carry the ASCII domain, and nothing leaves for an address SES cannot deliver to.
func TestSendUsesTheDeliveryAddress(t *testing.T) {
	message := func(to string) Message {
		return Message{ID: "order-1", To: to, Subject: "Ordrebekræftelse", Body: "Tak for din ordre."}
	}
	t.Run("smtp", func(t *testing.T) {
		receiver, sender := receiverAndSender(t)
		if err := sender.Send(t.Context(), message(danishDomain)); err != nil {
			t.Fatal(err)
		}
		if err := sender.Send(t.Context(), message("søren@example.com")); !errors.Is(err, ErrAddressLetters) {
			t.Errorf("an address that cannot get email: %v", err)
		}
		messages := receiver.Messages()
		if len(messages) != 1 || messages[0].To != "RCPT TO:<"+danishDomainASCII+">" || !strings.Contains(messages[0].Data, "\r\nTo: <"+danishDomainASCII+">\r\n") {
			t.Errorf("sent %+v", messages)
		}
	})
	t.Run("ses", func(t *testing.T) {
		var sent []string
		client := sesHTTPClient(func(r *http.Request) (*http.Response, error) {
			defer func() { _ = r.Body.Close() }()
			if strings.HasPrefix(r.URL.Host, "sts.") {
				return sesResponse(http.StatusOK, "text/xml", `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>fixture-access-key</AccessKeyId><SecretAccessKey>fixture-signing-value</SecretAccessKey><SessionToken>fixture</SessionToken><Expiration>`+
					time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`), nil
			}
			var request struct {
				Destination struct{ ToAddresses []string }
				Content     struct{ Raw struct{ Data []byte } }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			sent = append(sent, request.Destination.ToAddresses...)
			if !strings.Contains(string(request.Content.Raw.Data), "\r\nTo: <"+danishDomainASCII+">\r\n") {
				t.Error("the To header differs from the envelope")
			}
			return sesResponse(http.StatusOK, "application/json", `{"MessageId":"accepted"}`), nil
		})
		token := sesTestToken("fixture")
		sender, err := newSES("eu-central-1", "arn:aws:iam::123456789012:role/test-sender", DefaultFrom, &token, client)
		if err != nil {
			t.Fatal(err)
		}
		if err := sender.Send(t.Context(), message(danishDomain)); err != nil {
			t.Fatal(err)
		}
		if err := sender.Send(t.Context(), message("søren@example.com")); !errors.Is(err, ErrAddressLetters) {
			t.Errorf("an address that cannot get email: %v", err)
		}
		if len(sent) != 1 || sent[0] != danishDomainASCII {
			t.Errorf("sent to %q", sent)
		}
	})
}
