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
	fixtureExec(t, owner, "ALTER TABLE portal_order_charges DROP COLUMN void_at")
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+1, migrationChecksum(archiveMigration()))
}
