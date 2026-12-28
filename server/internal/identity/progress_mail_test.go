package identity

// cspell:words projekt venter svar leveret besked projektet

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

const progressOperatorPath = "/portal/operator/requests/" + proposalRequestID

// progressMailFixture has an ordered project, a signed-in operator and a sender that has
// already sent the order's own emails.
func progressMailFixture(t *testing.T) (*browserFixture, *fakeMailer) {
	t.Helper()
	b := projectHandoffFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET language='en'`)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	return b, m
}

func postProgressAction(t *testing.T, b *browserFixture, action string, form url.Values) {
	t.Helper()
	for range 2 { // The same change again gives no second email.
		if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/"+action, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("%s returned %d", action, status)
		}
	}
}

func shareProgress(t *testing.T, b *browserFixture, stage projectProgressStage) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "progress")
	setProgressStage(form, stage)
	postProgressAction(t, b, "progress", form)
}

// setProgressStage fills in a status with what the customer needs with it.
func setProgressStage(form url.Values, stage projectProgressStage) {
	form.Set("stage", string(stage))
	form.Del("note")
	form.Del("link")
	if stage.NeedsNote() {
		form.Set("note", "Which opening hours should we show?")
	}
	if stage.NeedsLink() {
		form.Set("link", "https://preview.example.com/shop")
	}
}

func recordDelivery(t *testing.T, b *browserFixture, outcome string) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "closeout")
	form.Set("outcome", outcome)
	form.Set("delivery_evidence", "Delivered the fictional configuration guide.")
	postProgressAction(t, b, "closeout", form)
}

// progressMails runs the mail worker twice and returns the emails about the project.
func progressMails(t *testing.T, b *browserFixture, m *fakeMailer) []mail.Message {
	t.Helper()
	deliverFixtureMail(t, b, m)
	var about []mail.Message
	for _, message := range deliverFixtureMail(t, b, m) {
		if strings.HasPrefix(message.ID, "progress-") {
			about = append(about, message)
		}
	}
	return about
}

func assertProgressMailPage(t *testing.T, b *browserFixture, want string) {
	t.Helper()
	if page := mustPage(t, b, progressOperatorPath+"?lang=en"); !strings.Contains(page, want) {
		t.Errorf("the operator's page lacks %q", want)
	}
}

func progressMailStateOf(t *testing.T, b *browserFixture) string {
	t.Helper()
	var state string
	if err := b.pool.QueryRow(t.Context(), `SELECT state FROM portal_progress_mails ORDER BY queued_at LIMIT 1`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestProjectThatNeedsTheCustomerEmailsThemOnce(t *testing.T) {
	b, m := progressMailFixture(t)
	want := []string{}
	for _, step := range []struct {
		stage   projectProgressStage
		subject string
	}{
		{progressInProgress, ""},
		{progressAwaitInput, "Your project is waiting for your input"},
		{progressInProgress, ""},
		{progressReadyReview, "Your project is ready for your review"},
	} {
		shareProgress(t, b, step.stage)
		if step.subject != "" {
			want = append(want, step.subject)
			assertProgressMailPage(t, b, "The email to the customer is on its way.")
		}
		sent := progressMails(t, b, m)
		if len(sent) != len(want) || len(want) > 0 && sent[len(sent)-1].Subject != want[len(want)-1] {
			t.Fatalf("after %s: %d emails, want %q", step.stage, len(sent), want)
		}
	}
	assertProgressMailPage(t, b, "The customer has been emailed about this.")
	for _, message := range progressMails(t, b, m) {
		if message.To != "client@example.invalid" || !strings.Contains(message.Body, "/requests/"+proposalRequestID+"?lang=en#project-progress\n") {
			t.Errorf("unexpected email %+v", message)
		}
		// The email holds nothing from the project.
		if text := message.Subject + message.Body; strings.Contains(text, "Fictional") || strings.Contains(text, "fictional") {
			t.Errorf("the email contains project text: %q", text)
		}
	}
}

func TestDeliveredProjectEmailsTheCustomerOnce(t *testing.T) {
	for outcome, subject := range map[string]string{"complete": "Dit projekt er leveret", "partial": "En del af dit projekt er leveret"} {
		t.Run(outcome, func(t *testing.T) {
			b, m := progressMailFixture(t)
			fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET language=NULL`)
			recordDelivery(t, b, outcome)
			sent := progressMails(t, b, m)
			if len(sent) != 1 || sent[0].Subject != subject || !strings.Contains(sent[0].Body, "?lang=da#project-progress\n") {
				t.Fatalf("unexpected emails: %+v", sent)
			}
			assertProgressMailPage(t, b, "The customer has been emailed about this.")
		})
	}
}

func TestConfirmedHandoffEmailsTheCustomerOnce(t *testing.T) {
	b, m := progressMailFixture(t)
	seedProjectHandoffReady(t, migrationDB(t))
	confirmProjectHandoff(t, b, progressOperatorPath)
	if sent := progressMails(t, b, m); len(sent) != 1 || sent[0].Subject != "Your project is delivered" {
		t.Fatalf("unexpected emails: %+v", sent)
	}
}

func TestProgressMailThatNoLongerHelpsIsNotSent(t *testing.T) {
	const withdraw = `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`
	for name, change := range map[string]struct {
		delivered bool
		then      string
		stage     projectProgressStage
	}{
		"moved on":            {stage: progressInProgress},
		"delivered meanwhile": {then: "deliver"},
		"withdrawn":           {then: withdraw},
		"withdrawn delivery":  {delivered: true, then: withdraw},
		"closed workspace": {then: `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',clock_timestamp())
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`},
		"no access": {then: `UPDATE portal_memberships SET revoked=true WHERE role='client'`},
		"too late":  {delivered: true, then: `UPDATE portal_progress_mails SET queued_at=clock_timestamp()-interval '4 days'`},
	} {
		t.Run(name, func(t *testing.T) {
			b, m := progressMailFixture(t)
			if change.delivered {
				recordDelivery(t, b, "complete")
			} else {
				shareProgress(t, b, progressAwaitInput)
			}
			want := 0
			switch {
			case change.stage != "":
				shareProgress(t, b, change.stage)
			case change.then == "deliver":
				recordDelivery(t, b, "complete")
				want = 1 // about the delivery
			default:
				fixtureExec(t, migrationDB(t), change.then)
			}
			sent := progressMails(t, b, m)
			if len(sent) != want || want == 1 && sent[0].Subject != "Your project is delivered" {
				t.Fatalf("unexpected emails: %+v", sent)
			}
			if state := progressMailStateOf(t, b); state != "declined" {
				t.Fatalf("the email is %s", state)
			}
		})
	}
}

// TestCompletedProjectWithPaceSendsOneEmail: the email that Pace starts already says that
// the project is complete.
func TestCompletedProjectWithPaceSendsOneEmail(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	b.signOut()
	triageSignIn(t, b, "pace-delivery-operator", "operator-workspace", "operator")
	setFixtureHandoffProgress(t, b, true)
	m := mailFixture(t, b)
	recordDelivery(t, b, "complete")
	completeFixtureOrder(t)
	if count := startedPaceChoices(t, b); count != 1 {
		t.Fatalf("%d Pace agreements started", count)
	}
	if sent := progressMails(t, b, m); len(sent) != 0 {
		t.Fatalf("the customer was also emailed about the delivery: %+v", sent)
	}
	started := 0
	for _, message := range m.messages() {
		if message.Subject == "Your project is complete and Pace is starting" {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("%d emails say that Pace starts", started)
	}
}

func TestOperatorSeesAProjectEmailThatKeepsFailing(t *testing.T) {
	b, m := progressMailFixture(t)
	owner := migrationDB(t)
	shareProgress(t, b, progressAwaitInput)
	m.fail = true
	refuseMailThreeTimes(t, b, "portal_progress_mails")
	assertProgressMailPage(t, b, "The email to the customer could not be sent. The portal will try again.")
	mustTellOperator(t, b, map[string]string{"en": "</a>: email about the project</li>", "da": "</a>: besked om projektet</li>"})
	wantMailFault(t, b, `UPDATE portal_progress_mails SET queued_at=clock_timestamp()-$1::interval`, map[string]int{"4 minutes": 200, "6 minutes": 503, "25 hours": 200})
	fixtureExec(t, owner, `UPDATE portal_progress_mails SET queued_at=clock_timestamp()`)
	m.fail = false
	if sent := progressMails(t, b, m); len(sent) != 1 || strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
		t.Errorf("%d emails were sent, or the line stays afterwards", len(sent))
	}
}

func TestUncertainProjectEmailIsNotRepeated(t *testing.T) {
	b, _ := progressMailFixture(t)
	shareProgress(t, b, progressReadyReview)
	lost := sendUncertainMail(t, b)
	if state := progressMailStateOf(t, b); state != "unconfirmed" || lost.attempts != 1 {
		t.Fatalf("an uncertain email is %s after %d attempts", state, lost.attempts)
	}
	assertProgressMailPage(t, b, "It is uncertain whether the email reached the customer.")
}

func TestAPortalWithoutASenderQueuesNoProjectMail(t *testing.T) {
	b := projectHandoffFixture(t)
	b.svc.mail.Store(nil)
	shareProgress(t, b, progressAwaitInput)
	recordDelivery(t, b, "complete")
	var queued int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_progress_mails`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("%d emails were queued: %v", queued, err)
	}
}
