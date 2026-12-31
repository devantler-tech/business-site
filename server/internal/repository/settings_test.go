package repository

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	fixtureToken = "ghs_made-up-token"
	fixtureFile  = "applications: []\n"
)

var connected = Connection{Installation: 7, Owner: 42, ID: 99}

// github is a made-up GitHub. Every answer is the right one until a test changes it.
type github struct {
	t                              *testing.T
	key                            *rsa.PrivateKey
	installation, grant, file      map[string]any
	installationStatus             int
	grantStatus, fileStatus        int
	revokeStatuses                 []int
	asked                          map[string]any
	issued, fileReads, revocations int
	onGrant, onFile                func()
	onGrantAnswer                  func(http.ResponseWriter)
}

func newGitHub(t *testing.T) (*github, *App) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &github{t: t, key: key,
		installation: map[string]any{"id": 7, "account": map[string]any{"id": 42}, "suspended_at": nil},
		grant: map[string]any{"token": fixtureToken, "repository_selection": "selected",
			"permissions": map[string]string{"single_file": "read", "metadata": "read"},
			"single_file": SettingsPath, "single_file_paths": []string{SettingsPath},
			"repositories": []any{map[string]any{"id": 99, "full_name": "made-up/shop", "owner": map[string]any{"id": 42}}}},
		file:               fileAnswer(fixtureFile),
		installationStatus: http.StatusOK, grantStatus: http.StatusCreated, fileStatus: http.StatusOK,
	}
	_, app := fakeAppWithKey(t, g, key)
	return g, app
}

func fakeApp(t *testing.T, github http.Handler) (string, *App) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return fakeAppWithKey(t, github, key)
}

func fakeAppWithKey(t *testing.T, github http.Handler, key *rsa.PrivateKey) (string, *App) {
	t.Helper()
	server := httptest.NewServer(github)
	t.Cleanup(server.Close)
	app, err := New(server.URL, "Iv23fixture", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return server.URL, app
}

func fileAnswer(content string) map[string]any {
	return map[string]any{"type": "file", "path": SettingsPath, "encoding": "base64", "size": len(content),
		"content": base64.StdEncoding.EncodeToString([]byte(content)) + "\n"}
}

// RoundTrip serves a started response in full, even if the caller cancels during it.
func (g *github) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	response := httptest.NewRecorder()
	g.ServeHTTP(response, r)
	return response.Result(), nil
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sent := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	status, answer := http.StatusNotFound, any(map[string]any{})
	switch r.Method + " " + r.URL.Path {
	case "GET /app/installations/7":
		g.checkProof(sent)
		status, answer = g.installationStatus, g.installation
	case "POST /app/installations/7/access_tokens":
		g.checkProof(sent)
		if err := json.NewDecoder(r.Body).Decode(&g.asked); err != nil {
			g.t.Error(err)
		}
		g.issued++
		if g.onGrant != nil {
			g.onGrant()
		}
		if g.onGrantAnswer != nil {
			g.onGrantAnswer(w)
			return
		}
		status, answer = g.grantStatus, g.grant
	case "GET /repos/made-up/shop/contents/" + SettingsPath:
		if sent != fixtureToken {
			g.t.Error("the file was read without the repository's own token")
		}
		g.fileReads++
		if g.onFile != nil {
			g.onFile()
		}
		if g.fileStatus == http.StatusFound {
			w.Header().Set("Location", "/repos/somebody/else/contents/"+SettingsPath)
		}
		status, answer = g.fileStatus, g.file
	case "DELETE /installation/token":
		if sent != fixtureToken {
			g.t.Error("another token was revoked")
		}
		status = http.StatusNoContent
		if g.revocations < len(g.revokeStatuses) {
			status = g.revokeStatuses[g.revocations]
		}
		g.revocations++
		w.WriteHeader(status)
		return
	default:
		g.t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(answer)
}

func (g *github) checkProof(proof string) {
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		g.t.Error("the App sent no signed proof")
		return
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, digest[:], signature) != nil {
		g.t.Error("the proof isn't signed with the App's key")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Issuer string `json:"iss"`
		From   int64  `json:"iat"`
		Until  int64  `json:"exp"`
	}
	now := time.Now().Unix()
	if json.Unmarshal(raw, &claims) != nil || claims.Issuer != "Iv23fixture" || claims.From > now || claims.Until <= now || claims.Until-claims.From > 600 {
		g.t.Errorf("GitHub refuses these claims: %+v", claims)
	}
}

func TestSettingsReadsOneFileAndEndsTheToken(t *testing.T) {
	g, app := newGitHub(t)
	content, found, err := app.Settings(t.Context(), connected)
	if err != nil || !found || string(content) != fixtureFile {
		t.Fatalf("got %q, %t, %v", content, found, err)
	}
	if got := fmt.Sprint(g.asked); got != "map[permissions:map[single_file:read] repository_ids:[99]]" {
		t.Errorf("asked for %s", got)
	}
	if g.issued != 1 || g.revocations != 1 {
		t.Errorf("%d tokens, %d revoked", g.issued, g.revocations)
	}
}

func TestSettingsSaysWhenThereIsNoFile(t *testing.T) {
	g, app := newGitHub(t)
	g.fileStatus = http.StatusNotFound
	content, found, err := app.Settings(t.Context(), connected)
	if err != nil || found || content != nil || g.revocations != 1 {
		t.Fatalf("got %q, %t, %v, %d revoked", content, found, err, g.revocations)
	}
}

func TestSettingsRefusesAnInstallationThatChanged(t *testing.T) {
	for name, change := range map[string]func(*github){
		"another owner":      func(g *github) { g.installation["account"] = map[string]any{"id": 43} },
		"paused":             func(g *github) { g.installation["suspended_at"] = "2026-12-31T00:00:00Z" },
		"removed":            func(g *github) { g.installationStatus = http.StatusNotFound },
		"another one's data": func(g *github) { g.installation["id"] = 8 },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			change(g)
			if _, _, err := app.Settings(t.Context(), connected); !errors.Is(err, StepInstallation) || g.issued != 0 {
				t.Fatalf("got %v and %d tokens", err, g.issued)
			}
		})
	}
	g, app := newGitHub(t)
	for _, connection := range []Connection{{}, {Installation: 7, Owner: 42}, {Installation: 7, ID: 99}, {Owner: 42, ID: 99}} {
		if _, _, err := app.Settings(t.Context(), connection); !errors.Is(err, StepInstallation) || g.issued != 0 {
			t.Errorf("%+v: got %v and %d tokens", connection, err, g.issued)
		}
	}
}

func TestSettingsRefusesATokenThatReachesMore(t *testing.T) {
	repository := func(id, owner int, name string) map[string]any {
		return map[string]any{"id": id, "full_name": name, "owner": map[string]any{"id": owner}}
	}
	for name, change := range map[string]func(map[string]any){
		"may write": func(g map[string]any) { g["permissions"] = map[string]string{"single_file": "write"} },
		"may read the code": func(g map[string]any) {
			g["permissions"] = map[string]string{"single_file": "read", "contents": "read"}
		},
		"may not read it":    func(g map[string]any) { g["permissions"] = map[string]string{"metadata": "read"} },
		"another file":       func(g map[string]any) { g["single_file_paths"] = []string{"README.md"} },
		"a second file":      func(g map[string]any) { g["single_file_paths"] = []string{SettingsPath, "README.md"} },
		"another single one": func(g map[string]any) { g["single_file_paths"], g["single_file"] = nil, "README.md" },
		"every repository":   func(g map[string]any) { g["repository_selection"] = "all" },
		"another repository": func(g map[string]any) { g["repositories"] = []any{repository(98, 42, "made-up/shop")} },
		"another owner":      func(g map[string]any) { g["repositories"] = []any{repository(99, 43, "made-up/shop")} },
		"a second repository": func(g map[string]any) {
			g["repositories"] = []any{repository(99, 42, "made-up/shop"), repository(98, 42, "made-up/other")}
		},
		"no repository":  func(g map[string]any) { g["repositories"] = []any{} },
		"a strange name": func(g map[string]any) { g["repositories"] = []any{repository(99, 42, "made-up/shop/../other")} },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			change(g.grant)
			if _, _, err := app.Settings(t.Context(), connected); !errors.Is(err, StepToken) || g.fileReads != 0 || g.revocations != 1 {
				t.Fatalf("got %v, %d reads, %d revoked", err, g.fileReads, g.revocations)
			}
		})
	}
	g, app := newGitHub(t)
	g.grantStatus, g.grant = http.StatusUnprocessableEntity, map[string]any{}
	if _, _, err := app.Settings(t.Context(), connected); !errors.Is(err, StepToken) || g.revocations != 0 {
		t.Errorf("no token: got %v, %d revoked", err, g.revocations)
	}
}

func TestSettingsRefusesAnotherAnswerThanTheFile(t *testing.T) {
	for name, change := range map[string]func(*github){
		"a new address":  func(g *github) { g.fileStatus = http.StatusFound },
		"refused":        func(g *github) { g.fileStatus = http.StatusForbidden },
		"a folder":       func(g *github) { g.file["type"] = "dir" },
		"another path":   func(g *github) { g.file["path"] = "README.md" },
		"too large":      func(g *github) { g.file = fileAnswer(strings.Repeat("a", maxSettings+1)) },
		"no content":     func(g *github) { g.file["encoding"], g.file["content"] = "none", "" },
		"cut off":        func(g *github) { g.file["size"] = len(fixtureFile) + 1 },
		"an open answer": func(g *github) { g.file["more"] = strings.Repeat("a", maxAnswer) },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			change(g)
			g.requireRejectedFile(app.Settings(t.Context(), connected))
		})
	}
	g, app := newGitHub(t)
	g.file = fileAnswer(strings.Repeat("a", maxSettings))
	if content, _, err := app.Settings(t.Context(), connected); err != nil || len(content) != maxSettings {
		t.Errorf("the largest allowed file: got %d bytes, %v", len(content), err)
	}
}

func (g *github) requireRejectedFile(content []byte, found bool, err error) {
	g.t.Helper()
	if !errors.Is(err, StepFile) || found || content != nil || g.fileReads != 1 || g.revocations != 1 {
		g.t.Fatalf("got %q, %t, %v, %d reads, %d revoked", content, found, err, g.fileReads, g.revocations)
	}
}

func TestSettingsEndsTheTokenAfterTheCallerGaveUp(t *testing.T) {
	for name, at := range map[string]func(*github, func()){
		"while GitHub makes the token": func(g *github, stop func()) { g.onGrant = stop },
		"while GitHub sends the file":  func(g *github, stop func()) { g.onFile = stop },
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			at(g, stop)
			if content, _, err := app.Settings(ctx, connected); err == nil || content != nil || g.revocations != 1 {
				t.Fatalf("got %q, %v, %d revoked", content, err, g.revocations)
			}
		})
	}
}

func TestSettingsDiscardsACompletedReadAfterCancellation(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			g, app := newGitHub(t)
			app.http.Transport = g
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			g.fileStatus, g.onFile = status, stop
			g.requireRejectedFile(app.Settings(ctx, connected))
		})
	}
}

func TestSettingsEndsATokenFromAnAnswerThatCannotBeRead(t *testing.T) {
	begun := `{"permissions":{"single_file":"read"},"token":"` + fixtureToken + `"`
	for name, body := range map[string]string{
		"broken off": begun + `,"repositories":[{"id":`,
		"too long":   begun + `,"padding":"` + strings.Repeat("x", maxAnswer) + `"}`,
		"not JSON":   begun + "}}",
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			g.onGrantAnswer = func(w http.ResponseWriter) {
				if name == "broken off" {
					w.Header().Set("Content-Length", "4096")
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(body))
			}
			content, found, err := app.Settings(t.Context(), connected)
			if !errors.Is(err, StepToken) || found || content != nil || g.fileReads != 0 {
				t.Errorf("the answer was used: %q, %v, %v", content, found, err)
			}
			if g.revocations != 1 {
				t.Errorf("the token was revoked %d times, want 1", g.revocations)
			}
		})
	}
}

func TestSettingsThrowsTheFileAwayWhenTheTokenStays(t *testing.T) {
	for name, test := range map[string]struct {
		answers []int
		calls   int
		want    error
	}{
		"the second try works": {[]int{http.StatusBadGateway}, 2, nil},
		"it has ended already": {[]int{http.StatusUnauthorized}, 1, nil},
		"it never works":       {[]int{http.StatusBadGateway, http.StatusBadGateway}, 2, StepRevoke},
	} {
		t.Run(name, func(t *testing.T) {
			g, app := newGitHub(t)
			g.revokeStatuses = test.answers
			content, found, err := app.Settings(t.Context(), connected)
			if !errors.Is(err, test.want) || found != (test.want == nil) || (content != nil) != found || g.revocations != test.calls {
				t.Fatalf("got %q, %t, %v, %d calls", content, found, err, g.revocations)
			}
		})
	}
}

func TestNewRefusesUnusableSettings(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	good := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	if _, err := New("https://api.github.com", "Iv23fixture", good, nil); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		origin, client string
		key            []byte
	}{
		"not encrypted": {"http://api.github.com", "Iv23fixture", good},
		"with a login":  {"https://somebody@api.github.com", "Iv23fixture", good},
		"with a path":   {"https://api.github.com/", "Iv23fixture", good},
		"no client":     {"https://api.github.com", "", good},
		"no key":        {"https://api.github.com", "Iv23fixture", nil},
		"a broken key":  {"https://api.github.com", "Iv23fixture", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})},
	} {
		if app, err := New(test.origin, test.client, test.key, nil); !errors.Is(err, StepSetup) || app != nil {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
