package repository

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// maxAnswer holds a full settings file in GitHub's text encoding and its description.
	maxAnswer = 64 << 10
	// revokeTime is kept apart from the caller's own time limit.
	revokeTime     = 10 * time.Second
	revokeAttempts = 2
)

var clientID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// App is our public GitHub App for customers' repositories. It isn't the App that our own
// repositories use, and it shares no key with it.
type App struct {
	client string
	key    *rsa.PrivateKey
	origin string
	http   *http.Client
	now    func() time.Time
}

// New returns the App with this client ID and private key. origin is GitHub's API.
func New(origin, client string, privateKey []byte, transport http.RoundTripper) (*App, error) {
	address, err := url.Parse(origin)
	if err != nil || address.Host == "" || address.User != nil || address.Path != "" || address.RawQuery != "" || address.Fragment != "" ||
		(address.Scheme != "https" && address.Hostname() != "127.0.0.1") || !clientID.MatchString(client) {
		return nil, StepSetup
	}
	key := parseKey(privateKey)
	if key == nil {
		return nil, StepSetup
	}
	return &App{client: client, key: key, origin: origin, now: time.Now, http: &http.Client{
		Transport: transport, Timeout: 30 * time.Second,
		// A new address may be somebody else's repository, so the token never follows one.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func parseKey(raw []byte) *rsa.PrivateKey {
	block, rest := pem.Decode(raw)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key
	}
	parsed, _ := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, _ := parsed.(*rsa.PrivateKey)
	return key
}

// proof is the App's own identity for one call. GitHub accepts at most ten minutes and asks
// for a start one minute back, for clocks that differ.
func (a *App) proof() (string, error) {
	now := a.now()
	claims, err := json.Marshal(map[string]any{"iss": a.client, "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(5 * time.Minute).Unix()})
	if err != nil {
		return "", err
	}
	signed := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (a *App) asApp(ctx context.Context, method, path string, body, answer any) (int, error) {
	proof, err := a.proof()
	if err != nil {
		return 0, err
	}
	return a.call(ctx, method, path, "Bearer "+proof, body, answer)
}

func (a *App) call(ctx context.Context, method, path, authorization string, body, answer any) (int, error) {
	var content io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		content = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.origin+path, content)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", authorization)
	res, err := a.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }() // The bounded body is already read or refused.
	if answer == nil || res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err == nil && len(raw) > maxAnswer {
		err = io.ErrShortBuffer
	}
	if err == nil {
		err = json.Unmarshal(raw, answer)
	}
	if issued, ok := answer.(interface{ keepToken(raw []byte) }); ok && err != nil {
		issued.keepToken(raw)
	}
	return res.StatusCode, err
}

// received finds a text field in an answer that broke off or was too long. A token in it
// already works, so it has to be known to be ended. The rest of such an answer is never used.
func received(raw []byte, field string) string {
	fields := json.NewDecoder(bytes.NewReader(raw))
	if start, err := fields.Token(); err != nil || start != json.Delim('{') {
		return ""
	}
	for fields.More() {
		name, err := fields.Token()
		var value json.RawMessage
		if err != nil || fields.Decode(&value) != nil {
			return ""
		}
		if name == field {
			var text string
			_ = json.Unmarshal(value, &text) // Another kind of value is no token.
			return text
		}
	}
	return ""
}

// revoke ends the token, also when the caller has already given up. GitHub answers 401 for a
// token that no longer works.
func (a *App) revoke(ctx context.Context, token string) bool {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), revokeTime)
	defer stop()
	for range revokeAttempts {
		status, err := a.call(ctx, http.MethodDelete, "/installation/token", "Bearer "+token, nil, nil)
		if err == nil && (status == http.StatusNoContent || status == http.StatusUnauthorized) {
			return true
		}
	}
	return false
}

// credential reports whether the text can be sent as a token at all.
func credential(token string) bool {
	return token != "" && len(token) <= 4<<10 && !strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' })
}
