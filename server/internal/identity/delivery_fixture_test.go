package identity

import (
	"testing"

	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func deliveryFlags() map[string]memprovider.InMemoryFlag {
	flags := paceQueueFlags()
	for _, key := range []string{"portal-invoice-billing", "portal-project-progress", "portal-work-delivery"} {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

func newDeliveryPace(t *testing.T) (*queueFixture, string) {
	t.Helper()
	q, feature := fundedPaceReview(t, "delivery-operator")
	q.worker = fixtureWorker(q.browserFixture, "pace-worker")
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	return q, feature
}

func deliveryReport(t *testing.T, q *queueFixture, lease *workLease) workRelease {
	t.Helper()
	ref := "https://github.com/" + lease.Repository + "/pull/3"
	return workRelease{Key: secret(), Fence: lease.Fence, Event: lease.Event, Note: "Private check", Outcome: "ready", Reference: ref,
		Proof: signedWorkProof(t, q.svc, q.worker, lease, ref)}
}

func deliveryState(t *testing.T, q *queueFixture, lease *workLease) (int64, string, string) {
	t.Helper()
	var event int64
	var state, reason string
	if err := q.pool.QueryRow(t.Context(), `SELECT event,state,reason FROM public.portal_delivery_history()
 WHERE request_id=$1 AND client_id=$2 AND coalesce(task,'')=$3`, lease.Request, lease.Client, lease.Task).Scan(&event, &state, &reason); err != nil {
		t.Fatal(err)
	}
	return event, state, reason
}

func deliverFixture(t *testing.T, q *queueFixture, lease *workLease) int64 {
	t.Helper()
	if err := q.svc.releaseWork(t.Context(), q.worker, deliveryReport(t, q, lease), admitted); err != nil {
		t.Fatal(err)
	}
	event, state, reason := deliveryState(t, q, lease)
	if reason != "" || lease.Class == workProject && state != "waiting" || lease.Class != workProject && state != "finished" {
		t.Fatalf("unexpected state %s (%s)", state, reason)
	}
	return event
}
