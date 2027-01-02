package identity

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// Neither a preview nor an ordinary delivery receipt authorizes publication.
const (
	suggestionPreviewDomain = "portal-suggestion-preview-v1."
	suggestionLiveDomain    = "portal-suggestion-live-v1."
)

type suggestionPreview struct {
	Idea, Head, Reference, URL, Fingerprint string
	EN, DA                                  suggestionCopy
	Sources                                 []string
	ScopeSHA256                             string
	SafeForAutomatic                        bool
}

type suggestionCopy struct {
	What   string `json:"what"`
	Why    string `json:"why"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func (c suggestionCopy) valid(summary string) bool {
	if c.What != summary || c.Before == c.After {
		return false
	}
	for _, line := range []string{c.What, c.Why, c.Before, c.After} {
		if !workerapi.ValidSummary(line) || questionRefusal(line) != "" {
			return false
		}
	}
	return true
}

// The independent release service must check each exception in #2197,
// plus the stricter cost and add-on limits for suggestions, at both steps.
type suggestionClearance struct {
	WithinAgreement    bool `json:"withinAgreement"`
	Supported          bool `json:"supported"`
	SameInfrastructure bool `json:"sameInfrastructure"`
	SamePriceAndTerms  bool `json:"samePriceAndTerms"`
	LawfulSameData     bool `json:"lawfulSameData"`
	SecurityPreserved  bool `json:"securityPreserved"`
	Reversible         bool `json:"reversible"`
	NoDoubt            bool `json:"noDoubt"`
	NoAddon            bool `json:"noAddon"`
	NoExtraCost        bool `json:"noExtraCost"`
}

func (c suggestionClearance) valid() bool {
	return c.WithinAgreement && c.Supported && c.SameInfrastructure && c.SamePriceAndTerms &&
		c.LawfulSameData && c.SecurityPreserved && c.Reversible && c.NoDoubt && c.NoAddon && c.NoExtraCost
}

// Separate from the maintainer's exceptions. Only a signed positive finding
// for every category permits publication without an individual answer.
type suggestionAssessment struct {
	SamePrices            bool `json:"samePrices"`
	SameContactDetails    bool `json:"sameContactDetails"`
	SameOpeningHours      bool `json:"sameOpeningHours"`
	SameLegalText         bool `json:"sameLegalText"`
	NoNewClaims           bool `json:"noNewClaims"`
	SameSignIn            bool `json:"sameSignIn"`
	SamePayment           bool `json:"samePayment"`
	SamePersonalDataForms bool `json:"samePersonalDataForms"`
	NoRemoval             bool `json:"noRemoval"`
}

func (a *suggestionAssessment) safe() bool {
	return a != nil && a.SamePrices && a.SameContactDetails && a.SameOpeningHours &&
		a.SameLegalText && a.NoNewClaims && a.SameSignIn && a.SamePayment && a.SamePersonalDataForms && a.NoRemoval
}

type suggestionSignal struct {
	Source   string `json:"source"`
	Evidence string `json:"evidenceSHA256"`
}

type suggestionPreviewReceipt struct {
	workReceipt
	Project           string                `json:"project"`
	Idea              string                `json:"idea"`
	Signals           []suggestionSignal    `json:"signals"`
	VisitorsAvailable bool                  `json:"visitorsAvailable"`
	EN                suggestionCopy        `json:"en"`
	DA                suggestionCopy        `json:"da"`
	Clearance         suggestionClearance   `json:"clearance"`
	Assessment        *suggestionAssessment `json:"assessment,omitempty"`
}

// Return only the names of independently verified sources. Keep private
// records, measurements and visitor counts out of the portal response.
func (r suggestionPreviewReceipt) sources(held *workLease) []string {
	seen := make(map[string]bool)
	var sources []string
	for _, signal := range r.Signals {
		switch signal.Source {
		case "goals":
			if strings.TrimSpace(held.Suggestion.Goals) == "" || signal.Evidence != workProofDigest(held.Suggestion.Goals) {
				return nil
			}
		case "scope":
			if strings.TrimSpace(held.Scope) == "" || signal.Evidence != workProofDigest(held.Scope) {
				return nil
			}
		case "requests", "answers":
			prefix := strings.TrimSuffix(signal.Source, "s") + ": "
			if !slices.ContainsFunc(held.Suggestion.History, func(entry string) bool {
				text, ok := strings.CutPrefix(entry, prefix)
				return ok && strings.TrimSpace(text) != "" && signal.Evidence == workProofDigest(entry)
			}) {
				return nil
			}
		case "faults", "accessibility", "speed", "visitors":
		default:
			return nil
		}
		if seen[signal.Source] || !validWorkDigest(signal.Evidence) {
			return nil
		}
		seen[signal.Source] = true
		sources = append(sources, signal.Source)
	}
	if seen["visitors"] != r.VisitorsAvailable {
		return nil
	}
	return sources
}

func (s *Foundation) verifySuggestionPreview(ctx context.Context, held *workLease, worker, raw string) (suggestionPreview, error) {
	if s.workers == nil || held == nil || held.Class != workFeature || held.Suggestion == nil ||
		held.Suggestion.Step != "build" || held.Suggestion.Automatic || held.Suggestion.Preview != "" || held.Suggestion.Project == "" ||
		!time.Now().Before(held.Expires) {
		return suggestionPreview{}, workStopped
	}
	v := s.workers.proof
	r, ok := decodeWorkReceipt[suggestionPreviewReceipt](v, suggestionPreviewDomain, raw)
	if !ok || r.Project != held.Suggestion.Project || !validWorkDigest(r.Idea) ||
		r.validate(held, worker, workRelease{Reference: r.Reference}) != "" || !r.fresh(time.Now()) ||
		!r.Clearance.valid() || !r.EN.valid(r.SummaryEN) || !r.DA.valid(r.SummaryDA) {
		return suggestionPreview{}, workStopped
	}
	sources := r.sources(held)
	page := verifiedWork{URL: r.URL, PageSHA256: r.PageSHA256, Signer: workProofDigest(string(v.key))}
	if len(sources) == 0 || !s.workStillLive(ctx, page) || !r.fresh(time.Now()) || !time.Now().Before(held.Expires) {
		return suggestionPreview{}, workStopped
	}
	return suggestionPreview{
		Idea: r.Idea, Head: r.Head, Reference: r.Reference, URL: r.URL, Fingerprint: workProofDigest(raw),
		EN: r.EN, DA: r.DA, Sources: sources,
		ScopeSHA256: workProofDigest(held.Scope), SafeForAutomatic: strings.TrimSpace(held.Scope) != "" && r.Assessment.safe(),
	}, nil
}

type suggestionLiveReceipt struct {
	workReceipt
	Project     string                `json:"project"`
	Preview     string                `json:"previewSHA256"`
	SameChange  bool                  `json:"sameChange"`
	ProjectHead string                `json:"projectHead"`
	RetestedOn  string                `json:"retestedOn"`
	Clearance   suggestionClearance   `json:"clearance"`
	Assessment  *suggestionAssessment `json:"assessment,omitempty"`
}

// After approval, the new commit may differ from the preview commit. The
// signer must verify the exact approved change on the latest project head.
// The common verifier still checks the final commit, scope and live page.
func (v workProofVerifier) deliveryReceipt(held *workLease, raw string) (workReceipt, bool) {
	task := held.Suggestion
	if task == nil {
		return decodeWorkReceipt[workReceipt](v, workProofDomain, raw)
	}
	r, ok := decodeWorkReceipt[suggestionLiveReceipt](v, suggestionLiveDomain, raw)
	if !ok || held.Class != workFeature || task.Step != "publish" || task.Project == "" || task.Project != r.Project ||
		task.Reference != r.Reference || !validWorkDigest(task.Preview) || r.Preview != task.Preview || !r.SameChange ||
		!workHead.MatchString(r.ProjectHead) || strings.Trim(r.ProjectHead, "0") == "" || r.RetestedOn != r.ProjectHead ||
		!r.Clearance.valid() || questionRefusal(r.SummaryEN) != "" || questionRefusal(r.SummaryDA) != "" {
		return workReceipt{}, false
	}
	if task.Automatic && (!r.Assessment.safe() || strings.TrimSpace(held.Scope) == "" || held.SuggestionScope != workProofDigest(held.Scope)) {
		return workReceipt{}, false
	}
	return r.workReceipt, true
}
