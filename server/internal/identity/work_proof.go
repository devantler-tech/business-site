package identity

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// The release system signs a receipt for this window. It records only the
// heads with successful results. The worker can carry the receipt, never mint it.
type workReceipt struct {
	Item             string    `json:"item"`
	Class            workClass `json:"class"`
	Fence            int64     `json:"fence"`
	Event            int64     `json:"event"`
	Worker           string    `json:"worker"`
	Issued           int64     `json:"issued"`
	Reference        string    `json:"reference"`
	Head             string    `json:"head"`
	Author           string    `json:"author"`
	ChecksPassed     string    `json:"checksPassed"`
	Reviewer         string    `json:"reviewer"`
	Approved         string    `json:"approved"`
	Deployed         string    `json:"deployed"`
	URL              string    `json:"url"`
	AcceptancePassed string    `json:"acceptancePassed"`
	RequestSHA256    string    `json:"requestSHA256"`
	PageSHA256       string    `json:"pageSHA256"`
	SummaryEN        string    `json:"summaryEN"`
	SummaryDA        string    `json:"summaryDA"`
}

type workProofVerifier struct {
	key   ed25519.PublicKey
	check func(context.Context, string, string) bool
}

type verifiedWork struct {
	URL, SummaryEN, SummaryDA, Head, Reviewer, Digest, PageSHA256, Signer string
}

var (
	workHead       = regexp.MustCompile(`^[a-f0-9]{40}$`)
	workHash       = regexp.MustCompile(`^[a-f0-9]{64}$`)
	workPullNumber = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
)

func validWorkDigest(value string) bool {
	return workHash.MatchString(value) && strings.Trim(value, "0") != ""
}

func workProofDigest(input string) string {
	return hex.EncodeToString(digest(input))
}

// Bind the acceptance test to exactly the text the worker received, including
// the accepted scope or the maintenance task. Notes cannot redefine it.
func workRequestDigest(lease *workLease) string {
	fields := []string{lease.Title, lease.Brief, lease.Scope, lease.Deliverables, lease.Kind, lease.Fix, lease.Instruction}
	if problem := lease.DeliveryProblem; problem != nil {
		fields = append(fields, "delivery-problem", strconv.FormatInt(problem.Event, 10), problem.Details)
	}
	if len(lease.Answers) > 0 {
		fields = append(fields, "customer-answers")
		fields = append(fields, lease.Answers...)
	}
	if task := lease.Suggestion; task != nil {
		fields = append(fields, task.Project, task.Step, task.Preview, task.Reference, task.Goals)
		if task.Automatic {
			fields = append(fields, "automatic")
		}
		fields = append(fields, task.History...)
	}
	body, _ := json.Marshal(fields) // A slice of strings always encodes.
	return workProofDigest(string(body))
}

const workProofDomain = "portal-delivery-v1."

func decodeWorkReceipt[T any](v workProofVerifier, domain, raw string) (T, bool) {
	var receipt T
	if len(raw) > workerapi.ProofLimit || len(v.key) != ed25519.PublicKeySize || strings.ContainsAny(raw, "\r\n") {
		return receipt, false
	}
	body, signed, ok := strings.Cut(raw, ".")
	encoding := base64.RawURLEncoding.Strict()
	signature, err := encoding.DecodeString(signed)
	if !ok || err != nil || !ed25519.Verify(v.key, []byte(domain+body), signature) {
		return receipt, false
	}
	data, err := encoding.DecodeString(body)
	if err != nil || json.Unmarshal(data, &receipt) != nil {
		return receipt, false
	}
	// Reject duplicate, omitted, unknown, null and differently cased fields.
	canonical, err := json.Marshal(receipt)
	return receipt, err == nil && bytes.Equal(canonical, data)
}

func workSummary(text string) bool {
	return text != "" && strings.TrimSpace(text) == text && utf8.RuneCountInString(text) <= 180 &&
		!strings.ContainsAny(text, "<>:/@\\") && !strings.ContainsFunc(text, func(r rune) bool {
		return !unicode.IsPrint(r) || r == utf8.RuneError
	})
}

func (r workReceipt) validate(held *workLease, worker string, input workRelease) string {
	prefix := "https://github.com/" + held.Repository + "/pull/"
	number, bound := strings.CutPrefix(r.Reference, prefix)
	if !bound || !workPullNumber.MatchString(number) || r.Reference != input.Reference ||
		!workHead.MatchString(r.Head) || strings.Trim(r.Head, "0") == "" ||
		r.Worker != worker || r.Item != workerLeaseResponse(held).Item || r.Class != held.Class ||
		r.Fence != held.Fence || r.Event != held.Event {
		return "mismatch"
	}
	if r.ChecksPassed != r.Head {
		return "checks"
	}
	if r.Approved != r.Head || !validWorkDigest(r.Author) || !validWorkDigest(r.Reviewer) ||
		r.Reviewer == r.Author || r.Reviewer == worker {
		return "review"
	}
	if r.Deployed != r.Head || !websitecheck.ValidAddress(r.URL) || strings.ContainsAny(r.URL, "?\r\n") {
		return "deployment"
	}
	if r.AcceptancePassed != r.Head || r.RequestSHA256 != workRequestDigest(held) || !validWorkDigest(r.PageSHA256) {
		return "acceptance"
	}
	if !workSummary(r.SummaryEN) || !workSummary(r.SummaryDA) {
		return "unreadable"
	}
	return ""
}

func (r workReceipt) fresh(now time.Time) bool {
	age := now.Sub(time.Unix(r.Issued, 0))
	return age >= 0 && age < 5*time.Minute
}

func (s *Foundation) verifyWorkProof(ctx context.Context, held *workLease, worker string, input workRelease) (verifiedWork, string) {
	if input.Proof == "" {
		return verifiedWork{}, "missing"
	}
	if s.workers == nil || held == nil {
		return verifiedWork{}, "unreadable"
	}
	v := s.workers.proof
	r, ok := v.deliveryReceipt(held, input.Proof)
	if !ok {
		return verifiedWork{}, "unreadable"
	}
	if reason := r.validate(held, worker, input); reason != "" {
		return verifiedWork{}, reason
	}
	if !r.fresh(time.Now()) {
		return verifiedWork{}, "stale"
	}
	work := verifiedWork{
		URL: r.URL, SummaryEN: r.SummaryEN, SummaryDA: r.SummaryDA, Head: r.Head, Reviewer: r.Reviewer,
		Digest: workProofDigest(input.Proof), PageSHA256: r.PageSHA256, Signer: workProofDigest(string(v.key)),
	}
	if !s.workStillLive(ctx, work) {
		return verifiedWork{}, "website"
	}
	if !r.fresh(time.Now()) {
		return verifiedWork{}, "stale"
	}
	return work, ""
}

// Recheck the page before accepting the customer's confirmation too. Removing
// or rotating the trust key also retires outstanding receipts.
func (s *Foundation) workStillLive(ctx context.Context, work verifiedWork) bool {
	if s.workers == nil || ctx.Err() != nil {
		return false
	}
	v := s.workers.proof
	return len(v.key) == ed25519.PublicKeySize && work.Signer == workProofDigest(string(v.key)) &&
		v.check != nil && v.check(ctx, work.URL, work.PageSHA256) && ctx.Err() == nil
}
