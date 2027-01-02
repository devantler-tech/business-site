package identity

import (
	"net/http"
	"strings"
	"testing"
)

func activityOperator(t *testing.T, b *browserFixture) {
	t.Helper()
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	b.as(sharedOperator)
	b.finish(b.start())
}

func TestAgentHistoryOneQuestionOneDecision(t *testing.T) {
	q, _, event := questionMailFixture(t, "en")
	b := q.browserFixture
	ctx := t.Context()
	const reply = "The opening hours page."
	if err := q.svc.answerQuestion(ctx, deliveryClient(t, q), proposalRequestID, event, projectFeedback{Answer: "answer", Details: reply}, nil); err != nil {
		t.Fatal(err)
	}
	const rejected = "Can we offer an extra service?"
	input := questionInput(q.claims(t, proposalRequestID, ""), rejected)
	if got, err := q.svc.askWork(ctx, q.worker, input, admitted); err != nil || got != "review" {
		t.Fatal(got, err)
	}
	reviewFixture(t, q, "stop", "offer")
	activityOperator(t, b)
	flags := questionFlags()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, b, flags)
	for lang, why := range map[string]string{"en": "It offers something new.", "da": "Det er et nyt tilbud."} {
		home := mustPage(t, b, overviewPath+lang)
		project := mustPage(t, b, progressOperatorPath+"?lang="+lang)
		inbox := mustPage(t, b, "/portal/operator/requests?lang="+lang)
		expectText(t, project, reply, "Which page is missing?", progressOperatorPath+"/question")
		_, entries, _ := strings.Cut(project, `id="agent-history"`)
		timeline, _, _ := strings.Cut(entries, "</section>")
		expectText(t, timeline, reply, "Which page is missing?", why)
		expectText(t, home, why)
		for _, list := range []string{home, inbox} {
			if strings.Count(list, "#work-questions") != 1 || strings.Contains(list, "#work-attention") || strings.Contains(list, "#work-answer") {
				t.Fatalf("expected one question link in %s", lang)
			}
		}
		if strings.Contains(home+project+inbox, rejected) || strings.Contains(project, "/work-answer") || strings.Contains(project, "You said yes") {
			t.Fatal("unreviewed text, duplicate decision or wrong speaker")
		}
	}
	setEligibilityFlags(t, b, without(flags, "portal-work-questions"))
	if strings.Contains(mustPage(t, b, progressOperatorPath+"?lang=en"), reply) {
		t.Fatal("customer reply survived its switch")
	}
}

func TestAgentHistoryVerifiedResult(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	event := deliverFixture(t, q, q.claim(t))
	b := q.browserFixture
	customer := deliveryClient(t, q)
	activityOperator(t, b)
	flags := deliveryFlags()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, b, flags)
	const live = "https://bakery.example.invalid/menu"
	for lang, summary := range map[string]string{"en": "The menu is online.", "da": "Menuen er online."} {
		home := mustPage(t, b, overviewPath+lang)
		expectText(t, home, live, summary, auditLabel(lang, "Waiting for the customer", "Afventer kunden"), auditLabel(lang, "Nothing delivered", "Intet leveret"))
		if strings.Count(home, live) != 1 || strings.Contains(home, fixtureRepository) {
			t.Fatal("expected the verified page once")
		}
	}
	if err := q.svc.answerDelivery(t.Context(), customer, proposalRequestID, event, projectFeedback{Answer: "works"}, nil); err != nil {
		t.Fatal(err)
	}
	home := mustPage(t, b, overviewPath+"en")
	if strings.Contains(home, "Nothing delivered") || !strings.Contains(home, live) {
		t.Fatal("confirmed delivery is missing")
	}
	setEligibilityFlags(t, b, without(flags, "portal-work-delivery"))
	if strings.Contains(mustPage(t, b, overviewPath+"en"), live) {
		t.Fatal("live link survived delivery switch")
	}
}

func TestAgentHistoryEachProjectNeedsItsOwnOffer(t *testing.T) {
	b, form := clientRequestForm(t)
	flags := agentHistoryFlags()
	setEligibilityFlags(t, b, flags)
	for lang, who := range map[string]string{"en": "Who are you?", "da": "Hvem er du?"} {
		first := mustPage(t, b, "/portal/requests/new?lang="+lang)
		expectText(t, first, who, "/portal/contact?lang="+lang)
		if strings.Contains(first, "submission_key") {
			t.Fatal("request form before introduction")
		}
	}
	if code, _, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL); code != 409 {
		t.Fatalf("first request without contact returned %d", code)
	}
	token := b.csrf("/portal/contact?lang=en")
	const name = "Mia Example"
	if code, _, headers := b.request(http.MethodPost, "/portal/contact", contactForm(token, "0", name, "mia@example.invalid", "Mill Bakery"), b.site.URL); code != 303 {
		t.Fatal(code)
	} else {
		expectText(t, mustPage(t, b, headers.Get("Location")), "/portal/requests/new?lang=en")
	}
	var paths []string
	for _, title := range []string{"Menu page", "Course calendar"} {
		next := requestForm(t, b)
		next.Set("title", title)
		code, _, headers := b.request(http.MethodPost, "/portal/requests", next, b.site.URL)
		if code != 303 {
			t.Fatal(code)
		}
		receipt := headers.Get("Location")
		expectText(t, mustPage(t, b, receipt), "Nothing is agreed or paid yet.")
		paths = append(paths, strings.Replace(receipt, "/portal/requests/", "/portal/operator/requests/", 1))
	}
	activityOperator(t, b)
	for lang, approval := range map[string]string{"en": "Sharing the offer approves this project.", "da": "Du godkender projektet, når du deler tilbuddet."} {
		home := mustPage(t, b, overviewPath+lang)
		expectText(t, home, "Menu page", "Course calendar")
		if strings.Count(home, name) != 2 || strings.Count(home, approval) != 2 || strings.Contains(home, "mia@example.invalid") {
			t.Fatal("missing or misplaced project contact or approval")
		}
		for _, path := range paths {
			expectText(t, mustPage(t, b, strings.Replace(path, "lang=en", "lang="+lang, 1)), approval, name, "Mill Bakery")
		}
	}
	setEligibilityFlags(t, b, without(flags, "portal-agent-activity"))
	if strings.Contains(mustPage(t, b, overviewPath+"en"), name) {
		t.Fatal("contact shown with activity off")
	}
}

func TestAgentHistoryOneDeliveryDecision(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	for range 2 {
		q.release(t, q.claim(t), "ready")
	}
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	b := q.browserFixture
	activityOperator(t, b)
	flags := deliveryFlags()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, b, flags)
	for lang, advice := range map[string]string{"en": "Check the change on the website.", "da": "Tjek ændringen på hjemmesiden."} {
		home := mustPage(t, b, overviewPath+lang)
		expectText(t, home, advice, (deliveryView{Reason: "missing"}).Explanation(lang), auditLabel(lang, "Reopen to request a fix.", "Åbn igen for at bede om en rettelse."))
		expectText(t, home, `data-delayed=`)
		if strings.Count(home, "#work-delivery") != 1 || strings.Contains(home, "#work-answer") {
			t.Fatal("expected one delivery decision")
		}
	}
}

func TestAgentHistoryRoutineTasksKeepOneAction(t *testing.T) {
	for lang, want := range map[string]string{"en": "The next successful check clears the alert.", "da": "Næste gang tjekket lykkes, forsvinder beskeden."} {
		page := pageData{Lang: lang, TriageEnabled: true, Agents: &agentActivity{}}
		page.urgentTasks(triagePageData{WebsiteAlerts: []hostedWebsite{{Request: proposalRequestID, Result: "failed"}}})
		var body strings.Builder
		if err := browserPage.ExecuteTemplate(&body, "operator-overview", page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.String(), want) || strings.Count(body.String(), "#hosted-website") != 1 {
			t.Fatal("missing outage guidance or repeated action")
		}
	}
}
