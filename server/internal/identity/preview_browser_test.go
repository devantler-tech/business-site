package identity

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestPreviewRoutesAreClosedOnTheOrdinaryPortal(t *testing.T) {
	b := newBrowserFixture(t)
	b.as(customerSubject)
	b.finish(b.startInvited(customerSubject, "fixture-customer", "client"))
	form := url.Values{"csrf_token": {b.csrf("/portal/")}, "lang": {"en"}}
	for _, path := range []string{"/portal/preview", "/portal/preview/leave"} {
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusNotFound {
			t.Errorf("ordinary portal exposed a preview action: status %d", status)
		}
	}
}

func TestMainPortalRefusesToCreatePracticeMembership(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	form := url.Values{"csrf_token": {b.csrf("/portal/operator")}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, "/portal/preview", form, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("the main portal accepted a practice request: %d", status)
	}
	var fictional bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=$1)`, previewWorkspace).Scan(&fictional); err != nil || fictional {
		t.Fatalf("the main database contains a fictional membership: %t, %v", fictional, err)
	}
}

func TestOrdinaryProvisioningReservesTheFictionalWorkspace(t *testing.T) {
	b := newBrowserFixture(t)
	invitation := Invitation{b.svc.broker.issuer, customerSubject, previewWorkspace, "client", time.Now().Add(time.Hour)}
	if err := b.svc.Invite(t.Context(), invitation); !errors.Is(err, ErrDenied) {
		t.Fatalf("ordinary provisioning accepted the reserved demo workspace: %v", err)
	}
	if validCustomerWorkspace(previewWorkspace) {
		t.Fatal("operator provisioning accepted the reserved demo workspace")
	}
}
