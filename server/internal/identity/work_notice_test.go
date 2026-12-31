package identity

// cspell:words ændring menuen

import (
	"strings"
	"testing"
)

func TestProgressDeliveryOneReminderThenOperatorAttention(t *testing.T) {
	q, m := deliveryPageFixture(t)
	deliverFixture(t, q, q.claim(t))
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	flags := deliveryFlags()
	delete(flags, "portal-work-delivery")
	setEligibilityFlags(t, q.browserFixture, flags)
	if len(deliverFixtureMail(t, q.browserFixture, m)) != 0 {
		t.Fatal("the disabled switch allowed the notice")
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	check := func(want int, attention bool) {
		t.Helper()
		deliverFixtureMail(t, q.browserFixture, m)
		messages := deliverFixtureMail(t, q.browserFixture, m)
		if len(messages) != want {
			t.Fatalf("got %d notices, want %d", len(messages), want)
		}
		page := mustPage(t, q.browserFixture, "/portal/operator/requests?lang=en")
		if strings.Contains(page, "#work-delivery") != attention {
			t.Fatalf("expected operator follow-up %t", attention)
		}
		var completed bool
		if err := q.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_order_completions)`).Scan(&completed); err != nil || completed {
			t.Fatal("silence must never confirm delivery", err)
		}
	}
	check(1, false)
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-interval '73 hours' WHERE event>0`)
	check(2, false)
	fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-interval '73 hours' WHERE event<0`)
	check(2, true)
	expectText(t, mustPage(t, q.browserFixture, overviewPath+"en"), "#work-delivery")
	notices := m.messages()
	if notices[0].ID == notices[1].ID || !strings.Contains(notices[1].Subject, "still need your answer") {
		t.Fatal("missing distinct reminder")
	}
}

func TestProgressDeliveryMailNamesTheChangeAndOnlyTheirLink(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	m := mailFixture(t, q.browserFixture)
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language='da'`)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	deliverFixture(t, q, q.claims(t, proposalRequestID, task))
	deliverFixtureMail(t, q.browserFixture, m)
	fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-interval '73 hours' WHERE event>0`)
	notices := deliverFixtureMail(t, q.browserFixture, m)
	if len(notices) != 1 || notices[0].To != "client@example.invalid" || notices[0].Subject != "Din ændring er online" {
		t.Fatal("the fix needs exactly one notice to this customer")
	}
	text := notices[0].Body
	for _, part := range []string{"Menuen er online.", "https://bakery.example.invalid/menu", progressCustomerPath + "?lang=da#work-delivery", "åbne opgaven igen"} {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q", part)
		}
	}
	if strings.Contains(text, fixtureRepository) || strings.Contains(text, includedTask) {
		t.Error("private details in the email")
	}
}

func TestProgressDeliveryNoReminderAfterConfirmation(t *testing.T) {
	q, m := deliveryPageFixture(t)
	deliverFixture(t, q, q.claim(t))
	first := deliverFixtureMail(t, q.browserFixture, m)
	if len(first) != 1 || first[0].Subject != "Please check your project" {
		t.Fatal("expected a single project delivery notice")
	}
	fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-interval '73 hours' WHERE event>0`)
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath), "progress-answer")
	form.Set("outcome", "works")
	postDelivery(t, q, progressCustomerPath, form, 303)
	messages := deliverFixtureMail(t, q.browserFixture, m)
	if len(messages) != 2 || messages[1].Subject != "Your project is complete and Pace is starting" {
		t.Fatal("confirmation should send only the ordered Pace receipt")
	}
}

func TestProgressDeliveryWithdrawnBeforeNotice(t *testing.T) {
	q, m := deliveryPageFixture(t)
	event := deliverFixture(t, q, q.claim(t))
	changeFixtureFunding(t, "withdrawn")
	if len(deliverFixtureMail(t, q.browserFixture, m)) != 0 {
		t.Fatal("withdrawn work announced")
	}
	assertDeliveryProblemOutdated(t, q, event)
}

func assertDeliveryProblemOutdated(t *testing.T, q *queueFixture, event int64) {
	t.Helper()
	problem := projectFeedback{Answer: "problem", Details: "The menu is missing."}
	if err := q.svc.answerDelivery(t.Context(), deliveryClient(t, q), proposalRequestID, event, problem, nil); err == nil {
		t.Fatal("an old problem form reopened closed work")
	}
}

func TestProgressDeliveryManualCompletionStopsReminders(t *testing.T) {
	q, m := deliveryPageFixture(t)
	event := deliverFixture(t, q, q.claim(t))
	if len(deliverFixtureMail(t, q.browserFixture, m)) != 1 {
		t.Fatal("missing initial delivery notice")
	}
	if err := q.svc.completeOrderWork(t.Context(), q.operator, proposalRequestID, orderID(t, q.browserFixture), true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), `name="delivery_event"`) {
		t.Fatal("customer still asked to confirm a completed order")
	}
	assertDeliveryProblemOutdated(t, q, event)
	fixtureExec(t, q.owner, `UPDATE portal_work_notices SET sent_at=clock_timestamp()-interval '73 hours' WHERE event>0`)
	for _, message := range deliverFixtureMail(t, q.browserFixture, m)[1:] {
		if strings.HasPrefix(message.ID, "delivery-") {
			t.Fatal("reminder after manual completion")
		}
	}
}

func TestProgressDeliveryMissingMailNeedsAttentionAfterSevenDays(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	event := deliverFixture(t, q, q.claim(t))
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	for _, hours := range []int{167, 169} {
		fixtureExec(t, q.owner, `UPDATE portal_work_events SET recorded_at=clock_timestamp()-make_interval(hours=>$2) WHERE seq=$1`, event, hours)
		page := mustPage(t, q.browserFixture, "/portal/operator/requests?lang=en")
		if strings.Contains(page, "#work-delivery") != (hours > 168) {
			t.Fatalf("unexpected operator attention at %d hours", hours)
		}
		assertDeliveryRecords(t, q, 0)
	}
}
