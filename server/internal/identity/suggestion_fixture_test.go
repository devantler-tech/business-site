package identity

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func rewindSuggestionsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindAutomaticFixture(t, owner)
	// Restore the public wrapper that follows the private question checker.
	_, wrapper, _ := strings.Cut(questionMigration(), "REVOKE ALL ON FUNCTION "+questionRelease)
	fixtureExec(t, owner, paceLeaseRoutine(wrapper, "portal_release_work_checked")+
		paceLeaseRoutine(buildRequestReviewSchema(), "portal_pace_work_candidate")+
		paceLeaseRoutine(earlierOrderEndsSchema, "portal_pace_work_authority")+
		paceLeaseRoutine(reviewHistory, "portal_record_work_review")+paceLeaseRoutine(reviewHistory, "portal_next_work_review")+
		projectInventoryBeforeSuggestions()+paceLeaseRoutine(projectArchiveSchema, "portal_project_close_reason")+
		`DROP TRIGGER portal_suggestions_closed ON portal_project_archives;
 DROP TRIGGER portal_suggestions_closed ON portal_workspace_archives;
 DROP TRIGGER portal_suggestions_closed ON portal_suggestion_events;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_project_archives;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_archives;
 DROP FUNCTION public.portal_suggestions_closed(),public.portal_suggestion_pending(text);
 DROP FUNCTION `+suggestionCalls+","+suggestionFunding+`;
 ALTER TABLE portal_work_notices DROP CONSTRAINT portal_work_notices_kind_check,
 ADD CONSTRAINT portal_work_notices_kind_check CHECK (kind IN ('delivery','question'));
 DROP TRIGGER portal_work_queue_revision_changed ON portal_project_handoffs;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_delivery_checks;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_delivery_answers;
 DROP TABLE portal_suggestion_events;`)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeSuggestions())+1, migrationChecksum(suggestionMigration()))
}

func suggestionFlags() map[string]memprovider.InMemoryFlag {
	f := deliveryFlags()
	for _, key := range []string{"portal-pace-suggestions", "portal-pace-work"} {
		f[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return f
}

func newSuggestion(t *testing.T) (*reportFixture, Principal) {
	t.Helper()
	r := newReport(t, true)
	installSuggestionFixture(t, r.svc)
	setEligibilityFlags(t, r.browserFixture, suggestionFlags())
	return r, deliveryClient(t, r.queueFixture)
}

func suggestionChoice(t *testing.T, r *reportFixture, p Principal, event int64, action, details string) {
	t.Helper()
	if err := r.svc.answerSuggestion(t.Context(), p, proposalRequestID, event, action, details, nil); err != nil {
		t.Fatalf("answer %s: %v", action, err)
	}
}

func suggestionState(t *testing.T, r *reportFixture, p Principal) suggestionPanel {
	t.Helper()
	panel, err := r.svc.readSuggestions(t.Context(), p, proposalRequestID)
	if err != nil {
		t.Fatal(err)
	}
	return panel
}

func buildSuggestion(t *testing.T, r *reportFixture) *workLease {
	t.Helper()
	ctx := t.Context()
	r.idle(t, "review before discovery")
	item, err := r.svc.nextWorkReview(ctx, r.reader, admitted)
	if err != nil || item == nil {
		t.Fatalf("missing review: %v", err)
	}
	if err := r.svc.recordWorkReview(ctx, r.reader, workReviewVerdict{item.Token, "feature", "", "Within scope."}, admitted); err != nil {
		t.Fatal(err)
	}
	return claimSuggestion(t, r, "build")
}

func claimSuggestion(t *testing.T, r *reportFixture, step string) *workLease {
	t.Helper()
	lease, err := r.svc.claimWork(t.Context(), r.worker, secret(), admitted)
	if err != nil || lease == nil || lease.Suggestion == nil || lease.Suggestion.Step != step || lease.Suggestion.Project != proposalRequestID {
		t.Fatalf("missing %s work: %+v %v", step, lease, err)
	}
	return lease
}

func offerSuggestion(t *testing.T, r *reportFixture, l *workLease, idea string) workRelease {
	t.Helper()
	receipt := fictionalSuggestion(t, r.worker, l)
	receipt.Idea = workProofDigest(idea)
	return workRelease{Key: secret(), Fence: l.Fence, Event: l.Event, Outcome: "paused", Note: "Checked preview",
		Preview: signSuggestionReceipt(t, installSuggestionFixture(t, r.svc), suggestionPreviewDomain, receipt)}
}

func readySuggestion(t *testing.T, r *reportFixture, p Principal) int64 {
	t.Helper()
	suggestionChoice(t, r, p, 0, "enable", "")
	lease := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, lease, "menu"), admitted); err != nil {
		t.Fatal("preview", err)
	}
	panel := suggestionState(t, r, p)
	if len(panel.Items) != 1 || panel.Items[0].State != "ready" || panel.Items[0].Preview.URL == "" {
		t.Fatalf("missing preview: %+v", panel)
	}
	return panel.Event
}
