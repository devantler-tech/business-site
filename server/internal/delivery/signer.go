// Package delivery signs that a customer's change is live. It reads each
// result from the system that produced it and signs nothing that it was told.
package delivery

// cspell:words noscript

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// Refusal names the evidence that is missing. It holds no customer text.
type Refusal string

func (r Refusal) Error() string { return "no receipt: " + string(r) }

// The reasons that keep a customer's work open.
const (
	Order      Refusal = "the approved record is incomplete"
	Unreadable Refusal = "GitHub did not give a complete answer"
	Merge      Refusal = "the change is not on the default branch through another account"
	Author     Refusal = "someone other than the worker wrote part of the change"
	Review     Refusal = "no independent account approved the final change"
	Checks     Refusal = "a required check did not pass"
	Deployment Refusal = "production has not reported a healthy rollout of the change"
	Website    Refusal = "the page could not be read"
	Acceptance Refusal = "the page does not show what was asked for"
)

// Record is the approved delivery record. It comes from a protected source, never
// from the worker or the change. It says what to check and where, not the results.
type Record struct {
	Lease workerapi.Lease `json:"lease"`
	Pull  int64           `json:"pull"`
	// Worker is the worker's own identity in the portal, as workerapi.Actor gives it.
	Worker string `json:"worker"`
	// WorkerLogin is the only GitHub account that may have written the change.
	WorkerLogin string `json:"workerLogin"`
	// Reviewers are the GitHub accounts whose approval counts.
	Reviewers []string `json:"reviewers"`
	Checks    []Check  `json:"checks"`
	// Rollout names the commit status that says production runs a commit, and
	// Deployer is the account of the release system that reports it.
	Rollout  string `json:"rollout"`
	Deployer string `json:"deployer"`
	URL      string `json:"url"`
	// Shows and Gone are the acceptance test: words a visitor must and must not see.
	Shows     []string `json:"shows"`
	Gone      []string `json:"gone"`
	SummaryEN string   `json:"summaryEN"`
	SummaryDA string   `json:"summaryDA"`
}

// Check is one required check and the GitHub App that must have reported it.
type Check struct {
	Name string `json:"name"`
	App  string `json:"app"`
}

// Signer holds the key and reads the evidence.
type Signer struct {
	Key    ed25519.PrivateKey
	GitHub GitHub
	// Page reads the live page. It is websitecheck.Page outside tests.
	Page func(ctx context.Context, address string) (body []byte, digest string)
}

// Sign returns a receipt when every result is there. It returns a Refusal otherwise.
func (s Signer) Sign(ctx context.Context, record *Record) (string, error) {
	if !record.complete() || len(s.Key) != ed25519.PrivateKeySize || s.Page == nil {
		return "", Order
	}
	change, err := s.change(ctx, record)
	if err != nil {
		return "", err
	}
	before, err := s.deployment(ctx, record, change.landed)
	if err != nil {
		return "", err
	}
	// The receipt's age counts from before the page was read.
	issued := time.Now().Unix()
	body, digest := s.Page(ctx, record.URL)
	if digest == "" {
		return "", Website
	}
	if !record.accepts(visibleText(body)) {
		return "", Acceptance
	}
	after, err := s.deployment(ctx, record, change.landed)
	if err != nil {
		return "", err
	}
	if before != after {
		return "", Deployment // It changed while the page was read.
	}
	receipt := workerapi.Receipt{
		Item: record.Lease.Item, Class: record.Lease.Class, Fence: record.Lease.Fence, Event: record.Lease.Event,
		Worker: record.Worker, Issued: issued,
		Reference: "https://github.com/" + record.Lease.Repository + "/pull/" + strconv.FormatInt(record.Pull, 10),
		Head:      change.head,
		// Every commit is by the worker's own GitHub account, so its portal identity names the author.
		Author: record.Worker, ChecksPassed: change.head,
		Reviewer: change.reviewer, Approved: change.head,
		Deployed: change.head, URL: record.URL, AcceptancePassed: change.head,
		RequestSHA256: record.Lease.RequestDigest(), PageSHA256: digest,
		SummaryEN: record.SummaryEN, SummaryDA: record.SummaryDA,
	}
	return receipt.Sign(s.Key), nil
}

var (
	repositoryName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	actorDigest    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func (r *Record) complete() bool {
	// A Pace suggestion has a receipt of its own with more to check.
	return r != nil && r.Lease.Suggestion == nil && r.Lease.Item != "" && r.Lease.Fence > 0 &&
		repositoryName.MatchString(r.Lease.Repository) && r.Pull > 0 &&
		actorDigest.MatchString(r.Worker) && r.policyComplete() && r.acceptanceComplete()
}

func (r Record) policyComplete() bool {
	return r.WorkerLogin != "" && r.Rollout != "" &&
		r.Deployer != "" && !sameLogin(r.Deployer, r.WorkerLogin) &&
		len(r.Reviewers) > 0 && !slices.Contains(r.Reviewers, "") &&
		!slices.ContainsFunc(r.Reviewers, func(login string) bool { return sameLogin(login, r.WorkerLogin) }) &&
		len(r.Checks) > 0 && !slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Name == "" || c.App == "" })
}

func (r Record) acceptanceComplete() bool {
	return websitecheck.ValidAddress(r.URL) && !strings.Contains(r.URL, "?") &&
		// A page that only answers proves nothing about the request.
		len(r.Shows) > 0 && !slices.ContainsFunc(slices.Concat(r.Shows, r.Gone), func(words string) bool { return plain(words) == "" }) &&
		workerapi.ValidSummary(r.SummaryEN) && workerapi.ValidSummary(r.SummaryDA)
}

func (r *Record) accepts(text string) bool {
	seen := func(words string) bool { return strings.Contains(text, plain(words)) }
	return !slices.ContainsFunc(r.Shows, func(words string) bool { return !seen(words) }) &&
		!slices.ContainsFunc(r.Gone, seen)
}

// plain puts one space between words, as a browser does.
func plain(text string) string { return strings.Join(strings.Fields(text), " ") }

// visibleText leaves out what a visitor never sees. Words hidden by a style
// sheet still count, so an acceptance test can't prove that something is visible.
func visibleText(body []byte) string {
	page, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return ""
	}
	var text strings.Builder
	addVisible(&text, page)
	return plain(text.String())
}

func addVisible(text *strings.Builder, node *html.Node) {
	switch node.Type {
	case html.TextNode:
		text.WriteString(node.Data)
		return
	case html.ElementNode:
		if slices.Contains([]string{"head", "script", "style", "template", "noscript"}, node.Data) ||
			slices.ContainsFunc(node.Attr, func(a html.Attribute) bool { return a.Key == "hidden" }) {
			return
		}
	}
	// Words in separate blocks stay apart. A word with part of it in bold stays in one piece.
	inline := slices.Contains([]string{"a", "abbr", "b", "em", "i", "mark", "small", "span", "strong", "sub", "sup", "u"}, node.Data)
	if !inline {
		text.WriteByte(' ')
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		addVisible(text, child)
	}
	if !inline {
		text.WriteByte(' ')
	}
}
