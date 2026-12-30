package projectcode

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Only a complete, paid portal request ID plus a known purpose can identify work
// on a branch alone. Neither a repository name nor a text search is evidence.
var workID = regexp.MustCompile(`^[A-Z2-7]{26}$`)

type workSource struct {
	client            *Client
	token, root, base string
	remaining         int64
}

func (s *workSource) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	if ctx.Err() != nil || s.remaining <= 0 {
		return nil, ErrUnavailable
	}
	data, read, err := s.client.getCounted(ctx, s.token, s.root+path, "application/vnd.github+json", min(s.remaining, limit))
	s.remaining -= read
	return data, err
}

func (s *workSource) read(ctx context.Context, path string, target any) error {
	data, err := s.get(ctx, path, maxAnswer)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, target) != nil {
		return ErrUnavailable
	}
	return nil
}

type commit struct {
	SHA string `json:"sha"`
}

func (s *workSource) pullRef(ctx context.Context, ref string) (string, error) {
	var result struct {
		Ref    string `json:"ref"`
		Object struct {
			commit
			Type string `json:"type"`
		} `json:"object"`
	}
	if err := s.read(ctx, "git/ref/"+ref, &result); err != nil {
		return "", err
	}
	if result.Ref != "refs/"+ref || result.Object.Type != "commit" || !revisionName.MatchString(result.Object.SHA) {
		return "", ErrUnavailable
	}
	return result.Object.SHA, nil
}

// The portal records the pull request against paid work. GitHub's temporary
// merge ref must join the exact default and proposed revisions we observed.
// A closed, conflicting or changing request may lack that proof. Never use
// the temporary merge commit as the customer's code. A delivered change is
// already part of the default revision, possibly through a squash merge.
func (s *workSource) proposed(ctx context.Context, number int) (head string, delivered bool, err error) {
	if number <= 0 || number > 999_999_999 {
		return "", false, ErrUnavailable
	}
	ref := "pull/" + strconv.Itoa(number) + "/"
	head, err = s.pullRef(ctx, ref+"head")
	if errors.Is(err, errNotFound) {
		return s.mergedProposal(ctx, number, "")
	}
	if err != nil || head == s.base {
		return head, err == nil, err
	}
	merge, err := s.pullRef(ctx, ref+"merge")
	if errors.Is(err, errNotFound) {
		// GitHub drops the temporary merge ref when a pull closes.
		// An ancestor of the default revision is already accounted for.
		ahead, compareErr := s.unmerged(ctx, head)
		if compareErr != nil {
			return "", false, compareErr
		}
		if !ahead {
			return head, true, nil
		}
		return s.mergedProposal(ctx, number, head)
	}
	if err != nil {
		return "", false, err
	}
	var test struct {
		commit
		Parents []commit `json:"parents"`
	}
	if err := s.read(ctx, "git/commits/"+merge, &test); err != nil {
		return "", false, err
	}
	if test.SHA != merge || len(test.Parents) != 2 || test.Parents[0].SHA != s.base || test.Parents[1].SHA != head {
		return "", false, errNotFound
	}
	return head, false, nil
}

// A squash merge puts a new commit on the default branch. The numbered
// pull request proves the relationship, and the pinned base proves delivery.
func (s *workSource) mergedProposal(ctx context.Context, number int, observedHead string) (string, bool, error) {
	var pull struct {
		Number      int    `json:"number"`
		State       string `json:"state"`
		Merged      bool   `json:"merged"`
		MergeCommit string `json:"merge_commit_sha"`
		Head        commit `json:"head"`
		Base        struct {
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := s.read(ctx, "pulls/"+strconv.Itoa(number), &pull); err != nil {
		return "", false, err
	}
	repository := strings.TrimSuffix(strings.TrimPrefix(s.root, "/repos/"), "/")
	if pull.Number != number || pull.State != "closed" || !pull.Merged || pull.Base.Repository.FullName != repository ||
		!revisionName.MatchString(pull.Head.SHA) || !revisionName.MatchString(pull.MergeCommit) ||
		(observedHead != "" && pull.Head.SHA != observedHead) {
		return "", false, errNotFound
	}
	if pull.MergeCommit != s.base {
		ahead, err := s.unmerged(ctx, pull.MergeCommit)
		if err != nil {
			return "", false, err
		}
		if ahead {
			return "", false, errNotFound
		}
	}
	return pull.Head.SHA, true, nil
}

type branch struct {
	Name   string `json:"name"`
	Commit commit `json:"commit"`
}

// Require a single local branch for each revision, even for a recorded pull.
// A pull head can otherwise belong to a fork. Keep no names in the download.
func (s *workSource) branches(ctx context.Context) (map[string]string, error) {
	names := make(map[string]string)
	seen := make(map[string]bool)
	haveBase := false
	for page := 1; ; page++ {
		var rows []branch
		if err := s.read(ctx, "branches?per_page=100&page="+strconv.Itoa(page), &rows); err != nil || rows == nil || len(rows) > 100 {
			return nil, ErrUnavailable
		}
		for _, row := range rows {
			sha := row.Commit.SHA
			if row.Name == "" || seen[row.Name] || !revisionName.MatchString(sha) {
				return nil, ErrUnavailable
			}
			seen[row.Name] = true
			if sha == s.base {
				haveBase = true
				continue
			}
			if strings.HasPrefix(row.Name, "dependabot/") || strings.HasPrefix(row.Name, "renovate/") {
				continue
			}
			if _, exists := names[sha]; exists {
				names[sha] = ""
			} else {
				names[sha] = row.Name
			}
		}
		if len(rows) < 100 {
			if !haveBase {
				return nil, ErrUnavailable
			}
			return names, nil
		}
	}
}

// A branch can survive the merge. Include it only if it still has work outside the default branch.
func (s *workSource) unmerged(ctx context.Context, sha string) (bool, error) {
	var comparison struct {
		Status string `json:"status"`
		Ahead  int    `json:"ahead_by"`
		Base   commit `json:"base_commit"`
	}
	if err := s.read(ctx, "compare/"+s.base+"..."+sha+"?per_page=1", &comparison); err != nil {
		return false, err
	}
	if comparison.Base.SHA == s.base {
		if comparison.Status == "behind" && comparison.Ahead == 0 {
			return false, nil
		}
		if comparison.Ahead > 0 && (comparison.Status == "ahead" || comparison.Status == "diverged") {
			return true, nil
		}
	}
	return false, errNotFound
}

type change struct {
	revision, purpose string
	review            bool
}

func (s *workSource) selectWork(ctx context.Context, paidIDs []string, pulls []int) ([]change, bool, error) {
	names, err := s.branches(ctx)
	if err != nil {
		return nil, false, ErrUnavailable
	}
	proposed, delivered := map[string]bool{}, map[string]bool{}
	omitted := false
	for _, number := range pulls {
		head, done, err := s.proposed(ctx, number)
		if done {
			delivered[head] = true
			continue
		}
		if err != nil && !errors.Is(err, errNotFound) {
			return nil, false, ErrUnavailable
		}
		if err != nil || names[head] == "" {
			omitted = true
			continue
		}
		proposed[head] = true
	}
	var selected []change
	for _, sha := range slices.Sorted(maps.Keys(names)) {
		if delivered[sha] {
			continue // Its branch can stay after the merge.
		}
		name := names[sha]
		item := change{revision: sha, review: proposed[sha]}
		if strings.HasPrefix(name, "work/") {
			id, purpose, _ := strings.Cut(strings.TrimPrefix(name, "work/"), "/")
			if purpose == "" || workPurposes[purpose] == "" || !slices.Contains(paidIDs, id) {
				omitted = true
				continue
			}
			item.purpose = purpose
		} else if !item.review || name == "" {
			omitted = true
			continue
		}
		if !item.review {
			ahead, err := s.unmerged(ctx, sha)
			if err != nil && !errors.Is(err, errNotFound) {
				return nil, false, ErrUnavailable
			}
			if !ahead {
				omitted = omitted || err != nil
				continue
			}
		}
		selected = append(selected, item)
	}
	return selected, omitted, nil
}
