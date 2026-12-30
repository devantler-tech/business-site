package identity

// cspell:words aftalt levering senest januar leveringsfristen overskredet projekt snart leveres leveringsfrist tilbud accepteret

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// orderWithDeliveryDate places an order with 21 days of delivery time.
func orderWithDeliveryDate(t *testing.T) *browserFixture {
	t.Helper()
	b := orderFactsFixture(t, orderFactsCase{monthly: "99"})
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("accepting the offer returned %d", status)
	}
	placeInvoiceOrder(t, b)
	setFixtureHandoffProgress(t, b, true)
	return b
}

// recordFixtureDelivery records the delivery as the signed-in operator.
func recordFixtureDelivery(t *testing.T, b *browserFixture) {
	t.Helper()
	seedProjectHandoffReady(t, migrationDB(t))
	form := projectHandoffForm(t, b, progressOperatorPath, mustPage(t, b, progressOperatorPath+"?lang=en"))
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("recording the delivery returned %d", status)
	}
}

// TestTheAgreedDeliveryDateIsShownUntilTheProjectIsDelivered orders a project with 21
// days of delivery time. An order after midnight in Denmark counts from the new day.
func TestTheAgreedDeliveryDateIsShownUntilTheProjectIsDelivered(t *testing.T) {
	b := orderWithDeliveryDate(t)
	customer := b.client
	operator := triageSignIn(t, b, "delivery-date-operator", "operator-workspace", "operator")

	owner := migrationDB(t)
	placed := func(at time.Time) {
		t.Helper()
		fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$1`, at)
	}
	page := func(client *http.Client, path, lang string) string {
		t.Helper()
		b.client = client
		return mustPage(t, b, path+"?lang="+lang)
	}
	customerPath := "/portal/requests/" + proposalRequestID

	placed(time.Date(2099, time.December, 30, 23, 30, 0, 0, time.UTC))
	for _, sees := range []struct {
		client           *http.Client
		path, lang, want string
	}{
		{customer, customerPath, "en", "Agreed delivery: by 21 January 2100"},
		{customer, customerPath, "da", "Aftalt levering: senest 21. januar 2100"},
		{operator, progressOperatorPath, "da", "Aftalt levering: senest 21. januar 2100"},
	} {
		body := page(sees.client, sees.path, sees.lang)
		if !strings.Contains(body, sees.want) {
			t.Errorf("%s does not say %q", sees.path, sees.want)
		}
		if strings.Contains(body, "Leveringsfristen er overskredet") {
			t.Errorf("%s says that a later date has passed", sees.path)
		}
	}

	today := time.Now().In(copenhagen)
	for days, late := range map[int]bool{21: false, 22: true} {
		placed(time.Date(today.Year(), today.Month(), today.Day()-days, 12, 0, 0, 0, copenhagen))
		if got := strings.Contains(page(operator, progressOperatorPath, "da"), "Leveringsfristen er overskredet"); got != late {
			t.Errorf("%d days after the order the operator is told that the date has passed: %t", days, got)
		}
		if strings.Contains(page(customer, customerPath, "da"), "Leveringsfristen er overskredet") {
			t.Error("the customer sees the operator's reminder")
		}
	}

	b.client = operator
	recordFixtureDelivery(t, b)
	for path, client := range map[string]*http.Client{customerPath: customer, progressOperatorPath: operator} {
		if body := page(client, path, "da"); strings.Contains(body, "Aftalt levering") || strings.Contains(body, "Leveringsfristen er overskredet") {
			t.Errorf("%s still shows the agreed date after the delivery", path)
		}
	}
}

// TestAnOrderWithoutADeliveryTimeShowsNoDate covers older offers and applications that
// already ran.
func TestAnOrderWithoutADeliveryTimeShowsNoDate(t *testing.T) {
	b := projectHandoffFixture(t)
	if body := mustPage(t, b, progressOperatorPath+"?lang=en"); strings.Contains(body, "Agreed delivery") {
		t.Error("an order without a delivery time shows a date")
	}
}

const (
	deliveryNearSubject = "Et projekt skal snart leveres"
	deliveryLateSubject = "En leveringsfrist er overskredet"
)

// placeDaysAgo moves the order to noon in Denmark so many days ago.
func placeDaysAgo(t *testing.T, days int) {
	t.Helper()
	today := time.Now().In(copenhagen)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET placed_at=$1`, time.Date(today.Year(), today.Month(), today.Day()-days, 12, 0, 0, 0, copenhagen))
}

// oldFixtureHistory keeps the emails about the offer and the order out of the way.
const oldFixtureHistory = `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '90 days';
 ALTER TABLE portal_proposal_acceptances DISABLE TRIGGER USER;
 UPDATE portal_proposal_acceptances SET recorded_at=clock_timestamp()-interval '90 days';
 ALTER TABLE portal_proposal_acceptances ENABLE TRIGGER USER`

func TestTheOperatorIsToldAboutAnAgreedDeliveryDate(t *testing.T) {
	for name, test := range map[string]struct {
		placed int // days ago, with 21 days of delivery time
		want   []string
	}{
		"four days before":  {placed: 17},
		"three days before": {placed: 18, want: []string{deliveryNearSubject}},
		"on the day":        {placed: 21, want: []string{deliveryNearSubject}},
		"the day after":     {placed: 22, want: []string{deliveryLateSubject}},
		"long after":        {placed: 80, want: []string{deliveryLateSubject}},
	} {
		t.Run(name, func(t *testing.T) {
			b := orderWithDeliveryDate(t)
			fixtureExec(t, migrationDB(t), oldFixtureHistory)
			placeDaysAgo(t, test.placed)
			waitingMails(t, b, test.want...)
		})
	}
	t.Run("before and after", func(t *testing.T) {
		b := orderWithDeliveryDate(t)
		fixtureExec(t, migrationDB(t), oldFixtureHistory)
		placeDaysAgo(t, 20)
		waitingMails(t, b, deliveryNearSubject)
		placeDaysAgo(t, 23)
		waitingMails(t, b, deliveryLateSubject)
	})
}

func TestAFeatureTurnedOffHoldsBackTheEmailsThatAreLeft(t *testing.T) {
	b := orderWithDeliveryDate(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET submitted_at=clock_timestamp()-interval '90 days'`)
	placeDaysAgo(t, 22)
	const acceptedSubject = "Et tilbud er accepteret"
	m := &refusingOrderMailer{refuse: func(message mail.Message) bool {
		if message.Subject == acceptedSubject {
			setFixtureHandoffProgress(t, b, false)
		}
		return false
	}}
	if err := errors.Join(b.svc.EnableOperatorMail(operatorFixtureAddress), b.svc.EnableMail(m), b.svc.SendQueuedMail(t.Context())); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, &m.fakeMailer, acceptedSubject)
	setFixtureHandoffProgress(t, b, true)
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, &m.fakeMailer, acceptedSubject, deliveryLateSubject)
}

func TestADeliveredOrStoppedProjectGivesNoDeliveryEmail(t *testing.T) {
	for name, change := range map[string]string{
		"closed request": closeFixtureRequests,
		"withdrawn":      `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject,withdrawn_at) SELECT id,'https://fixture.invalid','client',clock_timestamp()-interval '10 days' FROM portal_orders`,
		"completed":      `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'fixture','operator' FROM portal_orders`,
	} {
		t.Run(name, func(t *testing.T) {
			b := orderWithDeliveryDate(t)
			fixtureExec(t, migrationDB(t), oldFixtureHistory)
			placeDaysAgo(t, 22)
			fixtureExec(t, migrationDB(t), change)
			waitingMails(t, b)
		})
	}
	t.Run("delivered while the email waited", func(t *testing.T) {
		b := orderWithDeliveryDate(t)
		owner := migrationDB(t)
		fixtureExec(t, owner, oldFixtureHistory)
		placeDaysAgo(t, 22)
		m := refusedOperatorMail(t, b)
		fixtureExec(t, owner, `UPDATE portal_operator_mails SET retry_at=clock_timestamp()-interval '1 second'`)
		triageSignIn(t, b, "delivery-date-operator", "operator-workspace", "operator")
		recordFixtureDelivery(t, b)
		deliverFixtureMail(t, b, m)
		assertOperatorSubjects(t, m)
	})
}
