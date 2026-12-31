package identity

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindRegistrationSuggestions(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindCustomerIntroductionsFixture(t, owner)
	restoreFixtureFunction(t, owner, operatorRequestWaitTimingSchema, "public.portal_completed_operator_waits")
	fixtureExec(t, owner, "DROP FUNCTION "+technicalHoldTimingFunction+","+completedWorkHoldsFunction)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=173 AND checksum=$1", migrationChecksum(technicalHoldTimingMigration()))
	rewindProjectClosing(t, owner)
	fixtureExec(t, owner, paceLeaseRoutine(suggestionMigration(), "portal_pace_work_candidate")+paceLeaseRoutine(paceReleaseTables, "portal_pace_work_facts")+
		paceLeaseRoutine(suggestionTables, "portal_suggestion_paid")+paceLeaseRoutine(automaticMigration(), "portal_suggestion_window")+
		paceLeaseRoutine(suggestionMigration(), "portal_next_work_review")+
		`DROP FUNCTION `+applicationAuthority+","+applicationBudget+`;
 ALTER TABLE portal_suggestion_events DROP COLUMN source_repository,DROP COLUMN source_operator,
 DROP COLUMN source_pace,DROP COLUMN source_minor,DROP COLUMN source_automatic;`)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=$1 AND checksum=$2", len(beforeSuggestions())+3, migrationChecksum(registrationMigration()))
}
