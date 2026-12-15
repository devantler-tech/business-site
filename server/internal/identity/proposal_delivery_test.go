package identity

// cspell:words fristen leveringsfristen regnes

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/net/html"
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
		lang, duration, from, reviewStart, monthly string
	}{
		{"en", "21 calendar days", "after the order is placed", "The delivery window starts on the day you order.", "0"},
		{"da", "21 kalenderdage", "efter ordren er afgivet", "Leveringsfristen regnes fra den dag, du bestiller.", "99"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := proposalFixture(t)
			enableRequiredDeliveryWindows(t, b)
			confirmationFixture(t, b)
			draft := proposalForm(t, b)
			draft.Set("service_kind", "software")
			draft.Set("delivery_days", "21")
			draft.Set("monthly_dkk", trial.monthly)
			if trial.monthly != "0" {
				addFixtureProcessingSchedule(draft)
			}
			saveFixtureProposal(t, b, draft)
			saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
			triageSignIn(t, b, "delivery-window-customer", "private-client-key", "client")
			path := "/portal/requests/" + proposalRequestID
			review := workNativeForm(t, mustPage(t, b, path+"?lang="+trial.lang), "proposal-review")
			status, body, _ := b.request(http.MethodPost, path+"/proposal-review", review, b.site.URL)
			if status != http.StatusOK || !strings.Contains(body, trial.duration) || !strings.Contains(body, trial.reviewStart) {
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

func TestMissingDeliveryWindowPreventsSharingAndOrdering(t *testing.T) {
	t.Run("editor explains the sharing requirement", func(t *testing.T) {
		b := proposalFixture(t)
		path := "/portal/operator/requests/" + proposalRequestID
		const hintID = "proposal-delivery-help"
		if strings.Contains(mustPage(t, b, path+"?lang=en"), hintID) {
			t.Fatal("the editor shows a sharing requirement while the policy is off")
		}
		enableRequiredDeliveryWindows(t, b)

		for _, trial := range []struct{ lang, notice string }{
			{"en", "The window starts when the customer orders."},
			{"da", "Fristen regnes fra den dag, kunden bestiller."},
		} {
			page := mustPage(t, b, path+"?lang="+trial.lang)
			doc, err := html.Parse(strings.NewReader(page))
			if err != nil {
				t.Fatal(err)
			}
			fields := serviceQuoteControls(doc)["delivery_days"]
			if len(fields) != 1 || serviceQuoteHasAttr(fields[0], "required") ||
				serviceQuoteAttr(fields[0], "aria-describedby") != hintID || !strings.Contains(page, trial.notice) {
				t.Errorf("%s editor should explain the delivery window without blocking draft saves", trial.lang)
			}
		}

		draft := proposalForm(t, b)
		draft.Set("service_kind", "software")
		saveFixtureProposal(t, b, draft)
	})

	t.Run("operator can reissue a paid quote", func(t *testing.T) {
		b := sharingFixture(t)
		enableRequiredDeliveryWindows(t, b)
		path := "/portal/operator/requests/" + proposalRequestID
		for _, trial := range []struct{ lang, notice string }{
			{"en", "Enter a delivery window before sharing"},
			{"da", "Angiv en leveringsfrist, før du deler"},
		} {
			share := visibilityForm(t, b, "0", "1", "1", "share")
			share.Set("lang", trial.lang)
			status, body, _ := b.request(http.MethodPost, path+"/proposal-visibility", share, b.site.URL)
			if status != http.StatusConflict || !strings.Contains(body, trial.notice) {
				t.Errorf("%s operator was not told to add a delivery window: %d", trial.lang, status)
			}
		}
		var count int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_visibility WHERE request_id=$1`, proposalRequestID).Scan(&count); err != nil || count != 0 {
			t.Errorf("missing delivery window left %d sharing events: %v", count, err)
		}
		body := mustPage(t, b, path+"?lang=en")
		if !strings.Contains(body, "reissue=1#proposal-delivery-days") || strings.Contains(body, "Share version 1 for review") ||
			!strings.Contains(body, "Update the offer") || strings.Contains(body, "Share the current draft") {
			t.Fatal("an incomplete draft did not offer to prepare a new version")
		}
		body = mustPage(t, b, path+"?lang=en&reissue=1")
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		controls := serviceQuoteControls(doc)
		for _, field := range []struct{ name, original string }{
			{"scope", "A fictional first iteration"},
			{"one_time_dkk", "2995"},
			{"monthly_dkk", "99"},
		} {
			inputs := controls[field.name]
			if len(inputs) != 1 || !serviceQuoteHasAttr(inputs[0], "required") || serviceQuoteValue(inputs[0]) != field.original {
				t.Errorf("reissuing the quote did not prefill the required %s field", field.name)
			}
		}
		draft := proposalForm(t, b)
		draft.Set("service_kind", "software")
		draft.Set("delivery_days", "0")
		status, body, _ := b.request(http.MethodPost, path+"/proposals", draft, b.site.URL)
		if status != http.StatusBadRequest || !strings.Contains(body, "Enter the delivery window in whole calendar days") {
			t.Fatalf("the invalid number of days was not clearly refused: %d", status)
		}
		draft.Set("delivery_days", "21")
		saveFixtureProposal(t, b, draft)
		billingFlags(t, b, true)
		for _, trial := range []struct{ lang, followUp, notice, button string }{
			{"en", "Sharing paused", "Sharing offers with a delivery time is currently unavailable.", "Share version 2 for review"},
			{"da", "Deling sat på pause", "Deling af tilbud med leveringsfrist er ikke tilgængelig.", "Del version 2 til gennemgang"},
		} {
			body := mustPage(t, b, path+"?lang="+trial.lang)
			if !strings.Contains(body, trial.followUp) || !strings.Contains(body, trial.notice) || strings.Contains(body, trial.button) {
				t.Errorf("%s saved draft did not explain why sharing is unavailable", trial.lang)
			}
			share := visibilityForm(t, b, "0", "2", "2", "share")
			share.Set("lang", trial.lang)
			status, body, _ := b.request(http.MethodPost, path+"/proposal-visibility", share, b.site.URL)
			if status != http.StatusForbidden || !strings.Contains(body, trial.notice) ||
				!strings.Contains(body, path+"?lang="+trial.lang+"#offer-editor-title") {
				t.Errorf("%s sharing refusal did not explain the restriction and link back to the draft: %d", trial.lang, status)
			}
		}
		assertFixtureVisibilityCount(t.Context(), t, b, 0)
		enableRequiredDeliveryWindows(t, b)
		saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))
	})
	t.Run("old checkout submissions refuse new orders", func(t *testing.T) {
		b := billingFixture(t)
		path := "/portal/requests/" + proposalRequestID
		for _, trial := range []struct{ lang, notice string }{
			{"en", "Devantler Tech needs to update this quote"},
			{"da", "Devantler Tech skal opdatere dette tilbud"},
		} {
			billingFlags(t, b, true)
			order := orderForm(t, b, trial.lang)
			enableRequiredDeliveryWindows(t, b)
			body := mustPage(t, b, path+"?lang="+trial.lang)
			if !strings.Contains(body, trial.notice) || strings.Contains(body, path+`/orders"`) {
				t.Errorf("%s checkout was still actionable without an agreed delivery window", trial.lang)
			}
			status, body, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL)
			if status != http.StatusConflict || !strings.Contains(body, trial.notice) {
				t.Errorf("%s stale checkout submission was not refused: %d", trial.lang, status)
			}
		}
		var count int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders WHERE request_id=$1`, proposalRequestID).Scan(&count); err != nil || count != 0 {
			t.Errorf("missing delivery window left %d orders: %v", count, err)
		}
	})
	t.Run("existing orders still retry and download", func(t *testing.T) {
		b := billingFixture(t)
		order := placeConfirmationOrder(t, b, "en")
		path := "/portal/requests/" + proposalRequestID
		before := mustPage(t, b, path+"/agreement")
		enableRequiredDeliveryWindows(t, b)
		if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
			t.Errorf("an existing order could not safely retry: %d", status)
		}
		if after := mustPage(t, b, path+"/agreement"); after != before {
			t.Error("enforcement changed an existing agreement")
		}
	})
}

func enableRequiredDeliveryWindows(t *testing.T, b *browserFixture) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-delivery-window"),
		[]any{true, true, true, true, true, true, true, true})
}
