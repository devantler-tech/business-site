package identity

import (
	"net/http"
	"testing"
)

// The first claim records the maintainer's share as the sole approval.
// Use the original buyer's browser through the final delivery confirmation.
func TestProgressDeliveryFromSharedOffer(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	lease := q.claims(t, proposalRequestID, "")
	var shared bool
	err := q.owner.QueryRow(t.Context(), `SELECT a.shared_by=$2 FROM portal_work_leases l
 JOIN portal_work_approvals a ON (a.id,a.request_id)=(l.approval_id,l.request_id)
 WHERE l.fence=$1`, lease.Fence, q.operator.membershipIncarnation).Scan(&shared)
	if err != nil || !shared {
		t.Fatal("delivery did not use the original share", err)
	}
	event := deliverFixture(t, q, lease)
	q.signOut()
	q.as("consent-client")
	q.finish(q.start())
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"), "progress-answer")
	form.Set("outcome", "works")

	// The same evidence and customer answer cannot replace a missing grant.
	if err := q.svc.LinkOperators([]string{operatorSubject}); err != nil {
		t.Fatal(err)
	}
	postDelivery(t, q, progressCustomerPath, form, http.StatusConflict)
	assertDeliveryRecords(t, q, 0)
	if still, state, _ := deliveryState(t, q, lease); still != event || state != "waiting" {
		t.Fatal("lost authority consumed the pending delivery")
	}

	if err := q.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	postDelivery(t, q, progressCustomerPath, form, http.StatusSeeOther)
	assertDeliveryRecords(t, q, 1)
	if _, state, reason := deliveryState(t, q, lease); state != "finished" || reason != "" {
		t.Fatal("the customer could not complete the shared project")
	}
}
