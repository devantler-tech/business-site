package repository

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const fixtureAppID = 81

type connectionTransport func(*http.Request) (*http.Response, error)

func (transport connectionTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func verifyFixture(t *testing.T, app *App, g *github, status int, body string) {
	t.Helper()
	app.http.Transport = connectionTransport(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.Path != "/app" {
			t.Error("App verification called another endpoint")
		}
		g.checkProof(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
		recorder := httptest.NewRecorder()
		recorder.WriteHeader(status)
		_, _ = recorder.WriteString(body)
		return recorder.Result(), nil
	})
}

func TestVerifyIdentity(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		want       error
	}{
		{"matching", `{"id":81,"client_id":"Iv23fixture"}`, http.StatusOK, nil},
		{"optional client ID omitted", `{"id":81}`, http.StatusOK, nil},
		{"another App", `{"id":82,"client_id":"Iv23fixture"}`, http.StatusOK, StepSetup},
		{"missing numeric ID", `{"client_id":"Iv23fixture"}`, http.StatusOK, StepSetup},
		{"another client", `{"id":81,"client_id":"Iv23other"}`, http.StatusOK, StepSetup},
		{"invalid client", `{"id":81,"client_id":null}`, http.StatusOK, StepSetup},
		{"partial", `{"id":81`, http.StatusOK, StepSetup},
		{"rate limit", `{"id":81}`, http.StatusTooManyRequests, StepSetup},
	} {
		t.Run(test.name, func(t *testing.T) {
			g, app := newGitHub(t)
			verifyFixture(t, app, g, test.status, test.body)
			if err := app.VerifyIdentity(t.Context(), fixtureAppID); err != test.want {
				t.Fatalf("App verification returned %v, want %v", err, test.want)
			}
		})
	}
}

func connectionGitHub(t *testing.T) (*github, *App) {
	t.Helper()
	g, app := namesGitHub(t)
	verifyFixture(t, app, g, http.StatusOK, `{"id":81,"client_id":"Iv23fixture"}`)
	if err := app.VerifyIdentity(t.Context(), fixtureAppID); err != nil {
		t.Fatal(err)
	}
	app.http.Transport = g
	g.installation["app_id"] = fixtureAppID
	delete(g.grant, "single_file")
	delete(g.grant, "single_file_paths")
	return g, app
}

func TestConnectionActiveReadsOneRepositoryAndRevokes(t *testing.T) {
	g, app := connectionGitHub(t)
	active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected)
	if !active || err != nil {
		t.Fatalf("connection check returned %v, %v", active, err)
	}
	if fmt.Sprint(g.asked) != "map[permissions:map[metadata:read] repository_ids:[99]]" {
		t.Error("the request did not ask for metadata of exactly the connected repository")
	}
	if g.issued != 1 || g.revocations != 1 || g.fileReads != 0 {
		t.Fatalf("%d token requests, %d revocations, %d file reads", g.issued, g.revocations, g.fileReads)
	}
}

func TestConnectionActiveDistinguishesUnavailableInstallation(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*github)
		want   error
	}{
		{"removed", func(g *github) {
			g.installationStatus = http.StatusNotFound
			g.installation = map[string]any{"message": "Not Found"}
		}, nil},
		{"unconfirmed not found", func(g *github) { g.installationStatus = http.StatusNotFound }, StepInstallation},
		{"paused", func(g *github) { g.installation["suspended_at"] = "2026-12-31T00:00:00Z" }, nil},
		{"another App", func(g *github) { g.installation["app_id"] = 82 }, nil},
		{"another owner", func(g *github) { g.installation["account"] = map[string]int{"id": 43} }, nil},
		{"another installation", func(g *github) { g.installation["id"] = 8 }, StepInstallation},
		{"missing App", func(g *github) { delete(g.installation, "app_id") }, StepInstallation},
		{"missing account", func(g *github) { delete(g.installation, "account") }, StepInstallation},
		{"missing suspension", func(g *github) { delete(g.installation, "suspended_at") }, StepInstallation},
		{"invalid suspension", func(g *github) { g.installation["suspended_at"] = "unknown" }, StepInstallation},
		{"paused but incomplete", func(g *github) {
			g.installation["suspended_at"] = "2026-12-31T00:00:00Z"
			delete(g.installation, "app_id")
		}, StepInstallation},
		{"rate limit", func(g *github) { g.installationStatus = http.StatusTooManyRequests }, StepInstallation},
		{"refused", func(g *github) { g.installationStatus = http.StatusForbidden }, StepInstallation},
		{"failure", func(g *github) { g.installationStatus = http.StatusBadGateway }, StepInstallation},
	} {
		t.Run(test.name, func(t *testing.T) {
			g, app := connectionGitHub(t)
			test.change(g)
			active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected)
			if active || err != test.want || g.issued != 0 {
				t.Fatalf("connection check returned %v, %v, want %v with no token request", active, err, test.want)
			}
		})
	}
}

func TestConnectionActiveCannotDecideFromInstallationTransportErrors(t *testing.T) {
	for _, mechanism := range []string{"network failure", "partial not found"} {
		t.Run(mechanism, func(t *testing.T) {
			_, app := connectionGitHub(t)
			app.http.Transport = connectionTransport(func(request *http.Request) (*http.Response, error) {
				if request.Method != http.MethodGet || request.URL.Path != "/app/installations/7" {
					t.Fatal("looked up a repository after an incomplete installation check")
				}
				if mechanism == "network failure" {
					return nil, errors.New("private diagnostic detail")
				}
				recorder := httptest.NewRecorder()
				recorder.Header().Set("Content-Length", "30")
				recorder.WriteHeader(http.StatusNotFound)
				_, _ = recorder.WriteString(`{"message":"Not Found"}`)
				return recorder.Result(), nil
			})
			if active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected); active || err != StepInstallation {
				t.Fatalf("connection check returned %v, %v", active, err)
			}
		})
	}
}

func TestConnectionActiveRequiresExplicitRepositoryAbsence(t *testing.T) {
	const absence = "There is at least one repository that does not exist or is not accessible to the parent installation."
	message := fmt.Sprintf(`{"message":%q}`, absence)
	for _, test := range []struct {
		name, body string
		status     int
		truncated  bool
		want       error
	}{
		{"explicit absence", message, http.StatusUnprocessableEntity, false, nil},
		{"generic 422", `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity, false, StepToken},
		{"similar 422", fmt.Sprintf(`{"message":%q}`, absence+" Other details."), http.StatusUnprocessableEntity, false, StepToken},
		{"invalid JSON", strings.TrimSuffix(message, "}"), http.StatusUnprocessableEntity, false, StepToken},
		{"short JSON", message, http.StatusUnprocessableEntity, true, StepToken},
		{"mint endpoint not found", message, http.StatusNotFound, false, StepToken},
		{"rate limit", message, http.StatusTooManyRequests, false, StepToken},
	} {
		t.Run(test.name, func(t *testing.T) {
			g, app := connectionGitHub(t)
			g.onGrantAnswer = func(w http.ResponseWriter) {
				if test.truncated {
					w.Header().Set("Content-Length", strconv.Itoa(len(test.body)+10))
				}
				w.WriteHeader(test.status)
				_, _ = fmt.Fprint(w, test.body)
			}
			active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected)
			if active || err != test.want || g.issued != 1 || g.revocations != 0 {
				t.Fatalf("connection check returned %v, %v, want %v and no revocation", active, err, test.want)
			}
		})
	}
}

func TestConnectionActiveRejectsUnprovenScopeAndRevokes(t *testing.T) {
	ref := func(id, owner int) map[string]any {
		return map[string]any{"id": id, "owner": map[string]int{"id": owner}}
	}
	for name, change := range map[string]func(map[string]any){
		"extra permission": func(g map[string]any) { g["permissions"] = map[string]string{"metadata": "read", "contents": "read"} },
		"wrong level":      func(g map[string]any) { g["permissions"] = map[string]string{"metadata": "write"} },
		"missing permissions": func(g map[string]any) {
			delete(g, "permissions")
		},
		"all repositories": func(g map[string]any) { g["repository_selection"] = "all" },
		"empty list":       func(g map[string]any) { g["repositories"] = []any{} },
		"missing list":     func(g map[string]any) { delete(g, "repositories") },
		"other repository": func(g map[string]any) { g["repositories"] = []any{ref(98, 42)} },
		"too many results": func(g map[string]any) { g["repositories"] = []any{ref(99, 42), ref(98, 42)} },
		"other owner":      func(g map[string]any) { g["repositories"] = []any{ref(99, 43)} },
		"missing owner":    func(g map[string]any) { g["repositories"] = []any{ref(99, 0)} },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := connectionGitHub(t)
			change(g.grant)
			active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected)
			if active || err != StepToken || g.revocations != 1 {
				t.Fatalf("connection check returned %v, %v with %d revocations", active, err, g.revocations)
			}
		})
	}
}

func TestConnectionActiveRevokesAfterBrokenGrantAndCancellation(t *testing.T) {
	for name, change := range map[string]func(*github, context.CancelFunc){
		"partial grant": func(g *github, _ context.CancelFunc) {
			g.onGrantAnswer = func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprintf(w, `{"token":%q,"repositories":[`, fixtureToken)
			}
		},
		"large grant": func(g *github, _ context.CancelFunc) {
			g.onGrantAnswer = func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprintf(w, `{"token":%q,"padding":%q}`, fixtureToken, strings.Repeat("x", maxAnswer))
			}
		},
		"failure with a token": func(g *github, _ context.CancelFunc) {
			g.grantStatus = http.StatusUnprocessableEntity
			g.grant["message"] = repositoryUnavailable
		},
		"cancellation": func(g *github, cancel context.CancelFunc) { g.onGrant = cancel },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := connectionGitHub(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			change(g, cancel)
			if active, err := app.ConnectionActive(ctx, fixtureAppID, connected); active || err != StepToken || g.revocations != 1 {
				t.Fatalf("connection check returned %v, %v with %d revocations", active, err, g.revocations)
			}
		})
	}
	g, app := connectionGitHub(t)
	g.revokeStatuses = []int{http.StatusBadGateway, http.StatusBadGateway}
	if active, err := app.ConnectionActive(t.Context(), fixtureAppID, connected); active || err != StepRevoke || g.revocations != 2 {
		t.Fatalf("connection check returned %v, %v with %d revocations", active, err, g.revocations)
	}
}
