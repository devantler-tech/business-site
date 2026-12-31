package identity

import "testing"

// The activity page can be off after an operator paused work. Pauses
// still apply to discovery and to items already accepted by a customer.
func TestWorkLeaseClaimSuggestionPauseProject(t *testing.T)  { checkSuggestionPause(t, "project") }
func TestWorkLeaseClaimSuggestionPauseCustomer(t *testing.T) { checkSuggestionPause(t, "customer") }
func TestWorkLeaseClaimSuggestionPauseEveryone(t *testing.T) { checkSuggestionPause(t, "all") }

func checkSuggestionPause(t *testing.T, scope string) {
	t.Helper()
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	r.setPause(t, proposalRequestID, scope, true)
	r.idle(t, "no discovery")
	if len(suggestionState(t, r, p).Items) != 0 {
		t.Fatal("started discovery during a pause")
	}
	r.setPause(t, proposalRequestID, scope, false)
	l := buildSuggestion(t, r)
	preview := offerSuggestion(t, r, l, "menu")
	if err := r.svc.releaseWork(t.Context(), r.worker, preview, admitted); err != nil {
		t.Fatal("preview after continuing", err)
	}
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "accept", "")
	r.setPause(t, proposalRequestID, scope, true)
	r.idle(t, "accepted change is on hold")
	if r.svc.suggestionCurrent(t.Context(), r.pool, l) {
		t.Fatal("paused work has a publication window")
	}
	r.setPause(t, proposalRequestID, scope, false)
	publishSuggestion(t, r, claimSuggestion(t, r, "publish"))
}

func holdDiscovery(t *testing.T, r *reportFixture) (<-chan claimResult, func()) {
	t.Helper()
	blocked, resume := r.pause(t, "SELECT coalesce(public.portal_suggestion_window", 1)
	waiting := r.claimLater(raceContext(t), r.worker, secret(), admitted)
	reached(t, blocked, waiting)
	return waiting, resume
}

// The operator can pause all work from another project's page while a claim looks for an idea.
func TestWorkLeaseClaimSuggestionPauseDuringDiscovery(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	waiting, resume := holdDiscovery(t, r)
	fixtureExec(t, r.owner, `INSERT INTO portal_work_pauses(paused,operator_incarnation,submission_key) VALUES(true,$1::uuid,$2)`,
		r.operator.membershipIncarnation, secret())
	resume()
	if got := <-waiting; got.err != nil || got.lease != nil || len(suggestionState(t, r, p).Items) != 0 {
		t.Fatal("discovery survived the pause", got.err)
	}
}

// Both take the project lock, so a pause on the same project waits for the claim and then holds its work.
func TestWorkLeaseClaimSuggestionPauseAfterDiscovery(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	waiting, resume := holdDiscovery(t, r)
	paused := make(chan struct{})
	go func() {
		defer close(paused)
		r.setPause(t, proposalRequestID, "project", true)
	}()
	waitForFixtureProposalWrite(raceContext(t), t, r.pool, proposalRequestID)
	resume()
	if got := <-waiting; got.err != nil || got.lease != nil {
		t.Fatal("the claim did not finish before the pause", got.err)
	}
	<-paused
	r.idle(t, "the project is on hold")
}

func TestRetentionSuggestionNoticeAfterPause(t *testing.T) {
	for _, step := range []string{"due", "reminder", "never sent", "later reminder"} {
		t.Run(step, func(t *testing.T) {
			r, _, _, send := suggestionMailFixture(t, "en")
			sent := 0
			if step == "reminder" || step == "later reminder" {
				sent = 1
				send(sent)
			}
			if step == "reminder" {
				ageSuggestionPreview(t, r, 336)
			}
			r.setPause(t, proposalRequestID, "all", true)
			if step == "due" {
				send(0)
			}
			r.setPause(t, proposalRequestID, "all", false)
			send(sent)
			if step == "later reminder" {
				fixtureExec(t, r.owner, `UPDATE portal_work_pauses SET recorded_at=recorded_at-interval '2 days'`)
				ageSuggestionPreview(t, r, 336)
				send(sent + 1)
			}
		})
	}
}
