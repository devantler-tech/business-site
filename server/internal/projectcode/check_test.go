package projectcode

// cspell:words npmjs rediss serviceaccount

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	fixturePolicy  = "# The reviewed projects.\nsubject: system:serviceaccount:fictional:portal\nrepository_ids:\n  - 7\npermissions:\n  contents: read\n"
	fixtureReached = `{"total_count":1,"repositories":[{"id":7,"full_name":"` + fixtureRepository + `"}]}`
)

// answers puts the reviewed list and the list of what the token reaches in front of the
// fictional provider's archive.
type answers struct {
	http.RoundTripper
	policy, reached string
}

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	var body string
	switch r.URL.Path {
	case policyFolder + "fictional-policy.sts.yaml":
		body = a.policy
	case "/installation/repositories":
		body = a.reached
	default:
		return a.RoundTripper.RoundTrip(r)
	}
	status := http.StatusOK
	if body == "" || r.Header.Get("Authorization") != "Bearer "+fixtureToken {
		status = http.StatusForbidden
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewBufferString(body)), Request: r}, nil
}

func checked(t *testing.T, archive []byte, policy, reached string) *Client {
	t.Helper()
	client := provider(t, archive)
	client.http.Transport = answers{client.http.Transport, policy, reached}
	return client
}

func TestCheckDownloadsEveryListedProject(t *testing.T) {
	good := fixtureArchive(t, fixtureFile{"top/README.md", "Fictional project\n"})
	if err := checked(t, good, fixturePolicy, fixtureReached).Check(t.Context(), "fictional-policy"); err != nil {
		t.Fatalf("a working download was refused: %v", err)
	}
	broken := bytes.Replace(good, []byte("PK\x01\x02"), []byte("PK\x01\x03"), 1)
	const unknownToo = `{"total_count":2,"repositories":[{"id":7,"full_name":"` + fixtureRepository + `"},{"id":8,"full_name":"devantler-tech/unknown"}]}`
	for name, trial := range map[string]struct {
		archive         []byte
		policy, reached string
		want            CheckError
	}{
		"no reviewed list":              {good, "", fixtureReached, StepList},
		"an empty reviewed list":        {good, "repository_ids:\npermissions:\n", fixtureReached, StepList},
		"no answer about its reach":     {good, fixturePolicy, "", StepAccess},
		"a repository off the list":     {good, fixturePolicy, unknownToo, StepAccess},
		"more repositories than shown":  {good, fixturePolicy, `{"total_count":101,"repositories":[{"id":7,"full_name":"` + fixtureRepository + `"}]}`, StepAccess},
		"a listed one out of reach":     {good, "repository_ids:\n  - 7\n  - 8\n", fixtureReached, StepAccess},
		"a list with an unread line":    {good, "repository_ids:\n  - 7\n  - 8 # note\n", unknownToo, StepAccess},
		"a repository that is missing":  {good, "repository_ids:\n  - 7\n  - 8\n", unknownToo, StepCode},
		"an empty zip":                  {fixtureArchive(t), fixturePolicy, fixtureReached, StepCode},
		"a zip that does not open":      {broken, fixturePolicy, fixtureReached, StepCode},
		"a zip with only our own parts": {fixtureArchive(t, fixtureFile{"top/deploy/deployment.yaml", "x"}), fixturePolicy, fixtureReached, StepCode},
	} {
		if err := checked(t, trial.archive, trial.policy, trial.reached).Check(t.Context(), "fictional-policy"); !errors.Is(err, trial.want) {
			t.Errorf("%s gave %v, want %v", name, err, trial.want)
		}
	}
}

func TestDailyCheckUsesTheHandoverRulesForNPMSettings(t *testing.T) {
	for _, trial := range []struct {
		name, settings string
		want           error
	}{
		{"registry only", "registry=https://registry.npmjs.org/\n", nil},
		{"registry login", "//registry.npmjs.org/:_authToken=fictional\n", StepCredentials},
	} {
		t.Run(trial.name, func(t *testing.T) {
			archive := fixtureArchive(t, fixtureFile{"top/.npmrc", trial.settings})
			if err := checked(t, archive, fixturePolicy, fixtureReached).Check(t.Context(), "fictional-policy"); !errors.Is(err, trial.want) {
				t.Fatalf("the daily check returned %v, want %v", err, trial.want)
			}
		})
	}
}

func TestCheckNeedsTheLogin(t *testing.T) {
	client := checked(t, fixtureArchive(t, fixtureFile{"top/README.md", "x"}), fixturePolicy, fixtureReached)
	client.token = func(context.Context) (string, error) { return "", ErrUnavailable }
	if err := client.Check(t.Context(), "fictional-policy"); !errors.Is(err, StepLogin) {
		t.Errorf("a refused login gave %v", err)
	}
	// A token that GitHub refuses reads nothing, so no later step can pass either.
	client.token = func(context.Context) (string, error) { return "refused-token", nil }
	if err := client.Check(t.Context(), "fictional-policy"); !errors.Is(err, StepList) {
		t.Errorf("a token GitHub refuses gave %v", err)
	}
}

func TestCheckScansTheDeliveredArchive(t *testing.T) {
	privateKey := "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	for _, trial := range []struct {
		name, material string
	}{
		{"private key", privateKey},
		{"GitHub token", "ghp_" + strings.Repeat("x", 36)},
		{"Stripe secret", "sk_live_" + strings.Repeat("x", 24)},
		{"database password", "postgresql://" + "fictional:fixture-only@db.example.invalid/project"},
		{"Redis password without username", "redis://" + ":fixture-only@cache.example.invalid:6379/0"},
		{"TLS Redis password without username", "rediss://" + ":fixture-only@cache.example.invalid:6379/0"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			archive := fixtureArchive(t,
				fixtureFile{"top/README.md", "Fictional project\n"},
				fixtureFile{"top/src/config.txt", strings.Repeat("x", 4090) + "\n" + trial.material},
			)
			err := checked(t, archive, fixturePolicy, fixtureReached).Check(t.Context(), "fictional-policy")
			if err == nil || err.Error() != "credentials" {
				t.Fatal("the check must return only the credential step")
			}
		})
	}

	archive := fixtureArchive(t,
		fixtureFile{"top/deploy/ignored.txt", privateKey},
		fixtureFile{"top/README.md", "-----BEGIN CERTIFICATE-----\nA public certificate\n"},
		fixtureFile{"top/src/config.txt", "redis://cache.example.invalid:6379/0\n"},
	)
	if err := checked(t, archive, fixturePolicy, fixtureReached).Check(t.Context(), "fictional-policy"); err != nil {
		t.Fatal("the check refused a clean customer archive")
	}
}

func TestCheckRejectsAnUnreadableMember(t *testing.T) {
	archive := fixtureArchive(t, fixtureFile{"top/README.md", "Fictional project\n"})
	directory := bytes.Index(archive, []byte("PK\x01\x02"))
	if directory < 0 {
		t.Fatal("fixture has no central directory")
	}
	checksum := archive[directory+16 : directory+20]
	binary.LittleEndian.PutUint32(checksum, binary.LittleEndian.Uint32(checksum)^1)
	if err := checked(t, archive, fixturePolicy, fixtureReached).Check(t.Context(), "fictional-policy"); !errors.Is(err, StepCode) {
		t.Fatal("the check accepted an incomplete read")
	}
}
