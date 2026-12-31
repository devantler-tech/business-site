package delivery

// cspell:words Tiderne

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

const (
	repository  = "example/bakery"
	reviewed    = "1111111111111111111111111111111111111111"
	landed      = "2222222222222222222222222222222222222222"
	pullPath    = "/repos/" + repository + "/pulls/3"
	rolloutPath = "/repos/" + repository + "/commits/" + landed + "/statuses?per_page=100"
	pageDigest  = "fictional page digest"
)

func fictionalRecord() *Record {
	return &Record{
		Lease: workerapi.Lease{
			Item: "opening-hours", Class: "feature", Fence: 7, Event: 3, Repository: repository, Task: "Show the opening hours",
		},
		Pull: 3, Worker: workerapi.Actor("https://worker.example.invalid", "fictional"), WorkerLogin: "bakery-worker[bot]",
		Reviewers: []string{"bakery-reviewer[bot]"}, Checks: []Check{{Name: "Tests", App: "github-actions"}},
		Rollout: "bakery/production", Deployer: "bakery-release[bot]", URL: "https://bakery.example.com/hours",
		Shows: []string{"Open every day from 7 to 17"}, Gone: []string{"Closed on Mondays"},
		SummaryEN: "The opening hours are online.", SummaryDA: "Tiderne er online.",
	}
}

// fakeGitHub answers each address with one fixed text and counts the reads.
type fakeGitHub struct {
	answers map[string]string
	reads   map[string]int
	onRead  func(address string, count int)
}

func newFakeGitHub() *fakeGitHub {
	checks := func(commit string) string {
		return "/repos/" + repository + "/commits/" + commit + "/check-runs?check_name=Tests&filter=latest&per_page=100"
	}
	passed := `{"total_count":1,"check_runs":[{"name":"Tests","status":"completed","conclusion":"success","app":{"slug":"github-actions"}}]}`
	return &fakeGitHub{reads: map[string]int{}, answers: map[string]string{
		pullPath: `{"merged":true,"merged_by":{"login":"bakery-release[bot]"},"merge_commit_sha":"` + landed + `","commits":1,
			"head":{"sha":"` + reviewed + `","repo":{"full_name":"` + repository + `"}},"base":{"ref":"main","repo":{"default_branch":"main"}}}`,
		pullPath + "/commits?per_page=100": `[{"sha":"` + reviewed + `","author":{"login":"bakery-worker[bot]"},
			"committer":{"login":"web-flow"},"commit":{"verification":{"verified":true}}}]`,
		pullPath + "/reviews?per_page=100": `[{"user":{"login":"bakery-reviewer[bot]","id":42},"state":"APPROVED","commit_id":"` + reviewed + `"}]`,
		checks(reviewed):                   passed,
		checks(landed):                     passed,
		"/repos/" + repository + "/git/commits/" + reviewed: `{"tree":{"sha":"same"}}`,
		"/repos/" + repository + "/git/commits/" + landed:   `{"tree":{"sha":"same"}}`,
		rolloutPath: `[{"id":10,"context":"preview","state":"failure","creator":{"login":"bakery-release[bot]"}},
			{"id":9,"context":"bakery/production","state":"success","creator":{"login":"bakery-release[bot]"}}]`,
	}}
}

func (g *fakeGitHub) change(t *testing.T, address, before, after string) {
	t.Helper()
	if !strings.Contains(g.answers[address], before) {
		t.Fatalf("%s has no %q to change", address, before)
	}
	g.answers[address] = strings.ReplaceAll(g.answers[address], before, after)
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	address := r.URL.RequestURI()
	g.reads[address]++
	if g.onRead != nil {
		g.onRead(address, g.reads[address])
	}
	answer, known := g.answers[address]
	if !known || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fictional-token" {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write([]byte(answer))
}

const livePage = `<html><head><title>Closed on Mondays</title></head><body><h1>Hours</h1>
	<p>Open <b>every</b> day
	from 7 to 17</p><script>"Closed on Mondays"</script></body></html>`

func sign(t *testing.T, github *fakeGitHub, record *Record, page string) (string, error) {
	t.Helper()
	server := httptest.NewServer(github)
	t.Cleanup(server.Close)
	signer := Signer{
		Key:    ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)),
		GitHub: GitHub{Client: server.Client(), Address: server.URL, Token: "fictional-token"},
		Page: func(_ context.Context, address string) ([]byte, string) {
			if address != record.URL || page == "" {
				return nil, ""
			}
			return []byte(page), pageDigest
		},
	}
	return signer.Sign(t.Context(), record)
}

func TestSignsAChangeThatIsLive(t *testing.T) {
	receipt, err := sign(t, newFakeGitHub(), fictionalRecord(), livePage)
	if err != nil || strings.Count(receipt, ".") != 1 {
		t.Fatalf("no receipt for a delivered change: %v", err)
	}
	t.Run("again gives the same signed facts", func(t *testing.T) {
		if again, err := sign(t, newFakeGitHub(), fictionalRecord(), livePage); err != nil || len(again) != len(receipt) {
			t.Fatal("a second reading of the same facts differs", err)
		}
	})
	t.Run("other work landed in between and was tested", func(t *testing.T) {
		github := newFakeGitHub()
		github.change(t, "/repos/"+repository+"/git/commits/"+landed, "same", "combined")
		if _, err := sign(t, github, fictionalRecord(), livePage); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMissingEvidenceKeepsTheWorkOpen(t *testing.T) {
	const commits, reviews = pullPath + "/commits?per_page=100", pullPath + "/reviews?per_page=100"
	checks := "/repos/" + repository + "/commits/" + reviewed + "/check-runs?check_name=Tests&filter=latest&per_page=100"
	for _, tc := range []struct {
		name                   string
		want                   Refusal
		address, before, after string
	}{
		{"not merged", Merge, pullPath, `"merged":true`, `"merged":false`},
		{"another branch", Merge, pullPath, `"ref":"main"`, `"ref":"preview"`},
		{"from a copy of the repository", Merge, pullPath, `"full_name":"example/`, `"full_name":"stranger/`},
		{"merged by the worker", Merge, pullPath, "bakery-release[bot]", "Bakery-Worker[bot]"},
		{"another author", Author, commits, `"author":{"login":"bakery-worker[bot]"`, `"author":{"login":"bakery-reviewer[bot]"`},
		{"another committer", Author, commits, "web-flow", "stranger"},
		{"unsigned commit", Author, commits, `"verified":true`, `"verified":false`},
		{"commits left out", Unreadable, pullPath, `"commits":1`, `"commits":2`},
		{"head moved", Unreadable, commits, reviewed, landed},
		{"review of another revision", Review, reviews, reviewed, landed},
		{"unknown reviewer", Review, reviews, "bakery-reviewer[bot]", "stranger"},
		{"only a comment", Review, reviews, "APPROVED", "COMMENTED"},
		{"dismissed approval", Review, reviews, "APPROVED", "DISMISSED"},
		{"asks for changes", Review, reviews, "APPROVED", "CHANGES_REQUESTED"},
		{"failing check", Checks, checks, `"success"`, `"failure"`},
		{"skipped check", Checks, checks, `"success"`, `"skipped"`},
		{"unfinished check", Checks, checks, `"completed"`, `"in_progress"`},
		{"check from another app", Checks, checks, `"slug":"github-actions"`, `"slug":"stranger"`},
		{"checks left out", Unreadable, checks, `"total_count":1`, `"total_count":2`},
		{"not rolled out yet", Deployment, rolloutPath, `"bakery/production"`, `"bakery/preview"`},
		{"rollout failed", Deployment, rolloutPath, `"success"`, `"failure"`},
		{"rollout reported by the worker", Deployment, rolloutPath, `"success","creator":{"login":"bakery-release[bot]"`, `"success","creator":{"login":"bakery-worker[bot]"`},
		{"rollout failed after a good one", Deployment, rolloutPath, `"context":"preview"`, `"context":"bakery/production"`},
		{"unreadable answer", Unreadable, rolloutPath, `[{`, `{`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := newFakeGitHub()
			github.change(t, tc.address, tc.before, tc.after)
			receipt, err := sign(t, github, fictionalRecord(), livePage)
			if receipt != "" || !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
	t.Run("a missing answer", func(t *testing.T) {
		for address := range newFakeGitHub().answers {
			if strings.Contains(address, landed+"/check-runs") {
				continue // Only read when other work landed in between.
			}
			github := newFakeGitHub()
			delete(github.answers, address)
			if receipt, err := sign(t, github, fictionalRecord(), livePage); receipt != "" || !errors.Is(err, Unreadable) {
				t.Errorf("signed without %s: %v", address, err)
			}
		}
	})
	t.Run("combined result failed its checks", func(t *testing.T) {
		github := newFakeGitHub()
		github.change(t, "/repos/"+repository+"/git/commits/"+landed, "same", "combined")
		github.change(t, strings.Replace(checks, reviewed, landed, 1), `"success"`, `"failure"`)
		if receipt, err := sign(t, github, fictionalRecord(), livePage); receipt != "" || !errors.Is(err, Checks) {
			t.Error(err)
		}
	})
	t.Run("new rollout report while the page was read", func(t *testing.T) {
		github := newFakeGitHub()
		github.onRead = func(address string, count int) {
			if address == rolloutPath && count == 2 {
				github.change(t, rolloutPath, `"id":9`, `"id":11`)
			}
		}
		if receipt, err := sign(t, github, fictionalRecord(), livePage); receipt != "" || !errors.Is(err, Deployment) {
			t.Error(err)
		}
	})
	t.Run("approval followed by a request for changes", func(t *testing.T) {
		github := newFakeGitHub()
		github.change(t, reviews, "}]", `},{"user":{"login":"bakery-reviewer[bot]","id":42},"state":"CHANGES_REQUESTED","commit_id":"`+reviewed+`"}]`)
		if receipt, err := sign(t, github, fictionalRecord(), livePage); receipt != "" || !errors.Is(err, Review) {
			t.Error(err)
		}
	})
}

func TestThePageMustShowWhatWasAskedFor(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		want       Refusal
	}{
		{"no page", "", Website},
		{"wrong hours", strings.Replace(livePage, "17", "18", 1), Acceptance},
		{"only in a script", `<body><script>Open every day from 7 to 17</script></body>`, Acceptance},
		{"only in the title", `<head><title>Open every day from 7 to 17</title></head><body>Hours</body>`, Acceptance},
		{"after a nested template", `<body><template><template></template>Open every day from 7 to 17</template></body>`, Acceptance},
		{"in a hidden part", `<body><div hidden><p>Open every day from 7 to 17</p></div></body>`, Acceptance},
		{"only in a comment", `<body><!-- Open every day from 7 to 17 --></body>`, Acceptance},
		{"the old text is still there", strings.Replace(livePage, "Hours", "Closed <br/> on Mondays", 1), Acceptance},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if receipt, err := sign(t, newFakeGitHub(), fictionalRecord(), tc.page); receipt != "" || !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAnIncompleteRecordReadsNothing(t *testing.T) {
	for name, change := range map[string]func(*Record){
		"no acceptance test":           func(r *Record) { r.Shows = nil },
		"empty acceptance test":        func(r *Record) { r.Shows = []string{" "} },
		"no required checks":           func(r *Record) { r.Checks = nil },
		"check from any app":           func(r *Record) { r.Checks[0].App = "" },
		"no reviewers":                 func(r *Record) { r.Reviewers = nil },
		"worker as reviewer":           func(r *Record) { r.Reviewers = append(r.Reviewers, "Bakery-Worker[bot]") },
		"worker as release system":     func(r *Record) { r.Deployer = r.WorkerLogin },
		"another path in the forge":    func(r *Record) { r.Lease.Repository = "example/bakery/../other" },
		"address with a query":         func(r *Record) { r.URL += "?preview" },
		"internal address":             func(r *Record) { r.URL = "https://127.0.0.1/" },
		"worker without an identity":   func(r *Record) { r.Worker = "worker" },
		"text on two lines":            func(r *Record) { r.SummaryDA = "Tiderne er\nonline." },
		"text with a link":             func(r *Record) { r.SummaryEN = "See https://example.com" },
		"text that is too long":        func(r *Record) { r.SummaryEN = strings.Repeat("a", 181) },
		"suggestion with other limits": func(r *Record) { r.Lease.Suggestion = &workerapi.SuggestionTask{} },
	} {
		t.Run(name, func(t *testing.T) {
			record, github := fictionalRecord(), newFakeGitHub()
			change(record)
			if receipt, err := sign(t, github, record, livePage); receipt != "" || !errors.Is(err, Order) || len(github.reads) != 0 {
				t.Errorf("got %v after %d reads", err, len(github.reads))
			}
		})
	}
}

func TestTheRecordSurvivesItsOwnFormat(t *testing.T) {
	data, err := json.Marshal(fictionalRecord())
	if err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil || !record.complete() {
		t.Fatal("the written record can't be read back", err)
	}
}
