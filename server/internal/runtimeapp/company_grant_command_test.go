package runtimeapp

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestActualMigrationCanGrantCompanyWorkspace(t *testing.T) {
	file, pool, database := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	const failure = "company workspace grant failed\n"
	const success = "company workspace grant recorded\n"
	const command = "--grant-company-workspace"
	grant := []string{command, "--migration-database-file", file}
	refused := func(args ...string) {
		t.Helper()
		if output, err := runMigrationCommand(t, binary, args...); err == nil || output != failure {
			t.Fatalf("the company grant did not refuse: %q, %v", output, err)
		}
	}
	refused(grant...)
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file,
		"--runtime-role", "portal_runtime"); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("company grant fixture could not migrate")
	}
	refused(grant...)
	refused(command+"=false", "--migration-database-file", file)
	refused(command, command, "--migration-database-file", file)
	refused(append(grant, "--migrate")...)

	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ('https://fixture.invalid','another-customer','ordinary-customer','client'),
        ('https://fixture.invalid','fixture-staff','devantler-tech','operator')`); err != nil {
		t.Fatal(err)
	}
	runtime := *database
	runtime.User = url.UserPassword("portal_runtime", "fixture-only")
	runtimeFile := filepath.Join(filepath.Dir(file), "runtime-connection")
	if err := os.WriteFile(runtimeFile, []byte(runtime.String()), 0600); err != nil {
		t.Fatal(err)
	}
	refused(command, "--migration-database-file", runtimeFile)
	for range 2 {
		if output, err := runMigrationCommand(t, binary, grant...); err != nil || output != success {
			t.Fatalf("the migration owner could not grant the company workspace: %q, %v", output, err)
		}
	}
	var onlyCompany bool
	if err := pool.QueryRow(ctx, `SELECT array_agg(workspace_id)=ARRAY['devantler-tech']::text[]
 FROM portal_internal_funding_workspaces`).Scan(&onlyCompany); err != nil || !onlyCompany {
		t.Fatalf("the grant was missing or included another workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM portal_internal_funding_workspaces;
 INSERT INTO portal_workspace_settings(workspace_id, closed_at) VALUES ('devantler-tech', now())`); err != nil {
		t.Fatal(err)
	}
	refused(grant...)
	var remaining int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM portal_internal_funding_workspaces").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("a closed company workspace was granted: %d, %v", remaining, err)
	}
}
