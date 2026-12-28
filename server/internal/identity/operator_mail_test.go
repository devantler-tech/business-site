package identity

// cspell:words forespørgsel accepteret afvist bestilling fortrudt meldt problemer indberetning ulovligt indhold

import (
	"slices"
	"strings"
	"testing"
)

const operatorFixtureAddress = "operator@example.invalid"

// operatorMailFixture has a new request with an accepted offer and tells the operator about customers' actions.
func operatorMailFixture(t *testing.T) (*browserFixture, *fakeMailer) {
	t.Helper()
	b := billingFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET submitted_at=clock_timestamp()`)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	return b, mailFixture(t, b)
}

// operatorSubjects are the sorted subjects of the emails the operator got.
func operatorSubjects(m *fakeMailer) []string {
	var subjects []string
	for _, message := range m.messages() {
		if message.To == operatorFixtureAddress {
			subjects = append(subjects, message.Subject)
		}
	}
	slices.Sort(subjects)
	return subjects
}

func assertOperatorSubjects(t *testing.T, m *fakeMailer, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := operatorSubjects(m); !slices.Equal(got, want) {
		t.Fatalf("the operator got %q, want %q", got, want)
	}
}

func TestTheOperatorIsEmailedOnceAboutEachCustomerAction(t *testing.T) {
	b, m := operatorMailFixture(t)
	deliverTwice := func() {
		for range 2 { // The second run finds nothing new.
			deliverFixtureMail(t, b, m)
		}
	}
	deliverTwice()
	assertOperatorSubjects(t, m, "Ny forespørgsel i portalen", "Et tilbud er accepteret")

	placeEarlyStartOrder(t, b)
	deliverTwice()
	if status, _, _ := b.request("POST", withdrawalPath, withdrawalForm(t, b, "en"), b.site.URL); status != 303 {
		t.Fatalf("withdrawal refused: %d", status)
	}
	deliverTwice()
	assertOperatorSubjects(t, m, "Ny forespørgsel i portalen", "Et tilbud er accepteret", "Ny bestilling i portalen", "En kunde har fortrudt en aftale")

	ids := map[string]bool{}
	for _, message := range m.messages() {
		if message.To != operatorFixtureAddress {
			continue
		}
		ids[message.ID] = true
		if !strings.Contains(message.Body, "/operator/requests/"+proposalRequestID+"?lang=da\n") {
			t.Errorf("%q does not link to the request", message.Subject)
		}
		// Nothing the customer wrote or agreed may be in the email. The link holds a random test port.
		for line := range strings.Lines(message.Body) {
			for _, private := range []string{"fictional", "client", "2995", "99"} {
				if !strings.HasPrefix(line, "http") && strings.Contains(strings.ToLower(line), private) {
					t.Errorf("%q contains %q", message.Subject, private)
				}
			}
		}
	}
	if len(ids) != 4 {
		t.Errorf("the four emails have %d different references", len(ids))
	}
}

func TestTheOperatorIsEmailedAboutADeclinedOffer(t *testing.T) {
	b := sharingFixture(t)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	shareFixtureOffer(t, b, "0", "1")
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '8 days';
 INSERT INTO portal_proposal_declines(request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation)
 SELECT request_id,client_id,1,1,repeat('a',64),repeat('A',26),gen_random_uuid() FROM portal_proposals`)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, "Et tilbud er afvist")
}

func TestOldEventsAreNotAnnouncedWhenTheEmailsAreTurnedOn(t *testing.T) {
	b, m := operatorMailFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '8 days'`)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, "Et tilbud er accepteret")
}

func TestAPortalWithoutAnOperatorAddressFindsNoEvents(t *testing.T) {
	b := billingFixture(t)
	if err := b.svc.EnableOperatorMail(""); err == nil {
		t.Fatal("an empty address was accepted")
	}
	deliverFixtureMail(t, b, mailFixture(t, b))
	var events int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("%d events were found: %v", events, err)
	}
}

func TestOperatorMailRetriesOnlyADefiniteFailure(t *testing.T) {
	b, m := operatorMailFixture(t)
	states := func() (queued, unconfirmed int) {
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE state='queued' AND failed_attempts=1),count(*) FILTER (WHERE state='unconfirmed') FROM portal_operator_mails`).Scan(&queued, &unconfirmed); err != nil {
			t.Fatal(err)
		}
		return queued, unconfirmed
	}
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	if queued, _ := states(); queued != 2 {
		t.Fatalf("%d refused emails wait for another attempt, want 2", queued)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_operator_mails SET retry_at=clock_timestamp()-interval '1 second'`)
	lost := sendUncertainMail(t, b)
	if _, unconfirmed := states(); unconfirmed != 2 || lost.attempts != 2 {
		t.Fatalf("%d uncertain emails after %d attempts, want 2 after 2", unconfirmed, lost.attempts)
	}
}

// emptyOperatorMailFixture is a portal without customers that emails the operator.
func emptyOperatorMailFixture(t *testing.T) (*browserFixture, *fakeMailer) {
	t.Helper()
	b := newBrowserFixture(t)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	return b, mailFixture(t, b)
}

// reportMailFixture adds a way to report there.
func reportMailFixture(t *testing.T) (*browserFixture, *fakeMailer, func(reportKind) string) {
	t.Helper()
	b, m := emptyOperatorMailFixture(t)
	return b, m, func(kind reportKind) string {
		t.Helper()
		form := issueReportForm{Key: secret(), Lang: "en", Category: "other", Location: "https://fictional.invalid", Reason: "Fictional private text",
			Name: "Fictional Reporter", Email: "reporter@example.invalid"}
		if kind == problemReport {
			form.Name = ""
		}
		if err := b.svc.storeIssueReport(t.Context(), kind, form, b.svc.ready); err != nil {
			t.Fatal(err)
		}
		return form.Key
	}
}

// endReportMailWait moves the latest attempt an hour back, or a failed one to its next attempt.
func endReportMailWait(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_operator_mails SET retry_at=clock_timestamp()-interval '1 hour'`)
}

func TestReportsThatArriveTogetherGiveTheOperatorOneEmail(t *testing.T) {
	b, m, report := reportMailFixture(t)
	const problem, hosting = "Et problem er meldt i portalen", "En indberetning om ulovligt indhold"
	deliverTwice := func() {
		t.Helper()
		for range 2 { // The second run finds nothing new.
			deliverFixtureMail(t, b, m)
		}
	}
	old := report(problemReport)
	fixtureExec(t, migrationDB(t), `UPDATE portal_issue_reports SET received_at=clock_timestamp()-interval '8 days' WHERE id=$1`, old)
	deliverTwice()
	assertOperatorSubjects(t, m) // Old reports are not announced.

	notice := report(hostingReport)
	for range 3 {
		report(problemReport)
	}
	deliverTwice()
	assertOperatorSubjects(t, m, problem, hosting)

	late := report(problemReport)
	deliverTwice()
	assertOperatorSubjects(t, m, problem, hosting) // It waits until an hour after the last email.
	endReportMailWait(t)
	deliverTwice()
	assertOperatorSubjects(t, m, problem, problem, hosting)

	var bodies []string
	for _, message := range m.messages() {
		if message.To != operatorFixtureAddress {
			continue
		}
		bodies = append(bodies, message.Body)
		if text := strings.ToLower(message.Subject + message.Body); strings.Contains(text, "fictional") || strings.Contains(text, "reporter") {
			t.Errorf("%q contains something from the report", message.Subject)
		}
	}
	all := strings.Join(bodies, "")
	for _, want := range []string{"Der er meldt 3 nye problemer i portalen.", "/operator/reports?lang=da\n",
		"/operator/reports?lang=da&report=" + late + "\n", "/operator/hosting-reports?lang=da&report=" + notice + "\n"} {
		if strings.Count(all, want) != 1 {
			t.Errorf("the emails do not say %q once", want)
		}
	}

	// A deleted report takes its row with it.
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_issue_reports WHERE kind='problem'`)
	var left int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d rows are left, want the hosting report's: %v", left, err)
	}
}

func TestReportMailRetriesOnlyADefiniteFailure(t *testing.T) {
	b, m, report := reportMailFixture(t)
	report(problemReport)
	report(problemReport)
	assertRetriesOnlyADefiniteFailure(t, b, m)
}

// assertRetriesOnlyADefiniteFailure expects one email that waits.
func assertRetriesOnlyADefiniteFailure(t *testing.T, b *browserFixture, m *fakeMailer) {
	t.Helper()
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	m.fail = false
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m) // The next attempt is a minute away.
	endReportMailWait(t)
	if lost := sendUncertainMail(t, b); lost.attempts != 1 {
		t.Fatalf("%d attempts for one shared email", lost.attempts)
	}
	endReportMailWait(t)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m) // An uncertain email is never repeated.
}

func TestReportMailSentLateStillStartsTheHour(t *testing.T) {
	b, m, report := reportMailFixture(t)
	const problem = "Et problem er meldt i portalen"
	report(problemReport)
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	m.fail = false
	endReportMailWait(t) // The next attempt was due long ago, as after an outage.
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, problem)
	report(problemReport)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, problem) // The hour counts from the late email.
}
