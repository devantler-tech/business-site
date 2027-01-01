package repository

import (
	"context"
	"net/http"
	"slices"
	"strconv"
)

// Names returns what GitHub calls these repositories now, by their numbers. The names are only
// for showing them. GitHub puts them in the answer with the token, so nothing else is read, and
// the token itself is ended at once.
func (a *App) Names(ctx context.Context, installation, owner int64, repositories []int64) (names map[int64]string, err error) {
	if installation <= 0 || owner <= 0 || len(repositories) == 0 {
		return nil, StepInstallation
	}
	given, status, err := a.token(ctx, strconv.FormatInt(installation, 10), repositories, "metadata")
	if !credential(given.Token) {
		return nil, StepToken
	}
	defer func() {
		if !a.revoke(ctx, given.Token) {
			names, err = nil, StepRevoke
		}
	}()
	if err != nil || status != http.StatusCreated || !given.reads("metadata") {
		return nil, StepToken
	}
	names = map[int64]string{}
	for _, one := range given.Repositories {
		if one.Owner.ID != owner || !slices.Contains(repositories, one.ID) || !fullName.MatchString(one.FullName) {
			return nil, StepToken
		}
		names[one.ID] = one.FullName
	}
	return names, nil
}
