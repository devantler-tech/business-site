package identity

// cspell:words opsagt tilvalg annulleret forespørgsel sidste måned betales besøgsstatistik fortrudt

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

const (
	hostingEndedSubject  = "En kunde har opsagt hosting"
	addonEndedSubject    = "En kunde har opsagt et tilvalg"
	paceEndedSubject     = "En kunde har opsagt Pace"
	paceWithdrawnSubject = "En kunde har fortrudt en Pace-aftale"
	cancelledSubject     = "En kunde har annulleret en forespørgsel"
	lastPaidMonth        = "Den sidste måned, der betales for, er "
)

// leavingMails turns the operator's emails on, looks for events twice and returns the
// emails about what a customer left.
func leavingMails(t *testing.T, b *browserFixture, m *fakeMailer) (found []mail.Message) {
	t.Helper()
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	for range 2 { // The second run finds nothing new.
		deliverFixtureMail(t, b, m)
	}
	subjects := []string{hostingEndedSubject, addonEndedSubject, paceEndedSubject, paceWithdrawnSubject, cancelledSubject}
	for _, message := range m.messages() {
		if message.To != operatorFixtureAddress || !slices.Contains(subjects, message.Subject) {
			continue
		}
		if !strings.Contains(message.Body, "/operator/requests/"+proposalRequestID+"?lang=da\n") || strings.ContainsAny(message.ID, ": ") {
			t.Errorf("%q has no usable link or reference: %q", message.Subject, message.ID)
		}
		found = append(found, message)
	}
	return found
}

func wantLeavingMails(t *testing.T, got []mail.Message, subjects ...string) {
	t.Helper()
	var sent []string
	for _, message := range got {
		sent = append(sent, message.Subject)
	}
	slices.Sort(sent)
	slices.Sort(subjects)
	if !slices.Equal(sent, subjects) {
		t.Fatalf("the operator got %q, want %q", sent, subjects)
	}
}

func TestTheOperatorIsToldWhatACustomerEnds(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	addon, _ := addonEndForm(t, b, "statistics")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/addon-end", addon, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("add-on end refused", status)
	}
	m := &fakeMailer{}
	sent := leavingMails(t, b, m)
	wantLeavingMails(t, sent, addonEndedSubject)
	expectText(t, sent[0].Body, (orderAddon{ID: "statistics"}).Title("da"))
	if strings.Contains(sent[0].Body, lastPaidMonth) {
		t.Errorf("the email names a paid month before the first payment:\n%s", sent[0].Body)
	}

	// Hosting has been paid for since this month.
	month := currentMonth(time.Now())
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_from=$1`, month)
	if status, _, _ := b.request(http.MethodPost, clientEndPath, clientEndForm(t, b, "da", monthPeriod(month)), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("end refused", status)
	}
	sent = leavingMails(t, b, m)
	wantLeavingMails(t, sent, addonEndedSubject, hostingEndedSubject)
	expectText(t, sent[1].Body, lastPaidMonth+paceMonthLabel(month, "da")+".")
}

func TestTheOperatorIsNotToldWhatTheyOrStripeEnded(t *testing.T) {
	b, _, _ := bookedDanishOrder(t)
	form, _ := operatorEndForm(t, b, "ends-without-an-email")
	if status, _, _ := b.request(http.MethodPost, orderEndPath, endForm(form, currentMonth(time.Now())), b.site.URL); status != http.StatusSeeOther {
		t.Fatal("operator end refused", status)
	}
	wantLeavingMails(t, leavingMails(t, b, &fakeMailer{}))

	b, _ = subscribedCardOrder(t)
	mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": time.Now().Unix()})
	wantLeavingMails(t, leavingMails(t, b, &fakeMailer{}))
}

func TestTheOperatorIsToldEachTimeACustomerEndsPace(t *testing.T) {
	b, current := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	m := &fakeMailer{}
	sent := leavingMails(t, b, m)
	wantLeavingMails(t, sent, paceEndedSubject)
	expectText(t, sent[0].Body, lastPaidMonth+paceMonthLabel(current, "da")+".")

	// The customer has bought Pace again and ends it once more.
	fixtureExec(t, migrationDB(t), `UPDATE portal_pace_agreements SET accepted_at=accepted_at-interval '2 days',effective_month=$1`, current)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	wantLeavingMails(t, leavingMails(t, b, m), paceEndedSubject, paceEndedSubject)
}

func TestTheOperatorIsToldThatACustomerWithdrewFromPace(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	completeFixtureOrder(t)
	if count := startedPaceChoices(t, b); count != 1 {
		t.Fatalf("agreements = %d, want the Pace from checkout", count)
	}
	path := invoicePacePath + "/pace-change/withdrawal"
	_, form, found := strings.Cut(mustPage(t, b, invoicePacePath+"?lang=da"), `action="`+path+`"`)
	if !found {
		t.Fatal("the customer cannot withdraw from Pace")
	}
	form, _, _ = strings.Cut(form, "</form>")
	fields := url.Values{"lang": {"da"}, "confirmation": {"yes"}, "name": {"Fictional Buyer"}}
	for _, field := range []string{"csrf_token", "order", "change"} {
		fields.Set(field, hostingFormField(t, form, field))
	}
	if status, _, _ := b.request(http.MethodPost, path, fields, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("withdrawal returned %d", status)
	}
	wantLeavingMails(t, leavingMails(t, b, &fakeMailer{}), paceWithdrawnSubject)
}

func TestTheOperatorIsToldThatACustomerCancelledARequest(t *testing.T) {
	b := cancellationFixture(t)
	b.cancel(t, cancellationForm(t, cancellationPage(t, b, "da")), http.StatusSeeOther)
	wantLeavingMails(t, leavingMails(t, b, mailFixture(t, b)), cancelledSubject)

	// A request the operator closed is no news to them.
	b = cancellationFixture(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'https://operator.invalid','operator' FROM portal_requests WHERE id=$1`, proposalRequestID)
	wantLeavingMails(t, leavingMails(t, b, mailFixture(t, b)))
}

func TestAnOldEndIsNotAnnounced(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	addon, _ := addonEndForm(t, b, "statistics")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/addon-end", addon, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("add-on end refused", status)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_addon_ends SET recorded_at=clock_timestamp()-interval '8 days'`)
	wantLeavingMails(t, leavingMails(t, b, &fakeMailer{}))
}
