package zitadel

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// ErrNoGitHubAccount means that the customer has not linked a GitHub account.
var ErrNoGitHubAccount = errors.New("no GitHub account is linked")

// GitHubAccount returns the number of the GitHub account that is linked to this customer's
// sign-in. provider is the ID of the one GitHub sign-in in ZITADEL, so a link from another
// service never counts. The link's name is ignored: its owner can change it, and somebody
// else can take it afterwards. Two linked accounts are an error, because nothing says which
// of them the customer means.
func (c *Client) GitHubAccount(ctx context.Context, id, provider string) (int64, error) {
	if !identifier.MatchString(id) || !identifier.MatchString(provider) {
		return 0, ErrUnavailable
	}
	const limit = 100
	var found struct {
		Details struct {
			Total string `json:"totalResult"`
		} `json:"details"`
		Links []struct {
			Provider string `json:"idpId"`
			Account  string `json:"userId"`
		} `json:"result"`
	}
	query := map[string]any{"query": map[string]string{"limit": strconv.Itoa(limit)}}
	if _, err := c.call(ctx, http.MethodPost, "/v2/users/"+url.PathEscape(id)+"/links/_search", query, &found, nil); err != nil {
		return 0, err
	}
	// ZITADEL leaves the total out when it is 0.
	if total := found.Details.Total; len(found.Links) > limit || (total != strconv.Itoa(len(found.Links)) && (total != "" || len(found.Links) > 0)) {
		return 0, ErrUnavailable
	}
	var account int64
	for _, link := range found.Links {
		if link.Provider != provider {
			continue
		}
		number, err := strconv.ParseInt(link.Account, 10, 64)
		if err != nil || number <= 0 || account != 0 {
			return 0, ErrUnavailable
		}
		account = number
	}
	if account == 0 {
		return 0, ErrNoGitHubAccount
	}
	return account, nil
}
