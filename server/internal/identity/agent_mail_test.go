package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/jackc/pgx/v5"
)

const (
	summarySubject  = "Dit overblik / Daily summary"
	questionSubject = "En agent venter på svar / An agent needs an answer"
)

func morningMail(t *testing.T, b *browserFixture, m Mailer, at time.Time) error {
	t.Helper()
	ctx := t.Context()
	return b.svc.withRunLock(ctx, mailLock, func(conn *pgx.Conn) error {
		return b.svc.sendDailyMail(ctx, conn, m, *b.svc.portal.Load(), operatorFixtureAddress, at)
	})
}

func TestAgentMailOneMorningSummaryAcrossWorkers(t *testing.T) {
	b, m := operatorMailFixture(t)
	setEligibilityFlags(t, b, agentHistoryFlags())
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	cutoff := morningCutoff(time.Now()).AddDate(0, 0, 1)
	if err := morningMail(t, b, m, cutoff.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, m)
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- morningMail(t, b, m, cutoff.Add(7*time.Hour)) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	assertOperatorSubjects(t, m, summarySubject)
	body := m.messages()[0].Body
	for _, want := range []string{"2 · Forespørgsler og tilbud / Requests and offers", "/operator?lang=da", "/operator?lang=en"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %q", want, body)
		}
	}
	if strings.Contains(body, proposalRequestID) || strings.Contains(body, "Fictional") {
		t.Fatal("summary contains project details")
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_mails(kind,request_id)
 SELECT kind,id FROM portal_requests CROSS JOIN unnest(ARRAY['declined','order','withdrawal','cancelled','hosting-ended','pace-ended','pace-withdrawn','addon-ended:backup','answer']) kind`)
	for _, when := range []time.Time{cutoff.Add(12 * time.Hour), cutoff.AddDate(0, 0, 1), cutoff.AddDate(0, 0, 2)} {
		if err := morningMail(t, b, m, when); err != nil {
			t.Fatal(err)
		}
	}
	assertOperatorSubjects(t, m, summarySubject, summarySubject)
	if !strings.Contains(m.messages()[1].Body, "6 · Opsigelser og fortrydelser / Cancellations and withdrawals") || m.messages()[0].ID == m.messages()[1].ID {
		t.Fatal("late events were lost or used the same receipt")
	}
}

func TestAgentMailQuietAndUnconfirmedDays(t *testing.T) {
	t.Run("all routine events have a category", func(t *testing.T) {
		for kind := range operatorMailTexts {
			if kind == "website-down" || kind == "feedback" {
				continue
			}
			msg := dailyCounts{kind: 1}.message("https://portal.devantler.tech", operatorFixtureAddress, "2026-03-29")
			if !strings.HasPrefix(msg.Body, "1 · ") || !strings.Contains(msg.Body, " / ") {
				t.Errorf("missing summary label for %s", kind)
			}
		}
	})
	b, m := operatorMailFixture(t)
	setEligibilityFlags(t, b, agentHistoryFlags())
	at := morningCutoff(time.Now()).AddDate(0, 0, 1)
	if err := morningMail(t, b, m, at); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, m)
	fixtureExec(t, b.pool, queueOperatorMail)
	m.fail = true
	if err := morningMail(t, b, m, at); !errors.Is(err, errOperatorMailRetry) {
		t.Fatalf("failure was not retried: %v", err)
	}
	m.fail = false
	if err := morningMail(t, b, m, at); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, m)
	fixtureExec(t, migrationDB(t), `UPDATE portal_agent_mails SET retry_at=now(); UPDATE portal_operator_mails SET retry_at=now()`)
	lost := &unconfirmedMailer{}
	if err := morningMail(t, b, lost, at); !errors.Is(err, mail.ErrDeliveryUnconfirmed) || lost.attempts != 1 {
		t.Fatal("wrong uncertain outcome", err)
	}
	for _, run := range []time.Time{at, at.AddDate(0, 0, 1)} {
		if err := morningMail(t, b, m, run); err != nil {
			t.Fatal(err)
		}
	}
	assertOperatorSubjects(t, m)
	for _, date := range []time.Time{time.Date(2026, 3, 29, 6, 0, 0, 0, time.UTC), time.Date(2026, 10, 25, 7, 0, 0, 0, time.UTC)} {
		if !morningCutoff(date).Equal(date) {
			t.Fatal("wrong Danish cutoff", date)
		}
	}
}

func checkNextSummary(t *testing.T, b *browserFixture, m *fakeMailer, first string) {
	t.Helper()
	if err := morningMail(t, b, m, morningCutoff(time.Now()).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, m, first, summarySubject)
}

func TestAgentMailOnlyUnansweredStops(t *testing.T) {
	t.Run("delivery checks", checkDeliveryAlerts)
	t.Run("reviewed questions", checkConversationAlerts)
	r := newReport(t, false)
	b := r.browserFixture
	id := r.review(t, "Private customer instructions", "fix", "security")
	other := r.review(t, "Another question", "feature", "legal")
	cancelled := r.review(t, "A cancelled request", "fix", "technology")
	old := r.review(t, "Historical decision", "fix", "doubt")
	r.answer(t, old, r.latest(t, old, nil), nil, "recorded")
	fixtureExec(t, r.owner, `UPDATE portal_work_events SET recorded_at=now()-interval '3 days' WHERE request_id=$1`, old)
	fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,$2,$3,'Cancel my request.' FROM portal_requests WHERE id=$1`, cancelled, b.f.issuer, customerSubject)
	if err := r.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	var rows int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_agent_mails`).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("flag off recorded work", err)
	}
	m = mailFixture(t, b)
	setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-pace-unattended"))
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	var seen int64
	if err := r.owner.QueryRow(t.Context(), `SELECT seq FROM portal_work_events WHERE request_id=$1`, other).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	r.answer(t, other, seen, "We cannot do this.", "recorded")
	setEligibilityFlags(t, b, agentHistoryFlags())
	for range 2 {
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, questionSubject)
	body := m.messages()[0].Body
	for _, test := range []string{"?lang=en&question=", "?lang=da&question="} {
		if !strings.Contains(body, "/operator/requests/"+id+test) || !strings.Contains(body, "#work-answer") {
			t.Fatal("no direct question link", body)
		}
	}
	for _, private := range []string{"Private", "agreed website", "security", other, old, cancelled, "We cannot"} {
		if strings.Contains(body, private) {
			t.Fatal("private details in mail", private)
		}
	}
	checkNextSummary(t, b, m, questionSubject)
	if !strings.Contains(m.messages()[1].Body, "Agent activity") {
		t.Fatal("work did not appear in the summary")
	}
}

func TestAgentMailWebsiteDownNowRecoveryTomorrow(t *testing.T) {
	b, _, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	setEligibilityFlags(t, b, agentHistoryFlags())
	m := mailFixture(t, b)
	websiteInterval(t, b, websitecheck.Failed)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	websiteInterval(t, b, websitecheck.Failed)
	for range 2 {
		deliverFixtureMail(t, b, m)
	}
	const down = "En hjemmeside svarer ikke / A website is down"
	assertOperatorSubjects(t, m, down)
	websiteInterval(t, b, websitecheck.Answered)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, down)
	checkNextSummary(t, b, m, down)
	if strings.Contains(m.messages()[0].Body, fixtureWebsite) || !strings.Contains(m.messages()[1].Body, "Websites back online") {
		t.Fatal("website details or missing recovery")
	}
}

func TestAgentMailCustomerQuestionsAndReports(t *testing.T) {
	b, _ := answeredDeliveryFixture(t, "question")
	setEligibilityFlags(t, b, agentHistoryFlags())
	m := mailFixture(t, b)
	for range 2 {
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, "En kunde venter på svar / A customer needs an answer")
	if !strings.Contains(m.messages()[0].Body, "#customer-feedback") || strings.Contains(m.messages()[0].Body, "Fictional") {
		t.Fatal("wrong feedback mail")
	}
	b, m, report := reportMailFixture(t)
	setEligibilityFlags(t, b, agentHistoryFlags())
	report(problemReport)
	report(hostingReport)
	deliverFixtureMail(t, b, m)
	const decision = "En indberetning kræver svar / A report needs a decision"
	assertOperatorSubjects(t, m, decision)
	checkNextSummary(t, b, m, decision)
	if !strings.Contains(m.messages()[1].Body, "Reported problems") {
		t.Fatal("problem omitted")
	}
}

func TestAgentMailClosedSignInsStillDue(t *testing.T) {
	f := newSignInMailFixture(t, "gone", "back")
	setEligibilityFlags(t, f.browserFixture, agentHistoryFlags())
	for _, id := range []string{"gone", "back"} {
		f.join(t, id)
		f.leave(t, id, 45)
	}
	f.restart(t)
	assertOperatorSubjects(t, f.mailer)
	f.join(t, "back")
	if err := morningMail(t, f.browserFixture, f.mailer, morningCutoff(time.Now()).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, f.mailer, summarySubject)
	if !strings.Contains(f.mailer.messages()[0].Body, "1 · Lukkede adgange skal slettes") {
		t.Fatal("stale sign-in in summary")
	}
}

// Use the same signed-in project and mail worker as the customer tests.
func enableDecisionAlerts(t *testing.T, q *queueFixture) {
	t.Helper()
	if err := q.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	if err := q.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
}

func checkDeliveryAlerts(t *testing.T) {
	q, sender := deliveryPageFixture(t)
	enableDecisionAlerts(t, q)
	flags := deliveryFlags()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, q.browserFixture, flags)
	for i := range 2 {
		report := deliveryReport(t, q, q.claims(t, proposalRequestID, ""))
		report.Proof = ""
		if err := q.svc.releaseWork(t.Context(), q.worker, report, admitted); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			fixtureExec(t, q.owner, `UPDATE portal_work_events SET recorded_at=now()-interval '5 days' WHERE kind='held'`)
			setEligibilityFlags(t, q.browserFixture, agentHistoryFlags())
		}
		deliverFixtureMail(t, q.browserFixture, sender)
		assertOperatorSubjects(t, sender)
	}
	setEligibilityFlags(t, q.browserFixture, flags)
	for range 2 {
		deliverFixtureMail(t, q.browserFixture, sender)
	}
	assertOperatorSubjects(t, sender, "En levering venter på svar / A delivery needs a decision")
	text := sender.messages()[0].Body
	if !strings.Contains(text, "?lang=en#work-delivery") || strings.Contains(text, "Private check") || strings.Contains(text, fixtureRepository) {
		t.Fatal("delivery alert contains private details or links to the wrong decision")
	}
}

func checkConversationAlerts(t *testing.T) {
	q, sender, event := questionMailFixture(t, "en")
	enableDecisionAlerts(t, q)
	flags := questionFlags()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, q.browserFixture, flags)
	first := deliverFixtureMail(t, q.browserFixture, sender)
	if len(first) != 1 || first[0].To != "client@example.invalid" || first[0].Subject != "A question about your request" {
		t.Fatal("waiting for a customer must only notify that customer")
	}
	ctx, client := t.Context(), deliveryClient(t, q)
	if err := q.svc.answerQuestion(ctx, client, proposalRequestID, event, projectFeedback{Answer: "maintainer"}, nil); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `UPDATE portal_work_events SET recorded_at=now()-interval '5 days' WHERE seq>$1`, event)
	setEligibilityFlags(t, q.browserFixture, agentHistoryFlags())
	deliverFixtureMail(t, q.browserFixture, sender)
	assertOperatorSubjects(t, sender)
	setEligibilityFlags(t, q.browserFixture, flags)
	const referral = "En kunde venter på svar / A customer needs an answer"
	for range 2 {
		deliverFixtureMail(t, q.browserFixture, sender)
	}
	assertOperatorSubjects(t, sender, referral)
	var seen int64
	if err := q.pool.QueryRow(ctx, `SELECT latest FROM public.portal_question_history() WHERE event=$1`, event).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	resume := func(latest int64) {
		t.Helper()
		if err := q.svc.resumeQuestion(ctx, q.operator, proposalRequestID, latest, nil); err != nil {
			t.Fatal(err)
		}
	}
	resume(seen)
	ask := func(want string) {
		t.Helper()
		input := questionInput(q.claims(t, proposalRequestID, ""), "Could we offer another service?")
		if got, err := q.svc.askWork(ctx, q.worker, input, admitted); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	ask("review")
	seen = reviewFixture(t, q, "stop", "offer")
	deliverFixtureMail(t, q.browserFixture, sender)
	assertOperatorSubjects(t, sender, referral, questionSubject)
	resume(seen)
	for _, text := range []string{"What is the heading?", "Which photo should I use?"} {
		asked := askFixture(t, q, q.claims(t, proposalRequestID, ""), text)
		if err := q.svc.answerQuestion(ctx, client, proposalRequestID, asked, projectFeedback{Answer: "answer", Details: "Private answer"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	ask("limit")
	for range 2 {
		deliverFixtureMail(t, q.browserFixture, sender)
	}
	assertOperatorSubjects(t, sender, referral, questionSubject, questionSubject)
	var replies int
	if err := q.owner.QueryRow(ctx, `SELECT count(*) FROM portal_agent_mails m
 JOIN portal_work_replies r ON r.event=m.work_event WHERE NOT r.maintainer`).Scan(&replies); err != nil || replies != 0 {
		t.Fatal("a customer's reply counted as agent activity", replies, err)
	}
	for _, message := range sender.messages()[1:] {
		if message.To != operatorFixtureAddress || !strings.Contains(message.Body, "?lang=da#work-questions") || strings.Contains(message.Body, "Private answer") || strings.Contains(message.Body, "another service") || strings.Contains(message.Body, "Which page") {
			t.Fatal("unexpected recipient, link or question details in an alert")
		}
	}
}
