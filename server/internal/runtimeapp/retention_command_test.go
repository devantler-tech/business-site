package runtimeapp

import (
	"strings"
	"testing"
)

// TestActualExecutableRetentionPurge runs the exclusive purge as the migration
// role against a migrated database: a former client whose memberships ended
// more than three years ago goes, a current one stays, as does an undecided
// report of illegal content beside a closed one, and anything but its two
// arguments is refused before connecting. A deletion that fails fails the
// command and says how much went before it.
func TestActualExecutableRetentionPurge(t *testing.T) {
	file, pool, _ := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	if output, err := runMigrationCommand(t, binary, "--retention-purge", "--migration-database-file", file); err == nil || output != "portal retention purge failed\n" {
		t.Fatalf("a schema not yet migrated was purged: %q", output)
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("fixture migration failed")
	}
	for _, statement := range []string{
		"INSERT INTO portal_memberships VALUES('https://fixture.invalid','former','client-former','client',true)",
		"INSERT INTO portal_memberships VALUES('https://fixture.invalid','current','client-current','client',false)",
		"INSERT INTO portal_contacts(client_id,name,email,revision) VALUES('client-former','Fictional former client','former@example.invalid',1)",
		"UPDATE portal_membership_transitions SET recorded_at=now()-interval '3 years 1 day'",
		"INSERT INTO portal_issue_reports(id,received_at,kind,locale,category,location,reason,reporter_name,reporter_email,input_hash) SELECT repeat(letter,26),now()-interval '2 years','hosting','en','child-safety','https://fixture.invalid','Fictional report','','',decode(repeat('00',32),'hex') FROM unnest(ARRAY['A','B']) letter",
		"INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress,recorded_at) VALUES(repeat('A',26),1,'no-restriction','Fictional facts','','','Fictional redress',now()-interval '1 year 1 day')",
	} {
		if _, err := pool.Exec(t.Context(), statement); err != nil {
			t.Fatal("retention fixture write failed", err)
		}
	}
	for _, args := range [][]string{
		{"--retention-purge"},
		{"--retention-purge", "--migration-database-file", file, "--migrate"},
		{"--retention-purge", "--migration-database-file", file, "--runtime-role", "portal_web"},
		{"--retention-purge", "--retention-purge", "--migration-database-file", file},
		{"--retention-purge", "--migration-database-file", "relative"},
		{"--retention-purge", "--migration-database-projection", "relative"},
		{"--retention-purge", "--migration-database-file", file, "--migration-database-projection", file},
		{"--retention-purge", "--migration-database-projection", file, "--migration-database-projection", file},
	} {
		if output, err := runMigrationCommand(t, binary, args...); err == nil || output != "portal retention purge failed\n" {
			t.Errorf("%v was admitted: %q", args, output)
		}
	}
	output, err := runMigrationCommand(t, binary, "--retention-purge", "--migration-database-file", file)
	if err != nil || output != "portal retention purge completed: 1 former clients, 1 closed content reports\n" {
		t.Fatalf("purge did not complete: %q %v", output, err)
	}
	var former, current int
	if err := pool.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM portal_contacts WHERE client_id='client-former')+(SELECT count(*) FROM portal_memberships WHERE client_id='client-former'),(SELECT count(*) FROM portal_memberships WHERE client_id='client-current')").Scan(&former, &current); err != nil || former != 0 || current != 1 {
		t.Fatalf("purge kept the former client or removed the current one: %d %d %v", former, current, err)
	}
	var kept string
	if err := pool.QueryRow(t.Context(), "SELECT string_agg(id,',') FROM portal_issue_reports").Scan(&kept); err != nil || kept != strings.Repeat("B", 26) {
		t.Fatalf("purge kept the closed report or removed the undecided one: %q %v", kept, err)
	}
	for _, statement := range []string{
		"INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress,recorded_at) VALUES(repeat('B',26),1,'no-restriction','Fictional facts','','','Fictional redress',now()-interval '1 year 1 day')",
		"INSERT INTO portal_memberships VALUES('https://fixture.invalid','later','client-later','client',true)",
		"UPDATE portal_membership_transitions SET recorded_at=now()-interval '3 years 1 day' WHERE client_id='client-later'",
		"CREATE FUNCTION fixture_refuse() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'private fixture detail'; END$$",
		"CREATE TRIGGER fixture_refuse BEFORE DELETE ON portal_issue_reports FOR EACH ROW EXECUTE FUNCTION fixture_refuse()",
	} {
		if _, err := pool.Exec(t.Context(), statement); err != nil {
			t.Fatal("failing retention fixture write failed", err)
		}
	}
	output, err = runMigrationCommand(t, binary, "--retention-purge", "--migration-database-file", file)
	if err == nil || output != "portal retention purge incomplete: 1 former clients, 0 closed content reports\nportal retention purge failed\n" {
		t.Fatalf("a refused deletion passed as success or stopped the other one: %q %v", output, err)
	}
}
