package identity

// cspell:words koden projekt klar hente deres besked

import (
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

const lateStop = `UPDATE portal_request_closures SET closed_at=closed_at-interval '2 hours'`

func stoppedProjectMail(t *testing.T) (*browserFixture, *stoppedProject, *fakeMailer) {
	t.Helper()
	b, code := stoppedCollection(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET language='en'`)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	return b, code, m
}

// codeMails runs the mail worker twice and returns the emails about code to collect.
func codeMails(t *testing.T, b *browserFixture, m *fakeMailer) (about []mail.Message) {
	t.Helper()
	deliverFixtureMail(t, b, m)
	for _, message := range deliverFixtureMail(t, b, m) {
		if strings.HasPrefix(message.ID, "code-") {
			about = append(about, message)
		}
	}
	return about
}

func TestStoppedProjectEmailsTheCustomerOnce(t *testing.T) {
	b, _, m := stoppedProjectMail(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject+"; "+endHosting)
	if sent := codeMails(t, b, m); len(sent) != 0 {
		t.Fatal("emailed before the code was ready")
	}
	recordStop(t, b)
	snapshotFlags(t, b, false)
	if sent := codeMails(t, b, m); len(sent) != 0 {
		t.Fatal("emailed while the setting is off")
	}
	snapshotFlags(t, b, true)
	sent := codeMails(t, b, m)
	if len(sent) != 1 || sent[0].To != "client@example.invalid" || sent[0].Subject != "Your code is ready to collect" ||
		!strings.Contains(sent[0].Body, "/requests/"+proposalRequestID+"?lang=en#project-code\n") {
		t.Fatalf("one stop gave %+v", sent)
	}
	// The email holds nothing from the project.
	if text := strings.ToLower(sent[0].Subject + sent[0].Body); strings.Contains(text, "fictional") {
		t.Errorf("the email contains project text: %q", text)
	}
	// What the customer has paid for changes, but the project has not stopped again.
	fixtureExec(t, owner, `UPDATE portal_work_events SET reference='https://github.com/devantler-tech/fictional-project/pull/43' WHERE kind='ready'`)
	recordStop(t, b)
	if sent := codeMails(t, b, m); snapshots(t) != 2 || len(sent) != 1 {
		t.Fatalf("a change in the paid work gave %d emails", len(sent))
	}
}

func TestCustomerWhoKnowsAboutTheCodeGetsNoEmail(t *testing.T) {
	for name, stop := range map[string]string{
		"delivered": "", // The email about the delivery already links to it.
		"collected": endProject,
		"old stop":  endProject + `; UPDATE portal_request_closures SET closed_at=now()-interval '8 days'`,
	} {
		t.Run(name, func(t *testing.T) {
			b, _, m := stoppedProjectMail(t)
			owner := migrationDB(t)
			if stop == "" {
				customer := b.client
				b.client = triageSignIn(t, b, "delivery-operator", "operator-workspace", "operator")
				confirmProjectHandoff(t, b, "/portal/operator/requests/"+proposalRequestID)
				b.client = customer
			} else {
				fixtureExec(t, owner, stop)
			}
			hosting := endHosting
			if name == "old stop" {
				// The 1st of this month is a recent stop in the month's first week.
				hosting = strings.Replace(endHosting, "'1 month'", "'2 months'", 1)
			}
			fixtureExec(t, owner, hosting)
			recordStop(t, b)
			if snapshots(t) != 1 {
				t.Fatal("the code was not recorded")
			}
			if name == "collected" {
				collectDeliveredCode(t, b)
			}
			if sent := codeMails(t, b, m); len(sent) != 0 {
				t.Fatalf("emailed %+v", sent)
			}
		})
	}
}

func TestOperatorSeesWhyCodeCannotBeCollected(t *testing.T) {
	for name, text := range map[string]string{"no repository": "The project has no repository", "not packed": "The code can’t be packed."} {
		t.Run(name, func(t *testing.T) {
			b, code, _ := stoppedProjectMail(t)
			owner := migrationDB(t)
			triageSignIn(t, b, "attention-operator", "operator-workspace", "operator")
			code.problem = projectcode.ErrUnavailable
			fixtureExec(t, owner, endProject+"; "+endHosting)
			_ = b.svc.recordCodeSnapshots(t.Context())
			// The portal gets an hour to record the code itself.
			if strings.Contains(operatorInbox(t, b, "en"), "code-attention") {
				t.Fatal("the operator is told too early")
			}
			fixtureExec(t, owner, lateStop)
			if name == "no repository" {
				fixtureExec(t, owner, `DELETE FROM portal_work_targets`)
			}
			if page := operatorInbox(t, b, "en"); !strings.Contains(page, "Customers who can’t collect their code") || !strings.Contains(page, text) {
				t.Fatalf("the operator's list lacks %q", text)
			}
			// Closing the project tidies the list. The customer still waits for the code.
			fixtureExec(t, owner, archiveDeliveredProject)
			for _, lang := range []string{"en", "da"} {
				expectText(t, operatorInbox(t, b, lang), progressOperatorPath+"?lang="+lang+"#project-code-handoff")
			}
			if !strings.Contains(operatorInbox(t, b, "da"), "Kunder, der ikke kan hente deres kode") {
				t.Fatal("the operator's list is not in Danish")
			}
			snapshotFlags(t, b, false)
			if strings.Contains(operatorInbox(t, b, "en"), "code-attention") {
				t.Fatal("shown while the setting is off")
			}
			snapshotFlags(t, b, true)
			if name == "not packed" {
				code.problem = nil
				recordStop(t, b)
				if strings.Contains(operatorInbox(t, b, "en"), "code-attention") {
					t.Fatal("still shown after the code was recorded")
				}
			}
		})
	}
}

func TestOperatorSeesACodeEmailThatKeepsFailing(t *testing.T) {
	b, _, m := stoppedProjectMail(t)
	fixtureExec(t, migrationDB(t), endProject+"; "+endHosting)
	recordStop(t, b)
	triageSignIn(t, b, "attention-operator", "operator-workspace", "operator")
	m.fail = true
	refuseMailThreeTimes(t, b, "portal_code_mails")
	mustTellOperator(t, b, map[string]string{"en": "</a>: email about the code</li>", "da": "</a>: besked om koden</li>"})
	wantMailFault(t, b, "code", `UPDATE portal_code_mails SET queued_at=clock_timestamp()-$1::interval`, map[string]int{"4 minutes": 200, "6 minutes": 503, "25 hours": 200})
}
