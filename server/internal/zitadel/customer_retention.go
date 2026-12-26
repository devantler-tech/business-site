package zitadel

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

// RetentionPage requires the total and the full lookahead on every read. Only
// account IDs cross the boundary, never names, email addresses or profile data.
func (c *Client) RetentionPage(ctx context.Context, offset uint64) ([]customeridentity.Account, uint64, error) {
	const limit = customeridentity.AccountPageSize + 1
	query := map[string]any{
		"query":         map[string]any{"offset": strconv.FormatUint(offset, 10), "limit": limit, "asc": true},
		"sortingColumn": "USER_FIELD_NAME_CREATION_DATE",
		"queries":       c.humanFilters(),
	}
	var result struct {
		Details struct {
			Total *uint64 `json:"totalResult,string"`
		} `json:"details"`
		Result []user `json:"result"`
	}
	status, err := c.callBounded(ctx, http.MethodPost, "/v2/users", query, &result, nil, 512<<10)
	total := result.Details.Total
	if err != nil || status != http.StatusOK || total == nil || *total < offset || uint64(len(result.Result)) != min(*total-offset, limit) {
		return nil, 0, ErrUnavailable
	}
	accounts := make([]customeridentity.Account, 0, len(result.Result))
	seen := map[string]bool{}
	for _, u := range result.Result {
		if !identifier.MatchString(u.ID) || seen[u.ID] || !c.exactHuman(u, u.ID) {
			return nil, 0, ErrUnavailable
		}
		seen[u.ID] = true
		if len(accounts) < customeridentity.AccountPageSize {
			accounts = append(accounts, customeridentity.Account{ID: u.ID})
		}
	}
	return accounts, *total, nil
}

// CheckRetentionVisibility requires a known same-organization machine in the
// same search API. Loss of directory visibility must not look like zero work.
func (c *Client) CheckRetentionVisibility(ctx context.Context, control string) error {
	if !identifier.MatchString(control) {
		return ErrUnavailable
	}
	query := map[string]any{
		"query":   map[string]string{"limit": "2"},
		"queries": []any{map[string]any{"inUserIdsQuery": map[string][]string{"userIds": {control}}}},
	}
	var result struct {
		Details struct {
			Total uint64 `json:"totalResult,string"`
		} `json:"details"`
		Result []user `json:"result"`
	}
	status, err := c.call(ctx, http.MethodPost, "/v2/users", query, &result, nil)
	if err != nil || status != http.StatusOK || result.Details.Total != 1 || len(result.Result) != 1 {
		return ErrUnavailable
	}
	u := result.Result[0]
	if u.ID != control || u.Details.Owner != c.org || u.State != "USER_STATE_ACTIVE" || u.Machine == nil || u.Human != nil {
		return ErrUnavailable
	}
	return nil
}

// NoProviderRoles distinguishes positive evidence of privilege from an incomplete read.
func (c *Client) NoProviderRoles(ctx context.Context, id string) (bool, error) {
	if !identifier.MatchString(id) {
		return false, ErrUnavailable
	}
	free, err := c.rolesAbsent(ctx, id, authorizationService+"ListAuthorizations", "inUserIds")
	if err != nil || !free {
		return false, err
	}
	return c.rolesAbsent(ctx, id, permissionService+"ListAdministrators", "inUserIdsFilter")
}

func (c *Client) rolesAbsent(ctx context.Context, id, path, filter string) (bool, error) {
	query := userRoleQuery(id, filter)
	var payload struct {
		Pagination *struct {
			Total *uint64 `json:"totalResult,string"`
		} `json:"pagination"`
		Administrators []json.RawMessage `json:"administrators"`
		Authorizations []json.RawMessage `json:"authorizations"`
	}
	status, err := c.call(ctx, http.MethodPost, path, query, &payload, nil)
	if err != nil || status != http.StatusOK || payload.Pagination == nil || payload.Pagination.Total == nil ||
		(*payload.Pagination.Total == 0 && len(payload.Administrators)+len(payload.Authorizations) != 0) {
		return false, ErrUnavailable
	}
	return *payload.Pagination.Total == 0, nil
}
