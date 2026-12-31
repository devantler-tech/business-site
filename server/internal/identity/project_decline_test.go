package identity

// cspell:words bageri projekt

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

const declineProject = "Decline and email the customer"

// declineFixture has a project that waits for an offer, its customer, a signed-in operator
// and a sender.
func declineFixture(t *testing.T) (*browserFixture, *fakeMailer) {
	t.Helper()
	b := sharingFixture(t)
	customerIntroductionFlags(t, b, true)
	enroll(t, b.svc, b.f, "waiting-customer", "private-client-key", "client")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_contacts(client_id,name,email,company,revision,billing_country,cvr,street,zip,city)
 VALUES('private-client-key','Ada Example','ada@example.invalid','Et bageri',1,'DK','12345678','Testvej 1','1000','Testby')`)
	return b, mailFixture(t, b)
}

func declineForm(t *testing.T, b *browserFixture, action string) url.Values {
	t.Helper()
	return url.Values{"lang": {"en"}, "csrf_token": {b.csrf(archiveProjectPage)}, "view": {"project"}, "project": {proposalRequestID}, "action": {action}}
}

func postDecision(t *testing.T, b *browserFixture, action string, want int) {
	t.Helper()
	if status, _, _ := b.request(http.MethodPost, archivePath, declineForm(t, b, action), b.site.URL); status != want {
		t.Fatalf("%s returned %d, want %d", action, status, want)
	}
}

// declineMails runs the mail worker twice and returns the emails about a declined project.
func declineMails(t *testing.T, b *browserFixture, m *fakeMailer) []mail.Message {
	t.Helper()
	var about []mail.Message
	deliverFixtureMail(t, b, m)
	for _, message := range deliverFixtureMail(t, b, m) {
		if strings.HasPrefix(message.ID, "progress-") {
			about = append(about, message)
		}
	}
	return about
}

func wantDeclineRows(t *testing.T, mails, closures int) {
	t.Helper()
	var gotMails, gotClosures int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_progress_mails),(SELECT count(*) FROM portal_project_archives)`).Scan(&gotMails, &gotClosures); err != nil || gotMails != mails || gotClosures != closures {
		t.Fatalf("%d emails and %d closed projects, want %d and %d: %v", gotMails, gotClosures, mails, closures, err)
	}
}

func TestDecliningAProjectEmailsTheCustomerOnce(t *testing.T) {
	for lang, subject := range map[string]string{"en": "About your project", "da": "Om dit projekt"} {
		t.Run(lang, func(t *testing.T) {
			b, m := declineFixture(t)
			fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET language=$1`, lang)
			if page := mustPage(t, b, archiveProjectPage+"?lang=en"); !strings.Contains(page, declineProject) || !strings.Contains(page, "Close project") {
				t.Fatal("the page lacks a way to answer")
			}
			postDecision(t, b, "decline", http.StatusSeeOther)
			if page := mustPage(t, b, archiveProjectPage+"?lang=en"); !strings.Contains(page, "The email to the customer is on its way.") || strings.Contains(page, declineProject) {
				t.Error("the closed project does not say that the email waits")
			}
			sent := declineMails(t, b, m)
			if len(sent) != 1 || sent[0].To != "ada@example.invalid" || sent[0].Subject != subject || !strings.Contains(sent[0].Body, "/requests/"+proposalRequestID+"?lang="+lang+"\n") {
				t.Fatalf("unexpected email %+v", sent)
			}
			if text := sent[0].Subject + sent[0].Body; strings.Contains(text, "Fictional") || strings.Contains(text, "fictional") {
				t.Errorf("the email contains project text: %q", text)
			}
			if !strings.Contains(mustPage(t, b, archiveProjectPage+"?lang=en"), "The customer has been emailed about this.") {
				t.Error("the page does not say that the customer was told")
			}

			// The customer hears it once, also when the project is opened and declined again.
			postDecision(t, b, "reopen", http.StatusSeeOther)
			postDecision(t, b, "decline", http.StatusSeeOther)
			if sent := declineMails(t, b, m); len(sent) != 1 {
				t.Errorf("%d emails after declining twice", len(sent))
			}
		})
	}
}

func TestReopeningStopsTheEmailAboutADeclinedProject(t *testing.T) {
	b, m := declineFixture(t)
	postDecision(t, b, "decline", http.StatusSeeOther)
	postDecision(t, b, "reopen", http.StatusSeeOther)
	// Closing it without an answer, before the mail worker ran, doesn't bring the email back.
	postDecision(t, b, "close", http.StatusSeeOther)
	if sent := declineMails(t, b, m); len(sent) != 0 {
		t.Fatalf("a reopened project sent %+v", sent)
	}
	postDecision(t, b, "reopen", http.StatusSeeOther)
	postDecision(t, b, "decline", http.StatusSeeOther)
	if sent := declineMails(t, b, m); len(sent) != 1 {
		t.Fatalf("declining again sent %d emails", len(sent))
	}
}

func TestTheEmailWaitsWhileRequestsAreOff(t *testing.T) {
	b, m := declineFixture(t)
	postDecision(t, b, "decline", http.StatusSeeOther)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-customer-introduction"}, []any{true, false, true})
	if sent := declineMails(t, b, m); len(sent) != 0 {
		t.Fatalf("an email with a link nobody can open was sent: %+v", sent)
	}
	customerIntroductionFlags(t, b, true)
	if sent := declineMails(t, b, m); len(sent) != 1 {
		t.Fatalf("%d emails after requests came back", len(sent))
	}
}

func TestClosingAProjectStillSendsNothing(t *testing.T) {
	b, m := declineFixture(t)
	postDecision(t, b, "close", http.StatusSeeOther)
	wantDeclineRows(t, 0, 1)
	if sent := declineMails(t, b, m); len(sent) != 0 {
		t.Fatalf("closing sent %+v", sent)
	}
}

func TestOnlyAWaitingProjectCanBeDeclined(t *testing.T) {
	refused := func(t *testing.T, b *browserFixture) {
		t.Helper()
		if strings.Contains(mustPage(t, b, archiveProjectPage+"?lang=en"), declineProject) {
			t.Error("the page offers to decline")
		}
		postDecision(t, b, "decline", http.StatusBadRequest)
		wantDeclineRows(t, 0, 0)
	}
	t.Run("the setting is off", func(t *testing.T) {
		b, _ := declineFixture(t)
		customerIntroductionFlags(t, b, false)
		refused(t, b)
	})
	t.Run("no sender", func(t *testing.T) {
		b := sharingFixture(t)
		customerIntroductionFlags(t, b, true)
		refused(t, b)
	})
	t.Run("a shared offer", func(t *testing.T) {
		b, _ := declineFixture(t)
		saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
		refused(t, b)
	})
	t.Run("an ordered project", func(t *testing.T) {
		b := billingFixture(t)
		fundFixtureOrder(t)
		triageSignIn(t, b, "decliner", "operator-workspace", "operator")
		mailFixture(t, b)
		tx, err := b.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer rollbackProposalWrite(t.Context(), tx)
		if err := (&browser{foundation: b.svc}).declineProject(t.Context(), tx, proposalRequestID); err == nil {
			t.Error("an ordered project was declined")
		}
	})
	t.Run("a list of projects", func(t *testing.T) {
		b, _ := declineFixture(t)
		form := declineForm(t, b, "decline")
		form.Del("view")
		if status, _, _ := b.request(http.MethodPost, archivePath, form, b.site.URL); status != http.StatusBadRequest {
			t.Errorf("a list returned %d", status)
		}
		wantDeclineRows(t, 0, 0)
	})
	t.Run("a customer", func(t *testing.T) {
		b, _ := declineFixture(t)
		triageSignIn(t, b, "declined-customer", "private-client-key", "client")
		form := url.Values{"lang": {"en"}, "csrf_token": {b.csrf("/portal/requests/" + proposalRequestID)}, "view": {"project"}, "project": {proposalRequestID}, "action": {"decline"}}
		if status, _, _ := b.request(http.MethodPost, archivePath, form, b.site.URL); status != http.StatusForbidden {
			t.Errorf("a customer got %d", status)
		}
		wantDeclineRows(t, 0, 0)
	})
}
