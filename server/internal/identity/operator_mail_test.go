package identity

// cspell:words forespørgsel accepteret afvist bestilling fortrudt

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

	form := orderForm(t, b, "en")
	form.Set("early_start", "yes")
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != 303 {
		t.Fatalf("order refused: %d", status)
	}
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
	lost := &unconfirmedMailer{}
	if err := b.svc.EnableMail(lost); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("an uncertain email was not reported")
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, unconfirmed := states(); unconfirmed != 2 || lost.attempts != 2 {
		t.Fatalf("%d uncertain emails after %d attempts, want 2 after 2", unconfirmed, lost.attempts)
	}
}
