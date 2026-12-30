package identity

import "testing"

func TestWorkLeaseAutomaticPausePreservesConsent(t *testing.T) {
	for _, scope := range []string{"project", "customer", "all"} {
		t.Run(scope, func(t *testing.T) {
			r, p := newSuggestion(t)
			enableAutomatic(t, r, p)
			automaticBuild(t, r, "menu")
			l := claimSuggestion(t, r, "publish")
			r.setPause(t, proposalRequestID, scope, true)
			if r.svc.suggestionCurrent(t.Context(), r.pool, l) {
				t.Fatal("advance approval bypassed a pause")
			}
			proof := signedSuggestionDelivery(t, r.svc, r.worker, l, l.Suggestion.Reference)
			input := workRelease{Key: secret(), Fence: l.Fence, Event: l.Event, Outcome: "ready", Note: "Checked", Reference: l.Suggestion.Reference, Proof: proof}
			if r.svc.releaseWork(t.Context(), r.worker, input, admitted) == nil {
				t.Fatal("published through a pause")
			}
			r.idle(t, "automatic work was paused")
			r.setPause(t, proposalRequestID, scope, false)
			fresh := claimSuggestion(t, r, "publish")
			if !fresh.Suggestion.Automatic || fresh.Fence == l.Fence {
				t.Fatal("old lease revived or consent lost")
			}
			publishSuggestion(t, r, fresh)
		})
	}
}
