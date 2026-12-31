package identity

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

const endHostingLastMonth = `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'fixture','operator' FROM portal_orders ON CONFLICT DO NOTHING;
 INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')::date-interval '1 month','stripe' FROM portal_orders`

// Nobody can finish a suggestion after the service ends. It must not keep
// the operator from closing the project.
func TestSuggestionRetentionServiceEnds(t *testing.T) {
	for _, state := range []string{"build", "ready", "accepted"} {
		t.Run(state, func(t *testing.T) {
			r, p := newSuggestion(t)
			if state == "build" {
				suggestionChoice(t, r, p, 0, "enable", "")
				r.idle(t, "awaiting review")
			} else {
				event := readySuggestion(t, r, p)
				if state == "accepted" {
					suggestionChoice(t, r, p, event, "accept", "")
				}
			}
			fixtureExec(t, r.owner, endHostingLastMonth)
			r.idle(t, "ended service")
			panel := suggestionState(t, r, p)
			if len(panel.Items) != 1 || panel.Items[0].State != "withdrawn" {
				t.Fatal("the page still promises the suggestion")
			}
			if r.svc.answerSuggestion(t.Context(), p, proposalRequestID, panel.Event, "accept", "", nil) == nil {
				t.Fatal("accepted a suggestion that cannot go live")
			}
			checkSuggestionArchive(t, r, proposalRequestID, "closed")
		})
	}
}

func TestSuggestionRetentionTurnedOffDuringWork(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	finishSuggestionOrder(t, r)
	r.idle(t, "awaiting review")
	checkSuggestionArchive(t, r, proposalRequestID, "work")
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "disable", "")
	checkSuggestionArchive(t, r, proposalRequestID, "closed")
}

// Turning new suggestions off does not cancel a later yes to a finished one.
func TestSuggestionReviewYesWithSuggestionsOff(t *testing.T) {
	r, p := newSuggestion(t)
	readySuggestion(t, r, p)
	choose := func(action string) {
		t.Helper()
		suggestionChoice(t, r, p, suggestionState(t, r, p).Event, action, "")
	}
	choose("disable")
	r.idle(t, "suggestions off")
	choose("accept")
	l := claimSuggestion(t, r, "publish")
	choose("disable")
	r.refuses(t, "stopped after the yes", workStopped, l)
	r.release(t, l, "paused")
	choose("enable")
	publishSuggestion(t, r, claimSuggestion(t, r, "publish"))
	choose("disable")
	r.idle(t, "no new suggestion")
	if panel := suggestionState(t, r, p); len(panel.Items) != 1 || panel.Items[0].State != "live" {
		t.Fatal("one yes started another suggestion")
	}
}

func TestSuggestionLeaseClaimUsesTheCurrentDescription(t *testing.T) {
	r, p := newSuggestion(t)
	earlier := r.submit(t, "An old wish.")
	r.reviseFeature(t, earlier, 1)
	fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE id=$1`, earlier)
	r.reviseFeature(t, proposalRequestID, 1)
	suggestionChoice(t, r, p, 0, "enable", "")
	task := buildSuggestion(t, r).Suggestion
	const current = "Another fictional brief"
	if task.Goals != current || len(task.History) != 1 || !strings.HasSuffix(task.History[0], ": "+current) {
		t.Fatalf("the worker reads replaced text: %q %q", task.Goals, task.History)
	}
}

// A customer who has used their share must not hide the customers after them.
func TestSuggestionLeaseClaimReadsEveryChoice(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	trial(t, r.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `ALTER TABLE portal_suggestion_events DISABLE TRIGGER USER, DROP CONSTRAINT portal_suggestion_events_project_client_id_fkey;
 CREATE OR REPLACE FUNCTION public.portal_suggestion_enabled(item text, workspace text)
 RETURNS boolean LANGUAGE sql STABLE AS 'SELECT true';
 INSERT INTO portal_suggestion_events(project,client_id,state) SELECT 'project-'||n,'customer-'||n,'enable' FROM generate_series(1,60) n`)
		var found int
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM ("+nextSuggestion+") c").Scan(&found); err != nil || found != 61 {
			t.Fatalf("read %d choices: %v", found, err)
		}
	})
}
