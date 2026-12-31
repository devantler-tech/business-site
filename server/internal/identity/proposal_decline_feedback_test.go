package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOperatorSeesCurrentProposalDeclineFeedback(t *testing.T) {
	b := acceptanceFixture(t)
	setDeclineFeedbackFlag(t, b, true)
	request := "/portal/requests/" + proposalRequestID
	form := acceptanceForm(t, b)
	form.Set("reason", "price")
	if status, _, _ := b.request(http.MethodPost, request+"/proposal-decline", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("decline with reason: %d", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())

	inbox := "/portal/operator/requests"
	detail := inbox + "/" + proposalRequestID
	const englishReason = "Version 1 · The price is too high"
	if !strings.Contains(mustPage(t, b, detail+"?lang=en"), englishReason) ||
		!strings.Contains(mustPage(t, b, detail+"?lang=da"), "Version 1 · Prisen er for høj") {
		t.Fatal("the operator's declined-offer history did not show the reason in both languages")
	}
	if !strings.Contains(mustPage(t, b, inbox+"?lang=en"), "<dt>The price is too high</dt><dd>1</dd>") {
		t.Fatal("the operator inbox did not count the recent reason")
	}
	setDeclineFeedbackFlag(t, b, false)
	if page := mustPage(t, b, detail+"?lang=en"); !strings.Contains(page, "<li>Version 1</li>") || strings.Contains(page, englishReason) {
		t.Fatal("disabling feedback did not retain the declined offer without its reason")
	}
	if strings.Contains(mustPage(t, b, inbox+"?lang=en"), `id="proposal-decline-counts"`) {
		t.Fatal("the operator inbox showed the counts panel with feedback off")
	}
	assertStoredDeclineReason(t, b, "price")
	t.Run("closes before sending", func(t *testing.T) {
		provider := installReadProvider(t, b, proposalDeclineFeedbackFlag, 3, "portal-proposal-acceptance", proposalDeclineFeedbackFlag)
		release := onceRelease(provider.release)
		result, _ := startBrowserRequest(t, b, http.MethodGet, detail+"?lang=en", nil, "", release)
		select {
		case <-provider.blocked:
		case <-time.After(5 * time.Second):
			t.Fatal("the operator page missed the response checkpoint for feedback")
		}
		provider.denied.Store(true)
		release()
		select {
		case got := <-result:
			if got.status != http.StatusForbidden || strings.Contains(got.body, englishReason) {
				t.Fatalf("the operator page released buffered feedback after the flag closed: %d", got.status)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the operator page did not return after the feedback check")
		}
	})
	setDeclineFeedbackFlag(t, b, true)
	fixtureExec(t, migrationDB(t), `UPDATE portal_proposal_declines
 SET recorded_at=clock_timestamp()-interval '13 months' WHERE request_id=$1`, proposalRequestID)
	if !strings.Contains(mustPage(t, b, inbox+"?lang=en"), "No answers recorded.") ||
		!strings.Contains(mustPage(t, b, detail+"?lang=en"), englishReason) {
		t.Fatal("an old answer must remain with the offer without appearing in the recent count")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_proposal_declines SET reason=NULL WHERE request_id=$1`, proposalRequestID)
	if page := mustPage(t, b, detail+"?lang=en"); !strings.Contains(page, "<li>Version 1</li>") || strings.Contains(page, "Version 1 ·") {
		t.Fatal("a decline without a reason must appear without a substitute answer")
	}
}

func TestOperatorInboxRechecksAuthorityWhenDeclineFeedbackIsUnavailable(t *testing.T) {
	for _, outcome := range []string{"false", "error"} {
		for _, change := range []string{"unchanged", "revocation", "logout"} {
			t.Run(outcome+"/"+change, func(t *testing.T) {
				b := newBrowserFixture(t)
				acceptanceFlags(t, b, true, true, true, true, true, true)
				const title = "Fictional request for decline feedback"
				seedTriageRequest(t, b, proposalRequestID, title, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
				triageSignIn(t, b, "proposal-operator", operatorWorkspace, "operator")
				provider, release := closedDisplayCheckpoint(t, b, proposalDeclineFeedbackFlag, outcome)
				result, _ := startBrowserRequest(t, b, http.MethodGet, "/portal/operator/requests?lang=en", nil, "", release)
				select {
				case <-provider.blocked:
				case <-time.After(5 * time.Second):
					t.Fatal("the inbox did not evaluate the decline feedback gate")
				}
				switch change {
				case "revocation":
					revokeFixtureAccess(t.Context(), t, b, "proposal-operator")
				case "logout":
					b.signOut()
				}
				release()
				select {
				case got := <-result:
					if change == "unchanged" {
						if got.status != http.StatusOK || !strings.Contains(got.body, title) || strings.Contains(got.body, `id="proposal-decline-counts"`) {
							t.Fatalf("unavailable feedback changed the authorized inbox: %d", got.status)
						}
					} else if got.status != http.StatusForbidden || strings.Contains(got.body, title) {
						t.Fatalf("the inbox released private rows after %s: %d", change, got.status)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the inbox did not respond after the gate returned")
				}
			})
		}
	}
}
