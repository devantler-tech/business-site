package identity

// cspell:words forespørgsel tilbud venter svar

import (
	"testing"
	"time"
)

const (
	offerWaitingSubject   = "Et tilbud venter på svar"
	requestWaitingSubject = "En forespørgsel venter på et tilbud"
)

// waitingMails turns the operator's emails on, looks twice, and checks what the operator got.
func waitingMails(t *testing.T, b *browserFixture, want ...string) {
	t.Helper()
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	for range 2 { // The second run finds nothing new.
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, want...)
}

// The request itself is old in these fixtures, so only the waiting offer can be announced.
func sharedOfferFixture(t *testing.T, age string) *browserFixture {
	t.Helper()
	b := sharingFixture(t)
	shareFixtureOffer(t, b, "0", "1")
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '30 days'`)
	ageFixtureOffer(t, age)
	return b
}

// ageFixtureOffer moves the time of every share. The records can't be changed otherwise.
func ageFixtureOffer(t *testing.T, age string) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_proposal_visibility DISABLE TRIGGER USER;
 UPDATE portal_proposal_visibility SET recorded_at=clock_timestamp()-interval '`+age+`';
 ALTER TABLE portal_proposal_visibility ENABLE TRIGGER USER`)
}

func TestTheOperatorIsToldWhenAnOfferHasNoAnswer(t *testing.T) {
	for name, test := range map[string]struct {
		age  string
		want []string
	}{
		"before a week":        {age: "6 days 23 hours"},
		"after a week":         {age: "7 days 1 hour", want: []string{offerWaitingSubject}},
		"more than two weeks":  {age: "14 days 1 hour"},
		"just under two weeks": {age: "13 days 23 hours", want: []string{offerWaitingSubject}},
	} {
		t.Run(name, func(t *testing.T) { waitingMails(t, sharedOfferFixture(t, test.age), test.want...) })
	}
}

const closeFixtureRequests = `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'https://operator.invalid','operator' FROM portal_requests`

func TestAnAnsweredOrWithdrawnOfferIsNotWaiting(t *testing.T) {
	t.Run("declined", func(t *testing.T) {
		b := sharedOfferFixture(t, "8 days")
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_proposal_declines(request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation)
 SELECT request_id,client_id,1,1,repeat('a',64),repeat('A',26),gen_random_uuid() FROM portal_proposals`)
		waitingMails(t, b, "Et tilbud er afvist")
	})
	t.Run("withdrawn", func(t *testing.T) {
		b := withdrawnProposalFixture(t)
		fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '10 days'`)
		ageFixtureOffer(t, "8 days")
		waitingMails(t, b)
	})
	for name, change := range map[string]string{
		"closed request": closeFixtureRequests,
		"closed workspace": `INSERT INTO portal_workspaces(id) SELECT client_id FROM portal_requests ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) SELECT client_id,clock_timestamp() FROM portal_requests
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`,
	} {
		t.Run(name, func(t *testing.T) {
			b := sharedOfferFixture(t, "8 days")
			fixtureExec(t, migrationDB(t), change)
			waitingMails(t, b)
		})
	}
}

// refusedOperatorMail queues the operator's emails and fails to send them.
func refusedOperatorMail(t *testing.T, b *browserFixture) *fakeMailer {
	t.Helper()
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	m.fail = false
	return m
}

func TestAQueuedReminderIsDroppedWhenTheSaleMovesOn(t *testing.T) {
	b := sharedOfferFixture(t, "8 days")
	m := refusedOperatorMail(t, b)
	owner := migrationDB(t)
	var queued int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails WHERE kind='offer-waiting' AND state='queued'`).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("%d reminders wait for another attempt, want 1: %v", queued, err)
	}
	fixtureExec(t, owner, `UPDATE portal_operator_mails SET retry_at=clock_timestamp()-interval '1 second'`)
	fixtureExec(t, owner, closeFixtureRequests)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
}

func TestTheOperatorIsToldWhenARequestHasNoOffer(t *testing.T) {
	for name, test := range map[string]struct {
		change string
		want   []string
	}{
		// Five days always hold two working days, and one day never does.
		"after two working days": {`UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '5 days'`,
			[]string{"Ny forespørgsel i portalen", requestWaitingSubject}},
		"the next day": {`UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '1 day'`,
			[]string{"Ny forespørgsel i portalen"}},
		"more than two weeks": {`UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '15 days'`, nil},
		"started by the operator": {`ALTER TABLE portal_requests DISABLE TRIGGER USER;
 UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '5 days',started_by_operator=true;
 ALTER TABLE portal_requests ENABLE TRIGGER USER`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			b := proposalFixture(t)
			fixtureExec(t, migrationDB(t), test.change)
			waitingMails(t, b, test.want...)
		})
	}
}

func TestTwoWorkingDaysSkipTheWeekend(t *testing.T) {
	b := newBrowserFixture(t)
	copenhagen, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		t.Fatal(err)
	}
	// 4 January 2027 is a Monday, and the clocks go forward on 28 March.
	for from, want := range map[time.Time]time.Time{
		time.Date(2027, 1, 4, 10, 0, 0, 0, copenhagen):  time.Date(2027, 1, 6, 10, 0, 0, 0, copenhagen),
		time.Date(2027, 1, 7, 10, 0, 0, 0, copenhagen):  time.Date(2027, 1, 11, 10, 0, 0, 0, copenhagen),
		time.Date(2027, 1, 8, 23, 30, 0, 0, copenhagen): time.Date(2027, 1, 12, 23, 30, 0, 0, copenhagen),
		time.Date(2027, 1, 9, 10, 0, 0, 0, copenhagen):  time.Date(2027, 1, 12, 10, 0, 0, 0, copenhagen),
		time.Date(2027, 3, 26, 10, 0, 0, 0, copenhagen): time.Date(2027, 3, 30, 10, 0, 0, 0, copenhagen),
	} {
		var got time.Time
		if err := b.pool.QueryRow(t.Context(), `SELECT `+twoWorkingDaysAfter("$1::timestamptz"), from).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !got.Equal(want) {
			t.Errorf("two working days after %s is %s, want %s", from, got.In(copenhagen), want)
		}
	}
}
