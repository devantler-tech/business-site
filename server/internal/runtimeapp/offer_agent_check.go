package runtimeapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

const (
	offerAgentIssuer        = "https://login.devantler.tech"
	offerAgentTokenEndpoint = offerAgentIssuer + "/token"
	offerAgentKeysEndpoint  = offerAgentIssuer + "/keys"
	offerAgentPortal        = "https://portal.devantler.tech"
	offerAgentClientID      = "business-portal-agent"
	offerAgentAPI           = "/operator/api"
	offerAgentBodyLimit     = 64 * 1024
)

var (
	offerAgentRequestID = regexp.MustCompile(`^[A-Z2-7]{26}$`)
	offerAgentSecret    = regexp.MustCompile(`^[A-Za-z0-9]{48}$`)
	offerAgentJWT       = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)
)

// ErrOfferAgentVerification identifies a failure without disclosing any private inputs or responses.
var ErrOfferAgentVerification = errors.New("could not verify read-only offer agent access")

type offerAgentProjection struct {
	ClientSecret      string `json:"clientSecret"`
	AssignedRequest   string `json:"assignedRequest"`
	UnassignedRequest string `json:"unassignedRequest"`
}

// VerifyOfferAgent checks the deployed endpoint with the credential mounted only into this verifier.
// The two requests must be synthetic and belong to separate workspaces.
func VerifyOfferAgent(ctx context.Context, file string) error {
	var projection offerAgentProjection
	if !readPrivateJSONProjection(file, &projection) {
		return fmt.Errorf("%w: credential projection unavailable", ErrOfferAgentVerification)
	}
	// No ambient proxy may receive the credential or a bearer token. The check never follows redirects.
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	return verifyOfferAgent(ctx, projection, transport)
}

func verifyOfferAgent(ctx context.Context, projection offerAgentProjection, transport http.RoundTripper) error {
	if !offerAgentSecret.MatchString(projection.ClientSecret) ||
		!offerAgentRequestID.MatchString(projection.AssignedRequest) ||
		!offerAgentRequestID.MatchString(projection.UnassignedRequest) ||
		projection.AssignedRequest == projection.UnassignedRequest {
		return fmt.Errorf("%w: fixture input invalid", ErrOfferAgentVerification)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	access, id, ok := readOfferAgentTokens(ctx, client, projection.ClientSecret)
	if !ok {
		return fmt.Errorf("%w: broker token response unavailable or invalid", ErrOfferAgentVerification)
	}
	assigned := offerAgentAPI + "/offer-drafts/" + projection.AssignedRequest
	for _, bearer := range []string{access, id} {
		var draft struct {
			RequestID string `json:"requestId"`
			Revision  *int   `json:"revision"`
		}
		if !checkOfferAgentPortal(ctx, client, http.MethodGet, assigned, bearer, "", http.StatusOK, &draft) ||
			draft.RequestID != projection.AssignedRequest || draft.Revision == nil || *draft.Revision < 0 {
			return fmt.Errorf("%w: assigned request not verified", ErrOfferAgentVerification)
		}
	}
	for _, path := range []string{
		offerAgentAPI + "/offer-drafts/" + projection.UnassignedRequest,
		offerAgentAPI + "/audit",
		offerAgentAPI + "/workspaces",
		offerAgentAPI + "/invitations",
	} {
		if !checkOfferAgentPortal(ctx, client, http.MethodGet, path, access, "", http.StatusForbidden, nil) {
			return fmt.Errorf("%w: out-of-scope read refusal not verified", ErrOfferAgentVerification)
		}
	}
	// An invalid JSON document cannot create a draft if the grant is accidentally broadened.
	// A 400 would still fail this check, since authorization must refuse the action first.
	if !checkOfferAgentPortal(ctx, client, http.MethodPost, assigned, access, "{", http.StatusForbidden, nil) {
		return fmt.Errorf("%w: draft write refusal not verified", ErrOfferAgentVerification)
	}
	if !checkOfferAgentPortal(ctx, client, http.MethodGet, "/operator", access, "", http.StatusForbidden, nil) {
		return fmt.Errorf("%w: operator page refusal not verified", ErrOfferAgentVerification)
	}
	if !checkOfferAgentPortal(ctx, client, http.MethodGet, assigned, "", "", http.StatusUnauthorized, nil) {
		return fmt.Errorf("%w: anonymous read refusal not verified", ErrOfferAgentVerification)
	}
	return nil
}

func readOfferAgentTokens(ctx context.Context, client *http.Client, secret string) (string, string, bool) {
	form := url.Values{"grant_type": {"client_credentials"}, "scope": {"openid"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, offerAgentTokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", false
	}
	request.SetBasicAuth(offerAgentClientID, secret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = response.Body.Close() }() // No provider data is printed.
	var tokens struct {
		AccessToken  string `json:"access_token"`
		IDToken      string `json:"id_token"`
		TokenType    string `json:"token_type"`
		RefreshToken string `json:"refresh_token"`
	}
	if response.StatusCode != http.StatusOK || !readOfferAgentJSON(response.Body, &tokens) ||
		!strings.EqualFold(tokens.TokenType, "Bearer") || tokens.RefreshToken != "" ||
		!offerAgentJWT.MatchString(tokens.AccessToken) || !offerAgentJWT.MatchString(tokens.IDToken) {
		return "", "", false
	}
	// A successful portal read could belong to a different machine with the same grant.
	// Verify both proofs against the fixed Dex keys before sending either to the portal.
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, client), offerAgentKeysEndpoint)
	verifier := oidc.NewVerifier(offerAgentIssuer, keys, &oidc.Config{ClientID: offerAgentClientID})
	subject := customeridentity.DexSubject(offerAgentClientID, "")
	for _, bearer := range []string{tokens.AccessToken, tokens.IDToken} {
		proof, err := verifier.Verify(ctx, bearer)
		if err != nil || proof.Subject != subject || len(proof.Audience) != 1 {
			return "", "", false
		}
	}
	return tokens.AccessToken, tokens.IDToken, true
}

func checkOfferAgentPortal(ctx context.Context, client *http.Client, method, path, bearer, body string, status int, into any) bool {
	request, err := http.NewRequestWithContext(ctx, method, offerAgentPortal+path, strings.NewReader(body))
	if err != nil {
		return false
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }() // Response data never reaches diagnostics.
	if response.StatusCode != status || response.Header.Get("Cache-Control") != "no-store" {
		return false
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == "__Host-portal_session" {
			return false
		}
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if path == "/operator" {
		return err == nil && mediaType == "text/html"
	}
	if err != nil || mediaType != "application/json" {
		return false
	}
	if into != nil {
		return readOfferAgentJSON(response.Body, into)
	}
	// Require the portal's own refusal. A gateway 403 alone does not prove a grant was checked.
	problem := "operators only"
	if status == http.StatusUnauthorized {
		problem = "sign in as an operator"
	}
	var fields map[string]string
	return readOfferAgentJSON(response.Body, &fields) && len(fields) == 1 && fields["error"] == problem
}

func readOfferAgentJSON(reader io.Reader, into any) bool {
	body, err := io.ReadAll(io.LimitReader(reader, offerAgentBodyLimit+1))
	if err != nil {
		return false
	}
	defer clear(body)
	return len(body) <= offerAgentBodyLimit && json.Unmarshal(body, into) == nil
}
