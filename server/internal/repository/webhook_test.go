package repository

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	webhookFixtureKey      = "installation-webhook-fixture-key"
	webhookFixtureDelivery = "09361a39-7c1b-4371-907a-56c09b00e17b"
	webhookCreatedBody     = `{"action":"created","installation":{"id":17}}`
	webhookBodyCanary      = "fictional-webhook-private-detail"
)

func signedWebhookFixture(event string, payload []byte, key string) http.Header {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(payload)
	headers := make(http.Header)
	headers.Set("X-GitHub-Event", event)
	headers.Set("X-GitHub-Delivery", webhookFixtureDelivery)
	headers.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return headers
}

func TestInstallationWebhookAcceptsGitHubSignatureExample(t *testing.T) {
	// This fixed vector comes from GitHub's webhook validation documentation.
	headers := make(http.Header)
	headers.Set("X-GitHub-Event", "ping")
	headers.Set("X-GitHub-Delivery", webhookFixtureDelivery)
	headers.Set("X-Hub-Signature-256", "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17")
	got, err := ReadInstallationWebhook(strings.NewReader("Hello, World!"), headers, []byte("It's a Secret to Everybody"))
	if err != nil || !reflect.DeepEqual(got, InstallationWebhook{DeliveryID: webhookFixtureDelivery}) {
		t.Fatal("the reader did not accept GitHub's published signature vector")
	}
}

func TestInstallationWebhookEffects(t *testing.T) {
	for _, tc := range []struct {
		name, event, body string
		want              InstallationWebhook
	}{
		{"created requires a live recheck", "installation", webhookCreatedBody, InstallationWebhook{RecheckInstallationID: 17}},
		{"unsuspended requires a live recheck", "installation", `{"action":"unsuspend","installation":{"id":17}}`, InstallationWebhook{RecheckInstallationID: 17}},
		{"added requires a live recheck", "installation_repositories", `{"action":"added","installation":{"id":17},"repositories_added":[{"id":31}],"repositories_removed":[]}`, InstallationWebhook{RecheckInstallationID: 17}},
		{"suspended revokes the installation", "installation", `{"action":"suspend","installation":{"id":17}}`, InstallationWebhook{RevokedInstallationID: 17}},
		{"deleted revokes the installation", "installation", `{"action":"deleted","installation":{"id":17}}`, InstallationWebhook{RevokedInstallationID: 17}},
		{"removed revokes only the listed repositories", "installation_repositories", `{"action":"removed","installation":{"id":17},"repositories_added":[],"repositories_removed":[{"id":31},{"id":32}]}`, InstallationWebhook{
			RevokedRepositories: []RepositoryAccess{{InstallationID: 17, RepositoryID: 31}, {InstallationID: 17, RepositoryID: 32}},
		}},
		{"empty removal revokes the installation pending a recheck", "installation_repositories", `{"action":"removed","installation":{"id":17},"repositories_added":[],"repositories_removed":[]}`, InstallationWebhook{
			RevokedInstallationID: 17, RecheckInstallationID: 17,
		}},
		{"deleted repository revokes all its bindings without an installation", "repository", `{"action":"deleted","repository":{"id":31,"owner":{"id":42}}}`, InstallationWebhook{
			RevokedRepositories: []RepositoryAccess{{RepositoryID: 31}},
		}},
		{"deleted repository is not narrowed by an installation", "repository", `{"action":"deleted","installation":{"id":17},"repository":{"id":31}}`, InstallationWebhook{
			RevokedRepositories: []RepositoryAccess{{RepositoryID: 31}},
		}},
		{"transferred repository revokes only the prior owner's bindings", "repository", `{"action":"transferred","repository":{"id":31,"owner":{"id":42}},"changes":{"owner":{"from":{"user":{"id":43}}}}}`, InstallationWebhook{
			RevokedRepositories: []RepositoryAccess{{RepositoryID: 31, PreviousOwnerID: 43}},
		}},
		{"transferred repository revokes all bindings with no prior owner", "repository", `{"action":"transferred","repository":{"id":31,"owner":{"id":42}},"changes":{"owner":{"from":{}}}}`, InstallationWebhook{
			RevokedRepositories: []RepositoryAccess{{RepositoryID: 31}},
		}},
		{"unknown event with a known action has no effects", "issues", `{"action":"deleted","installation":{"id":17},"repository":{"id":31}}`, InstallationWebhook{}},
		{"event names are case-sensitive", "Installation", `{"action":"deleted","installation":{"id":17}}`, InstallationWebhook{}},
		{"unknown action on a known event has no effects", "repository", `{"action":"renamed","installation":{"id":17},"repository":{"id":31}}`, InstallationWebhook{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			headers := signedWebhookFixture(tc.event, body, webhookFixtureKey)
			got, err := ReadInstallationWebhook(bytes.NewReader(body), headers, []byte(webhookFixtureKey))
			if err != nil {
				t.Fatal("valid signed delivery was refused")
			}
			want := tc.want
			want.DeliveryID = webhookFixtureDelivery
			if !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected webhook effects: got %#v, want %#v", got, want)
			}
		})
	}
}

func TestInstallationWebhookPreservesEachDeliveryID(t *testing.T) {
	body := []byte(webhookCreatedBody)
	headers := signedWebhookFixture("installation", body, webhookFixtureKey)
	for _, delivery := range []string{webhookFixtureDelivery, strings.ToUpper(webhookFixtureDelivery), "40237383-b327-4046-bb91-f9c112729673"} {
		headers.Set("X-GitHub-Delivery", delivery)
		got, err := ReadInstallationWebhook(bytes.NewReader(body), headers, []byte(webhookFixtureKey))
		want := InstallationWebhook{DeliveryID: strings.ToLower(delivery), RecheckInstallationID: 17}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("the reader did not preserve the delivery ID and recheck effect")
		}
	}
	for _, delivery := range []string{"", webhookBodyCanary} {
		headers.Set("X-GitHub-Delivery", delivery)
		requireRejectedWebhook(t, body, headers)
	}
}

func requireRejectedWebhook(t *testing.T, body []byte, headers http.Header) {
	t.Helper()
	got, err := ReadInstallationWebhook(bytes.NewReader(body), headers, []byte(webhookFixtureKey))
	if err == nil || !reflect.DeepEqual(got, InstallationWebhook{}) {
		t.Fatal("a refused delivery must return an error and no effects")
	}
	for _, private := range []string{webhookBodyCanary, webhookFixtureKey, headers.Get("X-GitHub-Delivery"), headers.Get("X-Hub-Signature-256"), headers.Get("X-Hub-Signature")} {
		if private != "" && strings.Contains(err.Error(), private) {
			t.Fatal("a webhook error exposed private fixture data")
		}
	}
}

func TestInstallationWebhookRefusesInvalidSignaturesAndOversizedBodies(t *testing.T) {
	body := []byte(webhookCreatedBody)
	signed := signedWebhookFixture("installation", body, webhookFixtureKey)
	t.Run("changed bytes", func(t *testing.T) {
		// The presentation changes, but JSON still describes the same event.
		requireRejectedWebhook(t, append(bytes.Clone(body), '\n'), signed)
	})
	t.Run("wrong key", func(t *testing.T) {
		requireRejectedWebhook(t, body, signedWebhookFixture("installation", body, "different-fixture-key"))
	})
	t.Run("missing signature", func(t *testing.T) {
		headers := signed.Clone()
		headers.Del("X-Hub-Signature-256")
		requireRejectedWebhook(t, body, headers)
	})
	t.Run("legacy signature", func(t *testing.T) {
		headers := signed.Clone()
		headers.Del("X-Hub-Signature-256")
		// This is the legacy signature of webhookCreatedBody using webhookFixtureKey.
		headers.Set("X-Hub-Signature", "sha1=60aefc05bb2a482ac4702356b84e0ed41fad674b")
		requireRejectedWebhook(t, body, headers)
	})
	t.Run("duplicate signature", func(t *testing.T) {
		headers := signed.Clone()
		headers.Add("X-Hub-Signature-256", signed.Get("X-Hub-Signature-256"))
		requireRejectedWebhook(t, body, headers)
	})
	t.Run("oversized signed JSON", func(t *testing.T) {
		oversized := bytes.Repeat([]byte{' '}, maxInstallationWebhookBytes+1)
		copy(oversized, body)
		requireRejectedWebhook(t, oversized, signedWebhookFixture("installation", oversized, webhookFixtureKey))
	})
}

func TestInstallationWebhookRefusesMalformedApplicablePayloads(t *testing.T) {
	for _, tc := range []struct{ name, event, body string }{
		{"malformed JSON", "installation", `{"action":"suspend","installation":` + webhookBodyCanary + `}`},
		{"installation ID has the wrong type", "installation", `{"action":"suspend","installation":{"id":"` + webhookBodyCanary + `"}}`},
		{"removed repository ID is missing", "installation_repositories", `{"action":"removed","installation":{"id":17},"repositories_added":[],"repositories_removed":[{"id":31},{"name":"` + webhookBodyCanary + `"}]}`},
		{"transferred repository has no ID", "repository", `{"action":"transferred","repository":{},"changes":{"owner":{"from":{"user":{"id":43}}}}}`},
		{"transferred repository has no owner change", "repository", `{"action":"transferred","repository":{"id":31}}`},
		{"deleted repository has no ID", "repository", `{"action":"deleted","installation":{"id":17},"repository":{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			requireRejectedWebhook(t, body, signedWebhookFixture(tc.event, body, webhookFixtureKey))
		})
	}
}
