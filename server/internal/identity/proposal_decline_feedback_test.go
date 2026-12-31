package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestOperatorSeesCurrentProposalDeclineFeedback(t *testing.T) {
	b := acceptanceFixture(t)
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
