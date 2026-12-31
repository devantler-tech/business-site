package identity

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindArchives(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, "DROP FUNCTION "+deletionCalls+","+strings.Join(deletionInternals, ","))
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+2, migrationChecksum(projectDeletionSchema))
	fixtureExec(t, owner, "DROP FUNCTION "+archiveCalls+","+cleanupOperator+"; DROP TABLE "+archiveTables)
	for name, source := range map[string]string{
		"portal_purge_closed_workspace":    workspaceEarlyDeletionSchema,
		"portal_record_hosting_period":     hostingPeriodRecordSchema,
		"portal_revise_hosting_period":     hostingPeriodReviseSchema,
		"portal_lock_maintenance_decision": maintenanceAuthorizationsSchema,
		"portal_lock_work_slot":            workQueueCallsSchema,
	} {
		restoreFixtureFunction(t, owner, source, "public."+name+"(")
	}
	fixtureExec(t, owner, "ALTER TABLE portal_company_stripe_checkouts DROP COLUMN cancel_at")
	fixtureExec(t, owner, "ALTER TABLE portal_order_charges DROP COLUMN void_at")
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+1, migrationChecksum(archiveMigration()))
}
