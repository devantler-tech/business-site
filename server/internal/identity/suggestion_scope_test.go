package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkEligibilitySuggestionBelongsToOneCustomer(t *testing.T) {
	r, p := newSuggestion(t)
	ctx := t.Context()
	event := readySuggestion(t, r, p)
	otherID := secret()
	order := seedPaceSponsor(t, r.queueFixture, otherID, "other-bakery", time.Now())
	// This sponsor fixture otherwise represents a legacy order without a service agreement.
	fixtureExec(t, r.owner, "UPDATE portal_orders SET service_content_format=2 WHERE id=$1", order)
	other := authenticateExistingMember(t, r.browserFixture, "client-of-other-bakery")
	if !suggestionState(t, r, p).Paid {
		t.Fatal("missing original choice")
	}
	own, err := r.svc.readSuggestions(ctx, other, otherID)
	if err != nil || !own.Paid || len(own.Items) != 0 {
		t.Fatal("other project", own.Paid, len(own.Items), err)
	}
	denied, err := r.svc.readSuggestions(ctx, other, proposalRequestID)
	if err != nil || denied.Event != 0 || denied.Paid || len(denied.Items) != 0 {
		t.Fatal("revealed another project's suggestion", err)
	}
	for _, action := range []string{"accept", "refuse", "disable", "change"} {
		details := ""
		if action == "change" {
			details = "Show a new picture."
		}
		if err := r.svc.answerSuggestion(ctx, other, proposalRequestID, event, action, details, nil); err == nil {
			t.Fatalf("other customer could %s", action)
		}
	}
	if err := r.svc.answerSuggestion(ctx, other, otherID, event, "accept", "", nil); err == nil {
		t.Fatal("replayed the event on a different project")
	}
	if panel := suggestionState(t, r, p); panel.Event != event || panel.Items[0].State != "ready" {
		t.Fatal("changed the original choice")
	}
	suggestionChoice(t, r, p, event, "accept", "")
}

func TestWorkLeaseClaimSuggestionChecksTheLastSwitch(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	checked := false
	_, err := r.svc.claimWork(t.Context(), r.worker, secret(), func(ctx context.Context, tx pgx.Tx) error {
		var started bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_suggestion_events WHERE state='build')`).Scan(&started); err != nil {
			return err
		}
		if started {
			checked = true
			setEligibilityFlags(t, r.browserFixture, without(suggestionFlags(), "portal-pace-suggestions"))
		}
		return nil
	})
	if !checked || !errors.Is(err, workStopped) {
		t.Fatal("switch closed during the last check", err)
	}
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	if len(suggestionState(t, r, p).Items) != 0 {
		t.Fatal("kept the draft")
	}
}

func TestWorkLeaseClaimSuggestionAfterPaceStops(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	waiting, resume := holdDiscovery(t, r)
	fixtureExec(t, r.owner, `INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject)
 VALUES($1,'pace-slow',date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')-interval '1 month',$2,$3)`, r.order, p.issuer, p.subject)
	resume()
	if got := <-waiting; got.err != nil || got.lease != nil {
		t.Fatal("work after cancellation", got.err)
	}
	r.idle(t, "ended Pace")
	if panel := suggestionState(t, r, p); panel.Paid || len(panel.Items) != 0 {
		t.Fatal("kept discovery after Pace ended")
	}
}
