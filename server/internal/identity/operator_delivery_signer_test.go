package identity

import (
	"crypto/ed25519"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func TestOperatorDeliverySignerPolicySeparatesGrants(t *testing.T) {
	signer := newWorkerPolicyFixture(t, "release-signer", deliveryRecordReadAction)
	worker := newWorkerPolicyFixture(t, "author", workerClaimAction)
	reviewer := newWorkerPolicyFixture(t, "reviewer", reviewerReadAction, reviewerRecordAction)
	parse := func(proofKey string, entries ...workerPolicyEntry) (*workerAccess, error) {
		return parseWorkerPolicy(workerFixtureBroker, workerFixtureBrowser, workerFixtureJSON(t, entries), proofKey)
	}
	access, err := parse("", signer.entry, worker.entry, reviewer.entry)
	if err != nil {
		t.Fatal("independent signer registration was refused", err)
	}
	for _, caller := range []workerPolicyFixture{signer, worker, reviewer} {
		token := caller.token(t, map[string]any{"grants": []string{deliveryRecordReadAction, workerClaimAction, reviewerReadAction}})
		principal, err := access.verify(t.Context(), token)
		if err != nil {
			t.Fatal("registered caller's token was refused", err)
		}
		for _, action := range []string{deliveryRecordReadAction, workerClaimAction, reviewerReadAction, reviewerRecordAction} {
			want := slices.Contains(caller.entry.Grants, action)
			if access.allowed(t.Context(), principal, action) != want {
				t.Errorf("%s has wrong access to %s", caller.entry.Subject, action)
			}
		}
	}
	if _, err := access.verify(t.Context(), worker.token(t, map[string]any{"sub": signer.entry.Subject})); err != ErrDenied {
		t.Fatal("a worker key authenticated the signer identity")
	}

	for _, grants := range [][]string{
		{deliveryRecordReadAction, workerClaimAction},
		{workerClaimAction, deliveryRecordReadAction},
		{deliveryRecordReadAction, reviewerReadAction, reviewerRecordAction},
		{workerQuestionReadAction, workerQuestionReviewAction, deliveryRecordReadAction},
		{deliveryRecordReadAction, deliveryRecordReadAction},
	} {
		entry := signer.entry
		entry.Grants = grants
		if _, err := parse("", entry); err != ErrDenied {
			t.Errorf("accepted combined signer grants %q", grants)
		}
	}
	for _, caller := range []workerPolicyFixture{worker, reviewer, newWorkerPolicyFixture(t, "second-signer", deliveryRecordReadAction)} {
		alias := caller.entry
		alias.Issuer, alias.Subject = "https://other.example.invalid", signer.entry.Subject
		if _, err := parse("", alias, signer.entry); err != ErrDenied {
			t.Errorf("accepted a signer subject alias for %s", caller.entry.Subject)
		}
	}
	alias := signer.entry
	alias.PublicKey = worker.entry.PublicKey
	if _, err := parse("", worker.entry, alias); err != ErrDenied {
		t.Fatal("accepted a worker public key for the delivery signer")
	}
	proofKey := hex.EncodeToString(signer.private.Public().(ed25519.PublicKey))
	if _, err := parse(proofKey, signer.entry, worker.entry); err != ErrDenied {
		t.Fatal("accepted the receipt key for the signer JWT")
	}
}

func TestOperatorDeliverySignerQueryRequiresTheExactPosition(t *testing.T) {
	worker := strings.Repeat("a", 64)
	item := thirdFixtureRequest
	valid := "worker=" + worker + "&item=" + item + "&fence=1&event=0&pull=23"
	r := httptest.NewRequest(http.MethodGet, deliveryRecordPath+"?"+valid, nil)
	want := deliveryRecordPosition{worker: worker, item: item, fence: 1, event: 0, pull: 23}
	if position, err := readDeliveryRecordPosition(r); err != nil || position != want {
		t.Fatalf("the delivery position was not read: %v", err)
	}
	for name, query := range map[string]string{
		"missing":        strings.Replace(valid, "&event=0", "", 1),
		"duplicate":      valid + "&fence=1",
		"escaped alias":  strings.Replace(valid, "&event=0", "&fen%63e=0", 1),
		"unknown":        strings.Replace(valid, "worker=", "owner=", 1),
		"empty segment":  valid + "&",
		"bad encoding":   strings.Replace(valid, "event=0", "event=%", 1),
		"not a digest":   strings.Replace(valid, worker, strings.Repeat("A", 64), 1),
		"not an item":    strings.Replace(valid, item, "project", 1),
		"zero fence":     strings.Replace(valid, "fence=1", "fence=0", 1),
		"negative event": strings.Replace(valid, "event=0", "event=-1", 1),
		"overflow":       strings.Replace(valid, "event=0", "event=9223372036854775808", 1),
		"signed integer": strings.Replace(valid, "event=0", "event=%2B0", 1),
		"leading zero":   strings.Replace(valid, "pull=23", "pull=023", 1),
		"pull too large": strings.Replace(valid, "pull=23", "pull=12345678901", 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, deliveryRecordPath+"?"+query, nil)
			if _, err := readDeliveryRecordPosition(r); err != errOperatorInput {
				t.Fatal("accepted an invalid delivery position", err)
			}
		})
	}
	r = httptest.NewRequest(http.MethodGet, deliveryRecordPath+"?"+valid, strings.NewReader("{}"))
	if _, err := readDeliveryRecordPosition(r); err != errOperatorInput {
		t.Fatal("accepted a request body")
	}
}

func approvedDeliveryFlags() map[string]memprovider.InMemoryFlag {
	const gate = "portal-approved-delivery-record"
	flags := questionFlags()
	flags[gate] = memprovider.InMemoryFlag{Key: gate, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	return flags
}

func TestOperatorDeliverySignerHTTPRequiresExclusiveGrant(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	q := &queueFixture{browserFixture: b}
	setEligibilityFlags(t, b, queueFlags())
	signer := newWorkerPolicyFixture(t, "release-signer", deliveryRecordReadAction)
	worker := newWorkerPolicyFixture(t, "author", workerClaimAction, workerCurrentAction)
	reviewer := newWorkerPolicyFixture(t, "reviewer", reviewerReadAction, reviewerRecordAction)
	proof := newWorkerPolicyFixture(t, "receipt-key")
	proofKey := hex.EncodeToString(proof.private.Public().(ed25519.PublicKey))
	if err := b.svc.LinkWorkerPolicy(workerFixtureJSON(t, []workerPolicyEntry{signer.entry, worker.entry, reviewer.entry}), proofKey); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkDeliveryProjects(`[{
		"repository":"example/fictional", "origin":"https://fictional.example.invalid",
		"workerLogin":"author", "reviewers":["reviewer"], "checks":[{"name":"Build","app":"fixture-ci"}],
		"rollout":"production", "deployer":"release-system"
	}]`); err != nil {
		t.Fatal(err)
	}
	if !b.svc.workQueueReady(t.Context()) {
		t.Fatal("worker queue fixture was not enabled")
	}
	path := deliveryRecordPath + "?worker=" + workerapi.Actor(worker.entry.Issuer, worker.entry.Subject) +
		"&item=" + thirdFixtureRequest + "&fence=1&event=0&pull=23"
	if status, _, _ := b.request(http.MethodGet, operatorAPIRoot+path, nil, ""); status != http.StatusUnauthorized {
		t.Fatal("a browser operator reached the signer route", status)
	}
	q.site.Client().Jar = nil
	admin := linkFixtureAgent(t, b, nil)
	for _, denied := range []workerPolicyFixture{worker, reviewer} {
		token := denied.token(t, map[string]any{"grants": []string{deliveryRecordReadAction}})
		workerHTTPRequest(t, q, http.MethodGet, path, token, "", "", http.StatusForbidden)
	}
	workerHTTPRequest(t, q, http.MethodGet, path, fixtureAgentToken(t, b, admin), "", "", http.StatusUnauthorized)
	token := signer.token(t, nil)
	workerHTTPRequest(t, q, http.MethodGet, path, token, "", "ambiguous", http.StatusUnauthorized)
	workerHTTPRequest(t, q, http.MethodGet, workerAPIRoot+"/current", token, "", "", http.StatusForbidden)
	workerHTTPRequest(t, q, http.MethodGet, workerAPIRoot+"/review", token, "", "", http.StatusForbidden)
	workerHTTPRequest(t, q, http.MethodGet, path, token, "", "", http.StatusServiceUnavailable)
	flags := approvedDeliveryFlags()
	setEligibilityFlags(t, b, flags)
	workerHTTPRequest(t, q, http.MethodGet, path+"&fence=1", token, "", "", http.StatusBadRequest)
	workerHTTPRequest(t, q, http.MethodGet, path, token, "", "", http.StatusConflict)
	workerHTTPRequest(t, q, http.MethodPost, path, token, "{}", "", http.StatusMethodNotAllowed)
	setEligibilityFlags(t, b, without(flags, "portal-work-queue"))
	workerHTTPRequest(t, q, http.MethodGet, path+"&fence=1", token, "", "", http.StatusServiceUnavailable)
	if slices.Contains(b.auditRows(), "agent "+deliveryRecordReadAction+auditAttemptSuffix+" allowed") {
		t.Fatal("the signer route recorded a write attempt")
	}
}
