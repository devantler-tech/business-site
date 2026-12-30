package identity

// cspell:words Hvilken

import (
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

func questionMailFixture(t *testing.T, lang string) (*queueFixture, *fakeMailer, int64) {
	t.Helper()
	q, m := deliveryPageFixture(t)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language=$1 WHERE id=$2`, lang, proposalRequestID)
	question := "Which page is missing?"
	if lang == "da" {
		question = "Hvilken side mangler?"
	}
	event := askFixture(t, q, q.claims(t, proposalRequestID, ""), question)
	return q, m, event
}

func TestProgressQuestionMailRequiresItsSwitchAndSendsOneReminder(t *testing.T) {
	q, sender, event := questionMailFixture(t, "en")
	check := func(want int) []mail.Message {
		t.Helper()
		sent := deliverFixtureMail(t, q.browserFixture, sender)
		if len(sent) != want {
			t.Fatalf("got %d question emails, expected %d", len(sent), want)
		}
		return sent
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	check(0)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	first := check(1)[0]
	if first.To != "client@example.invalid" || first.Subject != "A question about your request" {
		t.Fatal("wrong question recipient or subject")
	}
	for _, part := range []string{"Devantler Tech’s AI agent", "person responsible", progressCustomerPath + "?lang=en#work-questions"} {
		if !strings.Contains(first.Body, part) {
			t.Fatalf("missing %q in question email", part)
		}
	}
	if strings.Contains(first.Body, fixtureRepository) || strings.Contains(first.Body, "Which page is missing?") {
		t.Fatal("private details left the portal")
	}
	age := func(hours int) {
		fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-make_interval(hours=>$2) WHERE event=$1`, event, hours)
	}
	age(71)
	check(1)
	age(73)
	reminder := check(2)[1]
	if reminder.ID == first.ID || reminder.Body != first.Body || reminder.Subject != "We still need your answer about your request" {
		t.Fatal("missing reminder for this exact question")
	}
	age(200)
	check(2)
	q.idle(t, "waiting for a customer")
}

func TestProgressQuestionMailStopsWhenWorkChanges(t *testing.T) {
	for _, outcome := range []string{"answer", "maintainer", "withdrawn"} {
		t.Run(outcome, func(t *testing.T) {
			q, sender, event := questionMailFixture(t, "da")
			sent := deliverFixtureMail(t, q.browserFixture, sender)
			if len(sent) != 1 || sent[0].Subject != "Et spørgsmål til din opgave" ||
				!strings.Contains(sent[0].Body, "Devantler Techs AI-agent") ||
				!strings.Contains(sent[0].Body, progressCustomerPath+"?lang=da#work-questions") {
				t.Fatal("missing Danish question email")
			}
			// A reminder may already be queued when the customer replies.
			fixtureExec(t, q.owner, `INSERT INTO portal_work_notices(request_id,event,kind) VALUES($1,$2,'question')`, proposalRequestID, -event)
			if outcome == "withdrawn" {
				changeFixtureFunding(t, outcome)
			} else {
				reply := projectFeedback{Answer: projectFeedbackAnswer(outcome)}
				if outcome == "answer" {
					reply.Details = "The menu page"
				}
				if err := q.svc.answerQuestion(t.Context(), deliveryClient(t, q), proposalRequestID, event, reply, nil); err != nil {
					t.Fatal(err)
				}
			}
			if len(deliverFixtureMail(t, q.browserFixture, sender)) != 1 {
				t.Fatal("a stale reminder reached the customer")
			}
			var status string
			if err := q.pool.QueryRow(t.Context(), `SELECT state FROM portal_work_notices WHERE event=$1`, -event).Scan(&status); err != nil || status != "declined" {
				t.Fatal("stale reminder still pending", err)
			}
		})
	}
}
