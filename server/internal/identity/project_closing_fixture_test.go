package identity

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindProjectClosing(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, paceLeaseRoutine(suggestionMigration(), "portal_project_close_reason")+
		paceLeaseRoutine(deletionRoutines, "portal_project_delete_service")+
		paceLeaseRoutine(deletionRoutines, "portal_project_delete_preview")+
		paceLeaseRoutine(deletionRoutines, "portal_delete_project")+
		`DROP FUNCTION public.portal_project_paid(text[],text[]),public.portal_order_owed(text);`)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeSuggestions())+4, migrationChecksum(projectClosingMigration()))
}
