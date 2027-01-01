package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

const (
	pageSize = 100
	// maxPages bounds what one person's lists can cost. A longer list is refused, never cut off.
	maxPages = 20
	// maxListAnswer holds a full page: GitHub describes one repository in about 7 kB.
	maxListAnswer = 2 << 20
)

const (
	// StepPerson means that GitHub didn't confirm the person, or that it is another person.
	StepPerson StepError = "person"
	// StepRepositories means that the person's repositories can't be read completely.
	StepRepositories StepError = "repositories"
	// StepNotInstalled means that our App is on none of the accounts that the person can reach.
	StepNotInstalled StepError = "not installed"
)

// oauthCode is the shape of GitHub's one-time codes. Nothing else is sent on.
var oauthCode = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Choice is a repository that the person may connect. The names are only for showing it.
type Choice struct {
	Connection
	FullName string
	Private  bool
}

// SignIn holds what exchanges a person's one-time code: the address of GitHub's sign-in
// and the App's client secret.
type SignIn struct{ Origin, Secret string }

// Choices proves who came back from GitHub's install page, and returns the repositories of
// that installation which this person administers. person is the number of the GitHub account
// that is linked in the portal. The installation's number comes from the address the browser
// opened, where anybody can write another one, so it counts only once GitHub lists it for
// this person.
func (a *App) Choices(ctx context.Context, signIn SignIn, code string, person, number int64) ([]Choice, error) {
	if number <= 0 {
		return nil, StepInstallation
	}
	return a.confirmed(ctx, signIn, code, person, func(installations []installation) ([]installation, error) {
		for _, one := range installations {
			if one.ID == number {
				return []installation{one}, nil
			}
		}
		return nil, StepInstallation
	})
}

// AllChoices does the same for a person who comes back from GitHub's sign-in page, where no
// installation is named. It returns the repositories of every installation of our App that
// GitHub lists for this person.
func (a *App) AllChoices(ctx context.Context, signIn SignIn, code string, person int64) ([]Choice, error) {
	return a.confirmed(ctx, signIn, code, person, func(installations []installation) ([]installation, error) {
		if len(installations) == 0 {
			return nil, StepNotInstalled
		}
		return installations, nil
	})
}

func (a *App) confirmed(ctx context.Context, signIn SignIn, code string, person int64, pick func([]installation) ([]installation, error)) (choices []Choice, err error) {
	if !validOrigin(signIn.Origin) || !credential(signIn.Secret) {
		return nil, StepSetup
	}
	if person <= 0 || !oauthCode.MatchString(code) {
		return nil, StepPerson
	}
	token, usable := a.exchange(ctx, signIn, code)
	if !credential(token) {
		return nil, StepPerson
	}
	defer func() {
		if !a.endSignIn(ctx, signIn, token) {
			choices, err = nil, StepRevoke
		} else if err == nil && ctx.Err() != nil {
			choices, err = nil, StepRepositories
		}
	}()
	if !usable {
		return nil, StepPerson
	}
	var who account
	if status, err := a.call(ctx, http.MethodGet, "/user", "Bearer "+token, nil, &who); err != nil || status != http.StatusOK || who.ID != person {
		return nil, StepPerson
	}
	reachable, err := a.reachable(ctx, token)
	if err != nil {
		return nil, err
	}
	picked, err := pick(reachable)
	if err != nil {
		return nil, err
	}
	choices = []Choice{}
	for _, one := range picked {
		administered, err := a.administered(ctx, token, one)
		if err != nil {
			return nil, err
		}
		choices = append(choices, administered...)
	}
	return choices, nil
}

type authorization struct {
	Token string `json:"access_token"`
	Type  string `json:"token_type"`
}

func (g *authorization) keepToken(raw []byte) {
	*g = authorization{Token: received(raw, "access_token")}
}

// exchange waits for the answer also when the caller gives up, so that the authorization
// that GitHub just made can be ended.
func (a *App) exchange(ctx context.Context, signIn SignIn, code string) (token string, usable bool) {
	var answer authorization
	status, _ := a.send(context.WithoutCancel(ctx), http.MethodPost, signIn.Origin+"/login/oauth/access_token", "",
		map[string]string{"client_id": a.client, "client_secret": signIn.Secret, "code": code}, &answer, maxAnswer)
	// GitHub answers 200 also for a code that is wrong or used, and then sends no token.
	if status != http.StatusOK {
		return "", false
	}
	return answer.Token, answer.Type == "bearer"
}

// reachable lists the installations of this App that the person can reach, without paused ones.
func (a *App) reachable(ctx context.Context, token string) ([]installation, error) {
	var found []installation
	err := a.pages(ctx, token, "/user/installations", func(raw json.RawMessage) (int, error) {
		var page []installation
		if err := json.Unmarshal(raw, &page); err != nil {
			return 0, err
		}
		for _, one := range page {
			if one.ID > 0 && one.Client == a.client && one.Account.ID > 0 && absent(one.SuspendedAt) {
				found = append(found, one)
			}
		}
		return len(page), nil
	})
	if err != nil {
		return nil, StepInstallation
	}
	return found, nil
}

func (a *App) administered(ctx context.Context, token string, from installation) ([]Choice, error) {
	choices := []Choice{}
	path := "/user/installations/" + strconv.FormatInt(from.ID, 10) + "/repositories"
	err := a.pages(ctx, token, path, func(raw json.RawMessage) (int, error) {
		var page []struct {
			ID          int64           `json:"id"`
			FullName    string          `json:"full_name"`
			Private     bool            `json:"private"`
			Owner       account         `json:"owner"`
			Permissions map[string]bool `json:"permissions"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return 0, err
		}
		for _, one := range page {
			if one.ID <= 0 || one.Owner.ID != from.Account.ID || !fullName.MatchString(one.FullName) {
				return 0, StepRepositories
			}
			if one.Permissions["admin"] {
				choices = append(choices, Choice{Connection: Connection{Installation: from.ID, Owner: one.Owner.ID, ID: one.ID},
					FullName: one.FullName, Private: one.Private})
			}
		}
		return len(page), nil
	})
	if err != nil {
		return nil, StepRepositories
	}
	return choices, nil
}

// pages reads every page of a list. GitHub says how long the list is, and a list that ends
// early is an error, so nobody mistakes a part of it for the whole.
func (a *App) pages(ctx context.Context, token, path string, read func(json.RawMessage) (int, error)) error {
	seen := 0
	for page := 1; page <= maxPages; page++ {
		var answer struct {
			Total         *int            `json:"total_count"`
			Installations json.RawMessage `json:"installations"`
			Repositories  json.RawMessage `json:"repositories"`
		}
		query := url.Values{"per_page": {strconv.Itoa(pageSize)}, "page": {strconv.Itoa(page)}}
		status, err := a.send(ctx, http.MethodGet, a.origin+path+"?"+query.Encode(), "Bearer "+token, nil, &answer, maxListAnswer)
		if err != nil || status != http.StatusOK || answer.Total == nil {
			return StepRepositories
		}
		items := answer.Repositories
		if items == nil {
			items = answer.Installations
		}
		count, err := read(items)
		if err != nil {
			return err
		}
		if seen += count; seen >= *answer.Total {
			return nil
		}
	}
	return StepRepositories
}

// endSignIn ends the person's authorization for this one visit. GitHub answers 404 for
// one that no longer works. A refusal of the request confirms nothing.
func (a *App) endSignIn(ctx context.Context, signIn SignIn, token string) bool {
	return a.untilEnded(ctx, []int{http.StatusNoContent, http.StatusNotFound}, func(ctx context.Context) (int, error) {
		return a.call(ctx, http.MethodDelete, "/applications/"+a.client+"/token", basic(a.client, signIn.Secret),
			map[string]string{"access_token": token}, nil)
	})
}
