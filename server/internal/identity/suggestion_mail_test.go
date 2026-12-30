package identity

// cspell:words forslag projekt påmindelse

import (
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

func suggestionMailFixture(t *testing.T, lang string) (*reportFixture, Principal, int64, func(int) []mail.Message) {
	t.Helper()
	r, p := newSuggestion(t)
	m := mailFixture(t, r.browserFixture)
	fixtureExec(t, r.owner, `UPDATE portal_requests SET language=$1 WHERE id=$2`, lang, proposalRequestID)
	seen := readySuggestion(t, r, p)
	send := func(want int) []mail.Message {
		t.Helper()
		var sent []mail.Message
		for _, message := range deliverFixtureMail(t, r.browserFixture, m) {
			if strings.HasPrefix(message.ID, "suggestion-") {
				sent = append(sent, message)
			}
		}
		if len(sent) != want {
			t.Fatalf("got %d suggestion emails, expected %d", len(sent), want)
		}
		return sent
	}
	return r, p, seen, send
}

func ageSuggestionPreview(t *testing.T, r *reportFixture, hours int) {
	t.Helper()
	fixtureExec(t, r.owner, `UPDATE portal_suggestion_events SET recorded_at=clock_timestamp()-make_interval(hours=>$1)
 WHERE state='ready'`, hours)
}

func TestASuggestionGetsOneReminder(t *testing.T) {
	r, p, seen, send := suggestionMailFixture(t, "en")
	setEligibilityFlags(t, r.browserFixture, without(suggestionFlags(), "portal-pace-suggestions"))
	send(0)
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	first := send(1)[0]
	if first.To != "client@example.invalid" || first.Subject != "A suggestion is ready for your project" ||
		!strings.Contains(first.Body, "30 days without a reply") || !strings.Contains(first.Body, progressCustomerPath+"?lang=en#work-suggestions") ||
		strings.Contains(first.Body, fictionalPreviewURL) || strings.Contains(first.Body, "menu") {
		t.Fatal("wrong recipient, missing project link or private details in the email")
	}
	if err := r.svc.answerSuggestion(t.Context(), p, proposalRequestID, seen, "disable", "", nil); err != nil {
		t.Fatal(err)
	}
	ageSuggestionPreview(t, r, 335)
	send(1)
	ageSuggestionPreview(t, r, 336)
	setEligibilityFlags(t, r.browserFixture, without(suggestionFlags(), "portal-pace-suggestions"))
	send(1)
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	reminder := send(2)[1]
	if reminder.ID == first.ID || reminder.Subject != "A reminder about your suggestion" || reminder.Body != first.Body {
		t.Fatal("the single reminder did not point to the same suggestion")
	}
	ageSuggestionPreview(t, r, 719)
	send(2)
	panel, err := r.svc.readSuggestions(t.Context(), p, proposalRequestID)
	if err != nil || len(panel.Items) != 1 || panel.Items[0].State != "ready" {
		t.Fatal("silence did not leave the decision open", err)
	}
}

func TestRetentionSuggestionEmailStopsWithTheProject(t *testing.T) {
	for _, outcome := range []string{"refuse", "expiry", "revoked", "unpaid"} {
		t.Run(outcome, func(t *testing.T) {
			r, p, seen, send := suggestionMailFixture(t, "da")
			first := send(1)[0]
			if first.Subject != "Et forslag til dit projekt er klart" || !strings.Contains(first.Body, "30 dage uden svar") ||
				!strings.Contains(first.Body, progressCustomerPath+"?lang=da#work-suggestions") {
				t.Fatal("missing Danish suggestion or link")
			}
			ageSuggestionPreview(t, r, 336)
			// A reminder may already have been scheduled before an answer.
			fixtureExec(t, r.owner, `INSERT INTO portal_work_notices(request_id,event,kind)
 SELECT project,-work_event,'suggestion' FROM portal_suggestion_events WHERE state='ready'`)
			switch outcome {
			case "refuse":
				if err := r.svc.answerSuggestion(t.Context(), p, proposalRequestID, seen, "refuse", "", nil); err != nil {
					t.Fatal(err)
				}
			case "expiry":
				ageSuggestionPreview(t, r, 720)
			case "revoked":
				if err := r.svc.Revoke(t.Context(), p.issuer, p.subject); err != nil {
					t.Fatal(err)
				}
			case "unpaid":
				fixtureExec(t, r.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture_suggestion' FROM portal_order_charges WHERE order_id=$1 AND period<>'acceptance'`, r.order)
			}
			send(1)
			if outcome == "expiry" {
				var retired bool
				if err := r.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_suggestion_events WHERE project=$1 AND state='withdrawn')
 AND (SELECT state='disable' FROM portal_suggestion_events WHERE project=$1 ORDER BY seq DESC LIMIT 1)`, proposalRequestID).Scan(&retired); err != nil || !retired {
					t.Fatal("the mail run did not withdraw the suggestion and turn suggestions off", err)
				}
			}
			var state string
			if err := r.pool.QueryRow(t.Context(), `SELECT state FROM portal_work_notices WHERE kind='suggestion' AND event<0`).Scan(&state); err != nil || state != "declined" {
				t.Fatalf("stale suggestion reminder still %q: %v", state, err)
			}
		})
	}
}
