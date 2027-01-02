package identity

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindProposalDeclineReasonsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindTechnicalHoldRequestTiming(t, owner)
	fixtureExec(t, owner, `ALTER TABLE public.portal_invoice_mails DROP COLUMN last_failure;
 DROP TABLE public.portal_repository_check_days;
 DELETE FROM portal_schema_version WHERE version IN (180,181);`)
	fixtureExec(t, owner, `DROP FUNCTION `+approvedDeliveryRecordFunction+`;
 ALTER TABLE public.portal_work_approvals DROP COLUMN approved_delivery;
 DELETE FROM portal_schema_version WHERE version=179;`)
	fixtureExec(t, owner, `DROP TABLE public.portal_account_expiry_receipts,public.portal_account_expiry_warnings;
 DELETE FROM portal_schema_version WHERE version=178;`)
	fixtureExec(t, owner, `ALTER TABLE public.portal_proposal_declines DROP COLUMN reason;
 DELETE FROM portal_schema_version WHERE version=177;`)
}

func TestProposalDeclineReasonMigrationPreservesLegacyInsertsAndDeletion(t *testing.T) {
	b := sharingFixture(t)
	owner := migrationDB(t)
	rewindProposalDeclineReasonsFixture(t, owner)
	const columns = `request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation`
	const values = `SELECT request_id,client_id,version,1,repeat('a',64),repeat('A',26),gen_random_uuid()`
	const proposal = ` FROM portal_proposals WHERE request_id=$1`
	const table = `INSERT INTO portal_proposal_declines(`
	const legacy = table + columns + `) ` + values + proposal
	const current = table + columns + `,reason) ` + values + `,$2` + proposal
	const removeDecline = `DELETE FROM portal_proposal_declines WHERE request_id=$1`
	fixtureExec(t, b.pool, legacy, proposalRequestID)
	if err := Migrate(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	assertStoredDeclineReason(t, b, "")
	fixtureExec(t, owner, removeDecline, proposalRequestID)
	fixtureExec(t, b.pool, legacy, proposalRequestID)
	assertStoredDeclineReason(t, b, "")
	fixtureExec(t, owner, removeDecline, proposalRequestID)
	_, err := b.pool.Exec(t.Context(), current, proposalRequestID, "unlisted")
	refused(t, "23514", "unsupported decline reason", err)
	fixtureExec(t, b.pool, current, proposalRequestID, "fit")
	assertStoredDeclineReason(t, b, "fit")
	_, err = b.pool.Exec(t.Context(), `UPDATE portal_proposal_declines SET reason='other' WHERE request_id=$1`, proposalRequestID)
	refused(t, "42501", "editing a decline reason as the runtime", err)
	fixtureExec(t, owner, `DELETE FROM portal_proposals WHERE request_id=$1`, proposalRequestID)
	if fixtureCount(t, "portal_proposal_declines") != 0 {
		t.Fatal("removing the proposal left the decline behind")
	}
}
