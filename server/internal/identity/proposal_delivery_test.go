package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestSoftwareProposalKeepsItsDeliveryWindow(t *testing.T) {
	b := proposalFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID
	form := proposalForm(t, b)
	form.Set("service_kind", "software")
	form.Set("delivery_days", "21")
	for range 2 {
		status, _, _ := b.request(http.MethodPost, path+"/proposals", form, b.site.URL)
		if status != http.StatusSeeOther {
			t.Errorf("saving or retrying the software quote returned %d, want 303", status)
		}
	}
	form.Set("delivery_days", "28")
	if status, _, _ := b.request(http.MethodPost, path+"/proposals", form, b.site.URL); status != http.StatusConflict {
		t.Errorf("reusing a save key with a different delivery window returned %d, want 409", status)
	}
	migrator := migrationDB(t)
	_, err := migrator.Exec(t.Context(), `UPDATE portal_proposals SET delivery_days=28 WHERE request_id=$1`, proposalRequestID)
	var check *pgconn.PgError
	if !errors.As(err, &check) || check.Code != "23514" || check.ConstraintName != "portal_proposal_service_content" {
		t.Fatal("PostgreSQL allowed or failed to check a changed window against the original quote hash")
	}
	for _, trial := range []struct{ lang, marker string }{
		{"en", "21 calendar days"},
		{"da", "21 kalenderdage"},
	} {
		body := mustPage(t, b, path+"?lang="+trial.lang)
		if !strings.Contains(body, trial.marker) || !strings.Contains(body, `name="delivery_days"`) {
			t.Errorf("%s operator detail did not show the saved window and its input", trial.lang)
		}
	}
}

func TestSoftwareOrderRetainsTheQuotedDeliveryWindow(t *testing.T) {
	for _, trial := range []struct {
		lang, duration, from, monthly string
		early                         bool
	}{
		{"en", "21 calendar days", "after the order is placed", "0", true},
		{"da", "21 kalenderdage", "efter fortrydelsesfristens udløb", "99", false},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := proposalFixture(t)
			billingFlags(t, b, true)
			confirmationFixture(t, b)
			draft := proposalForm(t, b)
			draft.Set("service_kind", "software")
			draft.Set("delivery_days", "21")
			draft.Set("monthly_dkk", trial.monthly)
			saveFixtureProposal(t, b, draft)
			saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
			triageSignIn(t, b, "delivery-window-customer", "private-client-key", "client")
			path := "/portal/requests/" + proposalRequestID
			review := workNativeForm(t, mustPage(t, b, path+"?lang="+trial.lang), "proposal-review")
			status, body, _ := b.request(http.MethodPost, path+"/proposal-review", review, b.site.URL)
			if status != http.StatusOK || !strings.Contains(body, trial.duration) {
				t.Fatalf("the %s confirmation page lost the delivery window: %d", trial.lang, status)
			}
			accept := workNativeForm(t, body, "proposal-acceptance")
			if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", accept, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("quoting the delivery window prevented acceptance: %d", status)
			}
			if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_contacts(client_id,name,email,company,revision)
 VALUES('private-client-key','Fictional Client','client@example.invalid','',1)`); err != nil {
				t.Fatal(err)
			}
			checkout := mustPage(t, b, path+"?lang="+trial.lang)
			start := strings.Index(checkout, `id="order-delivery-window"`)
			end := strings.Index(checkout, `name="early_start"`)
			if start < 0 || end <= start || !strings.Contains(checkout[start:end], trial.duration) || !strings.Contains(checkout[start:end], trial.from) {
				t.Errorf("the checkout did not explain when the delivery window starts")
			}
			form, _ := orderFormFields(t, b, trial.lang)
			form.Set("collection", "invoice")
			if trial.early {
				form.Set("early_start", "yes")
			}
			for range 2 {
				if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("placing or retrying the software order returned %d", status)
				}
			}
			status, agreement, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
			if status != http.StatusOK || !strings.Contains(agreement, trial.duration+" "+trial.from) {
				t.Errorf("the original agreement did not keep the chosen start of the delivery window: %d", status)
			}
		})
	}
}
