package identity

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindProjectApprovalFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindCustomerApprovalsFixture(t, owner)
	fixtureExec(t, owner, paceLeaseRoutine(paceQueueCandidatesSchema, "portal_work_candidates")+
		paceLeaseRoutine(paceLeaseSchema, "portal_work_window_end")+
		paceLeaseRoutine(paceLeaseSchema, "portal_validate_work_lease_selection")+
		paceLeaseRoutine(paceLeaseSchema, "portal_validate_work_lease_window")+
		paceLeaseRoutine(paceLeaseSchema, "portal_release_work_checked")+
		paceLeaseRoutine(projectQueueStatusSchema, "portal_project_queue_status")+`
 ALTER TABLE public.portal_work_approvals DROP COLUMN shared_by;
 ALTER TABLE public.portal_proposal_visibility DROP CONSTRAINT portal_work_share;
 DELETE FROM portal_schema_version WHERE version=155;`)
}

func rewindCustomerApprovalsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `DROP TABLE public.portal_customer_approvals;
 DELETE FROM portal_schema_version WHERE version=156;`)
}
