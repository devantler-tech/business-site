package runtimeapp

import (
	"testing"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Verify both sides of the migration contract on a fresh isolated database.
func verifyWorkSchema(t *testing.T, privateTable, publicFunction, privateFunction string) {
	t.Helper()
	ctx := t.Context()
	database := runtimeFixtureDatabase(t)
	owner := prepareConstructorDatabase(t, database)
	runtime, err := pgxpool.New(ctx, database.String())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	check := func() {
		t.Helper()
		if !migrationRoleAllowed(ctx, owner, true) || identity.CheckSchemaCurrent(ctx, runtime) != nil || identity.CheckRuntimeRole(ctx, runtime) != nil {
			t.Fatal("wrong owner, schema or runtime grants")
		}
	}
	check()
	for _, change := range []string{
		"GRANT SELECT ON " + privateTable + " TO portal_runtime",
		"REVOKE EXECUTE ON FUNCTION " + publicFunction + " FROM portal_runtime",
		"GRANT EXECUTE ON FUNCTION " + privateFunction + " TO portal_runtime",
	} {
		if _, err := owner.Exec(ctx, change); err != nil {
			t.Fatal(err)
		}
		if identity.CheckRuntimeRole(ctx, runtime) == nil {
			t.Fatal("accepted incorrect permissions", change)
		}
		if err := identity.MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
			t.Fatal(err)
		}
		check()
	}
	if _, err := owner.Exec(ctx, "ALTER TABLE "+privateTable+" RENAME TO absent_fixture_table"); err != nil {
		t.Fatal(err)
	}
	if migrationRoleAllowed(ctx, owner, true) {
		t.Fatal("accepted a missing private table")
	}
}

func TestMigrationDeliverySchemaAndRole(t *testing.T) {
	verifyWorkSchema(t, "portal_delivery_checks", "public.portal_delivery_history(timestamptz)",
		"public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text,text)")
}
