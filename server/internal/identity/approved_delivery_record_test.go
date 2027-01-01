package identity

// cspell:words åbningstiderne tiderne

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/delivery"
	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func TestParseDeliveryApprovalFields(t *testing.T) {
	form := url.Values{
		"csrf_token": {"fixture-csrf"}, "lang": {"en"}, "work_key": {thirdFixtureRequest}, "work_expected": {"0"},
		"acceptance": {thirdFixtureRequest}, "order": {thirdFixtureRequest}, "evidence_hash": {strings.Repeat("a", 64)},
		"delivery_url": {"https://bakery.example.com/hours"}, "delivery_shows": {"Open at seven\r\n\r\nOpen on Mondays"},
		"delivery_gone": {""}, "delivery_summary_en": {"The hours are online."}, "delivery_summary_da": {"Tiderne er online."},
	}
	parse := func() (workApprovalInput, bool) {
		req := httptest.NewRequest(http.MethodPost, "/work-approvals", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		input, _, ok := parseWorkForm(req, true)
		return input, ok
	}
	if input, ok := parse(); !ok || input.delivery == nil || len(input.delivery.Shows) != 2 || input.delivery.Shows[1] != "Open on Mondays" {
		t.Fatal("the approved form lost its acceptance phrases")
	}
	form.Add("delivery_summary_en", "A second summary.")
	if _, ok := parse(); ok {
		t.Fatal("duplicate approval fields were accepted")
	}
}

func TestApprovedDeliveryRecordFromOperatorToSigner(t *testing.T) {
	q := workerQueueFixture(t)
	flags := approvedDeliveryFlags()
	setEligibilityFlags(t, q.browserFixture, flags)
	if err := q.svc.LinkDeliveryProjects(`[{"repository":"` + fixtureRepository + `","origin":"https://bakery.example.com",
		"workerLogin":"fictional-worker","reviewers":["fictional-reviewer"],"checks":[{"name":"Tests","app":"fixture-ci"}],
		"rollout":"production","deployer":"fictional-release"}]`); err != nil {
		t.Fatal(err)
	}
	worker := newWorkerPolicyFixture(t, "fixture-worker", workerClaimAction, workerAskAction)
	signer := newWorkerPolicyFixture(t, "fixture-signer", deliveryRecordReadAction)
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	if err := q.svc.LinkWorkerPolicy(workerFixtureJSON(t, []workerPolicyEntry{worker.entry, signer.entry}), hex.EncodeToString(key.Public().(ed25519.PublicKey))); err != nil {
		t.Fatal(err)
	}
	var err error
	q.worker, err = q.svc.workers.verify(t.Context(), worker.token(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	approval := preparedApproval(t, q.browserFixture, q.operator)
	approval.delivery = &delivery.Approval{
		URL: "https://bakery.example.com/hours", Shows: []string{"Open at seven"}, Gone: []string{"Closed on Mondays"},
		SummaryEN: "The opening hours are online.", SummaryDA: "Åbningstiderne er online.",
	}
	if _, err := q.svc.persistWorkApproval(t.Context(), q.operator, proposalRequestID, approval); err != nil {
		t.Fatal(err)
	}
	lease := q.claims(t, proposalRequestID, "")
	approval.delivery.Shows = []string{"A different change"}
	if _, err := q.svc.persistWorkApproval(t.Context(), q.operator, proposalRequestID, approval); !errors.Is(err, errProposalConflict) {
		t.Fatalf("the held approval accepted different text: %v", err)
	}
	first := lease
	event := askFixture(t, q, first, "Which opening hours changed?")
	answer := projectFeedback{Answer: "answer", Details: "The bakery opens at seven."}
	if err := q.svc.answerQuestion(t.Context(), deliveryClient(t, q), first.Request, event, answer, nil); err != nil {
		t.Fatal(err)
	}
	lease = q.claims(t, first.Request, "")
	if len(lease.Answers) != 1 {
		t.Fatal("the fixture did not attach the customer reply to the lease")
	}
	actor := q.actor(t)
	var saved []byte
	if err := q.pool.QueryRow(t.Context(), `SELECT public.portal_approved_delivery_record($1,$2)`, actor, lease.Fence).Scan(&saved); err != nil {
		t.Fatalf("read the approved record as the runtime role: %v", err)
	}
	var stored delivery.ApprovedRecord
	if err := json.Unmarshal(saved, &stored); err != nil {
		t.Fatalf("decode the approval on the active lease: %v", err)
	}
	if stored.Acceptance.URL != approval.delivery.URL {
		t.Fatal("the active lease did not retain the approved delivery record")
	}

	pathFor := func(l *workLease) string {
		return fmt.Sprintf("%s?worker=%s&item=%s&fence=%d&event=%d&pull=23", deliveryRecordPath, actor, l.Request, l.Fence, l.Event)
	}
	path := pathFor(lease)
	workerHTTPRequest(t, q, http.MethodGet, path, worker.token(t, nil), "", "", http.StatusForbidden)
	var record delivery.Record
	token := signer.token(t, nil)
	signerPrincipal, err := q.svc.workers.verify(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.svc.approvedDeliveryRecord(t.Context(), signerPrincipal, actor, lease.Request, lease.Fence, lease.Event, 23, admitted); err != nil {
		t.Fatalf("read the approved record through the signer service: %v", err)
	}
	workerHTTPRequest(t, q, http.MethodGet, pathFor(first), token, "", "", http.StatusConflict)
	raw := workerHTTPRequest(t, q, http.MethodGet, path, token, "", "", http.StatusOK)
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Shows) != 1 || record.Shows[0] != "Open at seven" || record.Lease.RequestDigest() != workerLeaseResponse(lease).RequestDigest() {
		t.Fatal("the response did not contain the original approval and active work")
	}
	workflow := fixtureDeliveryWorkflow(t, key)
	proof, err := workflow.Sign(t.Context(), &record)
	if err != nil || proof == "" {
		t.Fatalf("the workflow could not use the approved record: %v", err)
	}
	if receipt, ok := decodeWorkReceipt[workerapi.Receipt](q.svc.workers.proof, workerapi.ReceiptDomain, proof); !ok || receipt.Fence != lease.Fence || receipt.Worker != q.actor(t) {
		t.Fatal("the workflow did not sign the active lease")
	}
	setEligibilityFlags(t, q.browserFixture, without(flags, "portal-work-questions"))
	workerHTTPRequest(t, q, http.MethodGet, path, token, "", "", http.StatusConflict)
}

// TestApprovedDeliveryFormFitsTheLongestRecord sends phrases that fill the
// saved record and that a browser encodes as three characters for each byte.
func TestApprovedDeliveryFormFitsTheLongestRecord(t *testing.T) {
	b := workBrowserFixture(t)
	fixtureExec(t, fixtureOwnerDB(t), `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
		SELECT id,client_id,$2,'i','s' FROM portal_requests WHERE id=$1`, proposalRequestID, fixtureRepository)
	setEligibilityFlags(t, b, approvedDeliveryFlags())
	if err := b.svc.LinkDeliveryProjects(`[{"repository":"` + fixtureRepository + `","origin":"https://bakery.example.com",
		"workerLogin":"fictional-worker","reviewers":["fictional-reviewer"],"checks":[{"name":"Tests","app":"fixture-ci"}],
		"rollout":"production","deployer":"fictional-release"}]`); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", workReviewPath+"?review=funding", nil, "")
	if status != 200 {
		t.Fatalf("the review is unavailable: %d", status)
	}
	if !strings.Contains(body, `name="delivery_shows"`) {
		t.Fatal("the review has no delivery fields")
	}
	form := workNativeForm(t, body, "work-approvals")
	phrases := strings.TrimSpace(strings.Repeat(strings.Repeat("å", 225)+"\r\n", 16))
	form.Set("delivery_url", "https://bakery.example.com/hours")
	form.Set("delivery_shows", phrases)
	form.Set("delivery_gone", phrases)
	form.Set("delivery_summary_en", "The opening hours are online.")
	form.Set("delivery_summary_da", "Åbningstiderne er online.")
	if size := len(form.Encode()); size < 32*1024 {
		t.Fatalf("the form is too small to test the limit: %d", size)
	}
	if status, _, _ := b.request("POST", strings.TrimSuffix(workReviewPath, "work-review")+"work-approvals", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the longest delivery record was refused: %d", status)
	}
}

func fixtureDeliveryWorkflow(t *testing.T, key ed25519.PrivateKey) delivery.Signer {
	t.Helper()
	const (
		head   = "1111111111111111111111111111111111111111"
		landed = "2222222222222222222222222222222222222222"
		repo   = "/repos/" + fixtureRepository
		pull   = repo + "/pulls/23"
	)
	checks := func(commit string) string {
		return repo + "/commits/" + commit + "/check-runs?check_name=Tests&filter=latest&per_page=100"
	}
	passed := `{"total_count":1,"check_runs":[{"name":"Tests","status":"completed","conclusion":"success","app":{"slug":"fixture-ci"}}]}`
	answers := map[string]string{
		pull:                           fmt.Sprintf(`{"merged":true,"merged_by":{"login":"fictional-release"},"merge_commit_sha":%q,"commits":1,"head":{"sha":%q,"repo":{"full_name":%q}},"base":{"ref":"main","repo":{"default_branch":"main"}}}`, landed, head, fixtureRepository),
		pull + "/commits?per_page=100": fmt.Sprintf(`[{"sha":%q,"author":{"login":"fictional-worker"},"committer":{"login":"web-flow"},"commit":{"verification":{"verified":true}}}]`, head),
		pull + "/reviews?per_page=100": fmt.Sprintf(`[{"user":{"login":"fictional-reviewer","id":29},"state":"APPROVED","commit_id":%q}]`, head),
		checks(head):                   passed, checks(landed): passed,
		repo + "/git/commits/" + head: `{"tree":{"sha":"tree"}}`, repo + "/git/commits/" + landed: `{"tree":{"sha":"tree"}}`,
		repo + "/commits/" + landed + "/statuses?per_page=100": `[{"id":9,"context":"production","state":"success","creator":{"login":"fictional-release"}}]`,
	}
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer, ok := answers[r.URL.RequestURI()]; ok && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(answer))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(github.Close)
	return delivery.Signer{
		Key: key, GitHub: delivery.GitHub{Address: github.URL, Client: github.Client(), Token: "fixture-only"},
		Page: func(_ context.Context, address string) ([]byte, string) {
			if address != "https://bakery.example.com/hours" {
				return nil, ""
			}
			const page = "<main>Open at seven</main>"
			return []byte(page), workProofDigest(page)
		},
	}
}
