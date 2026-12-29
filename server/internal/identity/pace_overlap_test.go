package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestCardPaceOrderingNextMonthKeepsThisMonthsWithdrawal(t *testing.T) {
	b, recorder, clock, renewal, order := startedCardPaceFixture(t)
	*clock = renewal
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	deliverFixtureMail(t, b, mailFixture(t, b))
	payFixtureMonth(t, b, clock, order, renewal, 62500)

	const action = "requests/" + proposalRequestID + "/pace-change/withdrawal"
	var running url.Values
	for _, lang := range []string{"da", "en"} {
		page := mustPage(t, b, invoicePacePath+"?lang="+lang)
		forms := map[string]url.Values{}
		for part := range strings.SplitSeq(page, "</form>") {
			if strings.Contains(part, action) {
				form := workNativeForm(t, part+"</form>", action)
				forms[form.Get("change")] = form
			}
		}
		running = forms[recorder.calls[0].Agreement]
		if len(forms) != 2 || running == nil {
			t.Fatalf("%s: expected separate withdrawals for running Slow Pace and upcoming Medium Pace, got %d", lang, len(forms))
		}
		for id := range forms {
			if !strings.Contains(page, "/pace-change/"+id+"/receipt") {
				t.Fatalf("%s: missing receipt action for one of the agreements", lang)
			}
		}
	}
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change/withdrawal", running, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("withdrawing this month's Pace returned %d", status)
	}
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	if strings.Count(page, action) != 1 || workNativeForm(t, page, action).Get("change") == running.Get("change") {
		t.Fatal("only the withdrawal for next month's Pace should remain")
	}
	syncCardPaceTwice(t, b)
	payFixtureMonth(t, b, clock, order, renewal.AddDate(0, 1, 0), 162500)
}
