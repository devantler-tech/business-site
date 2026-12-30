package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestAnAgentQuestionUsesTheExistingAnswer(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	id := r.submit(t, "Please change the phone number.")
	ctx := t.Context()
	review, err := r.svc.nextWorkReview(ctx, r.reader, admitted)
	if err != nil || review == nil {
		t.Fatal("missing review", err)
	}
	const note = "Publish this number? It is private. | Use the <shop> number."
	if err := r.svc.recordWorkReview(ctx, r.reader, workReviewVerdict{review.Token, "fix", "legal", note}, admitted); err != nil {
		t.Fatal(err)
	}
	path := "/portal/operator/requests/" + id
	for _, gate := range []string{"portal-agent-activity", "portal-work-queue"} {
		setEligibilityFlags(t, b, without(agentHistoryFlags(), gate))
		home, project := mustPage(t, b, overviewPath+"en"), mustPage(t, b, path+"?lang=en")
		for _, marker := range []string{"Needs you", "agent-history", "work-pause", "The agent suggests"} {
			if strings.Contains(home+project, marker) {
				t.Fatalf("new view %q without %s", marker, gate)
			}
		}
		if gate == "portal-agent-activity" {
			expectText(t, project, "work-answer", "Agent's note", "Publish this number?")
		}
	}
	setEligibilityFlags(t, b, agentHistoryFlags())
	for _, tc := range []struct{ lang, needs, doing, advice, result, timeline, why string }{
		{"en", "Needs you", "What the agents are doing", "The agent suggests", "shows the customer your reply", "Timeline", "Law or personal data"},
		{"da", "Kræver dit svar", "Det arbejder agenterne på", "Agenten foreslår", "kunden ser dit svar", "Forløb", "Lovgivning eller personoplysninger"},
	} {
		home := mustPage(t, b, overviewPath+tc.lang)
		link := path + "?lang=" + tc.lang
		form := workNativeForm(t, mustPage(t, b, link), "work-answer")
		question := "&amp;question=" + form.Get("seen") + "#work-answer"
		expectText(t, home, tc.needs, tc.doing, tc.timeline, link+question, tc.advice, tc.why,
			"Publish this number?", "It is private.", "Use the &lt;shop&gt; number.", tc.result)
		if strings.Index(home, tc.needs) > strings.Index(home, tc.doing) || strings.Contains(home, "<shop>") {
			t.Fatal("unsafe or misplaced question")
		}
		project := mustPage(t, b, link+strings.Replace(question, "&amp;", "&", 1))
		expectText(t, project, tc.advice, tc.result, tc.timeline, "Please change the phone number.", path+"/work-answer")
		if strings.Count(project, path+"/work-answer") != 1 {
			t.Fatal("more than one answer mechanism")
		}
	}
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "work-answer")
	form.Set("answer", "no")
	form.Set("reply", "Please send the shop number.")
	if code, _, _ := b.request(http.MethodPost, path+"/work-answer", form, b.site.URL); code != http.StatusSeeOther {
		t.Fatalf("answer failed: %d", code)
	}
	home := mustPage(t, b, overviewPath+"en")
	expectText(t, home, "No questions are waiting for you.")
	if strings.Contains(home, "#work-answer") {
		t.Fatal("answered question still offered")
	}
	expectText(t, mustPage(t, b, path+"?lang=en"), "Please send the shop number.")
}

func TestAnAgentPauseIsVisibleOnCustomerHome(t *testing.T) {
	r := newReport(t, false)
	id := r.submit(t, "A new page")
	b := r.browserFixture
	// A closed build stays on Home while its monthly invoice is active.
	flags := agentHistoryFlags()
	flags["portal-invoice-billing"] = flags["portal-identity"]
	setEligibilityFlags(t, b, flags)
	r.setPause(t, proposalRequestID, "project", true)
	triageSignIn(t, b, "customer-in-same-workspace", "private-client-key", "client")
	for lang, hold := range map[string]string{"en": "Work is on hold.", "da": "Arbejdet er sat på pause."} {
		for _, url := range []string{"/portal/", "/portal/requests/" + id} {
			html := mustPage(t, b, url+"?lang="+lang)
			if !strings.Contains(html, hold) || strings.Contains(html, "/work-pause") {
				t.Errorf("customer did not see only the result in %s on %s", lang, url)
			}
		}
	}
	r.setPause(t, proposalRequestID, "project", false)
	if strings.Contains(mustPage(t, b, "/portal/?lang=en"), "Work is on hold.") {
		t.Fatal("a lifted pause still shows on Home")
	}
}

func TestAnAgentNoteKeepsTheOriginalEvidence(t *testing.T) {
	var body strings.Builder
	d := triagePageData{pageData: pageData{Lang: "en", Agents: &agentActivity{}},
		Requests:   []projectRequest{{ID: proposalRequestID, Title: "Change the phone number", ProjectTitle: "Bread shop"}},
		WorkPauses: []workPause{{Scope: "project"}}}
	if err := browserPage.ExecuteTemplate(&body, "agent-history", d); err != nil || !strings.Contains(body.String(), "This project · Bread shop") {
		t.Fatal("a pause must name the whole project", err)
	}
	for _, lang := range []string{"en", "da"} {
		page := requestPageData{pageData: pageData{Lang: lang}, Order: &projectOrder{}, WorkPaused: true}
		page.Progress.Status = "in-progress"
		if page.ReceiptStage() == progressInProgress.Label(lang) {
			t.Fatal("paused work shown as active")
		}
		page.Progress.Status = "awaiting-payment"
		if page.ReceiptStage() != page.Progress.Status.Label(lang) {
			t.Fatal("a pause hid a payment")
		}
	}
	for _, raw := range []string{"Call the shop.", "Could we call?", "Needs approval | ", "   "} {
		n := workStop{Reason: "technology", Explanation: raw}.Question("en")
		if n.Advice != "" || !strings.Contains(n.Ask+n.Reason, strings.TrimSpace(raw)) {
			t.Errorf("old note changed: %+v", n)
		}
	}
}
