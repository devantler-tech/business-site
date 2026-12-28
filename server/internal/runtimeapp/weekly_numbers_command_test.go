package runtimeapp

import (
	"strings"
	"testing"
)

// TestActualExecutableWeeklyNumbers runs the report as the migration role. Before the
// migration every number is unknown and the command fails; after it, an empty portal
// reports zeros. Anything but its two arguments is refused before connecting.
func TestActualExecutableWeeklyNumbers(t *testing.T) {
	file, _, _ := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	const failure = "weekly business numbers failed\n"
	report := []string{"--weekly-numbers", "--migration-database-file", file}
	output, err := runMigrationCommand(t, binary, report...)
	if err == nil || !strings.HasSuffix(output, failure) || !strings.Contains(output, "\nrequests unknown unknown\n") || strings.Contains(output, " 0") {
		t.Fatalf("numbers without their tables did not stay unknown: %q, %v", output, err)
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("fixture migration failed")
	}
	for _, args := range [][]string{
		{"--weekly-numbers"},
		{"--weekly-numbers=false", "--migration-database-file", file},
		{"--weekly-numbers", "--weekly-numbers", "--migration-database-file", file},
		{"--weekly-numbers", "--migration-database-file", file, "--migrate"},
		{"--weekly-numbers", "--migration-database-file", file, "--migration-database-projection", file},
	} {
		if output, err := runMigrationCommand(t, binary, args...); err == nil || output != failure {
			t.Errorf("%v was admitted: %q", args, output)
		}
	}
	if output, err := runMigrationCommand(t, binary, "--weekly-numbers", "--migration-database-file", "relative"); err == nil || output != "weekly-numbers/v1 unknown\n"+failure {
		t.Errorf("an unusable connection file was admitted: %q", output)
	}
	output, err = runMigrationCommand(t, binary, report...)
	if err != nil || !strings.HasPrefix(output, "weekly-numbers/v1 week=") || !strings.Contains(output, "\nrequests 0 0\n") || !strings.Contains(output, "\npaid-dkk 0.00 0.00\n") {
		t.Fatalf("an empty portal did not report zeros: %q, %v", output, err)
	}
}
