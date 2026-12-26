package identity

// cspell:words kalenderdage tabindex

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func enableQuoteUpdateTermsFixture(t *testing.T, b *browserFixture) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(),
		"portal-invoice-billing", "portal-delivery-window", "portal-update-terms"),
		[]any{true, true, true, true, true, true, true, true, true})
}

func TestLaunchStandaloneSoftwareQuoteRequiresUpdateTerms(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			for _, trial := range []struct {
				name, monthly, monthlyTerms string
				wantStatus, wantEvents      int
			}{
				{"without-hosting", "0", "", http.StatusConflict, 0},
				{"with-hosting", "99", "Hosting and routine maintenance", http.StatusSeeOther, 1},
			} {
				t.Run(trial.name, func(t *testing.T) {
					b := proposalFixture(t)
					enableQuoteUpdateTermsFixture(t, b)

					draft := proposalForm(t, b)
					draft.Set("lang", lang)
					draft.Set("service_kind", "software")
					draft.Set("delivery_days", "21")
					draft.Set("monthly_dkk", trial.monthly)
					draft.Set("monthly_terms", trial.monthlyTerms)
					if trial.monthly == "0" {
						dropFixtureProcessingSchedule(draft)
					}
					saveFixtureProposal(t, b, draft)

					path := "/portal/operator/requests/" + proposalRequestID + "/proposal-visibility"
					share := visibilityForm(t, b, "0", "1", "1", "share")
					share.Set("lang", lang)
					status, _, _ := b.request(http.MethodPost, path, share, b.site.URL)
					if status != trial.wantStatus {
						t.Errorf("sharing returned %d, want %d", status, trial.wantStatus)
					}
					var events int
					if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_visibility WHERE request_id=$1`,
						proposalRequestID).Scan(&events); err != nil || events != trial.wantEvents {
						t.Errorf("sharing produced %d visibility events, want %d: %v", events, trial.wantEvents, err)
					}
					if trial.monthly == "0" {
						page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang+"&reissue=1")
						if !regexp.MustCompile(`<input[^>]+name="delivery_days"[^>]+value="21"[^>]*>`).MatchString(page) {
							t.Error("reissuing a quote for missing update terms lost its existing delivery window")
						}
						want := "Update the offer"
						if lang == "da" {
							want = "Opdater tilbuddet"
						}
						if !strings.Contains(page, want) {
							t.Error("a draft with missing update terms did not say to update the offer")
						}
					}
				})
			}
		})
	}
}

// The checkout must bind the coverage the buyer sees to the stored agreement.
// An unchecked acknowledgement may not produce an order or queue mail.
func TestStandaloneSoftwareUpdateTermsReachOriginalAgreement(t *testing.T) {
	for _, trial := range []struct {
		lang, kind, scope, days, summary string
	}{
		{"en", "included", "Security fixes for the integration", "28", "28 calendar days after delivery"},
		{"da", "included", "Security fixes for the integration", "28", "28 kalenderdage efter levering"},
		{"en", "statutory", "", "", "Statutory updates are covered"},
		{"da", "statutory", "", "", "Lovpligtige opdateringer"},
	} {
		t.Run(trial.lang+"/"+trial.kind, func(t *testing.T) {
			b := proposalFixture(t)
			enableQuoteUpdateTermsFixture(t, b)
			confirmationFixture(t, b)

			quote := proposalForm(t, b)
			quote.Set("lang", trial.lang)
			quote.Set("service_kind", "software")
			quote.Set("delivery_days", "21")
			quote.Set("monthly_dkk", "0")
			dropFixtureProcessingSchedule(quote)
			quote.Set("monthly_terms", "")
			quote.Set("update_kind", trial.kind)
			quote.Set("update_scope", trial.scope)
			quote.Set("update_days", trial.days)
			saveFixtureProposal(t, b, quote)

			if trial.scope != "" {
				_, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_proposals SET update_scope='Fictional replacement' WHERE request_id=$1`, proposalRequestID)
				var constraint *pgconn.PgError
				if !errors.As(err, &constraint) || constraint.Code != "23514" || constraint.ConstraintName != "portal_proposal_service_content" {
					t.Fatalf("the stored quote permitted editing the agreed update coverage: %v", err)
				}
			}

			operator := b.client
			saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
			later := proposalForm(t, b)
			later.Set("service_kind", "software")
			later.Set("delivery_days", "56")
			triageSignIn(t, b, "update-coverage-buyer", "private-client-key", "client")
			insertFixtureClientContact(t, b)
			path := "/portal/requests/" + proposalRequestID
			document := mustPage(t, b, path+"?lang="+trial.lang)
			review := workNativeForm(t, document, "proposal-review")
			status, body, _ := b.request(http.MethodPost, path+"/proposal-review", review, b.site.URL)
			if status != http.StatusOK || !strings.Contains(body, trial.summary) || !strings.Contains(body, trial.scope) {
				t.Fatalf("review returned %d without the agreed coverage", status)
			}
			accept := workNativeForm(t, body, "proposal-acceptance")
			if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", accept, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("accepting the standalone quote returned %d", status)
			}
			order, checkout := orderFormFields(t, b, trial.lang)
			if !strings.Contains(checkout, trial.summary) || !strings.Contains(checkout, trial.scope) {
				t.Fatal("checkout lost the agreed update coverage")
			}
			order.Set("collection", "invoice")
			ackControl := regexp.MustCompile(`<input[^>]*name="update_acknowledged"[^>]*>`).FindString(checkout)
			if trial.kind == "statutory" {
				if !strings.Contains(ackControl, " required") || strings.Contains(ackControl, " checked") {
					t.Fatal("checkout did not show a separate unchecked acknowledgement")
				}
			} else {
				if ackControl != "" {
					t.Fatal("additional updates asked for the no-additional-updates acknowledgement")
				}
				order.Set("update_acknowledged", "yes")
			}
			status, refusal, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL)
			if status != http.StatusConflict || !strings.Contains(refusal, refusalText[orderRefused][trial.lang]) {
				t.Fatalf("wrong update confirmation outcome (%d)", status)
			}
			var orders, queued int
			if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders),
				(SELECT count(*) FROM portal_mail_outbox)`).Scan(&orders, &queued); err != nil || orders != 0 || queued != 0 {
				t.Fatalf("refused acknowledgement created orders=%d queued=%d: %v", orders, queued, err)
			}
			link := checkoutContactLink(t, refusal, map[string]string{"en": "Open request", "da": "Åbn forespørgsel"}[trial.lang])
			if trial.kind == "statutory" {
				if link != path+"?lang="+trial.lang+"#update-acknowledged" {
					t.Fatal("missing confirmation did not lead back to the checkbox")
				}
				order.Set("update_acknowledged", "yes")
			} else {
				reason := map[string]string{"en": "Check which updates are included", "da": "Se, hvilke opdateringer tilbuddet omfatter"}[trial.lang]
				if link != path+"?lang="+trial.lang+"#checkout-project-title" || !strings.Contains(refusal, reason) {
					t.Fatal("unexpected confirmation did not lead back to the offer details")
				}
				if !strings.Contains(checkout, `id="checkout-project-title" tabindex="-1"`) {
					t.Fatal("the offer details must accept focus from the recovery link without an extra tab stop")
				}
				order.Del("update_acknowledged")
			}
			for range 2 {
				if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("placing or retrying the order returned %d", status)
				}
			}
			agreement := mustPage(t, b, path+"/agreement?lang="+trial.lang)
			if !strings.Contains(agreement, trial.summary) || !strings.Contains(agreement, trial.scope) {
				t.Fatal("the retained original confirmation lost the agreed update coverage")
			}
			buyer := b.client
			b.client = operator
			if status, body, _ := b.request(http.MethodPost, "/portal/operator/requests/"+proposalRequestID+"/proposals", later, b.site.URL); status != http.StatusConflict || !strings.Contains(body, "The customer has placed an order") {
				t.Fatalf("saving a later draft for the ordered quote returned %d", status)
			}
			insertLegacyOfferDraft(t, b.pool, 1, "A draft saved after the agreement")
			b.client = buyer
			if original := mustPage(t, b, path+"/agreement?lang="+trial.lang); original != agreement {
				t.Fatal("a later draft changed the original confirmation")
			}
			var acknowledged bool
			if err := b.pool.QueryRow(t.Context(), `SELECT COALESCE(update_terms_acknowledged_at=placed_at,false) FROM portal_orders WHERE request_id=$1`, proposalRequestID).Scan(&acknowledged); err != nil || acknowledged != (trial.kind == "statutory") {
				t.Fatalf("the committed acknowledgment differs from the submitted order: %t %v", acknowledged, err)
			}
		})
	}
}
