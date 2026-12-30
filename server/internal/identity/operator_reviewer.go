package identity

import (
	"context"
	"encoding/json/v2"
	"mime"
	"net/http"
	"regexp"
	"strings"
)

// Only the portal chooses the request and its accepted scope. All text here
// is untrusted data. The reviewer has no repository or lease.
type workReviewBrief struct {
	Token         string `json:"token"`
	Language      string `json:"language"`
	CustomerTitle string `json:"customerTitle"`
	CustomerBrief string `json:"customerBrief"`
	Scope         string `json:"scope"`
	Deliverables  string `json:"deliverables"`
}

type workReviewVerdict struct {
	Token       string `json:"token"`
	Class       string `json:"class"`
	Reason      string `json:"reason"`
	Explanation string `json:"explanation"`
}

var workReviewTokenPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (v workReviewVerdict) valid() bool {
	if !workReviewTokenPattern.MatchString(v.Token) || (v.Class != "fix" && v.Class != "feature") {
		return false
	}
	switch v.Reason {
	case "", "unsupported", "technology", "money", "legal", "security", "irreversible", "doubt", "hosting-price":
		return strings.TrimSpace(v.Explanation) == v.Explanation && validRequestText(v.Explanation, 300, false)
	}
	return false
}

func (b *browser) readForReviewer(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, reviewerReadAction)
	if err != nil {
		return nil, err
	}
	if r.ContentLength != 0 {
		return nil, errOperatorInput
	}
	return b.foundation.nextWorkReview(ctx, p, check)
}

func (b *browser) recordForReviewer(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, reviewerRecordAction)
	if err != nil {
		return nil, err
	}
	input, err := readReviewVerdict(r)
	if err != nil {
		return nil, err
	}
	return nil, b.foundation.recordWorkReview(ctx, p, input, check)
}

// Require an explicit empty reason to let an item proceed. Missing, null,
// repeated or differently spelled fields must never clear a request.
func readReviewVerdict(r *http.Request) (workReviewVerdict, error) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var body struct {
		Token       string  `json:"token"`
		Class       string  `json:"class"`
		Reason      *string `json:"reason"`
		Explanation string  `json:"explanation"`
	}
	if err != nil || kind != "application/json" || json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)) != nil || body.Reason == nil {
		return workReviewVerdict{}, errOperatorInput
	}
	v := workReviewVerdict{Token: body.Token, Class: body.Class, Reason: *body.Reason, Explanation: body.Explanation}
	if !v.valid() {
		return workReviewVerdict{}, errOperatorInput
	}
	return v, nil
}
