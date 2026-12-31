package repository

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"testing"
)

func namesGitHub(t *testing.T) (*github, *App) {
	t.Helper()
	g, app := newGitHub(t)
	g.grant["permissions"] = map[string]string{"metadata": "read"}
	return g, app
}

func TestNamesReadsNothingElse(t *testing.T) {
	g, app := namesGitHub(t)
	names, err := app.Names(t.Context(), 7, 42, []int64{99})
	if err != nil || !maps.Equal(names, map[int64]string{99: "made-up/shop"}) {
		t.Fatalf("got %v, %v", names, err)
	}
	if got := fmt.Sprint(g.asked); got != "map[permissions:map[metadata:read] repository_ids:[99]]" {
		t.Errorf("asked for %s", got)
	}
	if g.issued != 1 || g.revocations != 1 || g.fileReads != 0 {
		t.Errorf("%d tokens, %d revoked, %d reads", g.issued, g.revocations, g.fileReads)
	}
}

func TestNamesRefusesATokenThatReachesMore(t *testing.T) {
	repository := func(id, owner int, name string) []any {
		return []any{map[string]any{"id": id, "full_name": name, "owner": map[string]any{"id": owner}}}
	}
	for name, change := range map[string]func(*github){
		"may read the code":  func(g *github) { g.grant["permissions"] = map[string]string{"metadata": "read", "contents": "read"} },
		"may write":          func(g *github) { g.grant["permissions"] = map[string]string{"metadata": "write"} },
		"every repository":   func(g *github) { g.grant["repository_selection"] = "all" },
		"another repository": func(g *github) { g.grant["repositories"] = repository(98, 42, "made-up/shop") },
		"another owner":      func(g *github) { g.grant["repositories"] = repository(99, 43, "made-up/shop") },
		"a strange name":     func(g *github) { g.grant["repositories"] = repository(99, 42, "made-up/<b>shop") },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := namesGitHub(t)
			change(g)
			if names, err := app.Names(t.Context(), 7, 42, []int64{99}); !errors.Is(err, StepToken) || names != nil || g.revocations != 1 {
				t.Fatalf("got %v, %v, %d revoked", names, err, g.revocations)
			}
		})
	}
	g, app := namesGitHub(t)
	g.grantStatus = http.StatusUnprocessableEntity
	if _, err := app.Names(t.Context(), 7, 42, []int64{99}); !errors.Is(err, StepToken) || g.revocations != 0 {
		t.Errorf("no token: got %v, %d revoked", err, g.revocations)
	}
	g, app = namesGitHub(t)
	g.revokeStatuses = []int{http.StatusBadGateway, http.StatusBadGateway}
	if names, err := app.Names(t.Context(), 7, 42, []int64{99}); !errors.Is(err, StepRevoke) || names != nil {
		t.Errorf("with a token that stays: %v, %v", names, err)
	}
	g, app = namesGitHub(t)
	for _, wrong := range [][2]int64{{0, 42}, {7, 0}} {
		if _, err := app.Names(t.Context(), wrong[0], wrong[1], []int64{99}); !errors.Is(err, StepInstallation) || g.issued != 0 {
			t.Errorf("%v: %v", wrong, err)
		}
	}
	if _, err := app.Names(t.Context(), 7, 42, nil); !errors.Is(err, StepInstallation) || g.issued != 0 {
		t.Errorf("no repositories: %v", err)
	}
}
