package identity

// cspell:words ansvarlige projektet spørger Hvilken

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func postQuestion(t *testing.T, q *queueFixture, path string, form url.Values, want int) {
	t.Helper()
	action := "/progress-answer"
	if path == progressOperatorPath {
		action = "/question"
	}
	status, _, headers := q.request(http.MethodPost, path+action, form, q.site.URL)
	if status != want {
		t.Fatalf("question %q returned %d, want %d", form.Get("outcome"), status, want)
	}
	if status == http.StatusSeeOther && headers.Get("Location") != path+"?lang="+form.Get("lang")+"#work-questions" {
		t.Fatal("the reply did not return to the same conversation")
	}
}

func TestProgressQuestionPortalShowsOnlyOwnAnswers(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	const first = "Which menu is missing?"
	askFixture(t, q, q.claims(t, proposalRequestID, ""), first)
	for _, copy := range []struct{ lang, label, human string }{
		{"en", "Devantler Tech’s AI agent asks", "Ask the person responsible for my project instead"},
		{"da", "Devantler Techs AI-agent spørger", "Spørg den ansvarlige for projektet i stedet"},
	} {
		page := mustPage(t, q.browserFixture, progressCustomerPath+"?lang="+copy.lang)
		for _, required := range []string{copy.label, copy.human, `lang="en"><strong>` + first} {
			if !strings.Contains(page, required) {
				t.Errorf("missing %q", required)
			}
		}
	}
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath), "progress-answer")
	form.Set("outcome", "answer")
	postQuestion(t, q, progressCustomerPath, form, http.StatusBadRequest)
	form.Set("details", "Not <b>these</b>")
	form.Set("delivery_event", "1")
	postQuestion(t, q, progressCustomerPath, form, http.StatusBadRequest)
	form.Del("delivery_event")
	form.Set("client", "other")
	postQuestion(t, q, progressCustomerPath, form, http.StatusBadRequest)
	form.Del("client")
	form.Set("outcome", "resume")
	postQuestion(t, q, progressCustomerPath, form, http.StatusBadRequest)
	form.Set("outcome", "answer")
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), "work-questions") {
		t.Fatal("disabled page showed a question")
	}
	postQuestion(t, q, progressCustomerPath, form, http.StatusNotFound)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	customer := q.client
	triageSignIn(t, q.browserFixture, "another-customer", "another-project", "client")
	if status, body, _ := q.request(http.MethodGet, progressCustomerPath, nil, ""); status == http.StatusOK || strings.Contains(body, "work-questions") {
		t.Fatal("other customer saw the question")
	}
	other := authenticateExistingMember(t, q.browserFixture, "another-customer")
	history, err := q.svc.questionViews(t.Context(), other, proposalRequestID, "private-client-key", false)
	if err != nil || len(history.Rows) != 0 {
		t.Fatal("the timeline trusted a workspace over the current membership", err)
	}
	q.client = customer
	postQuestion(t, q, progressCustomerPath, form, http.StatusSeeOther)
	postQuestion(t, q, progressCustomerPath, form, http.StatusConflict)
	askFixture(t, q, q.claims(t, proposalRequestID, ""), "Which page shows the wrong name?")
	triageSignIn(t, q.browserFixture, "question-reviewer", "operator-workspace", "operator")
	page := mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en")
	if !strings.Contains(page, "Not &lt;b&gt;these&lt;/b&gt;") || strings.Contains(page, "<b>these</b>") ||
		!strings.Contains(page, first) || !strings.Contains(page, "Which page shows the wrong name?") {
		t.Fatal("missing or unsafe question history")
	}
}

func TestProgressQuestionPortalWaitsForAPerson(t *testing.T) {
	q, _, event := questionMailFixture(t, "en")
	customer := q.client
	reviewer := triageSignIn(t, q.browserFixture, "question-reviewer", "operator-workspace", "operator")
	inbox := func() string { return mustPage(t, q.browserFixture, "/portal/operator/requests?lang=en") }
	if strings.Contains(inbox(), "#work-questions") {
		t.Fatal("unanswered question appeared before a reminder")
	}
	// No email could be sent, so nobody else notices that the work waits.
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_events DISABLE TRIGGER USER`)
	age := func(hours int) {
		fixtureExec(t, q.owner, `UPDATE portal_work_events SET recorded_at=clock_timestamp()-make_interval(hours=>$2) WHERE seq=$1`, event, hours)
	}
	age(7*24 - 1)
	if strings.Contains(inbox(), "#work-questions") {
		t.Fatal("unanswered question appeared before seven days")
	}
	age(7*24 + 1)
	if page := inbox(); !strings.Contains(page, "#work-questions") || strings.Contains(page, "after the reminder") {
		t.Fatal("a question without any email never reached the maintainer")
	}
	age(0)
	fixtureExec(t, q.owner, `ALTER TABLE portal_work_events ENABLE TRIGGER USER`)
	fixtureExec(t, q.owner, `INSERT INTO portal_work_notices(request_id,event,kind,state,sent_at) VALUES($1,$2,'question','sent',now())`, proposalRequestID, -event)
	if !strings.Contains(inbox(), "Waiting for the customer after the reminder.") {
		t.Fatal("missing reminder state")
	}
	q.client = customer
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath), "progress-answer")
	form.Set("outcome", "maintainer")
	postQuestion(t, q, progressCustomerPath, form, http.StatusSeeOther)
	q.idle(t, "customer requested the maintainer")
	q.client = reviewer
	if !strings.Contains(inbox(), "Help was requested") {
		t.Fatal("missing request for a person")
	}
	resume := workNativeForm(t, mustPage(t, q.browserFixture, progressOperatorPath), "question")
	resume.Set("outcome", "resume")
	postQuestion(t, q, progressOperatorPath, resume, http.StatusSeeOther)
	ask := questionInput(q.claims(t, proposalRequestID, ""), "Could we offer this new service?")
	if state, err := q.svc.askWork(t.Context(), q.worker, ask, admitted); state != "review" || err != nil {
		t.Fatal("question bypassed review", err)
	}
	checkHidden := func(when string) {
		t.Helper()
		q.client = customer
		page := mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en")
		if strings.Contains(page, ask.Question) || strings.Contains(page, `name="question_event"`) || strings.Contains(page, "Question blocked.") {
			t.Fatalf("question reached customer %s", when)
		}
		q.client = reviewer
	}
	checkHidden("before review")
	reviewFixture(t, q, "stop", "offer")
	if page := inbox(); !strings.Contains(page, "Question blocked. It offers something new.") || strings.Contains(page, ask.Question) {
		t.Fatal("blocked question missing or raw text leaked")
	}
	checkHidden("after refusal")
}

func TestProgressQuestionPortalExplainsEachStop(t *testing.T) {
	for _, reason := range []string{"offer", "promise", "terms", "approval", "unsupported", "infrastructure", "money", "law", "security", "irreversible", "doubt"} {
		item := questionView{State: "blocked", Reason: reason}
		en, da := item.StopReason("en"), item.StopReason("da")
		if !item.Paused() || en == "" || da == "" || en == da {
			t.Errorf("missing reason in one language for %s", reason)
		}
	}
}

func TestProgressQuestionPortalArchivesWithdrawnWork(t *testing.T) {
	q, _, _ := questionMailFixture(t, "da")
	customer := mustPage(t, q.browserFixture, progressCustomerPath+"?lang=da")
	if !strings.Contains(customer, "Hvilken side mangler?") {
		t.Fatal("Danish question missing")
	}
	changeFixtureFunding(t, "withdrawn")
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), "work-questions") {
		t.Fatal("withdrawn work still asked the customer for help")
	}
	triageSignIn(t, q.browserFixture, "question-reviewer", "operator-workspace", "operator")
	history := mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en")
	if !strings.Contains(history, "Hvilken side mangler?") || strings.Contains(history, `name="question_event"`) {
		t.Fatal("withdrawn question must stay in the history without a resume action")
	}
}
