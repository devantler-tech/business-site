package runtimeapp

import (
	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
)

func TestMigrationSuggestionHistoryIsAppendOnly(t *testing.T) {
	ctx := t.Context()
	db := runtimeFixtureDatabase(t)
	owner := prepareConstructorDatabase(t, db)
	runtime, err := pgxpool.New(ctx, db.String())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if identity.CheckRuntimeRole(ctx, runtime) != nil || !migrationRoleAllowed(ctx, owner, true) {
		t.Fatal("incomplete suggestion migration")
	}
	for _, statement := range []string{
		"GRANT UPDATE ON portal_suggestion_events TO portal_runtime",
		"REVOKE INSERT ON portal_suggestion_events FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_paid(text,text) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_notice_current(bigint,boolean) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_automatic_consent(text,text) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_automatic_allowed(text) FROM portal_runtime",
		"GRANT EXECUTE ON FUNCTION portal_suggestion_funding(text,text,timestamptz) TO portal_runtime",
		"GRANT EXECUTE ON FUNCTION portal_suggestion_pending(text) TO portal_runtime",
		"GRANT EXECUTE ON FUNCTION portal_suggestions_closed() TO portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_pause(text,bigint,text) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_enabled(text,text) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_window(text,timestamptz) FROM portal_runtime",
		"REVOKE EXECUTE ON FUNCTION portal_suggestion_registration(text,text,text,uuid,text,text,text,text,text,text) FROM portal_runtime",
		"GRANT EXECUTE ON FUNCTION portal_application_budget(text,timestamptz) TO portal_runtime",
	} {
		if _, err := owner.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
		if identity.CheckRuntimeRole(ctx, runtime) == nil {
			t.Fatal("accepted changed privilege", statement)
		}
		if err := identity.MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
			t.Fatal(err)
		}
		if identity.CheckRuntimeRole(ctx, runtime) != nil {
			t.Fatal("grant repair failed")
		}
	}
	if _, err := owner.Exec(ctx, "ALTER TABLE portal_suggestion_events RENAME TO missing_fixture"); err != nil {
		t.Fatal(err)
	}
	if migrationRoleAllowed(ctx, owner, true) {
		t.Fatal("accepted missing history")
	}
}
