package repository

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const fixtureMetadata = `{"id":99,"owner":{"id":42},"name":"shop","homepage":"https://shop.example"}`

type metadataGitHub struct {
	*github
	body   string
	status int
	reads  int
	onRead func()
}

func newMetadataGitHub(t *testing.T) (*metadataGitHub, *App) {
	t.Helper()
	github, app := namesGitHub(t)
	delete(github.grant, "single_file")
	delete(github.grant, "single_file_paths")
	g := &metadataGitHub{github: github, body: fixtureMetadata, status: http.StatusOK}
	app.http.Transport = g
	return g, app
}

func (g *metadataGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.URL.Path != "/repos/made-up/shop" {
		return g.github.RoundTrip(r)
	}
	if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+fixtureToken {
		g.t.Error("metadata was read without the selected repository's own token or with unexpected options")
	}
	g.reads++
	if g.onRead != nil {
		g.onRead()
	}
	response := httptest.NewRecorder()
	response.WriteHeader(g.status)
	_, _ = response.WriteString(g.body)
	return response.Result(), nil
}

func TestMetadataReadsOnlyTheSelectedRepository(t *testing.T) {
	for _, test := range []struct {
		name, body, homepage string
	}{
		{"homepage", fixtureMetadata, "https://shop.example"},
		{"missing homepage", `{"id":99,"owner":{"id":42},"name":"shop","homepage":null}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			g, app := newMetadataGitHub(t)
			g.body = test.body
			data, err := app.Metadata(t.Context(), connected)
			if data != (Metadata{Title: "shop", Homepage: test.homepage}) || err != nil {
				t.Fatalf("metadata = %+v, %v", data, err)
			}
			if fmt.Sprint(g.asked) != "map[permissions:map[metadata:read] repository_ids:[99]]" {
				t.Error("the token request did not ask for metadata of exactly the connected repository")
			}
			if g.issued != 1 || g.revocations != 1 || g.reads != 1 || g.fileReads != 0 {
				t.Fatalf("%d tokens, %d revocations, %d metadata reads, %d file reads", g.issued, g.revocations, g.reads, g.fileReads)
			}
		})
	}
}

func TestMetadataRequiresTheConnectedInstallation(t *testing.T) {
	for name, change := range map[string]func(*metadataGitHub){
		"other owner": func(g *metadataGitHub) { g.installation["account"] = map[string]int{"id": 43} },
		"paused":      func(g *metadataGitHub) { g.installation["suspended_at"] = "2026-12-31T00:00:00Z" },
	} {
		testMetadataRefused(t, name, change, StepInstallation, 0)
	}
}

func TestMetadataRevokesRejectedGrants(t *testing.T) {
	repository := func(id, owner int, name string) map[string]any {
		return map[string]any{"id": id, "owner": map[string]int{"id": owner}, "full_name": name}
	}
	for name, change := range map[string]func(*metadataGitHub){
		"extra permission": func(g *metadataGitHub) {
			g.grant["permissions"] = map[string]string{"metadata": "read", "contents": "read"}
		},
		"write permission": func(g *metadataGitHub) { g.grant["permissions"] = map[string]string{"metadata": "write"} },
		"all repositories": func(g *metadataGitHub) { g.grant["repository_selection"] = "all" },
		"other repository": func(g *metadataGitHub) { g.grant["repositories"] = []any{repository(98, 42, "made-up/shop")} },
		"other owner":      func(g *metadataGitHub) { g.grant["repositories"] = []any{repository(99, 43, "made-up/shop")} },
		"second repository": func(g *metadataGitHub) {
			g.grant["repositories"] = []any{repository(99, 42, "made-up/shop"), repository(98, 42, "made-up/other")}
		},
		"dot segment": func(g *metadataGitHub) { g.grant["repositories"] = []any{repository(99, 42, "made-up/..")} },
		"error status": func(g *metadataGitHub) {
			g.grantStatus = http.StatusBadGateway
		},
		"malformed grant": func(g *metadataGitHub) {
			g.onGrantAnswer = func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprintf(w, `{"token":%q,"repositories":[`, fixtureToken)
			}
		},
	} {
		testMetadataRefused(t, name, change, StepToken, 1)
	}
}

func testMetadataRefused(t *testing.T, name string, change func(*metadataGitHub), step StepError, tokens int) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		g, app := newMetadataGitHub(t)
		change(g)
		data, err := app.Metadata(t.Context(), connected)
		if data != (Metadata{}) || err != step || g.reads != 0 || g.issued != tokens || g.revocations != tokens {
			t.Fatalf("metadata = %+v, %v with %d reads, %d tokens and %d revocations", data, err, g.reads, g.issued, g.revocations)
		}
	})
}

func TestMetadataRejectsAnUnboundOrUnavailableRead(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"wrong ID", `{"id":98,"owner":{"id":42},"name":"shop"}`, http.StatusOK},
		{"wrong owner", `{"id":99,"owner":{"id":43},"name":"shop"}`, http.StatusOK},
		{"wrong name", `{"id":99,"owner":{"id":42},"name":"other"}`, http.StatusOK},
		{"invalid JSON", `{"id":99`, http.StatusOK},
		{"unavailable", fixtureMetadata, http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			g, app := newMetadataGitHub(t)
			g.body, g.status = test.body, test.status
			data, err := app.Metadata(t.Context(), connected)
			if data != (Metadata{}) || err != StepMetadata || g.reads != 1 || g.revocations != 1 {
				t.Fatalf("metadata = %+v, %v with %d reads and %d revocations", data, err, g.reads, g.revocations)
			}
		})
	}
}

func TestMetadataRevokesAfterCancellation(t *testing.T) {
	for _, step := range []StepError{StepToken, StepMetadata} {
		t.Run(string(step), func(t *testing.T) {
			g, app := newMetadataGitHub(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if step == StepToken {
				g.onGrant = cancel
			} else {
				g.onRead = cancel
			}
			data, err := app.Metadata(ctx, connected)
			if data != (Metadata{}) || err != step || g.revocations != 1 {
				t.Fatalf("metadata = %+v, %v with %d revocations", data, err, g.revocations)
			}
		})
	}
}

func TestMetadataDiscardsAReadIfRevocationFails(t *testing.T) {
	g, app := newMetadataGitHub(t)
	g.revokeStatuses = []int{http.StatusBadGateway, http.StatusBadGateway}
	data, err := app.Metadata(t.Context(), connected)
	if data != (Metadata{}) || err != StepRevoke || g.reads != 1 || g.revocations != 2 {
		t.Fatalf("metadata = %+v, %v with %d reads and %d revocations", data, err, g.reads, g.revocations)
	}
}
