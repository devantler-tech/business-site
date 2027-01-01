package identity

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestProposalDeclineReceiptBelongsToTheOriginalMembership(t *testing.T) {
	b := acceptanceFixture(t)
	setDeclineFeedbackFlag(t, b, true)
	request := "/portal/requests/" + proposalRequestID
	decline := request + "/proposal-decline"
	download := decline + "/1/receipt"
	form := acceptanceForm(t, b)
	for _, reason := range []string{"price", "timing"} {
		form.Set("reason", reason)
		if status, _, _ := b.request(http.MethodPost, decline, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("initial decline or retry returned %d", status)
		}
	}
	assertStoredDeclineReason(t, b, "price")
	setDeclineFeedbackFlag(t, b, false)
	status, body, headers := b.request(http.MethodGet, download, nil, "")
	var receipt proposalDeclineReceipt
	if status != http.StatusOK || json.Unmarshal([]byte(body), &receipt) != nil ||
		receipt.ProposalVersion != 1 || receipt.RecordedAt.IsZero() || receipt.Reason != "price" ||
		headers.Get("Content-Type") != "application/json" ||
		headers.Get("Content-Disposition") != `attachment; filename="devantler-tech-proposal-decline.json"` ||
		!strings.Contains(headers.Get("Cache-Control"), "no-store") {
		t.Fatalf("the original member did not receive their private decline receipt: %d", status)
	}
	page := mustPage(t, b, request+"?lang=en")
	link := strings.Index(page, `href="`+download+`?lang=en"`)
	offer := strings.Index(page, `<details class="offer-original-request"><summary>Declined proposal`)
	if link < 0 || offer < 0 || link >= offer {
		t.Error("the original member's download link must appear before the collapsed proposal details")
	}
	for _, path := range []string{decline + "/2/receipt", "/portal/requests/" + secret() + "/proposal-decline/1/receipt"} {
		if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
			t.Errorf("download for the wrong offer returned %d", status)
		}
	}
	acceptanceFlags(t, b, true, true, true, true, true, false)
	if status, _, _ := b.request(http.MethodGet, download, nil, ""); status != http.StatusNotFound {
		t.Errorf("download with proposal decisions off returned %d", status)
	}
	acceptanceFlags(t, b, true, true, true, true, true, true)
	for _, member := range []struct{ subject, workspace string }{
		{"other-decline-member", "private-client-key"}, {"foreign-decline-member", "other-workspace"},
	} {
		triageSignIn(t, b, member.subject, member.workspace, "client")
		if status, _, h := b.request(http.MethodGet, download, nil, ""); status != http.StatusNotFound || h.Get("Content-Disposition") != "" {
			t.Errorf("a different member received the decline receipt: %d", status)
		}
		_, body, _ := b.request(http.MethodGet, request+"?lang=en", nil, "")
		if strings.Contains(body, download) {
			t.Error("a different member received a decline receipt link")
		}
	}
}

func TestProposalDeclineReceiptRefusesRevocationAfterReading(t *testing.T) {
	b := acceptanceFixture(t)
	setDeclineFeedbackFlag(t, b, true)
	path := "/portal/requests/" + proposalRequestID + "/proposal-decline"
	form := acceptanceForm(t, b)
	form.Set("reason", "alternative")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("decline returned %d", status)
	}
	download := path + "/1/receipt"
	status, body := requestAfterReadRevocation(t, b, "SELECT d.proposal_version,d.recorded_at", download, "consent-client")
	if status != http.StatusForbidden || strings.Contains(body, `"reason"`) {
		t.Fatalf("revocation during the download read returned %d", status)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_memberships SET revoked=false
 WHERE issuer=$1 AND subject='consent-client' AND client_id='private-client-key'`, b.f.issuer)
	b.finish(b.start())
	if status, _, _ := b.request(http.MethodGet, download, nil, ""); status != http.StatusNotFound {
		t.Fatalf("a new membership for the original subject received an old receipt: %d", status)
	}
}
