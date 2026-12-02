package zitadel

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

// AccountRemover uses the guard's instance reader and a separate customer-only
// removal credential. It is installed only after the native restore gate.
type AccountRemover struct {
	guard    *GrantGuard
	remover  *Client
	targetID string
	endpoint string
}

// NewAccountRemover binds the check and removal to one provider and customer organization.
func NewAccountRemover(guard *GrantGuard, remover *Client, targetID, endpoint string) (*AccountRemover, error) {
	if guard == nil || guard.reader == nil || remover == nil || guard.reader == remover ||
		guard.reader.base != remover.base || guard.reader.org != remover.org || !identifier.MatchString(targetID) || endpoint == "" {
		return nil, ErrUnavailable
	}
	return &AccountRemover{guard: guard, remover: remover, targetID: targetID, endpoint: endpoint}, nil
}

// AuthorizeDeletion reads the original account's immutable provider identity.
func (r *AccountRemover) AuthorizeDeletion(ctx context.Context, id string) (customeridentity.DeletionTarget, error) {
	if !identifier.MatchString(id) || r.guard.VerifyRegistration(ctx, r.targetID, r.endpoint) != nil {
		return customeridentity.DeletionTarget{}, ErrUnavailable
	}
	account, absent, err := r.guard.reader.removalAccount(ctx, id)
	if err != nil || absent || !r.exactHuman(account, id) || !r.hasNoProviderRoles(ctx, id) {
		return customeridentity.DeletionTarget{}, ErrUnavailable
	}
	return customeridentity.DeletionTarget{UserID: id, Organization: account.Details.Owner, CreatedAt: account.Details.CreatedAt}, nil
}

// DeleteCustomerAccount confirms absence through the independent reader, including
// when a prior attempt completed the removal but could not confirm it.
func (r *AccountRemover) DeleteCustomerAccount(ctx context.Context, target customeridentity.DeletionTarget, allowed func() bool) error {
	if allowed == nil || !allowed() || target.Organization != r.remover.org || !identifier.MatchString(target.UserID) ||
		target.CreatedAt.IsZero() || r.guard.VerifyRegistration(ctx, r.targetID, r.endpoint) != nil {
		return ErrUnavailable
	}
	account, absent, err := r.guard.reader.removalAccount(ctx, target.UserID)
	if err != nil {
		return err
	}
	if absent && allowed() {
		return nil
	}
	if !r.exactHuman(account, target.UserID) || !account.Details.CreatedAt.Equal(target.CreatedAt) ||
		!r.hasNoProviderRoles(ctx, target.UserID) {
		return ErrUnavailable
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
	if _, absent, err := r.guard.reader.removalAccount(ctx, target.UserID); err != nil || !absent {
		return ErrUnavailable
	}
	return nil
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
	// A gateway 404 or malformed reply cannot establish provider-side absence.
	if status == http.StatusNotFound && missing.Code == 5 {
		return user{}, true, nil
	}
	if status != http.StatusOK || payload.User.ID != id {
		return user{}, false, ErrUnavailable
	}
	return payload.User, false, nil
}

func (r *AccountRemover) exactHuman(account user, id string) bool {
	switch account.State {
	case "USER_STATE_ACTIVE", "USER_STATE_INACTIVE", "USER_STATE_LOCKED", "USER_STATE_INITIAL":
	default:
		return false
	}
	return account.ID == id && account.Details.Owner == r.remover.org && account.Human != nil && account.Machine == nil &&
		!account.Details.CreatedAt.IsZero() && !account.Details.CreatedAt.After(time.Now())
}

func (r *AccountRemover) hasNoProviderRoles(ctx context.Context, id string) bool {
	return r.rolesAbsent(ctx, id, authorizationService+"ListAuthorizations", "inUserIds") &&
		r.rolesAbsent(ctx, id, permissionService+"ListAdministrators", "inUserIdsFilter")
}

func (r *AccountRemover) rolesAbsent(ctx context.Context, id, path, filter string) bool {
	query := map[string]any{
		"pagination": map[string]string{"limit": "2"},
		"filters":    []any{map[string]any{filter: map[string][]string{"ids": {id}}}},
	}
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
