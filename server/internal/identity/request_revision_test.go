package identity

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func revisionForm(t *testing.T, b *browserFixture, path string) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", path+"?lang=en", nil, "")
	key := requestKeyInput.FindStringSubmatch(body)
	token := csrfInput.FindStringSubmatch(body)
	revision := regexp.MustCompile(`name="request_revision" value="([0-9]+)"`).FindStringSubmatch(body)
	if status != http.StatusOK || len(key) != 2 || len(token) != 2 || len(revision) != 2 {
		t.Fatalf("editable request form returned %d or missed a bound field", status)
	}
	return url.Values{"request_revision": {revision[1]}, "submission_key": {key[1]}, "csrf_token": {html.UnescapeString(token[1])},
		"lang": {"en"}, "product": {"app"}, "title": {"Updated booking tools"}, "brief": {"Visitors need to change a booked time."}}
}

func TestCustomerRevisesBriefWithoutReplacingOriginalReceipt(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	original := requestForm(t, b)
	status, _, reply := b.request("POST", "/portal/requests", original, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatal("original request was refused", status)
	}
	receipt, _, _ := strings.Cut(reply.Get("Location"), "?")
	path := receipt + "/edit"
	first := revisionForm(t, b, path)
	stale := revisionForm(t, b, path)
	for range 2 {
		if status, _, _ = b.request("POST", path, first, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("edit or its exact retry was refused", status)
		}
	}
	stale.Set("title", "An outdated change")
	if status, _, _ = b.request("POST", path, stale, b.site.URL); status != http.StatusConflict {
		t.Fatal("an outdated revision overwrote the latest", status)
	}
	if status, _, _ = b.request("POST", "/portal/requests", original, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("editing changed how the original submission key retries", status)
	}
	status, body, _ := b.request("GET", receipt+"?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, first.Get("title")) || !strings.Contains(body, "Rediger forespørgsel") {
		t.Fatal("the customer could not read and edit the latest brief", status)
	}
	b.signOut()
	b.as("client-b")
	b.finish(b.startInvited("client-b", "client-b", "client"))
	if status, _, _ = b.request("GET", path+"?lang=en", nil, ""); status != http.StatusNotFound {
		t.Fatal("a different workspace could open the editor", status)
	}
}

func TestProposalDecisionControlsCustomerRequestRevision(t *testing.T) {
	for _, trial := range []struct {
		decision string
		status   int
	}{
		{"proposal-decline", http.StatusOK},
		{"proposal-acceptance", http.StatusConflict},
	} {
		t.Run(trial.decision, func(t *testing.T) {
			b := acceptanceFixture(t)
			path := "/portal/requests/" + proposalRequestID
			if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != http.StatusConflict {
				t.Fatal("a pending shared offer allowed the editor to open", status)
			}
			form := acceptanceForm(t, b)
			if status, _, _ := b.request("POST", path+"/"+trial.decision, form, b.site.URL); status != http.StatusSeeOther {
				t.Fatal("the offer decision did not commit", status)
			}
			if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != trial.status {
				t.Fatal("the editor did not reflect the recorded decision", status)
			}
			if trial.decision == "proposal-acceptance" {
				b.signOut()
				b.as("proposal-operator")
				b.finish(b.start())
				saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
				b.signOut()
				b.as("consent-client")
				b.finish(b.start())
				if status, _, _ := b.request("GET", path+"/edit", nil, ""); status != http.StatusConflict {
					t.Fatal("withdrawing an accepted offer reopened the request", status)
				}
			}
		})
	}
}

func TestOperatorCannotShareAnOfferForAnEarlierRequestRevision(t *testing.T) {
	b := sharingFixture(t)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	customerPath := "/portal/requests/" + proposalRequestID + "/edit"
	triageSignIn(t, b, "revision-customer", "private-client-key", "client")
	if status, _, _ := b.request("POST", customerPath, revisionForm(t, b, customerPath), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("request before sharing was not editable", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	status, body, _ := b.request("GET", operatorPath+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Updated booking tools") ||
		!strings.Contains(body, `name="request_revision" value="1"`) ||
		strings.Contains(body, "Share version 1 for review") {
		t.Fatal("operator did not see the current brief or was offered a stale share", status)
	}
	stale := visibilityForm(t, b, "0", "1", "1", "share")
	if status, _, _ = b.request("POST", operatorPath+"/proposal-visibility", stale, b.site.URL); status != http.StatusConflict {
		t.Fatal("server allowed a stale share", status)
	}
	newOffer := proposalForm(t, b)
	newOffer.Set("request_revision", "1")
	if status, _, _ = b.request("POST", operatorPath+"/proposals", newOffer, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("operator could not prepare an offer for the revised brief", status)
	}
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))
}

func TestProposalSharingSerializesWithCustomerRevision(t *testing.T) {
	b := sharingFixture(t)
	client := enroll(t, b.svc, b.f, "revision-racing-customer", "private-client-key", "client")
	operator := enroll(t, b.svc, b.f, "revision-racing-operator", "operator-workspace", "operator")
	var calls sync.WaitGroup
	var edit, share error
	calls.Go(func() {
		d := projectRequest{ID: proposalRequestID, Key: secret(), Product: "website", Title: "A revised website", Brief: "A new homepage."}
		edit = b.svc.persistRequestRevision(t.Context(), client, d, nil)
	})
	calls.Go(func() {
		d := visibilityDecision{Key: secret(), Proposal: 1, ExpectedProposal: 1, Action: "share"}
		share = b.svc.persistVisibility(t.Context(), operator, proposalRequestID, d)
	})
	calls.Wait()
	if (edit != nil || !errors.Is(share, errProposalConflict)) && (share != nil || !errors.Is(edit, errRequestConflict)) {
		t.Fatalf("edit and share did not serialize: edit=%v share=%v", edit, share)
	}
}

func TestProposalWithdrawalReopensTheCustomerRequestEditor(t *testing.T) {
	b := sharingFixture(t)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
	triageSignIn(t, b, "revision-withdrawn-customer", "private-client-key", "client")
	path := "/portal/requests/" + proposalRequestID + "/edit"
	if status, _, _ := b.request("POST", path, revisionForm(t, b, path), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("withdrawal did not allow a revised brief", status)
	}
}
