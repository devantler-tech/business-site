package projectcode

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
)

const fixturePath = ".github/devantler-tech.yaml"

// contents puts the files of one repository in front of the fictional provider.
type contents struct {
	http.RoundTripper
	status int
	body   []byte
}

func (c contents) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/repos/"+fixtureRepository+"/contents/"+fixturePath {
		return c.RoundTripper.RoundTrip(r)
	}
	status := c.status
	if r.Header.Get("Authorization") != "Bearer "+fixtureToken || r.Header.Get("Accept") != "application/vnd.github.raw+json" || r.URL.RawQuery != "ref="+fixtureRevision {
		status = http.StatusBadRequest
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(c.body)), Request: r}, nil
}

func withFile(t *testing.T, status int, body []byte) *Client {
	t.Helper()
	client := provider(t, nil)
	client.http.Transport = contents{client.http.Transport, status, body}
	return client
}

func TestFileReadsTheDefaultBranch(t *testing.T) {
	want := []byte("applications: []\n")
	got, revision, err := withFile(t, http.StatusOK, want).File(t.Context(), fixtureRepository, fixturePath)
	if err != nil || !bytes.Equal(got, want) || revision != fixtureRevision {
		t.Errorf("read %q at %q: %v", got, revision, err)
	}
}

// A repository without the file and one that can't be read must never look the same. The
// first one names no application, and the second one says nothing about that.
func TestFileTellsMissingFromUnreadable(t *testing.T) {
	if _, revision, err := withFile(t, http.StatusNotFound, nil).File(t.Context(), fixtureRepository, fixturePath); !errors.Is(err, ErrNoFile) || errors.Is(err, ErrUnavailable) || revision != fixtureRevision {
		t.Errorf("a missing file gave %v at %q", err, revision)
	}
	for name, client := range map[string]*Client{
		"a refusal":         withFile(t, http.StatusForbidden, nil),
		"a provider error":  withFile(t, http.StatusBadGateway, nil),
		"a file too large":  withFile(t, http.StatusOK, make([]byte, maxFile+1)),
		"an empty identity": withFile(t, http.StatusOK, nil),
	} {
		if name == "an empty identity" {
			client.token = func(context.Context) (string, error) { return "", nil }
		}
		if _, _, err := client.File(t.Context(), fixtureRepository, fixturePath); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNoFile) {
			t.Errorf("%s gave %v", name, err)
		}
	}
	if content, _, err := withFile(t, http.StatusOK, make([]byte, maxFile)).File(t.Context(), fixtureRepository, fixturePath); err != nil || len(content) != maxFile {
		t.Errorf("a file at the limit gave %d bytes: %v", len(content), err)
	}
}

func TestFileRefusesWhatItCannotName(t *testing.T) {
	client := withFile(t, http.StatusOK, []byte("x"))
	for _, repository := range []string{"", "someone-else/project", "devantler-tech/a/b", "devantler-tech/unknown"} {
		if _, _, err := client.File(t.Context(), repository, fixturePath); !errors.Is(err, ErrUnavailable) {
			t.Errorf("repository %q gave %v", repository, err)
		}
	}
	for _, path := range []string{"", ".", "/" + fixturePath, "../" + fixturePath, ".github/../" + fixturePath} {
		if _, _, err := client.File(t.Context(), fixtureRepository, path); !errors.Is(err, ErrUnavailable) {
			t.Errorf("path %q gave %v", path, err)
		}
	}
}

func TestRepositoriesNamesWhatThePolicyReaches(t *testing.T) {
	got, err := checked(t, nil, fixturePolicy, fixtureReached).Repositories(t.Context())
	if err != nil || !slices.Equal(got, []string{fixtureRepository}) {
		t.Errorf("reached %v: %v", got, err)
	}
	for name, answer := range map[string]string{
		"no answer":                    "",
		"no list":                      "<html>",
		"more repositories than shown": `{"total_count":101,"repositories":[{"id":7,"full_name":"` + fixtureRepository + `"}]}`,
	} {
		if got, err := checked(t, nil, fixturePolicy, answer).Repositories(t.Context()); !errors.Is(err, ErrUnavailable) || got != nil {
			t.Errorf("%s gave %v: %v", name, got, err)
		}
	}
}
