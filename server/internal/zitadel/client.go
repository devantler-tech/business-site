// Package zitadel supplies the portal's organization-scoped customer directory.
package zitadel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// ErrUnavailable omits provider responses, credentials and customer details.
var ErrUnavailable = errors.New("customer directory is unavailable")

// Client is the customer organization's bounded ZITADEL client.
type Client struct {
	base, org string
	token     func() (string, error)
	http      *http.Client
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,200}$`)

// New constructs a client without reading a credential or contacting ZITADEL.
func New(base, org string, token func() (string, error), client *http.Client) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" || !identifier.MatchString(org) || token == nil {
		return nil, ErrUnavailable
	}
	if client == nil {
		client = http.DefaultClient
	}
	bounded := *client
	bounded.Timeout = 10 * time.Second
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{strings.TrimSuffix(base, "/"), org, token, &bounded}, nil
}

type user struct {
	ID      string    `json:"userId"`
	State   string    `json:"state"`
	Machine *struct{} `json:"machine"`
	Details struct {
		Owner     string    `json:"resourceOwner"`
		CreatedAt time.Time `json:"creationDate"`
	} `json:"details"`
	Human *struct {
		Profile struct {
			DisplayName       string `json:"displayName"`
			PreferredLanguage string `json:"preferredLanguage"`
		} `json:"profile"`
		Email struct {
			Address  string `json:"email"`
			Verified bool   `json:"isVerified"`
		} `json:"email"`
	} `json:"human"`
}

// call never follows redirects or returns a provider's diagnostic body. The
// projected credential is read for each call so rotation needs no process restart.
func (c *Client) call(ctx context.Context, method, path string, body, result any, allowed func() bool) (int, error) {
	return c.callBounded(ctx, method, path, body, result, allowed, 64<<10)
}

func (c *Client) callBounded(ctx context.Context, method, path string, body, result any, allowed func() bool, maxBytes int64) (int, error) {
	return c.exchange(ctx, method, path, body, result, allowed, maxBytes, nil)
}

func (c *Client) exchange(ctx context.Context, method, path string, body, result any, allowed func() bool, maxBytes int64, notFound any) (int, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, ErrUnavailable
	}
	token, err := c.token()
	if err != nil || token == "" || len(token) > 16384 || strings.ContainsAny(token, " \t\r\n") {
		return 0, ErrUnavailable
	}
	if ctx.Err() != nil || (allowed != nil && !allowed()) {
		return 0, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(encoded))
	if err != nil {
		return 0, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-zitadel-orgid", c.org)
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/zitadel.") {
		req.Header.Set("Connect-Protocol-Version", "1")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer func() {
		// The response is read-only and bounded; close cannot change its admission.
		_ = res.Body.Close()
	}()
	if res.StatusCode == http.StatusNotFound && notFound != nil {
		result = notFound
	} else if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes || json.Unmarshal(data, result) != nil {
		return res.StatusCode, ErrUnavailable
	}
	return res.StatusCode, nil
}

// find returns the account with this address, or an empty one if there is none.
func (c *Client) find(ctx context.Context, email string) (user, error) {
	query := map[string]any{"query": map[string]string{"limit": "2"}, "queries": []any{
		map[string]any{"organizationIdQuery": map[string]string{"organizationId": c.org}},
		map[string]any{"emailQuery": map[string]string{"emailAddress": email, "method": "TEXT_QUERY_METHOD_EQUALS_IGNORE_CASE"}},
	}}
	var found struct {
		Result []user `json:"result"`
	}
	if _, err := c.call(ctx, "POST", "/v2/users", query, &found, nil); err != nil {
		return user{}, err
	}
	if len(found.Result) == 0 {
		return user{}, nil
	}
	if len(found.Result) != 1 {
		return user{}, ErrUnavailable
	}
	u := found.Result[0]
	if !identifier.MatchString(u.ID) || u.Details.Owner != c.org || u.Human == nil || !strings.EqualFold(u.Human.Email.Address, email) {
		return user{}, ErrUnavailable
	}
	return u, nil
}

// findWritten finds the account by the address that can be delivered to, or by the same
// address with the domain as people write it, which older accounts can have.
func (c *Client) findWritten(ctx context.Context, address string) (user, error) {
	found, err := c.find(ctx, address)
	written := mail.ReadableAddress(address)
	if err != nil || written == address {
		return found, err
	}
	older, err := c.find(ctx, written)
	if err != nil || (found.ID != "" && older.ID != "" && found.ID != older.ID) {
		return user{}, ErrUnavailable
	}
	if found.ID == "" {
		return older, nil
	}
	return found, nil
}

// EnsureUser creates or reuses one human in the configured organization. It
// reports whether ZITADEL's native setup email was sent: a new account gets it, and
// so does an account whose owner has not chosen a password yet. That owner cannot
// sign in without the code in the email, which lasts 72 hours.
func (c *Client) EnsureUser(ctx context.Context, name, email string, allowed func() bool) (string, bool, error) {
	// ZITADEL sends its own email, so it gets the form of the address that can be delivered
	// to. The user name keeps the address as people write it, and both work to sign in.
	address, err := mail.DeliveryAddress(email)
	parts := strings.Fields(name)
	if allowed == nil || err != nil || len(email) > 254 || len(parts) < 2 || len(name) > 200 || strings.ContainsAny(name, "\r\n\x00") {
		return "", false, ErrUnavailable
	}
	existing, err := c.findWritten(ctx, address)
	if err != nil {
		return "", false, err
	}
	if existing.ID != "" {
		return c.reuse(ctx, existing, address, allowed)
	}
	body := map[string]any{"userName": email, "profile": map[string]string{"firstName": parts[0], "lastName": strings.Join(parts[1:], " "), "displayName": name}, "email": map[string]any{"email": address, "isEmailVerified": false}}
	var created struct {
		ID      string `json:"userId"`
		Details struct {
			Owner string `json:"resourceOwner"`
		} `json:"details"`
	}
	existing, err = c.create(ctx, "/management/v1/users/human", address, body, &created, allowed)
	if existing.ID != "" {
		return c.reuse(ctx, existing, address, allowed)
	}
	if err != nil || !identifier.MatchString(created.ID) || created.Details.Owner != c.org {
		return "", false, ErrUnavailable
	}
	return created.ID, true, nil
}

// create asks ZITADEL for a new account. When another request was first, it returns the account
// that then has the address.
func (c *Client) create(ctx context.Context, path, address string, body, created any, allowed func() bool) (user, error) {
	status, err := c.call(ctx, http.MethodPost, path, body, created, allowed)
	if status != http.StatusConflict {
		return user{}, err
	}
	existing, err := c.findWritten(ctx, address)
	if err != nil || existing.ID == "" {
		return user{}, ErrUnavailable
	}
	return existing, nil
}

// reuse sends the setup email again to an account that was never activated. ZITADEL
// changes the saved address when the request names another one.
func (c *Client) reuse(ctx context.Context, existing user, address string, allowed func() bool) (string, bool, error) {
	if existing.State != "USER_STATE_INITIAL" {
		return existing.ID, false, nil
	}
	body := map[string]string{}
	if !strings.EqualFold(existing.Human.Email.Address, address) {
		body["email"] = address
	}
	var sent map[string]json.RawMessage
	if _, err := c.call(ctx, http.MethodPost, "/management/v1/users/"+existing.ID+"/_resend_initialization", body, &sent, allowed); err != nil {
		return "", false, ErrUnavailable
	}
	return existing.ID, true, nil
}

func (c *Client) readUser(ctx context.Context, id string) (user, error) {
	if !identifier.MatchString(id) {
		return user{}, ErrUnavailable
	}
	var existing struct {
		User user `json:"user"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/v2/users/"+id, nil, &existing, nil); err != nil || existing.User.ID != id {
		return user{}, ErrUnavailable
	}
	return existing.User, nil
}

func (c *Client) readHuman(ctx context.Context, id string) (user, error) {
	existing, err := c.readUser(ctx, id)
	if err != nil || existing.Details.Owner != c.org || existing.Human == nil {
		return user{}, ErrUnavailable
	}
	return existing, nil
}

// VerifyUser confirms the exact customer account still exists in this organization.
func (c *Client) VerifyUser(ctx context.Context, id string) error {
	_, err := c.readHuman(ctx, id)
	return err
}

func (c *Client) state(ctx context.Context, id, action string, allowed func() bool) error {
	if allowed == nil {
		return ErrUnavailable
	}
	existing, err := c.readHuman(ctx, id)
	if err != nil {
		return err
	}
	state := existing.State
	if state != "USER_STATE_ACTIVE" && state != "USER_STATE_INACTIVE" {
		return ErrUnavailable
	}
	if (action == "deactivate" && state == "USER_STATE_INACTIVE") || (action == "reactivate" && state == "USER_STATE_ACTIVE") {
		return nil
	}
	var changed map[string]json.RawMessage
	_, err = c.call(ctx, "POST", "/management/v1/users/"+id+"/_"+action, struct{}{}, &changed, allowed)
	return err
}

// DeactivateUser disables a customer without deleting any data.
func (c *Client) DeactivateUser(ctx context.Context, id string, allowed func() bool) error {
	return c.state(ctx, id, "deactivate", allowed)
}

// ReactivateUser re-enables a previously disabled customer.
func (c *Client) ReactivateUser(ctx context.Context, id string, allowed func() bool) error {
	return c.state(ctx, id, "reactivate", allowed)
}
