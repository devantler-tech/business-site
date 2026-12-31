package identity

import (
	"strconv"
	"testing"
)

func TestWorkLeaseAutomaticSuggestionArchive(t *testing.T) {
	r, p := newSuggestion(t)
	event := automaticSuggestion(t, r, p)
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "undo", strconv.FormatInt(event, 10))
	undo := suggestionState(t, r, p)
	if !undo.Automatic || len(undo.Items) != 1 || undo.Items[0].State != "undo" || undo.Items[0].URL == "" {
		t.Fatal("missing undo request or automatic setting")
	}
	request := undo.Items[0].URL
	if suggestionWorkCount(t, r.owner, request) != 1 {
		t.Fatal("the undo request does not count its suggestion")
	}
	finishSuggestionOrder(t, r)
	checkSuggestionArchive(t, r, proposalRequestID, "work")
	fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE id=$1`, request)
	// Closing must revoke the earlier choice even while automatic work is off.
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	checkSuggestionArchive(t, r, proposalRequestID, "closed")
	checkSuggestionArchive(t, r, proposalRequestID, "reopened")
	setEligibilityFlags(t, r.browserFixture, automaticFlags())
	panel := suggestionState(t, r, p)
	if !panel.Paid || panel.Enabled || panel.Automatic || panel.AutoPaused || panel.Event <= undo.Event {
		t.Fatal("reopening restored automatic work")
	}
	suggestionChoice(t, r, p, panel.Event, "enable", "")
	panel = suggestionState(t, r, p)
	if !panel.Enabled || panel.Automatic || panel.AutoPaused {
		t.Fatal("a new manual choice reused automatic permission")
	}
}

func TestWorkLeaseAutomaticClosedProjectMail(t *testing.T) {
	r, p := newSuggestion(t)
	m := mailFixture(t, r.browserFixture)
	automaticSuggestion(t, r, p)
	finishSuggestionOrder(t, r)
	checkSuggestionArchive(t, r, proposalRequestID, "closed")
	if messages := deliverFixtureMail(t, r.browserFixture, m); len(messages) != 0 {
		t.Fatal("sent a link to a closed project")
	}
}
