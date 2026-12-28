package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimeShowsItsOwnReleaseInPublicFooters(t *testing.T) {
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	for _, file := range []string{"index.html", "da/index.html"} {
		page := `<!doctype html><footer data-business-footer><span data-release-version="footer" hidden=""></span></footer>`
		if err := os.WriteFile(filepath.Join(dir, file), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	artifact, err := loadPublic(dir)
	if err != nil {
		t.Fatal(err)
	}
	publicDigest = artifact.Digest()

	for _, tc := range []struct {
		name, version, tag, url string
	}{
		{name: "unstamped"},
		{name: "released", version: "3.51.7", tag: "v3.51.7", url: "https://github.com/devantler-tech/business-site/releases/tag/v3.51.7"},
		{name: "rollback", version: "3.50.2", tag: "v3.50.2", url: "https://github.com/devantler-tech/business-site/releases/tag/v3.50.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--public", dir, "--listen", "127.0.0.1:0"}
			if tc.version != "" {
				args = append(args, "--release-version", tc.version)
			}
			listen, _, _, join := startAnnouncedRuntime(t, args)
			defer join()
			client := &http.Client{Timeout: 10 * time.Second}
			for _, page := range []string{"/", "/da/"} {
				res, err := client.Get("http://" + listen + page)
				if err != nil {
					t.Fatal(err)
				}
				body, readErr := io.ReadAll(res.Body)
				closeErr := res.Body.Close()
				if readErr != nil || closeErr != nil || res.StatusCode != http.StatusOK {
					t.Fatalf("%s could not be read: status %d", page, res.StatusCode)
				}
				markup := string(body)
				if tc.version == "" {
					if strings.Contains(markup, "/releases/tag/") {
						t.Errorf("%s emitted a release link with no deployed version", page)
					}
					continue
				}
				if !strings.Contains(markup, `href="`+tc.url+`"`) || !strings.Contains(markup, ">"+tc.tag+"</a>") {
					t.Errorf("%s did not link %s to its own release", page, tc.tag)
				}
			}
		})
	}
}

func TestRuntimeRejectsMalformedOrDuplicateReleaseVersions(t *testing.T) {
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	for _, invalid := range [][]string{
		{"--release-version", ""},
		{"--release-version", "03.51.7"},
		{"--release-version", "3.51.7-rc.1"},
		{"--release-version", "https://example.invalid/"},
		{"--release-version", "3.51.7", "--release-version", "3.50.2"},
	} {
		var listened bool
		listen := func(string, string) (net.Listener, error) {
			listened = true
			return nil, errors.New("unexpected listener")
		}
		if err := runWithListen(t.Context(), append([]string{"--public", dir}, invalid...), io.Discard, listen); err == nil || listened {
			t.Errorf("invalid release version reached startup: %v", invalid)
		}
	}
}
