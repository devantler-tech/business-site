package mail

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type sesHTTPClient func(*http.Request) (*http.Response, error)

func (c sesHTTPClient) Do(r *http.Request) (*http.Response, error) { return c(r) }

type sesTestToken string

func (token *sesTestToken) GetIdentityToken() ([]byte, error) { return []byte(*token), nil }

func TestSESUsesProjectedIdentityAndPreservesMIME(t *testing.T) {
	const role = "arn:aws:iam::123456789012:role/test-sender"
	const from = `"Devantler Tech" <no-reply@devantler.tech>`
	const to = "recipient@example.invalid"
	token := sesTestToken("fixture-first-projection")
	var uploads, exchanges int
	status, receipt := http.StatusOK, `{"MessageId":"test-acceptance"}`
	credentialSession := "fixture-session-1"
	client := sesHTTPClient(func(r *http.Request) (*http.Response, error) {
		defer func() { _ = r.Body.Close() }()
		if r.URL.Host == "sts.eu-central-1.amazonaws.com" {
			exchanges++
			if err := r.ParseForm(); err != nil {
				t.Error("STS request form was invalid")
			}
			if r.Form.Get("Action") != "AssumeRoleWithWebIdentity" || r.Form.Get("RoleArn") != role ||
				r.Form.Get("WebIdentityToken") != string(token) || r.Header.Get("Authorization") != "" {
				t.Error("STS request did not use the intended workload role and token")
			}
			xml := fmt.Sprintf(`<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>fixture-access-key</AccessKeyId><SecretAccessKey>fixture-signing-value</SecretAccessKey><SessionToken>%s</SessionToken><Expiration>%s</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`,
				credentialSession, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			return sesResponse(http.StatusOK, "text/xml", xml), nil
		}
		uploads++
		if r.URL.Host != "email.eu-central-1.amazonaws.com" || r.URL.Path != "/v2/email/outbound-emails" ||
			r.Method != http.MethodPost || r.Header.Get("X-Amz-Security-Token") != credentialSession ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential=fixture-access-key/") {
			t.Error("SES did not receive a signed submission using the exchanged credentials")
		}
		var request struct {
			FromEmailAddress string
			Destination      struct{ ToAddresses []string }
			Content          struct{ Raw struct{ Data []byte } }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error("SES request JSON was invalid")
		}
		if request.FromEmailAddress != from || len(request.Destination.ToAddresses) != 1 || request.Destination.ToAddresses[0] != to {
			t.Error("SES request envelope differs")
		}
		data := string(request.Content.Raw.Data)
		contentType := "multipart/alternative"
		if uploads == 2 {
			contentType = "text/html"
		}
		for _, expected := range []string{"From: " + from, "Reply-To: <ned@devantler.tech>", "To: <" + to + ">", "Content-Type: " + contentType, "Message-ID:"} {
			if !strings.Contains(data, expected) {
				t.Errorf("missing MIME header %q", expected)
			}
		}
		return sesResponse(status, "application/json", receipt), nil
	})
	sender, err := newSES("eu-central-1", role, DefaultFrom, &token, client)
	if err != nil {
		t.Fatal(err)
	}
	message := Message{ID: "test-message", To: to, Subject: "Test email", Body: "Fixture message"}
	if err := sender.Send(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	if err := sender.submit(t.Context(), message, textPart("text/html", message.Body)); err != nil {
		t.Fatal(err)
	}
	if exchanges != 1 || uploads != 2 {
		t.Fatalf("got %d credential exchanges and %d sends", exchanges, uploads)
	}

	token = "fixture-renewed-projection"
	credentialSession = "fixture-session-2"
	sender.ses.credentials.Invalidate()
	status, receipt = http.StatusServiceUnavailable, `{"message":"private response detail"}`
	if err := sender.Send(t.Context(), message); !errors.Is(err, ErrDeliveryUnconfirmed) {
		t.Errorf("a service failure did not preserve the uncertain delivery outcome: %v", err)
	}
	if exchanges != 2 || uploads != 3 {
		t.Fatalf("token refresh or single submission failed, got %d exchanges and %d sends", exchanges, uploads)
	}
	status = http.StatusTooManyRequests
	if err := sender.Send(t.Context(), message); err == nil || err.Error() != "mail: message refused" {
		t.Errorf("explicit rejection did not return a sanitized retryable error: %v", err)
	}
	status, receipt = http.StatusOK, "{}"
	if err := sender.Send(t.Context(), message); !errors.Is(err, ErrDeliveryUnconfirmed) {
		t.Errorf("a missing SES receipt did not preserve the uncertain outcome: %v", err)
	}
}

func TestSESExchangeFailurePreventsSubmission(t *testing.T) {
	token := sesTestToken("fixture-token")
	client := sesHTTPClient(func(r *http.Request) (*http.Response, error) {
		defer func() { _ = r.Body.Close() }()
		if r.URL.Host != "sts.eu-central-1.amazonaws.com" {
			t.Error("email was submitted without exchanged credentials")
		}
		return sesResponse(http.StatusForbidden, "text/xml", `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private response detail</Message></Error></ErrorResponse>`), nil
	})
	sender, err := newSES("eu-central-1", "arn:aws:iam::123456789012:role/test-sender", DefaultFrom, &token, client)
	if err != nil {
		t.Fatal(err)
	}
	err = sender.Send(t.Context(), Message{ID: "test-message", To: "recipient@example.invalid", Subject: "Test email", Body: "Fixture message"})
	if err == nil || err.Error() != "mail: workload credentials unavailable" {
		t.Fatalf("credential exchange failure did not return a sanitized retryable error: %v", err)
	}
}

func TestSESRetriesOnlyWhatWasNeverSubmitted(t *testing.T) {
	for operation, unconfirmed := range map[string]bool{"dial": false, "read": true} {
		token := sesTestToken("fixture-projection")
		sender, err := newSES("eu-central-1", "arn:aws:iam::123456789012:role/test-sender", DefaultFrom, &token, sesHTTPClient(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Host, "sts.") {
				return sesResponse(http.StatusOK, "text/xml", `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>fixture-access-key</AccessKeyId><SecretAccessKey>fixture-signing-value</SecretAccessKey><SessionToken>fixture</SessionToken><Expiration>`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`), nil
			}
			return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: &net.OpError{Op: operation, Net: "tcp", Err: errors.New("fixture")}}
		}))
		if err != nil {
			t.Fatal(err)
		}
		err = sender.Send(t.Context(), Message{ID: "x", To: "recipient@example.invalid", Subject: "Test", Body: "Test\n"})
		if err == nil || errors.Is(err, ErrDeliveryUnconfirmed) != unconfirmed {
			t.Errorf("a failed %s became %v", operation, err)
		}
	}
}

func sesResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
