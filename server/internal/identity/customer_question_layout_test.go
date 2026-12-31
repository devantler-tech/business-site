package identity

// cspell:words svar spørgsmålet spørgsmål tabindex

import (
	"net/http"
	"strings"
	"testing"
)

func TestProgressQuestionLeadsHomeAndTheProject(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	const question = "Which menu is missing?"
	askFixture(t, q, q.claims(t, proposalRequestID, ""), question)
	paths := []string{"/portal/", progressCustomerPath}
	for _, tc := range []struct{ lang, action, history string }{
		{"en", "Answer the question", "Questions and answers"},
		{"da", "Svar på spørgsmålet", "Spørgsmål og svar"},
	} {
		for _, path := range paths {
			body := mustPage(t, q.browserFixture, path+"?lang="+tc.lang)
			step := customerProjectStep(t, body)
			target := "#work-questions"
			if path == "/portal/" {
				target = progressCustomerPath + "?lang=" + tc.lang + target
				if strings.Contains(body, question) || strings.Contains(body, "question_event") {
					t.Fatal("Home disclosed a question outside its request")
				}
			} else {
				expectText(t, body, `href="#work-questions">`+tc.history, `class="project-pane" tabindex="-1" id="work-questions"`, `href="#project"`, `href="#project-progress"`, `href="#order-payment"`, `href="#project-details"`)
				if strings.Count(body, `class="project-tabs"`) != 1 || strings.Count(body, `value="answer"`) != 1 || strings.Count(body, `value="maintainer"`) != 1 {
					t.Fatal("a question needs one tab bar, a reply and a way to ask a person")
				}
			}
			if strings.Count(step, `class="button`) != 1 || !strings.Contains(step, `class="button" href="`+target+`">`+tc.action) {
				t.Fatalf("%s %s: the question must be the only next step", tc.lang, path)
			}
		}
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	for _, path := range paths {
		if strings.Contains(mustPage(t, q.browserFixture, path+"?lang=en"), "work-questions") {
			t.Fatal("question appeared with its switch off")
		}
	}
	flags := questionFlags()
	flags["portal-work-delivery"] = deliveryFlags()["portal-work-delivery"]
	setEligibilityFlags(t, q.browserFixture, flags)
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"), "progress-answer")
	form.Set("outcome", "answer")
	form.Set("details", "The menu for Saturday.")
	postQuestion(t, q, progressCustomerPath, form, http.StatusSeeOther)
	deliverFixture(t, q, q.claims(t, proposalRequestID, ""))
	for _, path := range paths {
		body := mustPage(t, q.browserFixture, path+"?lang=en")
		step := customerProjectStep(t, body)
		if !strings.Contains(step, "#work-delivery") || strings.Contains(step, "#work-questions") || strings.Contains(body, "question_event") {
			t.Fatal("a previous question still competed with the current delivery")
		}
		if path == progressCustomerPath {
			expectText(t, body, `href="#work-questions"`, question, form.Get("details"), `value="works"`)
		}
	}
	postQuestion(t, q, progressCustomerPath, form, http.StatusConflict)
}

func TestCustomerHomePrioritizesDeliveryOverAnOlderQuestion(t *testing.T) {
	for _, delivery := range []bool{false, true} {
		project := homeRequestSummary{ID: proposalRequestID, Title: "Guide", Ordered: true, ProjectProgress: true, CanChange: true, AwaitingQuestion: true, AwaitingDelivery: delivery, Website: &hostedWebsite{Address: fixtureWebsite}}
		page := pageData{Lang: "en", RequestsEnabled: true, RecentRequests: []homeRequestSummary{project}}
		var out strings.Builder
		if err := browserPage.ExecuteTemplate(&out, "client-home", page); err != nil {
			t.Fatal(err)
		}
		step := customerProjectStep(t, out.String())
		if strings.Count(step, `class="button`) != 1 || strings.Contains(step, "#work-delivery") != delivery || strings.Contains(step, "#work-questions") == delivery {
			t.Fatal("Home did not prioritize the current work")
		}
		expectText(t, step, `href="`+fixtureWebsite+`"`, "&amp;project="+proposalRequestID, "#order-payment")
	}
}

func TestProgressQuestionOnAHostedFixLeadsHome(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	billingFlags(t, q.browserFixture, true)
	placeInvoiceOrder(t, q.browserFixture)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language='en'`)
	askFixture(t, q, q.claims(t, proposalRequestID, task), "Which field is missing?")
	for _, path := range []string{"/portal/", progressCustomerPath} {
		step := customerProjectStep(t, mustPage(t, q.browserFixture, path+"?lang=en"))
		if !strings.Contains(step, "#work-questions") || strings.Count(step, `class="button`) != 1 {
			t.Fatal("a question about a hosted fix must still be visible on its project")
		}
	}
}
