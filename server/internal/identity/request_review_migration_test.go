package identity

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Reconstruct the disposable v155 database before running the historical
// upgrades. Restore every replaced routine, including the operator checks.
func rewindRequestReviewFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	_, current, _ := strings.Cut(requestCancellationsSchema, "RENAME TO portal_work_item_unfinished;")
	fixtureExec(t, owner, paceLeaseRoutine(current, "portal_work_item_open")+
		paceLeaseRoutine(projectApprovalSchema, "portal_work_candidates")+
		paceLeaseRoutine(paceReleasesSchema, "portal_pace_work_candidate")+
		paceLeaseRoutine(paceReleaseTables, "portal_pace_release_state")+
		paceLeaseRoutine(paceReleaseTables, "portal_release_pace_feature")+
		paceLeaseRoutine(paceReviewSchema, "portal_pace_review_state")+
		paceLeaseRoutine(paceLeaseSchema, "portal_claim_work")+
		paceLeaseRoutine(projectApprovalSchema, "portal_validate_work_lease_selection")+
		paceLeaseRoutine(projectApprovalSchema, "portal_validate_work_lease_window")+
		paceLeaseRoutine(projectApprovalSchema, "portal_work_window_end")+
		paceLeaseRoutine(paceLeaseSchema, "portal_renew_work")+
		paceLeaseRoutine(projectApprovalSchema, "portal_release_work_checked")+
		paceLeaseRoutine(workQueueCallsSchema, "portal_current_work")+
		paceLeaseRoutine(paceReleaseTables, "portal_pace_read_revision")+
		paceLeaseRoutine(workQueueCallsSchema, "portal_record_work_event")+
		`DROP FUNCTION `+requestReviewCalls+`,
  public.portal_review_agreement(text,text),public.portal_reviewed_work(text,text,text),
  public.portal_reported_fix(text,text,timestamptz),public.portal_reported_fix_current(public.portal_work_leases,timestamptz);
 ALTER TABLE public.portal_work_leases
   DROP COLUMN review_event,DROP COLUMN hosting_period,DROP COLUMN hosting_revision,
   ADD CONSTRAINT portal_work_lease_class CHECK (
    class IN ('project','maintenance','pace')
    AND (class='project')=(approval_id IS NOT NULL)
    AND (class='project')=(approval_generation IS NOT NULL)
    AND (class='maintenance')=(authorization_id IS NOT NULL)
    AND num_nonnulls(order_id,addon_id,charge_period)=CASE WHEN class='pace' THEN 3 ELSE 0 END);
 ALTER TABLE public.portal_work_events
   DROP COLUMN reviewer,DROP COLUMN reviewed_revision,DROP COLUMN reviewed_acceptance,DROP COLUMN reviewed_class,DROP COLUMN customer_reply,DROP COLUMN failed,
   DROP CONSTRAINT portal_work_events_reason_check,
   ADD CONSTRAINT portal_work_events_reason_check CHECK (reason IN ('customer','operator','legal','technology','hosting-price')),
   ADD CONSTRAINT portal_work_event_actor CHECK (
    (fence IS NULL)=(operator_issuer IS NOT NULL) AND (fence IS NULL)=(operator_subject IS NOT NULL));
 DROP TABLE public.portal_card_checkout_preparations;
 DELETE FROM portal_schema_version WHERE version IN (156,157);`)
}
