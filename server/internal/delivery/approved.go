package delivery

import (
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// Approval contains the text the operator approves with the work.
type Approval struct {
	URL       string   `json:"url"`
	Shows     []string `json:"shows"`
	Gone      []string `json:"gone"`
	SummaryEN string   `json:"summaryEN"`
	SummaryDA string   `json:"summaryDA"`
}

// Empty permits an operator to use the ordinary approval and closure paths.
func (a Approval) Empty() bool {
	return a.URL == "" && len(a.Shows) == 0 && len(a.Gone) == 0 && a.SummaryEN == "" && a.SummaryDA == ""
}

// ProjectPolicy holds the operator's project-specific evidence sources.
type ProjectPolicy struct {
	Repository  string   `json:"repository"`
	Origin      string   `json:"origin"`
	WorkerLogin string   `json:"workerLogin"`
	Reviewers   []string `json:"reviewers"`
	Checks      []Check  `json:"checks"`
	Rollout     string   `json:"rollout"`
	Deployer    string   `json:"deployer"`
}

// ApprovedRecord is the immutable snapshot saved with a work approval.
type ApprovedRecord struct {
	Project    ProjectPolicy `json:"project"`
	Acceptance Approval      `json:"acceptance"`
}

// ParseProjectPolicies reads the operator's provisioned project settings.
func ParseProjectPolicies(raw string) (map[string]ProjectPolicy, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 16384 {
		return nil, Order
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var entries []ProjectPolicy
	if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF || entries == nil || len(entries) > 20 {
		return nil, Order
	}
	policies := make(map[string]ProjectPolicy, len(entries))
	for _, entry := range entries {
		if _, exists := policies[entry.Repository]; exists || !entry.valid() {
			return nil, Order
		}
		policies[entry.Repository] = entry
	}
	return policies, nil
}

func (p ProjectPolicy) valid() bool {
	origin, err := url.Parse(p.Origin)
	if err != nil || origin == nil || p.Origin != "https://"+origin.Host || !websitecheck.ValidAddress(p.Origin+"/") {
		return false
	}
	record := ApprovedRecord{Project: p}.input()
	return repositoryName.MatchString(p.Repository) && record.policyComplete() && len(p.Reviewers) <= 16 && len(p.Checks) <= 24
}

// Approve records an acceptance test on the configured production site only.
func (p ProjectPolicy) Approve(a Approval) (*ApprovedRecord, error) {
	approved := &ApprovedRecord{Project: p, Acceptance: a}
	page, err := url.Parse(a.URL)
	if err != nil || page == nil || page.Scheme+"://"+page.Host != p.Origin || !p.valid() ||
		!approved.input().acceptanceComplete() || len(a.URL) > 2048 || len(a.Shows) > 16 || len(a.Gone) > 16 ||
		slices.ContainsFunc(slices.Concat(a.Shows, a.Gone), invalidAcceptanceText) {
		return nil, Order
	}
	return approved, nil
}

func invalidAcceptanceText(s string) bool {
	return len(s) > 500 || strings.ContainsFunc(s, unicode.IsControl)
}

func (a ApprovedRecord) input() Record {
	return Record{
		WorkerLogin: a.Project.WorkerLogin, Reviewers: a.Project.Reviewers, Checks: a.Project.Checks,
		Rollout: a.Project.Rollout, Deployer: a.Project.Deployer, URL: a.Acceptance.URL,
		Shows: a.Acceptance.Shows, Gone: a.Acceptance.Gone,
		SummaryEN: a.Acceptance.SummaryEN, SummaryDA: a.Acceptance.SummaryDA,
	}
}

// ForLease combines the approved snapshot with the server-read window.
func (a ApprovedRecord) ForLease(lease workerapi.Lease, worker string, pull int64) (*Record, error) {
	record := a.input()
	record.Lease, record.Worker, record.Pull = lease, worker, pull
	if lease.Repository != a.Project.Repository || !record.complete() {
		return nil, Order
	}
	return &record, nil
}
