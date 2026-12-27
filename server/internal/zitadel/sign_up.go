package zitadel

// cspell:words loginname

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// SignUpUser finds or creates the account of a person who has proved that the address is
// theirs, so ZITADEL sends no email about it. It reports whether the account is open: one
// that still waits for its setup email, or was deactivated, is not.
func (c *Client) SignUpUser(ctx context.Context, first, last, email, lang string, allowed func() bool) (string, bool, error) {
	address, err := mail.DeliveryAddress(email)
	if allowed == nil || err != nil || len(email) > 254 || strings.TrimSpace(first) == "" || strings.TrimSpace(last) == "" ||
		strings.ContainsAny(first+last, "\r\n\x00") {
		return "", false, ErrUnavailable
	}
	existing, err := c.findWritten(ctx, address)
	if err != nil || existing.ID != "" {
		return existing.ID, existing.open(), err
	}
	// The grant guard refuses an ID that is chosen here, so ZITADEL chooses it.
	body := map[string]any{"organizationId": c.org, "username": email, "human": map[string]any{
		"profile": map[string]string{"givenName": first, "familyName": last, "displayName": first + " " + last, "preferredLanguage": lang},
		"email":   map[string]any{"email": address, "isVerified": true},
	}}
	var created struct {
		ID string `json:"id"`
	}
	status, err := c.call(ctx, http.MethodPost, "/v2/users/new", body, &created, allowed)
	if status == http.StatusConflict {
		if existing, err = c.findWritten(ctx, address); err != nil || existing.ID == "" {
			return "", false, ErrUnavailable
		}
		return existing.ID, existing.open(), nil
	}
	if err != nil || !identifier.MatchString(created.ID) {
		return "", false, ErrUnavailable
	}
	return created.ID, true, nil
}

func (u user) open() bool { return u.State == "USER_STATE_ACTIVE" }

// PasswordPage returns the page where the owner of an account chooses the first password.
// Each call ends the page before it. It returns "" when there already is a way to sign in.
func (c *Client) PasswordPage(ctx context.Context, id, email string, allowed func() bool) (string, error) {
	if allowed == nil || !identifier.MatchString(id) {
		return "", ErrUnavailable
	}
	var made struct {
		Code string `json:"inviteCode"`
	}
	status, err := c.call(ctx, http.MethodPost, "/v2/users/"+id+"/invite_code", map[string]any{"returnCode": struct{}{}}, &made, allowed)
	if status == http.StatusBadRequest {
		return "", nil // ZITADEL makes no code for an account that has a password.
	}
	if err != nil || made.Code == "" {
		return "", ErrUnavailable
	}
	query := url.Values{"userID": {id}, "loginname": {email}, "code": {made.Code}, "orgID": {c.org}}
	return c.base + "/ui/login/user/invite?" + query.Encode(), nil
}
