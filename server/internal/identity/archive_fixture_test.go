package identity

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindArchives(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `DROP FUNCTION `+editCalls+`;
 DROP TABLE public.portal_project_titles;
 DROP TRIGGER portal_revision_author ON public.portal_request_revisions;
 DROP FUNCTION public.portal_require_revision_author(),public.portal_project_inventory();
 ALTER FUNCTION public.portal_project_inventory_v163() RENAME TO portal_project_inventory;
 ALTER TABLE public.portal_request_revisions DROP COLUMN operator_incarnation, ALTER COLUMN client_incarnation SET NOT NULL`)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+3, migrationChecksum(editMigration()))
	fixtureExec(t, owner, "DROP FUNCTION "+deletionCalls+","+strings.Join(deletionInternals, ","))
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+2, migrationChecksum(projectDeletionSchema))
	fixtureExec(t, owner, "DROP FUNCTION "+archiveCalls+","+cleanupOperator+"; DROP TABLE "+archiveTables)
	fixtureExec(t, owner, "ALTER TABLE portal_order_charges DROP COLUMN void_at")
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeArchives())+1, migrationChecksum(archiveMigration()))
}
