package identity

import (
	"net/http"
	"strings"
	"testing"
)

func placePaceAgreementForDownload(t *testing.T) (*browserFixture, string, string, string) {
	t.Helper()
	b, _ := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	var change, buyer, body string
	if err := b.pool.QueryRow(t.Context(), `SELECT id, subject, mail_body FROM portal_pace_agreements WHERE order_id=$1`,
		orderID(t, b)).Scan(&change, &buyer, &body); err != nil {
		t.Fatal(err)
	}
	return b, invoicePacePath + "/pace-change/" + change + "/agreement", buyer, body
}

func TestInvoicePaceAgreementKeepsTheOriginalConfirmationAvailable(t *testing.T) {
	b, path, _, original := placePaceAgreementForDownload(t)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN+"\nLater clauses.", fixtureTermsDA+"\nSenere vilkår.", true)); err != nil {
		t.Fatal(err)
	}
	billingFlags(t, b, false)
	for _, trial := range []struct{ lang, label string }{
		{"en", "Download your latest Pace confirmation"},
		{"da", "Hent din seneste Pace-bekræftelse"},
	} {
		status, receipt, _ := b.request(http.MethodGet, invoicePacePath+"?lang="+trial.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(receipt, trial.label) || !strings.Contains(receipt, path) {
			t.Errorf("%s receipt lost the Pace confirmation after billing was disabled: %d", trial.lang, status)
		}
	}
	status, body, headers := b.request(http.MethodGet, path+"?lang=da", nil, "")
	if status != http.StatusOK || body != original ||
		headers.Get("Content-Type") != "text/plain; charset=utf-8" ||
		headers.Get("Content-Disposition") != `attachment; filename="devantler-tech-pace-confirmation.txt"` ||
		!strings.Contains(headers.Get("Cache-Control"), "no-store") {
		t.Fatalf("Pace download did not preserve the buyer's original private confirmation: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, strings.Replace(path, proposalRequestID, strings.Repeat("Z", 26), 1), nil, ""); status != http.StatusNotFound {
		t.Errorf("a Pace confirmation was available under an unrelated request: %d", status)
	}

	for _, trial := range []struct{ subject, workspace string }{
		{"pace-workspace-member", "private-client-key"},
		{"pace-other-workspace", "other-workspace"},
	} {
		b.signOut()
		b.as(trial.subject)
		b.finish(b.startInvited(trial.subject, trial.workspace, "client"))
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		if status != http.StatusNotFound || body == original {
			t.Errorf("a different customer could download the confirmation: %d", status)
		}
		_, receipt, _ := b.request(http.MethodGet, invoicePacePath+"?lang=en", nil, "")
		if strings.Contains(receipt, "Download your latest Pace confirmation") {
			t.Error("a different customer saw the download link")
		}
	}
}

func TestInvoicePaceAgreementRefusesRevocationAfterTheConfirmationIsRead(t *testing.T) {
	b, path, buyer, original := placePaceAgreementForDownload(t)
	status, body := requestAfterReadRevocation(t, b, "SELECT p.id,CASE WHEN", path, buyer)
	if status != http.StatusForbidden || body == original {
		t.Fatalf("revoked membership received the Pace confirmation: %d", status)
	}
}
