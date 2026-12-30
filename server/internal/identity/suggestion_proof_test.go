package identity

// cspell:words genvej menuen hurtigere klik

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

const fictionalPreviewURL = "https://preview.bakery.example.invalid/menu"

func installSuggestionFixture(t *testing.T, s *Foundation) ed25519.PrivateKey {
	t.Helper()
	key := installProofFixture(t, s)
	s.workers.proof.check = func(_ context.Context, address, digest string) bool {
		return address == fictionalPreviewURL && digest == workProofDigest("Preview of the menu")
	}
	return key
}

func signSuggestionReceipt(t *testing.T, key ed25519.PrivateKey, domain string, value any) string {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	body := encode([]byte(workerFixtureJSON(t, value)))
	return body + "." + encode(ed25519.Sign(key, []byte(domain+body)))
}

func fictionalClearance() suggestionClearance {
	return suggestionClearance{
		WithinAgreement: true, Supported: true, SameInfrastructure: true, SamePriceAndTerms: true,
		LawfulSameData: true, SecurityPreserved: true, Reversible: true, NoDoubt: true, NoAddon: true, NoExtraCost: true,
	}
}

func fictionalSuggestion(t *testing.T, p Principal, held *workLease) suggestionPreviewReceipt {
	t.Helper()
	receipt := fictionalReceipt(t, p, held, "https://github.com/"+held.Repository+"/pull/3")
	receipt.URL, receipt.PageSHA256 = fictionalPreviewURL, workProofDigest("Preview of the menu")
	receipt.SummaryEN, receipt.SummaryDA = "A shortcut to the menu.", "En genvej til menuen."
	return suggestionPreviewReceipt{
		workReceipt: receipt, Project: held.Suggestion.Project, Idea: workProofDigest("direct menu access"),
		Signals:   []suggestionSignal{{"accessibility", workProofDigest("Keyboard navigation check")}},
		EN:        suggestionCopy{receipt.SummaryEN, "Visitors can find the menu faster.", "The menu takes two clicks.", "One click opens the menu."},
		DA:        suggestionCopy{receipt.SummaryDA, "Besøgende finder menuen hurtigere.", "Menuen kræver to klik.", "Et klik åbner menuen."},
		Clearance: fictionalClearance(),
	}
}

func signedSuggestionPreview(t *testing.T, svc *Foundation, p Principal, lease *workLease) string {
	t.Helper()
	return signSuggestionReceipt(t, installSuggestionFixture(t, svc), suggestionPreviewDomain, fictionalSuggestion(t, p, lease))
}

func fictionalPublication(t *testing.T, p Principal, held *workLease, ref string) suggestionLiveReceipt {
	t.Helper()
	receipt := fictionalReceipt(t, p, held, ref)
	head := strings.Repeat("2", 40)
	receipt.Head, receipt.ChecksPassed, receipt.Approved, receipt.Deployed, receipt.AcceptancePassed = head, head, head, head, head
	base := strings.Repeat("3", 40)
	return suggestionLiveReceipt{
		workReceipt: receipt, Project: held.Suggestion.Project, Preview: held.Suggestion.Preview,
		SameChange: true, ProjectHead: base, RetestedOn: base, Clearance: fictionalClearance(),
	}
}

func signedSuggestionDelivery(t *testing.T, svc *Foundation, p Principal, lease *workLease, ref string) string {
	t.Helper()
	live := fictionalPublication(t, p, lease, ref)
	if lease.Suggestion.Automatic {
		live.Assessment = fictionalAssessment()
	}
	return signSuggestionReceipt(t, installProofFixture(t, svc), suggestionLiveDomain, live)
}

func fictionalAssessment() *suggestionAssessment {
	return &suggestionAssessment{
		SamePrices: true, SameContactDetails: true, SameOpeningHours: true,
		SameLegalText: true, NoNewClaims: true, SameSignIn: true, SamePayment: true,
		SamePersonalDataForms: true, NoRemoval: true,
	}
}

func safeAutomaticOffer(t *testing.T, r *reportFixture, l *workLease, idea string) workRelease {
	t.Helper()
	offer := fictionalSuggestion(t, r.worker, l)
	offer.Idea, offer.Assessment = workProofDigest(idea), fictionalAssessment()
	return workRelease{Key: secret(), Fence: l.Fence, Event: l.Event, Outcome: "paused", Note: "Checked preview",
		Preview: signSuggestionReceipt(t, installSuggestionFixture(t, r.svc), suggestionPreviewDomain, offer)}
}

func suggestionWindow() (*workLease, Principal) {
	return &workLease{
		Class: workFeature, Fence: 4, Event: 9, Request: secret(), Repository: fixtureRepository,
		Scope: "Bakery menu", Expires: time.Now().Add(time.Minute),
		Suggestion: &suggestionTask{
			Project: proposalRequestID, Step: "build", Goals: "Easy to find",
			History: []string{"request: Add a menu", "answer: By the logo", "answer: "},
		},
	}, Principal{issuer: "https://workers.example.invalid", subject: "fictional-author"}
}

func TestWorkReviewSuggestionVerifiedPreview(t *testing.T) {
	s := new(Foundation)
	held, p := suggestionWindow()
	key := installSuggestionFixture(t, s)
	r := fictionalSuggestion(t, p, held)
	raw := signSuggestionReceipt(t, key, suggestionPreviewDomain, r)
	verify := func(proof string) (suggestionPreview, error) {
		return s.verifySuggestionPreview(t.Context(), held, r.Worker, proof)
	}
	got, err := verify(raw)
	if err != nil || got.Idea != r.Idea || got.Fingerprint != workProofDigest(raw) || got.Reference != r.Reference ||
		got.Head != r.Head || got.URL != fictionalPreviewURL || got.EN != r.EN || got.DA != r.DA ||
		!slices.Equal(got.Sources, []string{"accessibility"}) {
		t.Fatal("missing verified preview", err)
	}
	reject := func(t *testing.T, proof string) {
		t.Helper()
		if got, err := verify(proof); err != workStopped || got.URL != "" || got.Fingerprint != "" || got.EN.What != "" {
			t.Fatal("unverified preview reached the customer")
		}
	}
	reject(t, "")
	reject(t, raw+"\n")
	reject(t, signSuggestionReceipt(t, key, workProofDomain, r))
	reject(t, signSuggestionReceipt(t, newWorkerPolicyFixture(t, "writer").private, suggestionPreviewDomain, r))
	for _, test := range []struct {
		name   string
		change func(*suggestionPreviewReceipt)
	}{
		{"expired", func(r *suggestionPreviewReceipt) { r.Issued -= 301 }},
		{"worker", func(r *suggestionPreviewReceipt) { r.Worker = workProofDigest("other") }},
		{"window", func(r *suggestionPreviewReceipt) { r.Fence++ }},
		{"old event", func(r *suggestionPreviewReceipt) { r.Event-- }},
		{"project", func(r *suggestionPreviewReceipt) { r.Project = secret() }},
		{"different scope", func(r *suggestionPreviewReceipt) { r.RequestSHA256 = workProofDigest("other") }},
		{"unidentified idea", func(r *suggestionPreviewReceipt) { r.Idea = "" }},
		{"checks", func(r *suggestionPreviewReceipt) { r.ChecksPassed = "" }},
		{"self review", func(r *suggestionPreviewReceipt) { r.Reviewer = r.Worker }},
		{"wrong head", func(r *suggestionPreviewReceipt) { r.Approved = strings.Repeat("2", 40) }},
		{"preview changed", func(r *suggestionPreviewReceipt) { r.PageSHA256 = workProofDigest("old") }},
		{"private preview", func(r *suggestionPreviewReceipt) { r.URL = "https://localhost" }},
		{"unsupported facts", func(r *suggestionPreviewReceipt) { r.Signals[0].Source = "rumour" }},
		{"unreadable facts", func(r *suggestionPreviewReceipt) { r.Signals[0].Evidence = "" }},
		{"invented goals", func(r *suggestionPreviewReceipt) { r.Signals[0].Source = "goals" }},
		{"invented scope", func(r *suggestionPreviewReceipt) { r.Signals[0].Source = "scope" }},
		{"invented answers", func(r *suggestionPreviewReceipt) { r.Signals[0].Source = "answers" }},
		{"wrong answer", func(r *suggestionPreviewReceipt) {
			r.Signals[0] = suggestionSignal{"answers", workProofDigest(held.Suggestion.History[0])}
		}},
		{"wrong request", func(r *suggestionPreviewReceipt) {
			r.Signals[0] = suggestionSignal{"requests", workProofDigest(held.Suggestion.History[1])}
		}},
		{"empty answer", func(r *suggestionPreviewReceipt) {
			r.Signals[0] = suggestionSignal{"answers", workProofDigest(held.Suggestion.History[2])}
		}},
		{"missing facts", func(r *suggestionPreviewReceipt) { r.Signals = nil }},
		{"duplicate facts", func(r *suggestionPreviewReceipt) { r.Signals = append(r.Signals, r.Signals[0]) }},
		{"missing visitor numbers", func(r *suggestionPreviewReceipt) { r.Signals[0].Source = "visitors" }},
		{"no change", func(r *suggestionPreviewReceipt) { r.EN.After = r.EN.Before }},
		{"missing Danish", func(r *suggestionPreviewReceipt) { r.DA.Why = "" }},
		{"different summary", func(r *suggestionPreviewReceipt) { r.EN.What = "Something else" }},
		{"price", func(r *suggestionPreviewReceipt) { r.EN.Why = "Only 20 DKK" }},
		{"markup", func(r *suggestionPreviewReceipt) { r.DA.After = "**menu**" }},
		{"link", func(r *suggestionPreviewReceipt) { r.EN.Before = "bakery.example.invalid" }},
		{"long copy", func(r *suggestionPreviewReceipt) { r.EN.Why = strings.Repeat("a", 181) }},
		{"oversize", func(r *suggestionPreviewReceipt) { r.EN.Why = strings.Repeat("a", 6200) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := fictionalSuggestion(t, p, held)
			test.change(&bad)
			reject(t, signSuggestionReceipt(t, key, suggestionPreviewDomain, bad))
		})
	}
	r.Signals = append(r.Signals,
		suggestionSignal{"goals", workProofDigest(held.Suggestion.Goals)},
		suggestionSignal{"scope", workProofDigest(held.Scope)},
		suggestionSignal{"requests", workProofDigest(held.Suggestion.History[0])},
		suggestionSignal{"answers", workProofDigest(held.Suggestion.History[1])},
		suggestionSignal{"speed", workProofDigest("Speed test")},
		suggestionSignal{"faults", workProofDigest("Missing link")},
		suggestionSignal{"visitors", workProofDigest("Existing aggregate report")})
	r.VisitorsAvailable = true
	if _, err := verify(signSuggestionReceipt(t, key, suggestionPreviewDomain, r)); err != nil {
		t.Fatal("verified aggregate evidence refused")
	}
	scope, goals := held.Scope, held.Suggestion.Goals
	held.Scope, held.Suggestion.Goals = "", ""
	for _, source := range []string{"goals", "scope"} {
		blank := fictionalSuggestion(t, p, held)
		blank.Signals[0] = suggestionSignal{source, workProofDigest("")}
		reject(t, signSuggestionReceipt(t, key, suggestionPreviewDomain, blank))
	}
	held.Scope, held.Suggestion.Goals = scope, goals
	held.Suggestion.History[0] = "request: Other request"
	reject(t, raw)
	held.Suggestion.History[0] = "request: Add a menu"
	held.Suggestion.Goals = "New goals"
	reject(t, raw)
	held.Suggestion.Goals = "Easy to find"
	held.Suggestion.Step = "publish"
	resign := func() string {
		return signSuggestionReceipt(t, key, suggestionPreviewDomain, fictionalSuggestion(t, p, held))
	}
	reject(t, resign())
	held.Suggestion.Step = "build"
	held.Suggestion.Preview = workProofDigest("another preview")
	reject(t, resign())
	held.Suggestion.Preview = ""
	held.Class = workProject
	reject(t, resign())
	held.Class = workFeature
	held.Suggestion.Project = ""
	reject(t, resign())
	held.Suggestion.Project = proposalRequestID
	held.Expires = time.Now().Add(-time.Minute)
	reject(t, raw)
}

func TestWorkLeaseDeliverySuggestionLiveRequiresApprovedChangeOnLatestProject(t *testing.T) {
	s := new(Foundation)
	held, p := suggestionWindow()
	preview := signedSuggestionPreview(t, s, p, held)
	held.Suggestion.Step, held.Suggestion.Preview = "publish", workProofDigest(preview)
	held.Suggestion.Reference = "https://github.com/" + fixtureRepository + "/pull/3"
	key := installProofFixture(t, s)
	r := fictionalPublication(t, p, held, held.Suggestion.Reference)
	verify := func(t *testing.T, proof string, want string) {
		t.Helper()
		got, reason := s.verifyWorkProof(t.Context(), held, r.Worker, workRelease{Reference: r.Reference, Proof: proof})
		if reason != want || (want == "" && got.Head != r.Head) || (want != "" && got != (verifiedWork{})) {
			t.Fatalf("publication returned %q, want %q", reason, want)
		}
	}
	good := signSuggestionReceipt(t, key, suggestionLiveDomain, r)
	verify(t, good, "")
	verify(t, preview, "unreadable")
	verify(t, signWorkReceipt(key, workerFixtureJSON(t, r.workReceipt)), "unreadable")
	for _, test := range []struct {
		name   string
		change func(*suggestionLiveReceipt)
		why    string
	}{
		{"wrong project", func(r *suggestionLiveReceipt) { r.Project = secret() }, "unreadable"},
		{"other pull request", func(r *suggestionLiveReceipt) { r.Reference += "2" }, "unreadable"},
		{"another preview", func(r *suggestionLiveReceipt) { r.Preview = workProofDigest("other") }, "unreadable"},
		{"different change", func(r *suggestionLiveReceipt) { r.SameChange = false }, "unreadable"},
		{"no current version", func(r *suggestionLiveReceipt) { r.ProjectHead, r.RetestedOn = "", "" }, "unreadable"},
		{"unreadable version", func(r *suggestionLiveReceipt) { r.ProjectHead, r.RetestedOn = "unknown", "unknown" }, "unreadable"},
		{"null version", func(r *suggestionLiveReceipt) { r.ProjectHead = strings.Repeat("0", 40); r.RetestedOn = r.ProjectHead }, "unreadable"},
		{"untested", func(r *suggestionLiveReceipt) { r.RetestedOn = "" }, "unreadable"},
		{"old version", func(r *suggestionLiveReceipt) { r.RetestedOn = r.Head }, "unreadable"},
		{"revised price", func(r *suggestionLiveReceipt) { r.SummaryDA = "Nu 20 kr." }, "unreadable"},
		{"hidden link", func(r *suggestionLiveReceipt) { r.SummaryEN = "Visit bakery.invalid" }, "unreadable"},
		{"missing checks", func(r *suggestionLiveReceipt) { r.ChecksPassed = "" }, "checks"},
		{"live page changed", func(r *suggestionLiveReceipt) { r.PageSHA256 = workProofDigest("old") }, "website"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := r
			test.change(&bad)
			verify(t, signSuggestionReceipt(t, key, suggestionLiveDomain, bad), test.why)
		})
	}
	resign := func() string {
		return signSuggestionReceipt(t, key, suggestionLiveDomain, fictionalPublication(t, p, held, r.Reference))
	}
	held.Suggestion.Step = "build"
	verify(t, resign(), "unreadable")
	held.Suggestion.Step, held.Suggestion.Preview = "publish", ""
	verify(t, resign(), "unreadable")
	held.Suggestion.Preview = workProofDigest(preview)
	held.Suggestion.Project = ""
	verify(t, resign(), "unreadable")
	held.Suggestion = nil
	verify(t, good, "unreadable")
}

func TestWorkReviewSuggestionRequiresEveryClearanceAtBothSteps(t *testing.T) {
	for _, test := range []struct {
		name   string
		remove func(*suggestionClearance)
	}{
		{"agreement", func(c *suggestionClearance) { c.WithinAgreement = false }},
		{"unsupported", func(c *suggestionClearance) { c.Supported = false }},
		{"infrastructure", func(c *suggestionClearance) { c.SameInfrastructure = false }},
		{"money", func(c *suggestionClearance) { c.SamePriceAndTerms = false }},
		{"law", func(c *suggestionClearance) { c.LawfulSameData = false }},
		{"security", func(c *suggestionClearance) { c.SecurityPreserved = false }},
		{"irreversible", func(c *suggestionClearance) { c.Reversible = false }},
		{"doubt", func(c *suggestionClearance) { c.NoDoubt = false }},
		{"add-on", func(c *suggestionClearance) { c.NoAddon = false }},
		{"cost", func(c *suggestionClearance) { c.NoExtraCost = false }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := new(Foundation)
			held, p := suggestionWindow()
			draft := fictionalSuggestion(t, p, held)
			key := installSuggestionFixture(t, s)
			approved := signSuggestionReceipt(t, key, suggestionPreviewDomain, draft)
			test.remove(&draft.Clearance)
			proof := signSuggestionReceipt(t, key, suggestionPreviewDomain, draft)
			if _, err := s.verifySuggestionPreview(t.Context(), held, draft.Worker, proof); err != workStopped {
				t.Fatal("preview not stopped")
			}
			held.Suggestion.Step, held.Suggestion.Preview = "publish", workProofDigest(approved)
			held.Suggestion.Reference = draft.Reference
			live := fictionalPublication(t, p, held, draft.Reference)
			test.remove(&live.Clearance)
			proof = signSuggestionReceipt(t, installProofFixture(t, s), suggestionLiveDomain, live)
			if _, reason := s.verifyWorkProof(t.Context(), held, draft.Worker, workRelease{Reference: draft.Reference, Proof: proof}); reason != "unreadable" {
				t.Fatal("publication not stopped")
			}
		})
	}
}

func TestWorkReviewAutomaticAssessment(t *testing.T) {
	s := new(Foundation)
	held, p := suggestionWindow()
	draft := fictionalSuggestion(t, p, held)
	draft.Assessment = fictionalAssessment()
	key := installSuggestionFixture(t, s)
	verify := func(t *testing.T, value any) (suggestionPreview, error) {
		t.Helper()
		return s.verifySuggestionPreview(t.Context(), held, draft.Worker, signSuggestionReceipt(t, key, suggestionPreviewDomain, value))
	}
	preview, err := verify(t, draft)
	if err != nil || !preview.SafeForAutomatic || preview.ScopeSHA256 != workProofDigest(held.Scope) {
		t.Fatal("verified preview missing its assessment", err)
	}
	publish := new(Foundation)
	l, _ := suggestionWindow()
	l.Request = held.Request
	l.Suggestion.Step, l.Suggestion.Reference, l.Suggestion.Preview = "publish", preview.Reference, preview.Fingerprint
	l.Suggestion.Automatic, l.SuggestionScope = true, preview.ScopeSHA256
	live := fictionalPublication(t, p, l, preview.Reference)
	live.Assessment = fictionalAssessment()
	liveKey := installProofFixture(t, publish)
	check := func(t *testing.T, value any, want string) {
		t.Helper()
		proof := signSuggestionReceipt(t, liveKey, suggestionLiveDomain, value)
		got, reason := publish.verifyWorkProof(t.Context(), l, draft.Worker, workRelease{Reference: preview.Reference, Proof: proof})
		if reason != want || (want == "" && got.Head != live.Head) || (want != "" && got != (verifiedWork{})) {
			t.Fatalf("publication returned %q, want %q", reason, want)
		}
	}
	check(t, live, "")
	for _, test := range []struct {
		name   string
		change func(*suggestionAssessment)
	}{
		{"prices", func(a *suggestionAssessment) { a.SamePrices = false }},
		{"contact", func(a *suggestionAssessment) { a.SameContactDetails = false }},
		{"hours", func(a *suggestionAssessment) { a.SameOpeningHours = false }},
		{"legal", func(a *suggestionAssessment) { a.SameLegalText = false }},
		{"claim", func(a *suggestionAssessment) { a.NoNewClaims = false }},
		{"sign in", func(a *suggestionAssessment) { a.SameSignIn = false }},
		{"payment", func(a *suggestionAssessment) { a.SamePayment = false }},
		{"forms", func(a *suggestionAssessment) { a.SamePersonalDataForms = false }},
		{"removal", func(a *suggestionAssessment) { a.NoRemoval = false }},
		{"no assessment", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			var assessment *suggestionAssessment
			if test.change != nil {
				assessment = fictionalAssessment()
				test.change(assessment)
			}
			offer, delivery := draft, live
			offer.Assessment, delivery.Assessment = assessment, assessment
			if got, err := verify(t, offer); err != nil || got.SafeForAutomatic || got.URL == "" {
				t.Error("must ask the customer", err)
			}
			check(t, delivery, "unreadable")
		})
	}
	for _, replacement := range []string{"", `"samePrices":null,`, `"samePrices":"true",`} {
		incomplete := func(v any) json.RawMessage {
			return json.RawMessage(strings.Replace(workerFixtureJSON(t, v), `"samePrices":true,`, replacement, 1))
		}
		if got, err := verify(t, incomplete(draft)); err != workStopped || got.SafeForAutomatic {
			t.Fatal("unreadable assessment")
		}
		check(t, incomplete(live), "unreadable")
	}
	// Even a complete assessment on an ordinary release cannot be replayed as automatic.
	l.Suggestion.Automatic = false
	manual := fictionalPublication(t, p, l, preview.Reference)
	manual.Assessment = fictionalAssessment()
	l.Suggestion.Automatic = true
	check(t, manual, "acceptance")
	for _, scope := range []string{"Changed scope", ""} {
		l.Scope = scope
		if scope == "" {
			l.SuggestionScope = workProofDigest("")
		}
		changed := fictionalPublication(t, p, l, preview.Reference)
		changed.Assessment = fictionalAssessment()
		check(t, changed, "unreadable")
	}
	held.Scope = ""
	draft = fictionalSuggestion(t, p, held)
	draft.Assessment = fictionalAssessment()
	if got, err := verify(t, draft); err != nil || got.SafeForAutomatic {
		t.Fatal("empty scope permitted automatic publication")
	}
	held.Suggestion.Automatic = true
	draft = fictionalSuggestion(t, p, held)
	if _, err := verify(t, draft); err != workStopped {
		t.Fatal("build lease already marked for publication")
	}
}
