package zitadel

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
)

// AccountRemover uses the guard's instance reader and a separate customer-only
// removal credential. It is installed only after the native restore gate.
type AccountRemover struct {
	guard     *GrantGuard
	remover   *Client
	targetID  string
	endpoint  string
	controlID string
}

// NewAccountRemover binds the check and removal to one provider and customer
// organization. The control is the existing removal service machine account
// in that organization, whose visibility must be proved with the same reader.
func NewAccountRemover(guard *GrantGuard, remover *Client, targetID, endpoint, controlID string) (*AccountRemover, error) {
	if guard == nil || guard.reader == nil || remover == nil || guard.reader == remover ||
		guard.reader.base != remover.base || guard.reader.org != remover.org ||
		!identifier.MatchString(targetID) || endpoint == "" || !identifier.MatchString(controlID) {
		return nil, ErrUnavailable
	}
	return &AccountRemover{guard: guard, remover: remover, targetID: targetID, endpoint: endpoint, controlID: controlID}, nil
}

// AuthorizeDeletion reads the original account's immutable provider identity.
func (r *AccountRemover) AuthorizeDeletion(ctx context.Context, id string) (customeridentity.DeletionTarget, error) {
	if id == r.controlID || !identifier.MatchString(id) || r.guard.VerifyRegistration(ctx, r.targetID, r.endpoint) != nil {
		return customeridentity.DeletionTarget{}, ErrUnavailable
	}
	account, possiblyAbsent, err := r.guard.reader.removalAccount(ctx, id)
	if err != nil || possiblyAbsent || !r.exactHuman(account, id) || !r.hasNoProviderRoles(ctx, id) {
		return customeridentity.DeletionTarget{}, ErrUnavailable
	}
	return customeridentity.DeletionTarget{UserID: id, Organization: account.Details.Owner, CreatedAt: account.Details.CreatedAt}, nil
}

// DeleteCustomerAccount confirms absence through the independent reader, including
// when a prior attempt completed the removal but could not confirm it.
func (r *AccountRemover) DeleteCustomerAccount(ctx context.Context, target customeridentity.DeletionTarget, warned string, allowed func() bool) error {
	if allowed == nil || !allowed() || target.Organization != r.remover.org || !identifier.MatchString(target.UserID) ||
		target.UserID == r.controlID || target.CreatedAt.IsZero() || r.guard.VerifyRegistration(ctx, r.targetID, r.endpoint) != nil {
		return ErrUnavailable
	}
	account, possiblyAbsent, err := r.guard.reader.removalAccount(ctx, target.UserID)
	if err != nil {
		return err
	}
	if possiblyAbsent {
		return r.verifyAccountAbsence(ctx, target.UserID, allowed)
	}
	if !r.exactHuman(account, target.UserID) || !account.Details.CreatedAt.Equal(target.CreatedAt) ||
		!r.hasNoProviderRoles(ctx, target.UserID) {
		return ErrUnavailable
	}
	// A pending request can outlive a change of address. Never remove a
	// still-present account on the strength of mail sent to the old one.
	if warned != "" {
		profile := profileFor(account)
		address, err := mail.DeliveryAddress(profile.Email)
		if err != nil || !profile.EmailVerified || address != warned {
			return ErrUnavailable
		}
	}
	var result struct {
		Details struct {
			Owner string `json:"resourceOwner"`
		} `json:"details"`
	}
	if _, err := r.remover.call(ctx, http.MethodDelete, "/v2/users/"+target.UserID, nil, &result, allowed); err != nil ||
		result.Details.Owner != target.Organization {
		return ErrUnavailable
	}
	if _, possiblyAbsent, err := r.guard.reader.removalAccount(ctx, target.UserID); err != nil || !possiblyAbsent {
		return ErrUnavailable
	}
	return r.verifyAccountAbsence(ctx, target.UserID, allowed)
}

func (c *Client) removalAccount(ctx context.Context, id string) (user, bool, error) {
	if !identifier.MatchString(id) {
		return user{}, false, ErrUnavailable
	}
	var payload struct {
		User user `json:"user"`
	}
	var missing struct {
		Code int `json:"code"`
	}
	status, err := c.exchange(ctx, http.MethodGet, "/v2/users/"+id, nil, &payload, nil, 64<<10, &missing)
	if err != nil {
		return user{}, false, err
	}
	// GetUser can return the same NotFound for a failed provider read. A
	// recognized reply only indicates that an independent search is needed.
	if status == http.StatusNotFound && missing.Code == 5 {
		return user{}, true, nil
	}
	if status != http.StatusOK || payload.User.ID != id {
		return user{}, false, ErrUnavailable
	}
	return payload.User, false, nil
}

func (r *AccountRemover) verifyAccountAbsence(ctx context.Context, id string, allowed func() bool) error {
	query := map[string]any{
		"query": map[string]string{"limit": "2"},
		"queries": []any{
			map[string]any{"inUserIdsQuery": map[string][]string{"userIds": {id, r.controlID}}},
		},
	}
	var response struct {
		Details struct {
			Total uint64 `json:"totalResult,string"`
		} `json:"details"`
		Result []user `json:"result"`
	}
	status, err := r.guard.reader.call(ctx, http.MethodPost, "/v2/users", query, &response, nil)
	if err != nil || status != http.StatusOK || response.Details.Total != 1 || len(response.Result) != 1 {
		return ErrUnavailable
	}
	// Require a visible same-organization control in that exact result set.
	// An empty result, for example after loss of read access, proves nothing.
	control := response.Result[0]
	if control.ID != r.controlID || control.Details.Owner != r.remover.org || control.State != "USER_STATE_ACTIVE" ||
		control.Machine == nil || control.Human != nil || !allowed() {
		return ErrUnavailable
	}
	return nil
}

func (r *AccountRemover) exactHuman(account user, id string) bool {
	return r.remover.exactHuman(account, id)
}

func (c *Client) exactHuman(account user, id string) bool {
	switch account.State {
	case "USER_STATE_ACTIVE", "USER_STATE_INACTIVE", "USER_STATE_LOCKED", "USER_STATE_INITIAL":
	default:
		return false
	}
	return account.ID == id && account.Details.Owner == c.org && account.Human != nil && account.Machine == nil &&
		!account.Details.CreatedAt.IsZero() && !account.Details.CreatedAt.After(time.Now())
}

func (r *AccountRemover) hasNoProviderRoles(ctx context.Context, id string) bool {
	return r.rolesAbsent(ctx, id, authorizationService+"ListAuthorizations", "inUserIds") &&
		r.rolesAbsent(ctx, id, permissionService+"ListAdministrators", "inUserIdsFilter")
}

func userRoleQuery(id, filter string) map[string]any {
	return map[string]any{
		"pagination": map[string]string{"limit": "2"},
		"filters":    []any{map[string]any{filter: map[string][]string{"ids": {id}}}},
	}
}

func (r *AccountRemover) rolesAbsent(ctx context.Context, id, path, filter string) bool {
	query := userRoleQuery(id, filter)
	var payload struct {
		Pagination *struct {
			Total uint64 `json:"totalResult,string"`
		} `json:"pagination"`
		Administrators []json.RawMessage `json:"administrators"`
		Authorizations []json.RawMessage `json:"authorizations"`
	}
	_, err := r.guard.reader.call(ctx, http.MethodPost, path, query, &payload, nil)
	return err == nil && payload.Pagination != nil && payload.Pagination.Total == 0 &&
		len(payload.Administrators) == 0 && len(payload.Authorizations) == 0
}
