package identity

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func rewindAutomaticFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindRegistrationSuggestions(t, owner)
	fixtureExec(t, owner, paceLeaseRoutine(suggestionTables, "portal_suggestion_enabled")+paceLeaseRoutine(suggestionTables, "portal_suggestion_window")+
		paceLeaseRoutine(suggestionMigration(), "portal_project_inventory")+
		paceLeaseRoutine(suggestionTables, "portal_suggestion_pending")+
		`DROP FUNCTION `+automaticCalls+`;
 ALTER TABLE portal_work_notices DROP CONSTRAINT portal_work_notices_kind_check,
 ADD CONSTRAINT portal_work_notices_kind_check CHECK (kind IN ('delivery','question','suggestion'));
 ALTER TABLE portal_suggestion_events DROP COLUMN automatic,DROP COLUMN live_head,DROP COLUMN consent,
 DROP COLUMN wording,DROP COLUMN language,DROP COLUMN reverses,DROP COLUMN undo_request,
 DROP CONSTRAINT suggestion_states,DROP CONSTRAINT suggestion_setting,
 ADD CONSTRAINT portal_suggestion_events_state_check CHECK (state IN ('enable','disable','build','ready','accepted','changed','refused','withdrawn','live')),
 ADD CONSTRAINT portal_suggestion_events_check CHECK ((feature IS NULL)=(state IN ('enable','disable')));`)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeSuggestions())+2, migrationChecksum(automaticMigration()))
}

func automaticFlags() map[string]memprovider.InMemoryFlag {
	f := suggestionFlags()
	const key = "portal-pace-automatic"
	f[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	return f
}

func enableAutomatic(t *testing.T, r *reportFixture, p Principal) {
	t.Helper()
	setEligibilityFlags(t, r.browserFixture, automaticFlags())
	suggestionChoice(t, r, p, 0, "enable", "")
	panel := suggestionState(t, r, p)
	suggestionChoice(t, r, p, panel.Event, "automatic", panel.Consent("en"))
}

func automaticBuild(t *testing.T, r *reportFixture, idea string) {
	t.Helper()
	l := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, safeAutomaticOffer(t, r, l, idea), admitted); err != nil {
		t.Fatal("automatic preview", err)
	}
}

func publishAutomatic(t *testing.T, r *reportFixture, p Principal, idea string) int64 {
	t.Helper()
	automaticBuild(t, r, idea)
	if state := suggestionState(t, r, p).Items[0].State; state != "automatic" {
		t.Fatal("expected current advance approval", state)
	}
	l := claimSuggestion(t, r, "publish")
	if !l.Suggestion.Automatic {
		t.Fatal("missing automatic publication context")
	}
	publishSuggestion(t, r, l)
	item := suggestionState(t, r, p).Items[0]
	if item.State != "live" || !item.Automatic || item.WorkEvent <= 0 {
		t.Fatalf("missing live item: %+v", item)
	}
	return item.WorkEvent
}

func automaticSuggestion(t *testing.T, r *reportFixture, p Principal) int64 {
	t.Helper()
	enableAutomatic(t, r, p)
	return publishAutomatic(t, r, p, "menu")
}
