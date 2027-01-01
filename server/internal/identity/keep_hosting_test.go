package identity

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestHostingContinuesAfterTheCardPermissionIsWithdrawn follows the operator's steps
// in BILLING.md ("Keeping hosting without the card"): Stripe stops the old card, and
// a new order takes over, by invoice or with another card.
func TestHostingContinuesAfterTheCardPermissionIsWithdrawn(t *testing.T) {
	for _, collection := range []string{"invoice", "card"} {
		t.Run(collection, func(t *testing.T) {
			b, _ := subscribedCardOrder(t)
			operator := enroll(t, b.svc, b.f, "hosting-operator", "operator-workspace", "operator")

			// A new request needs the first project to be handed over or closed.
			owner := migrationDB(t)
			seedProjectHandoffReady(t, owner)
			fixtureExec(t, owner, `INSERT INTO portal_project_handoffs(request_id,client_id,finished_event,outcome,verified_at)
 SELECT request_id,client_id,seq,'complete',now() FROM portal_work_events WHERE request_id=$1`, proposalRequestID)

			// 1. The operator cancels the subscription in the Stripe Dashboard.
			stoppedAt := time.Now().Truncate(time.Second)
			mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": stoppedAt.Unix()})
			sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
			if len(sent) != 1 {
				t.Fatalf("%d emails about the stopped card payment, want one", len(sent))
			}
			expectText(t, sent[0].Body, "No more monthly amounts will be charged to your card.", "If you want to keep hosting")

			// 2. The customer sends a request of the kind "other".
			form := newRequestForm(t, b, "Keep my hosting")
			form.Set("product", "other")
			if status, _, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the request returned %d", status)
			}
			var id string
			if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_requests WHERE title='Keep my hosting'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			path := "/portal/requests/" + id

			// 3. The operator offers the same monthly price and 0 DKK one time.
			draft := projectProposal{Key: secret(), Scope: "Hosting of the delivered project continues", Deliverables: "Hosting", Currency: "DKK", MonthlyMinor: 12500, OneTimeTerms: "Nothing to pay", MonthlyTerms: "Hosting", Processing: fixtureProcessingSchedule}
			if err := b.svc.persistProposal(t.Context(), operator, id, draft); err != nil {
				t.Fatal(err)
			}
			if err := b.svc.persistVisibilityChecked(t.Context(), operator, id, visibilityDecision{Key: secret(), ExpectedProposal: 1, Proposal: 1, Action: "share"}, nil); err != nil {
				t.Fatal(err)
			}
			offer := mustPage(t, b, path+"?lang=en")
			expectText(t, offer, "125 DKK")
			if strings.Contains(offer, "Normal price") || strings.Contains(offer, "Discount") {
				t.Error("continued hosting is presented as a discount")
			}

			// 4. The customer accepts and orders.
			status, review, _ := b.request(http.MethodPost, path+"/proposal-review", acceptanceReviewForm(t, b), b.site.URL)
			key, csrf := regexp.MustCompile(`name="context_key" value="([^"]+)"`).FindStringSubmatch(review), csrfInput.FindStringSubmatch(review)
			if status != http.StatusOK || len(key) != 2 || len(csrf) != 2 {
				t.Fatalf("no review of the offer: %d", status)
			}
			accept := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "context_key": {key[1]}, "confirm": {"yes"}, "lang": {"en"}}
			if status, _, _ = b.request(http.MethodPost, path+"/proposal-acceptance", accept, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("acceptance returned %d", status)
			}
			status, checkout, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
			order := checkoutFormFields(t, status, checkout, "en")
			order.Set("collection", collection)
			if status, _, _ = b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the order returned %d", status)
			}

			// The old card's last month follows its UTC renewal boundary. The new
			// order is billed from the month after it was placed in Copenhagen.
			var last, from, placed time.Time
			var oneTime, monthly int64
			if err := b.pool.QueryRow(t.Context(), `SELECT e.last_month,n.monthly_from,n.placed_at,n.one_time_minor,n.monthly_minor
 FROM portal_order_ends e JOIN portal_orders o ON o.id=e.order_id, portal_orders n WHERE o.request_id=$1 AND n.request_id=$2`, proposalRequestID, id).Scan(&last, &from, &placed, &oneTime, &monthly); err != nil {
				t.Fatal(err)
			}
			wantLast := billingMonth("card", stoppedAt.Add(-time.Second))
			wantFrom := firstOfNextMonth(placed)
			if !last.Equal(wantLast) || !from.Equal(wantFrom) || oneTime != 0 || monthly != 12500 {
				t.Errorf("old card last month %s (want %s), replacement from %s (want %s) at %d and %d a month", monthPeriod(last), monthPeriod(wantLast), monthPeriod(from), monthPeriod(wantFrom), oneTime, monthly)
			}
		})
	}
}
