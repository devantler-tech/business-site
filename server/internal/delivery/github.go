package delivery

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// GitHub reads one repository's records. It writes nothing.
type GitHub struct {
	Client  *http.Client
	Address string // https://api.github.com outside tests
	Token   string
}

const (
	answerLimit = 4 << 20
	pageSize    = 100
	// GitHub signs the merges and web edits it makes with this account.
	webCommitter = "web-flow"
)

type account struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

func sameLogin(a, b string) bool { return strings.EqualFold(a, b) }

// read refuses anything but one complete answer from the address it asked.
func (g GitHub) read(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, g.Address+path, http.NoBody)
	if err != nil || g.Client == nil {
		return Unreadable
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+g.Token)
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := *g.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return Unreadable
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, answerLimit+1))
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil || response.StatusCode != http.StatusOK ||
		len(body) > answerLimit || json.Unmarshal(body, into) != nil {
		return Unreadable
	}
	return nil
}

// landedChange is the reviewed head and the commit that carries it on the
// default branch.
type landedChange struct{ head, landed, reviewer string }

func (s Signer) change(ctx context.Context, record *Record) (landedChange, error) {
	repository := "/repos/" + record.Lease.Repository
	pull := repository + "/pulls/" + strconv.FormatInt(record.Pull, 10)
	var merged struct {
		Merged   bool    `json:"merged"`
		MergedBy account `json:"merged_by"`
		Landed   string  `json:"merge_commit_sha"`
		Commits  int     `json:"commits"`
		Head     struct {
			SHA  string `json:"sha"`
			Repo struct {
				Name string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref  string `json:"ref"`
			Repo struct {
				Default string `json:"default_branch"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := s.GitHub.read(ctx, pull, &merged); err != nil {
		return landedChange{}, err
	}
	if !merged.Merged || merged.Landed == "" || merged.Base.Ref == "" || merged.Base.Ref != merged.Base.Repo.Default ||
		!strings.EqualFold(merged.Head.Repo.Name, record.Lease.Repository) ||
		merged.MergedBy.Login == "" || sameLogin(merged.MergedBy.Login, record.WorkerLogin) {
		return landedChange{}, Merge
	}
	change := landedChange{head: merged.Head.SHA, landed: merged.Landed}
	if err := s.authors(ctx, record, pull, change.head, merged.Commits); err != nil {
		return landedChange{}, err
	}
	reviewer, err := s.review(ctx, record, pull, change.head)
	if err != nil {
		return landedChange{}, err
	}
	change.reviewer = reviewer
	if err := s.checks(ctx, record, repository, change.head); err != nil {
		return landedChange{}, err
	}
	same, err := s.sameFiles(ctx, repository, change)
	if err != nil {
		return landedChange{}, err
	}
	if !same {
		// Other work landed in between, so the result needs its own passing checks.
		return change, s.checks(ctx, record, repository, change.landed)
	}
	return change, nil
}

func (s Signer) authors(ctx context.Context, record *Record, pull, head string, total int) error {
	var commits []struct {
		SHA       string  `json:"sha"`
		Author    account `json:"author"`
		Committer account `json:"committer"`
		Commit    struct {
			Verification struct {
				Verified bool `json:"verified"`
			} `json:"verification"`
		} `json:"commit"`
	}
	if err := s.GitHub.read(ctx, pull+"/commits?per_page="+strconv.Itoa(pageSize), &commits); err != nil {
		return err
	}
	if len(commits) == 0 || len(commits) != total || commits[len(commits)-1].SHA != head {
		return Unreadable // A longer change is not read in part.
	}
	for i := range commits {
		commit := &commits[i]
		if !commit.Commit.Verification.Verified || !sameLogin(commit.Author.Login, record.WorkerLogin) ||
			!sameLogin(commit.Committer.Login, record.WorkerLogin) && commit.Committer.Login != webCommitter {
			return Author
		}
	}
	return nil
}

// review returns the independent reviewer of exactly this head. A reviewer's
// last decision counts, and one that asks for changes stops the receipt.
func (s Signer) review(ctx context.Context, record *Record, pull, head string) (string, error) {
	var reviews []struct {
		User   account `json:"user"`
		State  string  `json:"state"`
		Commit string  `json:"commit_id"`
	}
	if err := s.GitHub.read(ctx, pull+"/reviews?per_page="+strconv.Itoa(pageSize), &reviews); err != nil {
		return "", err
	}
	if len(reviews) == pageSize {
		return "", Unreadable // The last decisions could be on the next page.
	}
	last := make(map[int64]string)
	for _, review := range reviews {
		if review.State == "COMMENTED" || review.User.ID == 0 ||
			!slices.ContainsFunc(record.Reviewers, func(login string) bool { return sameLogin(login, review.User.Login) }) {
			continue
		}
		last[review.User.ID] = review.State
		if review.State == "APPROVED" && review.Commit != head {
			last[review.User.ID] = "OUTDATED"
		}
	}
	reviewer := ""
	for id, state := range last {
		switch state {
		case "CHANGES_REQUESTED":
			return "", Review
		case "APPROVED":
			name := workerapi.Actor("https://github.com", strconv.FormatInt(id, 10))
			if reviewer == "" || name < reviewer { // The same facts give the same receipt.
				reviewer = name
			}
		}
	}
	if reviewer == "" {
		return "", Review
	}
	return reviewer, nil
}

func (s Signer) checks(ctx context.Context, record *Record, repository, commit string) error {
	for _, required := range record.Checks {
		var found struct {
			Total int `json:"total_count"`
			Runs  []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
				App        struct {
					Slug string `json:"slug"`
				} `json:"app"`
			} `json:"check_runs"`
		}
		query := url.Values{"check_name": {required.Name}, "filter": {"latest"}, "per_page": {strconv.Itoa(pageSize)}}
		if err := s.GitHub.read(ctx, repository+"/commits/"+url.PathEscape(commit)+"/check-runs?"+query.Encode(), &found); err != nil {
			return err
		}
		if found.Total != len(found.Runs) {
			return Unreadable
		}
		passed := false
		for _, run := range found.Runs {
			if run.Name != required.Name || run.App.Slug != required.App {
				continue
			}
			if run.Status != "completed" || run.Conclusion != "success" {
				return Checks
			}
			passed = true
		}
		if !passed {
			return Checks
		}
	}
	return nil
}

// sameFiles tells if what landed is file for file what was reviewed.
func (s Signer) sameFiles(ctx context.Context, repository string, change landedChange) (bool, error) {
	var trees [2]string
	for i, commit := range []string{change.head, change.landed} {
		var found struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		}
		if err := s.GitHub.read(ctx, repository+"/git/commits/"+url.PathEscape(commit), &found); err != nil {
			return false, err
		}
		if found.Tree.SHA == "" {
			return false, Unreadable
		}
		trees[i] = found.Tree.SHA
	}
	return trees[0] == trees[1], nil
}

// deployment returns the newest rollout status of the landed commit, when the
// release system reported that production runs it and is healthy.
func (s Signer) deployment(ctx context.Context, record *Record, landed string) (int64, error) {
	var statuses []struct {
		ID      int64   `json:"id"`
		Context string  `json:"context"`
		State   string  `json:"state"`
		Creator account `json:"creator"`
	}
	// GitHub gives the newest first.
	path := "/repos/" + record.Lease.Repository + "/commits/" + url.PathEscape(landed) + "/statuses?per_page=" + strconv.Itoa(pageSize)
	if err := s.GitHub.read(ctx, path, &statuses); err != nil {
		return 0, err
	}
	for _, status := range statuses {
		if status.Context != record.Rollout {
			continue
		}
		if status.ID == 0 || status.State != "success" || !sameLogin(status.Creator.Login, record.Deployer) {
			break
		}
		return status.ID, nil
	}
	return 0, Deployment
}
