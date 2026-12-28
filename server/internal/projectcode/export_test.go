package projectcode

// cspell:words zipball

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const (
	fixtureRepository = "devantler-tech/fictional-project"
	fixtureRevision   = "0123456789abcdef0123456789abcdef01234567"
	fixtureToken      = "fictional-token"
)

type fixtureFile struct{ name, body string }

func fixtureArchive(t *testing.T, files ...fixtureFile) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, file := range files {
		f, err := w.Create(file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, file.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// provider answers like GitHub: the API redirects to a second host, which must not
// get the credential.
func provider(t *testing.T, archive []byte) *Client {
	t.Helper()
	files := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the archive host got the credential")
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(files.Close)
	// Two names for this machine are two hosts, so the client treats them as such.
	other := strings.Replace(files.URL, "127.0.0.1", "example.com", 1)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/" + fixtureRepository + "/commits/HEAD":
			_, _ = io.WriteString(w, fixtureRevision)
		case "/repos/" + fixtureRepository + "/zipball/" + fixtureRevision:
			http.Redirect(w, r, other+"/archive?token=short-lived", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)
	transport := api.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return new(net.Dialer).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}
	client, err := New(api.URL, func(context.Context) (string, error) { return fixtureToken, nil }, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(other)
	if err != nil {
		t.Fatal(err)
	}
	client.archives = address.Host
	return client
}

func exportedFiles(t *testing.T, archive []byte) []fixtureFile {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var files []fixtureFile
	for _, file := range r.File {
		f, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, fixtureFile{file.Name, string(body)})
	}
	return files
}

func TestExportHoldsTheProductAndNothingOfOurs(t *testing.T) {
	const top = "devantler-tech-fictional-project-0123456/"
	client := provider(t, fixtureArchive(t,
		fixtureFile{top, ""}, fixtureFile{top + "src/", ""},
		fixtureFile{top + "src/main.go", "package main\n"},
		fixtureFile{top + "src/deploy/notes.md", "The customer's own folder.\n"},
		fixtureFile{top + "README.md", "Fictional project\n"},
		fixtureFile{top + ".github/workflows/release.yaml", "on: push\n"},
		fixtureFile{top + ".claude/skills/maintain/SKILL.md", "ours\n"},
		fixtureFile{top + "deploy/deployment.yaml", "kind: Deployment\n"},
	))
	first, revision, err := client.Export(t.Context(), fixtureRepository)
	if err != nil {
		t.Fatal(err)
	}
	if revision != fixtureRevision {
		t.Errorf("exported revision %q", revision)
	}
	want := []fixtureFile{
		{"fictional-project/README.md", "Fictional project\n"},
		{"fictional-project/src/deploy/notes.md", "The customer's own folder.\n"},
		{"fictional-project/src/main.go", "package main\n"},
	}
	if got := exportedFiles(t, first); !slices.Equal(got, want) {
		t.Errorf("exported %+v, want %+v", got, want)
	}
	again, _, err := client.Export(t.Context(), fixtureRepository)
	if err != nil || !bytes.Equal(first, again) {
		t.Error("a repeated export gave another archive")
	}
}

func TestExportRefusesWhatItCannotTrust(t *testing.T) {
	good := fixtureArchive(t, fixtureFile{"top/README.md", "Fictional project\n"})
	for name, archive := range map[string][]byte{
		"not a zip":            []byte("<html>"),
		"a path that climbs":   fixtureArchive(t, fixtureFile{"top/../../outside", "x"}),
		"a file beside it":     fixtureArchive(t, fixtureFile{"README.md", "x"}),
		"a backslash":          fixtureArchive(t, fixtureFile{`top/..\outside`, "x"}),
		"nothing but our part": fixtureArchive(t, fixtureFile{"top/deploy/deployment.yaml", "x"}),
	} {
		if _, _, err := provider(t, archive).Export(t.Context(), fixtureRepository); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s was exported: %v", name, err)
		}
	}
	for _, repository := range []string{"", "someone-else/project", "devantler-tech/", "devantler-tech/a/b", "devantler-tech/unknown"} {
		if _, _, err := provider(t, good).Export(t.Context(), repository); !errors.Is(err, ErrUnavailable) {
			t.Errorf("repository %q was exported: %v", repository, err)
		}
	}
	client := provider(t, good)
	client.archives = "elsewhere.example.com"
	if _, _, err := client.Export(t.Context(), fixtureRepository); !errors.Is(err, ErrUnavailable) {
		t.Error("an unknown host was followed")
	}
	client = provider(t, good)
	client.token = func(context.Context) (string, error) { return "", nil }
	if _, _, err := client.Export(t.Context(), fixtureRepository); !errors.Is(err, ErrUnavailable) {
		t.Error("an export went ahead without a credential")
	}
	ended, end := context.WithCancel(t.Context())
	end()
	if _, _, err := provider(t, good).Export(ended, fixtureRepository); !errors.Is(err, ErrUnavailable) {
		t.Error("an ended request was exported")
	}
}

func TestNewRequiresASafeAddress(t *testing.T) {
	token := func(context.Context) (string, error) { return fixtureToken, nil }
	for _, base := range []string{"", "http://api.example.com", "https://user@api.example.com", "https://api.example.com/path", "https://api.example.com?q=1"} {
		if _, err := New(base, token, nil); !errors.Is(err, ErrUnavailable) {
			t.Errorf("address %q was accepted", base)
		}
	}
	if _, err := New("https://api.example.com", nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Error("a client without a credential was accepted")
	}
	if _, err := New("https://api.example.com/", token, nil); err != nil {
		t.Error("a safe address was refused")
	}
}
