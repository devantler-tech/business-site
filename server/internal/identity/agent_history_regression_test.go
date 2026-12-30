package identity

import (
	"strings"
	"testing"
	"time"
)

func TestAgentMailOpenDecisionsSurviveDowntime(t *testing.T) {
	t.Run("question about delivery", func(t *testing.T) {
		b, _ := answeredDeliveryFixture(t, "question")
		fixtureExec(t, migrationDB(t), `UPDATE portal_project_feedback SET received_at=now()-interval '10 days'`)
		setEligibilityFlags(t, b, agentHistoryFlags())
		m := mailFixture(t, b)
		for range 2 {
			deliverFixtureMail(t, b, m)
		}
		assertOperatorSubjects(t, m, "En kunde venter på svar / A customer needs an answer")
	})
	r := newReport(t, false)
	b := r.browserFixture
	id := r.review(t, "Please fix the menu.", "fix", "security")
	answered := r.review(t, "Another request.", "fix", "doubt")
	r.answer(t, answered, r.latest(t, answered, nil), nil, "recorded")
	fixtureExec(t, r.owner, `UPDATE portal_work_events SET recorded_at=now()-interval '5 days'`)
	if err := r.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-pace-unattended"))
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	for range 2 {
		setEligibilityFlags(t, b, agentHistoryFlags())
		deliverFixtureMail(t, b, m)
		r.decide(t, "recorded", id, nil, "note", nil, "Private note")
		setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-pace-unattended"))
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, questionSubject)
	if !strings.Contains(m.messages()[0].Body, "/operator/requests/"+id+"?lang=en") {
		t.Fatal("sent a stale decision instead of the open stop")
	}
}

func TestAgentHistoryCountsOnlyAgentProjects(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	read := func() []agentProject {
		t.Helper()
		setEligibilityFlags(t, b, agentHistoryFlags())
		a, err := r.svc.readAgentActivity(t.Context(), r.operator, "en", "")
		if err != nil {
			t.Fatal(err)
		}
		return a.Projects
	}
	const note = "I will call the shop."
	r.decide(t, "recorded", proposalRequestID, nil, "note", nil, note)
	if len(read()) != 0 {
		t.Error("a request and a maintainer note became agent activity")
	}
	id := r.review(t, "Fix the opening hours.", "fix", "")
	r.review(t, "Check the menu.", "fix", "")
	fixtureExec(t, r.owner, `UPDATE portal_work_events SET recorded_at=now()-interval '5 minutes' WHERE reviewer IS NOT NULL`)
	first := read()
	if len(first) != 1 || first[0].Request != proposalRequestID || first[0].Title == "" {
		t.Fatal("missing original project")
	}
	r.decide(t, "recorded", id, nil, "note", nil, note)
	next := read()
	if len(next) != 1 || next[0].Now == note || next[0].Last != first[0].Last {
		t.Error("an operator note replaced the last agent action")
	}
	if err := r.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	if err := morningMail(t, b, m, morningCutoff(time.Now()).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	var summaries int
	for _, msg := range m.messages() {
		if msg.Subject == summarySubject && strings.Contains(msg.Body, "1 · Projekter med nyt fra agenter / Agent activity by project") {
			summaries++
		}
	}
	if summaries != 1 {
		t.Error("two agent reviews on the same project should count as one project")
	}
	var receipts int
	if err := r.owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_agent_mails WHERE work_event IS NOT NULL`).Scan(&receipts); err != nil || receipts != 2 {
		t.Fatal("only the two agent reviews should have receipts", receipts, err)
	}
}
