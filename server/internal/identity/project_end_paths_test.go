package identity

import (
	"net/http"
	"testing"
)

// The 30 days protect collection when closing a workspace. A member can
// still collect the delivery later if the workspace stays open.
func TestCodeCollectionAfterTheHostingWindow(t *testing.T) {
	b, _ := projectCodeFixture(t, true)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_project_handoffs SET verified_at=now()-interval '6 months'`)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '4 months','stripe' FROM portal_orders`)
	collectDeliveredCode(t, b)
}

// A card refund changes the payment record. It does not withdraw the
// order or undo a complete delivery.
func TestCodeCollectionAfterCardRefunds(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(375000, "dkk"))
	code := &collectionFixture{}
	if err := b.svc.LinkProjectCode(code); err != nil {
		t.Fatal(err)
	}
	setFlags := func(on bool) {
		setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-project-progress", "portal-project-code", "portal-project-handover"),
			[]any{true, true, true, true, true, true, true, true, true, true, on})
	}
	setFlags(false)
	client := b.client
	b.client = triageSignIn(t, b, "code-operator", "operator-workspace", "operator")
	seedProjectHandoffReady(t, migrationDB(t))
	confirmProjectHandoff(t, b, "/portal/operator/requests/"+proposalRequestID)
	b.client = client

	refundSession(t, b, fake, "evt_part", 375000, 100000)
	collectDeliveredCode(t, b)
	setFlags(true)
	collectDeliveredCode(t, b)
	if len(code.paid) != 1 {
		t.Fatal("missing paid work after a partial refund")
	}
	setFlags(false)
	refundSession(t, b, fake, "evt_all", 375000, 375000)
	collectDeliveredCode(t, b)
	setFlags(true)
	collectDeliveredCode(t, b)
	if len(code.paid) != 0 {
		t.Fatal("work included after a full refund")
	}
	if got := codeDownloads(t); got != 4 {
		t.Fatalf("recorded %d downloads after two refunds", got)
	}
}

func collectDeliveredCode(t *testing.T, b *browserFixture) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, codeCustomerPath+"?lang=en"), "code")
	status, body, _ := b.request(http.MethodPost, codeCustomerPath+"/code", form, b.site.URL)
	if status != http.StatusOK || body != "fictional zip" {
		t.Fatalf("expected the delivered ZIP, got status %d", status)
	}
}
