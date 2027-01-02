package identity

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

const (
	workerFixtureBroker   = "https://broker.example.invalid"
	workerFixtureBrowser  = "portal-browser"
	workerFixtureAudience = "portal-worker"
)

type workerPolicyFixture struct {
	entry   workerPolicyEntry
	private ed25519.PrivateKey
}

func newWorkerPolicyFixture(t *testing.T, subject string, grants ...string) workerPolicyFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return workerPolicyFixture{
		entry: workerPolicyEntry{
			Issuer: "https://workers.example.invalid", Audience: workerFixtureAudience, Subject: subject,
			PublicKey: workerFixturePEM(t, public), Grants: append([]string{}, grants...),
		},
		private: private,
	}
}

func workerFixturePEM(t *testing.T, public any) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func workerFixtureJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (fixture workerPolicyFixture) policy(t *testing.T) string {
	t.Helper()
	return workerFixtureJSON(t, []workerPolicyEntry{fixture.entry})
}

func (fixture workerPolicyFixture) token(t *testing.T, extra map[string]any) string {
	t.Helper()
	return fixture.tokenWithAlgorithm(t, "EdDSA", extra)
}

func (fixture workerPolicyFixture) tokenWithAlgorithm(t *testing.T, algorithm string, extra map[string]any) string {
	t.Helper()
	now := time.Now().Unix()
	claims := map[string]any{
		"iss": fixture.entry.Issuer, "sub": fixture.entry.Subject, "aud": fixture.entry.Audience,
		"iat": now - 60, "exp": now + 240,
	}
	for name, value := range extra {
		claims[name] = value
	}
	encode := base64.RawURLEncoding.EncodeToString
	header := workerFixtureJSON(t, map[string]string{"typ": "JWT", "alg": algorithm})
	signed := encode([]byte(header)) + "." + encode([]byte(workerFixtureJSON(t, claims)))
	return signed + "." + encode(ed25519.Sign(fixture.private, []byte(signed)))
}

func TestOperatorWorkerPolicyRejectsAmbiguousOrForeignConfiguration(t *testing.T) {
	fixture := newWorkerPolicyFixture(t, "worker-one", workerClaimAction)
	raw := fixture.policy(t)
	if err := ValidateWorkers(workerFixtureBroker, workerFixtureBrowser, raw); err != nil {
		t.Fatal("valid policy was refused", err)
	}
	for _, raw := range []string{"", "[]"} {
		if access, err := parseWorkers(workerFixtureBroker, workerFixtureBrowser, raw); access != nil || err != nil {
			t.Fatal("absent policy did not stay closed", err)
		}
	}
	duplicate := fixture.entry
	duplicate.Audience = "another-worker-audience"
	reusedKey := fixture.entry
	reusedKey.Subject = "worker-two"
	escapedIssuer := `"\u0069` + strings.TrimPrefix("issuer", "i") + `":`
	for name, raw := range map[string]string{
		"null":                   "null",
		"object":                 "{}",
		"null-entry":             "[null]",
		"trailing-value":         raw + " []",
		"unknown-property":       strings.Replace(raw, `"issuer":`, `"role":"operator","issuer":`, 1),
		"duplicate-property":     strings.Replace(raw, `"issuer":`, `"issuer":"another-worker","issuer":`, 1),
		"duplicate-escaped-name": strings.Replace(raw, `"issuer":`, escapedIssuer+`"another-worker","issuer":`, 1),
		"duplicate-registration": workerFixtureJSON(t, []workerPolicyEntry{fixture.entry, duplicate}),
		"duplicate-public-key":   workerFixtureJSON(t, []workerPolicyEntry{fixture.entry, reusedKey}),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateWorkers(workerFixtureBroker, workerFixtureBrowser, raw); err != ErrDenied {
				t.Fatal("invalid policy accepted", err)
			}
		})
	}
	otherKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(fixture.private)
	if err != nil {
		t.Fatal(err)
	}
	privatePEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))
	for _, test := range []struct {
		name, field string
		value       any
	}{
		{"broker-issuer", "issuer", workerFixtureBroker},
		{"empty-issuer", "issuer", ""},
		{"browser-audience", "audience", workerFixtureBrowser},
		{"empty-audience", "audience", ""},
		{"invalid-subject", "subject", "worker\x00one"},
		{"empty-subject", "subject", ""},
		{"null-grants", "grants", nil},
		{"wildcard-grant", "grants", []string{"work.*"}},
		{"operator-grant", "grants", []string{"invitations.list"}},
		{"duplicate-grant", "grants", []string{workerClaimAction, workerClaimAction}},
		{"private-key", "public_key", privatePEM},
		{"private-key-before-public", "public_key", privatePEM + fixture.entry.PublicKey},
		{"non-ed25519-key", "public_key", workerFixturePEM(t, otherKey.PublicKey())},
		{"multiple-keys", "public_key", fixture.entry.PublicKey + fixture.entry.PublicKey},
		{"extra-pem-text", "public_key", fixture.entry.PublicKey + "extra"},
	} {
		t.Run(test.name, func(t *testing.T) {
			entry := map[string]any{}
			if err := json.Unmarshal([]byte(workerFixtureJSON(t, fixture.entry)), &entry); err != nil {
				t.Fatal(err)
			}
			entry[test.field] = test.value
			if err := ValidateWorkers(workerFixtureBroker, workerFixtureBrowser, workerFixtureJSON(t, []any{entry})); err != ErrDenied {
				t.Fatal("invalid policy value accepted", err)
			}
			delete(entry, test.field)
			if err := ValidateWorkers(workerFixtureBroker, workerFixtureBrowser, workerFixtureJSON(t, []any{entry})); err != ErrDenied {
				t.Fatal("missing policy property accepted", err)
			}
		})
	}
}

func TestOperatorWorkerTokenBindsKeyIdentityAndLifetime(t *testing.T) {
	fixture := newWorkerPolicyFixture(t, "worker-one", workerClaimAction)
	other := newWorkerPolicyFixture(t, "worker-two", workerCurrentAction)
	access, err := parseWorkers(workerFixtureBroker, workerFixtureBrowser, workerFixtureJSON(t, []workerPolicyEntry{fixture.entry, other.entry}))
	if err != nil {
		t.Fatal(err)
	}
	for _, worker := range []workerPolicyFixture{fixture, other} {
		p, err := access.verify(t.Context(), worker.token(t, nil))
		if err != nil || p.issuer != worker.entry.Issuer || p.subject != worker.entry.Subject || p.audience != worker.entry.Audience || !time.Now().Before(p.expires) {
			t.Fatal("valid bounded token failed registration binding", err)
		}
	}
	now := time.Now().Unix()
	for name, claims := range map[string]map[string]any{
		"broker-issuer":      {"iss": workerFixtureBroker},
		"different-issuer":   {"iss": fixture.entry.Issuer + "/"},
		"browser-audience":   {"aud": workerFixtureBrowser},
		"agent-audience":     {"aud": fixtureAgentAudience},
		"multiple-audiences": {"aud": []string{fixture.entry.Audience, workerFixtureBrowser}},
		"wrong-subject":      {"sub": "unknown-worker"},
		"other-registration": {"sub": other.entry.Subject},
		"browser-nonce":      {"nonce": "browser-attempt"},
		"authorized-party":   {"azp": fixtureAgentAudience},
		"future-not-before":  {"nbf": now + 60},
		"future-issued-at":   {"iat": now + 60},
		"missing-issued-at":  {"iat": nil},
		"expired":            {"iat": now - 60, "exp": now - 1},
		"over-five-minutes":  {"iat": now - 60, "exp": now + 241},
		"fractional-expiry":  {"iat": now - 60, "exp": float64(now) + 240.5},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := access.verify(t.Context(), fixture.token(t, claims)); err != ErrDenied {
				t.Fatal("invalid token was verified", err)
			}
		})
	}
	for _, raw := range []string{
		other.token(t, map[string]any{"sub": fixture.entry.Subject}),
		fixture.tokenWithAlgorithm(t, "RS256", nil), "", "bad-token", strings.Repeat("a", 16385),
	} {
		if _, err := access.verify(t.Context(), raw); err != ErrDenied {
			t.Fatal("invalid signature, algorithm or encoding was accepted", err)
		}
	}
}

func TestOperatorWorkerGrantsAreExplicitAndRechecked(t *testing.T) {
	workerActions := []string{workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction, workerMaterialsAction, workerPictureAction}
	for _, grants := range [][]string{nil, {workerClaimAction}, {workerCurrentAction}, {workerRenewAction}, {workerReleaseAction}, {workerMaterialsAction}, {workerPictureAction}} {
		fixture := newWorkerPolicyFixture(t, "worker-one", grants...)
		access, err := parseWorkers(workerFixtureBroker, workerFixtureBrowser, fixture.policy(t))
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		raw := fixture.token(t, map[string]any{"grants": workerActions, "role": "operator"})
		p, err := access.verify(ctx, raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range workerActions {
			want := len(grants) == 1 && grants[0] == action
			if access.allowed(ctx, p, action) != want {
				t.Fatalf("grants %v authorized %q incorrectly", grants, action)
			}
		}
		if access.allowed(ctx, p, "openapi.read") || access.allowed(ctx, p, "work.eligibility.list") {
			t.Fatal("worker borrowed administrative access")
		}
		if len(grants) == 0 {
			continue
		}
		action := grants[0]
		var removed *workerAccess
		if _, err := removed.verify(ctx, raw); err != ErrDenied || removed.allowed(ctx, p, action) {
			t.Fatal("removed policy retained access")
		}
		fixture.entry.Grants = []string{}
		updated, err := parseWorkers(workerFixtureBroker, workerFixtureBrowser, fixture.policy(t))
		if err != nil || updated.allowed(ctx, p, action) {
			t.Fatal("revoked grant retained access", err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := access.verify(canceled, raw); err != ErrDenied || access.allowed(canceled, p, action) {
			t.Fatal("canceled request retained access")
		}
		p.expires = time.Now()
		if access.allowed(ctx, p, action) {
			t.Fatal("expired principal retained access")
		}
	}
}
