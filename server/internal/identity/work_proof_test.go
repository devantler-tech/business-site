package identity

// cspell:words Menuen

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func fictionalReceipt(t *testing.T, p Principal, held *workLease, reference string) workReceipt {
	t.Helper()
	worker, err := workActor(p)
	if err != nil {
		t.Fatal(err)
	}
	const head = "1234567890123456789012345678901234567890"
	return workReceipt{workerapi.Receipt{
		Item: workerLeaseResponse(held).Item, Class: string(held.Class), Fence: held.Fence, Event: held.Event,
		Worker: worker, Issued: time.Now().Unix(), Reference: reference, Head: head,
		Author: worker, ChecksPassed: head, Reviewer: workProofDigest("independent reviewer"), Approved: head,
		Deployed: head, URL: "https://bakery.example.invalid/menu", AcceptancePassed: head,
		RequestSHA256: workRequestDigest(held), PageSHA256: workProofDigest("Today's menu"),
		SummaryEN: "The menu is online.", SummaryDA: "Menuen er online.",
	}}
}

func signWorkReceipt(key ed25519.PrivateKey, text string) string {
	encode := base64.RawURLEncoding.EncodeToString
	body := encode([]byte(text))
	return body + "." + encode(ed25519.Sign(key, []byte(workProofDomain+body)))
}

func installProofFixture(t *testing.T, s *Foundation) ed25519.PrivateKey {
	t.Helper()
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if s.workers == nil {
		s.workers = &workerAccess{}
	}
	s.workers.proof = workProofVerifier{key, func(_ context.Context, address, digest string) bool {
		return address == "https://bakery.example.invalid/menu" && digest == workProofDigest("Today's menu")
	}}
	return private
}

func signedWorkProof(t *testing.T, s *Foundation, p Principal, held *workLease, reference string) string {
	t.Helper()
	return signWorkReceipt(installProofFixture(t, s), workerFixtureJSON(t, fictionalReceipt(t, p, held, reference)))
}

func TestWorkLeaseProofOnlyAdmitsIndependentEvidence(t *testing.T) {
	s := new(Foundation)
	key := installProofFixture(t, s)
	held := &workLease{Fence: 7, Event: 3, Class: workFix, Request: proposalRequestID,
		Repository: fixtureRepository, Task: secret(), Fix: "Restore the menu"}
	p := Principal{issuer: "https://worker.example.invalid", subject: "fictional-author"}
	good := fictionalReceipt(t, p, held, "https://github.com/"+fixtureRepository+"/pull/3")
	verify := func(t *testing.T, proof, expected string) {
		t.Helper()
		report := workRelease{Fence: held.Fence, Event: held.Event, Reference: good.Reference, Proof: proof}
		result, reason := s.verifyWorkProof(t.Context(), held, good.Worker, report)
		if reason != expected || (expected != "" && result != (verifiedWork{})) {
			t.Errorf("got %q, want %q and no unverified content", reason, expected)
		}
		if expected == "" && (result.SummaryEN != good.SummaryEN || result.SummaryDA != good.SummaryDA ||
			result.Digest != workProofDigest(proof) || result.Head != good.Head || result.Reviewer != good.Reviewer ||
			!s.workStillLive(t.Context(), result)) {
			t.Error("verified evidence missing")
		}
	}
	raw := workerFixtureJSON(t, good)
	signed := signWorkReceipt(key, raw)
	if good.Sign(key) != signed {
		t.Fatal("the release system and the portal write a receipt differently")
	}
	verify(t, signed, "")
	verify(t, "", "missing")
	verify(t, raw, "unreadable")
	verify(t, signed+"\n", "unreadable")
	verify(t, signWorkReceipt(newWorkerPolicyFixture(t, "writer").private, raw), "unreadable")
	verify(t, signWorkReceipt(key, `{"worker":"duplicate",`+raw[1:]), "unreadable")
	verify(t, signWorkReceipt(key, strings.Replace(raw, `"event":3`, `"event":3,"other":true`, 1)), "unreadable")
	verify(t, signWorkReceipt(key, strings.Repeat("x", 7000)), "unreadable")

	for _, tc := range []struct {
		name, reason string
		change       func(*workReceipt)
	}{
		{"wrong task", "mismatch", func(r *workReceipt) { r.Item = held.Request }},
		{"class", "mismatch", func(r *workReceipt) { r.Class = string(workProject) }},
		{"another window", "mismatch", func(r *workReceipt) { r.Fence++ }},
		{"stale event", "mismatch", func(r *workReceipt) { r.Event-- }},
		{"different worker", "mismatch", func(r *workReceipt) { r.Worker = workProofDigest("other") }},
		{"reference", "mismatch", func(r *workReceipt) { r.Reference += "2" }},
		{"missing revision", "mismatch", func(r *workReceipt) { r.Head = "" }},
		{"future", "stale", func(r *workReceipt) { r.Issued += 60 }},
		{"expired", "stale", func(r *workReceipt) { r.Issued -= 300 }},
		{"checks", "checks", func(r *workReceipt) { r.ChecksPassed = "" }},
		{"no review", "review", func(r *workReceipt) { r.Approved = "" }},
		{"reviewer missing", "review", func(r *workReceipt) { r.Reviewer = "" }},
		{"author missing", "review", func(r *workReceipt) { r.Author = "" }},
		{"self review", "review", func(r *workReceipt) { r.Author = r.Reviewer }},
		{"worker review", "review", func(r *workReceipt) { r.Author, r.Reviewer = r.Reviewer, r.Worker }},
		{"deployment", "deployment", func(r *workReceipt) { r.Deployed = strings.Repeat("1", 40) }},
		{"private address", "deployment", func(r *workReceipt) { r.URL = "https://127.0.0.1" }},
		{"query", "deployment", func(r *workReceipt) { r.URL += "?customer" }},
		{"no live acceptance", "acceptance", func(r *workReceipt) { r.AcceptancePassed = "" }},
		{"other scope", "acceptance", func(r *workReceipt) { r.RequestSHA256 = workProofDigest("other") }},
		{"missing page", "acceptance", func(r *workReceipt) { r.PageSHA256 = "" }},
		{"live page changed", "website", func(r *workReceipt) { r.PageSHA256 = workProofDigest("old") }},
		{"no Danish", "unreadable", func(r *workReceipt) { r.SummaryDA = "" }},
		{"line break", "unreadable", func(r *workReceipt) { r.SummaryEN += "\nMore" }},
		{"markup", "unreadable", func(r *workReceipt) { r.SummaryEN = "<b>Menu</b>" }},
		{"long text", "unreadable", func(r *workReceipt) { r.SummaryEN = strings.Repeat("a", 181) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := good
			tc.change(&r)
			verify(t, signWorkReceipt(key, workerFixtureJSON(t, r)), tc.reason)
		})
	}
	held.Repository = "devantler-tech/other"
	verify(t, signed, "mismatch")
	held.Repository = fixtureRepository
	held.Fix += " with a link"
	verify(t, signed, "acceptance")
	held.Fix = "Restore the menu"
	verified, _ := s.verifyWorkProof(t.Context(), held, good.Worker, workRelease{Reference: good.Reference, Proof: signed})
	installProofFixture(t, s)
	if s.workStillLive(t.Context(), verified) {
		t.Error("confirmation trusted a retired signer")
	}
	s.workers.proof = workProofVerifier{}
	verify(t, signed, "unreadable")
}

func TestWorkLeaseProofRequiresIndependentSigner(t *testing.T) {
	worker := newWorkerPolicyFixture(t, "writer", workerReleaseAction)
	s := &Foundation{broker: &Broker{issuer: workerFixtureBroker, clientID: workerFixtureBrowser}}
	key := func(f workerPolicyFixture) string {
		return hex.EncodeToString(f.private.Public().(ed25519.PublicKey))
	}
	if err := s.LinkWorkerPolicy(worker.policy(t), key(worker)); err != ErrDenied || s.workers != nil {
		t.Fatal("worker's key may sign its own evidence")
	}
	if err := s.LinkWorkerPolicy(worker.policy(t), key(newWorkerPolicyFixture(t, "release"))); err != nil ||
		s.workers.proof.check == nil {
		t.Fatal("independent signer refused")
	}
}
