package identity

// cspell:words svaret levering

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// answeredDeliveryFixture has a delivered project whose customer answered, and a signed-in
// operator who gets email. The order's own emails have been sent.
func answeredDeliveryFixture(t *testing.T, answer string) (*browserFixture, *fakeMailer) {
	t.Helper()
	return answerDeliveryAfter(t, answer, false)
}

func answerDeliveryAfter(t *testing.T, answer string, archived bool) (*browserFixture, *fakeMailer) {
	t.Helper()
	b, m := operatorMailFixture(t)
	placeInvoiceOrder(t, b)
	customer := b.client
	b.client = triageSignIn(t, b, "answer-operator", "operator-workspace", "operator")
	setFixtureHandoffProgress(t, b, true)
	recordDelivery(t, b, "complete")
	if archived {
		fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	}
	deliverFixtureMail(t, b, m)
	operator := b.client
	b.client = customer
	const path = "/portal/requests/" + proposalRequestID
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "feedback")
	form.Set("outcome", answer)
	form.Set("details", "Fictional trouble with the menu.")
	for range 2 { // The same answer again changes nothing.
		if status, _, _ := b.request(http.MethodPost, path+"/feedback", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the answer returned %d", status)
		}
	}
	b.client = operator
	return b, m
}

func feedbackSubjects(m *fakeMailer) int {
	count := 0
	for _, subject := range operatorSubjects(m) {
		if subject == "En kunde har svaret på en levering" {
			count++
		}
	}
	return count
}

func TestOperatorIsEmailedOnceWhenACustomerIsNotHappy(t *testing.T) {
	for answer, want := range map[string]int{"problem": 1, "question": 1, "works": 0} {
		t.Run(answer, func(t *testing.T) {
			b, m := answeredDeliveryFixture(t, answer)
			for range 2 {
				deliverFixtureMail(t, b, m)
			}
			if got := feedbackSubjects(m); got != want {
				t.Fatalf("%d emails, want %d", got, want)
			}
			for _, message := range m.messages() {
				if strings.HasPrefix(message.ID, "operator-feedback-") && (strings.Contains(message.Body, "menu") || strings.Contains(message.Body, "Fictional") ||
					strings.Contains(message.Body, "client@") || !strings.Contains(message.Body, "/operator/requests/"+proposalRequestID+"?lang=da\n")) {
					t.Errorf("unexpected email: %q", message.Body)
				}
			}
			// The list marks exactly the answers that need the operator.
			title := `class="operator-inbox-title"`
			inbox, filtered := operatorInbox(t, b, "en"), mustPage(t, b, "/portal/operator/requests?lang=en&offer=feedback")
			if strings.Count(inbox, "<span>Customer needs an answer</span>") != want || strings.Count(filtered, title) != want {
				t.Fatal("the request list does not show exactly the answers that need the operator")
			}
		})
	}
}

func TestOperatorMarksAnAnswerAsDealtWith(t *testing.T) {
	b, _ := answeredDeliveryFixture(t, "problem")
	page := mustPage(t, b, progressOperatorPath+"?lang=en")
	form := workNativeForm(t, page, "feedback-handled")
	extra := workNativeForm(t, page, "feedback-handled")
	extra.Set("note", "not a field")
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/feedback-handled", extra, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("an unknown field returned %d", status)
	}
	postProgressAction(t, b, "feedback-handled", form)
	page = mustPage(t, b, progressOperatorPath+"?lang=en")
	if !strings.Contains(page, "Dealt with on") || strings.Contains(page, "/feedback-handled") {
		t.Error("the operator's page does not say that the answer was dealt with")
	}
	if strings.Contains(operatorInbox(t, b, "en"), "<span>Customer needs an answer</span>") ||
		strings.Contains(mustPage(t, b, "/portal/operator/requests?lang=en&offer=feedback"), `class="operator-inbox-title"`) {
		t.Error("the request list still shows the answer")
	}
}

func TestOnlyAnAnswerThatNeedsTheOperatorCanBeDealtWith(t *testing.T) {
	b, _ := answeredDeliveryFixture(t, "works")
	page := mustPage(t, b, progressOperatorPath+"?lang=en")
	if strings.Contains(page, "/feedback-handled") {
		t.Error("the operator is asked to deal with an answer that it works")
	}
	form := url.Values{"csrf_token": {b.csrf(progressOperatorPath)}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/feedback-handled", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("an answer that needs nothing returned %d", status)
	}
}
