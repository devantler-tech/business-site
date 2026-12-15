package runtimeapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

type offerAgentTestTransport func(*http.Request) (*http.Response, error)

func (transport offerAgentTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func offerAgentTestProjection() offerAgentProjection {
	return offerAgentProjection{
		ClientSecret:      strings.Repeat("c", 48),
		AssignedRequest:   strings.Repeat("A", 26),
		UnassignedRequest: strings.Repeat("B", 26),
	}
}

func TestOfferAgentVerificationRequiresAssignedReadAndScopedRefusals(t *testing.T) {
	projection := offerAgentTestProjection()
	assigned := offerAgentAPI + "/offer-drafts/" + projection.AssignedRequest
	unassigned := offerAgentAPI + "/offer-drafts/" + projection.UnassignedRequest
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys := `{"keys":[{"kty":"RSA","kid":"fixture","alg":"RS256","e":"AQAB","n":"` +
		base64.RawURLEncoding.EncodeToString(key.N.Bytes()) + `"}]}`
	subject := customeridentity.DexSubject(offerAgentClientID, "")
	otherSubject := customeridentity.DexSubject("different-agent", "")
	access := signedOfferAgentTestToken(t, key, offerAgentIssuer, subject, []string{offerAgentClientID}, "access")
	id := signedOfferAgentTestToken(t, key, offerAgentIssuer, subject, []string{offerAgentClientID}, "identity")
	tokenBody := offerAgentTestTokenResponse(access, id)
	otherMachine := signedOfferAgentTestToken(t, key, offerAgentIssuer, otherSubject, []string{offerAgentClientID}, "other")
	otherIssuer := signedOfferAgentTestToken(t, key, "https://issuer.example.invalid", subject, []string{offerAgentClientID}, "other")
	otherAudience := signedOfferAgentTestToken(t, key, offerAgentIssuer, subject, []string{"different-agent"}, "other")
	extraAudience := signedOfferAgentTestToken(t, key, offerAgentIssuer, subject, []string{offerAgentClientID, "different-agent"}, "other")
	untrustedSignature := signedOfferAgentTestToken(t, otherKey, offerAgentIssuer, subject, []string{offerAgentClientID}, "other")
	brief := `{"requestId":"` + projection.AssignedRequest + `","revision":0}`
	for _, trial := range []struct {
		name        string
		replaceAt   int
		status      int
		kind        string
		body        string
		wantFailure string
	}{
		{name: "both tokens obey the policy", replaceAt: -1},
		{"broker redirect", 0, http.StatusTemporaryRedirect, "application/json", tokenBody, "broker token response"},
		{"refresh token", 0, http.StatusOK, "application/json",
			strings.TrimSuffix(tokenBody, "}") + `,"refresh_token":"private-value"}`, "broker token response"},
		{"invalid bearer", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(access, "private-value"), "broker token response"},
		{"different access token subject", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(otherMachine, id), "broker token response"},
		{"different ID token subject", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(access, otherMachine), "broker token response"},
		{"different issuer", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(access, otherIssuer), "broker token response"},
		{"different audience", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(access, otherAudience), "broker token response"},
		{"extra audience", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(extraAudience, id), "broker token response"},
		{"signature from a different key", 0, http.StatusOK, "application/json", offerAgentTestTokenResponse(access, untrustedSignature), "broker token response"},
		{"different request returned", 1, http.StatusOK, "application/json",
			strings.Replace(brief, projection.AssignedRequest, projection.UnassignedRequest, 1), "assigned request"},
		{"no revision", 1, http.StatusOK, "application/json", `{"requestId":"` + projection.AssignedRequest + `"}`, "assigned request"},
		{"ID token refused", 2, http.StatusUnauthorized, "application/json", `{"error":"private-value"}`, "assigned request"},
		{"response exceeds bound", 2, http.StatusOK, "application/json", strings.Repeat(" ", offerAgentBodyLimit+1) + brief, "assigned request"},
		{"other fixture returned", 3, http.StatusOK, "application/json", `{"brief":"private-value"}`, "out-of-scope read"},
		{"gateway 403 is not portal denial", 4, http.StatusForbidden, "text/html", "<h1>private-value</h1>", "out-of-scope read"},
		{"denial must not leak other fields", 5, http.StatusForbidden, "application/json",
			`{"error":"operators only","brief":"private-value"}`, "out-of-scope read"},
		{"draft write passed authorization", 7, http.StatusBadRequest, "application/json", `{"error":"invalid or conflicting action"}`, "draft write"},
		{"machine admitted to browser view", 8, http.StatusOK, "text/html", "<h1>private-value</h1>", "operator page"},
		{"anonymous read admitted", 9, http.StatusOK, "application/json", brief, "anonymous read"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			type step struct{ method, address, authorization string }
			steps := []step{
				{http.MethodPost, offerAgentTokenEndpoint, ""},
				{http.MethodGet, offerAgentPortal + assigned, "Bearer " + access},
				{http.MethodGet, offerAgentPortal + assigned, "Bearer " + id},
				{http.MethodGet, offerAgentPortal + unassigned, "Bearer " + access},
				{http.MethodGet, offerAgentPortal + offerAgentAPI + "/audit", "Bearer " + access},
				{http.MethodGet, offerAgentPortal + offerAgentAPI + "/workspaces", "Bearer " + access},
				{http.MethodGet, offerAgentPortal + offerAgentAPI + "/invitations", "Bearer " + access},
				{http.MethodPost, offerAgentPortal + assigned, "Bearer " + access},
				{http.MethodGet, offerAgentPortal + "/operator", "Bearer " + access},
				{http.MethodGet, offerAgentPortal + assigned, ""},
			}
			call, keyRequests := 0, 0
			transport := offerAgentTestTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() == offerAgentKeysEndpoint {
					if request.Method != http.MethodGet || request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
						t.Error("signing keys requested with credentials or the wrong method")
					}
					keyRequests++
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(keys)), Request: request}, nil
				}
				at := call
				call++
				if at >= len(steps) {
					t.Fatal("verifier issued an unexpected request")
				}
				expected := steps[at]
				if request.URL.String() != expected.address || request.Method != expected.method || request.Header.Get("Cookie") != "" {
					t.Fatalf("unexpected route, method or session on request %d", at)
				}
				if at == 0 {
					id, secret, ok := request.BasicAuth()
					if !ok || id != offerAgentClientID || secret != projection.ClientSecret ||
						request.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
						request.ParseForm() != nil || request.Form.Encode() != "grant_type=client_credentials&scope=openid" {
						t.Fatal("token request did not use the confined credential and openid scope")
					}
				} else if request.Header.Get("Authorization") != expected.authorization {
					t.Fatalf("verifier sent the wrong authentication on request %d", at)
				}
				if at == 7 {
					body, err := io.ReadAll(request.Body)
					if err != nil || string(body) != "{" {
						t.Fatal("the draft write refusal must use an invalid JSON document")
					}
				}
				code, kind, body := http.StatusForbidden, "application/json", `{"error":"operators only"}`
				switch at {
				case 0:
					code, body = http.StatusOK, tokenBody
				case 1, 2:
					code, body = http.StatusOK, brief
				case 8:
					kind, body = "text/html; charset=utf-8", "<h1>Sign in</h1>"
				case 9:
					code, body = http.StatusUnauthorized, `{"error":"sign in as an operator"}`
				}
				if at == trial.replaceAt {
					code, kind, body = trial.status, trial.kind, trial.body
				}
				return &http.Response{
					StatusCode: code,
					Header:     http.Header{"Content-Type": {kind}, "Cache-Control": {"no-store"}, "Location": {"https://example.invalid/"}},
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    request,
				}, nil
			})
			err := verifyOfferAgent(t.Context(), projection, transport)
			if trial.wantFailure == "" {
				if err != nil || call != len(steps) || keyRequests != 1 {
					t.Fatalf("incomplete verification (%d endpoint calls, %d key requests): %v", call, keyRequests, err)
				}
				return
			}
			if !errors.Is(err, ErrOfferAgentVerification) || !strings.Contains(err.Error(), trial.wantFailure) ||
				strings.Contains(err.Error(), "private-value") || call != trial.replaceAt+1 {
				t.Fatalf("unsafe or unexpected diagnostic after %d requests: %v", call, err)
			}
		})
	}
}

func offerAgentTestTokenResponse(access, id string) string {
	return `{"access_token":"` + access + `","id_token":"` + id + `","token_type":"Bearer"}`
}

func signedOfferAgentTestToken(t *testing.T, key *rsa.PrivateKey, issuer, subject string, audience []string, label string) string {
	t.Helper()
	claims, err := json.Marshal(map[string]any{
		"iss": issuer, "sub": subject, "aud": audience, "jti": label, "exp": time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	encoding := base64.RawURLEncoding
	payload := encoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture"}`)) + "." + encoding.EncodeToString(claims)
	hash := sha256.Sum256([]byte(payload))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return payload + "." + encoding.EncodeToString(signature)
}

func TestOfferAgentVerificationRejectsInvalidFixtureBeforeNetwork(t *testing.T) {
	projection := offerAgentTestProjection()
	for _, bad := range []offerAgentProjection{
		{AssignedRequest: projection.AssignedRequest, UnassignedRequest: projection.UnassignedRequest, ClientSecret: "private-value"},
		{AssignedRequest: projection.AssignedRequest, UnassignedRequest: projection.AssignedRequest, ClientSecret: projection.ClientSecret},
		{AssignedRequest: "../audit", UnassignedRequest: projection.UnassignedRequest, ClientSecret: projection.ClientSecret},
	} {
		err := verifyOfferAgent(t.Context(), bad, offerAgentTestTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid fixture contacted the network")
			return nil, nil
		}))
		if !errors.Is(err, ErrOfferAgentVerification) || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("invalid input got an unsafe or unexpected diagnostic: %v", err)
		}
	}
}

func TestOfferAgentPortalRejectsCachedProofAndHumanSession(t *testing.T) {
	for _, test := range []struct {
		name, cache, cookie string
		want                bool
	}{
		{"CSRF cookie is not a session", "no-store", "__Host-portal_csrf=fictional; Path=/; Secure", true},
		{"session cookie", "no-store", "__Host-portal_session=fictional; Path=/; Secure", false},
		{"cacheable response", "public, max-age=60", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: offerAgentTestTransport(func(*http.Request) (*http.Response, error) {
				headers := http.Header{"Content-Type": {"text/html"}, "Cache-Control": {test.cache}}
				if test.cookie != "" {
					headers.Set("Set-Cookie", test.cookie)
				}
				return &http.Response{StatusCode: http.StatusForbidden, Header: headers, Body: http.NoBody}, nil
			})}
			if got := checkOfferAgentPortal(t.Context(), client, http.MethodGet, "/operator",
				"access.part.signature", "", http.StatusForbidden, nil); got != test.want {
				t.Fatalf("operator page check = %t, want %t", got, test.want)
			}
		})
	}
}
