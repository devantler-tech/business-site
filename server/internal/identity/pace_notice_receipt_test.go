package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func paceReceiptFixture(t *testing.T, b *browserFixture, order string) (string, url.Values) {
	t.Helper()
	var change string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_pace_agreements WHERE order_id=$1`, order).Scan(&change); err != nil {
		t.Fatal(err)
	}
	path := invoicePacePath + "/pace-change/" + change + "/receipt"
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	return path, url.Values{
		"csrf_token":   {hostingFormField(t, page, "csrf_token")},
		"lang":         {"en"},
		"confirmation": {"yes"},
		"order":        {order},
	}
}

// awaitReceiptFixture turns the order's new Pace into an agreement sold before
// early starts: it waits for the buyer's receipt and the withdrawal period.
func awaitReceiptFixture(t *testing.T, order string) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_pace_agreements SET early_start_at=NULL WHERE order_id=$1`, order)
}

func acknowledgeFixturePace(t *testing.T, b *browserFixture, order string) {
	t.Helper()
	deliverFixtureMail(t, b, mailFixture(t, b))
	path, form := paceReceiptFixture(t, b, order)
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); !strings.Contains(page, path) {
		t.Fatal("the customer has no Pace receipt action")
	}
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("Pace receipt returned %d", status)
	}
}

func TestPacePurchaseRolloutPreservesExistingAgreements(t *testing.T) {
	for _, path := range []string{"invoice", "card"} {
		t.Run(path, func(t *testing.T) {
			card := path == "card"
			var b *browserFixture
			if card {
				b, _, _, _ = openCardPaceFixture(t)
			} else {
				b, _ = invoicePaceFixture(t)
			}
			pace := "pace-medium"
			if card {
				pace = "pace-slow"
			}
			fields := paceInvoiceForm(t, b, pace)
			setPacePurchaseFixture(t, b, card, nil)
			action := invoicePacePath + "/pace-change"
			if status, _, _ := b.request(http.MethodPost, action, fields, b.site.URL); status != http.StatusForbidden {
				t.Fatalf("paid Pace without a rollout setting returned %d", status)
			}
			if page := mustPage(t, b, invoicePacePath+"?lang=en&pace="+pace); strings.Contains(page, `id="pace-plan"`) {
				t.Fatal("paid Pace options remained visible before activation")
			}
			var count int
			if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_agreements`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("closed activation recorded %d agreements: %v", count, err)
			}

			setPacePurchaseFixture(t, b, card, true)
			submitPaceChange(t, b, fields)
			setPacePurchaseFixture(t, b, card, false)
			submitPaceChange(t, b, fields)
			acknowledgeFixturePace(t, b, fields.Get("order"))
			withdrawal := workNativeForm(t, mustPage(t, b, invoicePacePath+"?lang=en"), "requests/"+proposalRequestID+"/pace-change/withdrawal")
			if status, _, _ := b.request(http.MethodPost, action+"/withdrawal", withdrawal, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("withdrawing an existing agreement during the pause returned %d", status)
			}
			if !card {
				submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
			}
		})
	}
}

func setPacePurchaseFixture(t *testing.T, b *browserFixture, card bool, enabled any) {
	t.Helper()
	flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-card-pace", "portal-pace-purchases")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, card, card, enabled})
}

// cspell:words mailen
func TestInvoicePaceReceiptRequiresTheBuyerAndSurvivesBillingPause(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	receiptPath, fields := paceReceiptFixture(t, b, order)
	if status, _, _ := b.request(http.MethodPost, receiptPath, fields, b.site.URL); status != http.StatusConflict {
		t.Fatalf("Pace receipt before the email was sent returned %d", status)
	}
	deliverFixtureMail(t, b, mailFixture(t, b))
	billingFlags(t, b, false)
	if page := mustPage(t, b, invoicePacePath+"?lang=da"); !strings.Contains(page, receiptPath) ||
		!strings.Contains(page, "Bekræft, at du har modtaget e-mailen") || strings.Contains(page, `id="pace-plan"`) {
		t.Fatal("the receipt action and new ordering behaved incorrectly during the billing pause")
	}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, receiptPath, fields, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("Pace receipt while billing was paused returned %d", status)
		}
	}
	b.signOut()
	b.as("another-pace-workspace-member")
	b.finish(b.startInvited("another-pace-workspace-member", "private-client-key", "client"))
	_, other := paceReceiptFixture(t, b, order)
	if status, _, _ := b.request(http.MethodPost, receiptPath, other, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("another member of the workspace could acknowledge the purchase: %d", status)
	}
	var receipts int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_notice_receipts`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("stored Pace receipts = %d, want one: %v", receipts, err)
	}
}

func TestCardPaceLateReceiptMovesRenewal(t *testing.T) {
	b, stripe, clock, initialRenewal := openCardPaceFixture(t)
	order := orderID(t, b)
	ordinaryDeadline := withdrawalDeadline(*clock)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	awaitReceiptFixture(t, order)
	*clock = initialRenewal.Add(-time.Hour)
	if clock.Before(ordinaryDeadline) {
		t.Fatal("late receipt fixture has not passed the ordinary acceptance deadline")
	}
	deliverFixtureMail(t, b, mailFixture(t, b))
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(stripe.calls) != 0 {
		t.Fatalf("the provider received a new price without a buyer receipt: %v", err)
	}
	receiptPath, fields := paceReceiptFixture(t, b, order)
	if status, _, _ := b.request(http.MethodPost, receiptPath, fields, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("late buyer receipt returned %d", status)
	}
	deadline := withdrawalDeadline(*clock)
	renewal := initialRenewal.AddDate(0, 1, 0)
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); !strings.Contains(page, "starts in "+renewal.Format("January 2006")) ||
		!strings.Contains(page, deadline.AddDate(0, 0, -1).Format(time.DateOnly)) {
		t.Fatal("the order did not show the updated renewal and withdrawal dates")
	}
	var before, after int64
	if err := b.pool.QueryRow(t.Context(), `
 SELECT old.gross_minor,new.gross_minor
 FROM public.portal_pace_pricing($1,$2,$3) old
 CROSS JOIN public.portal_pace_pricing($1,$2,$4) new`,
		order, monthPeriod(renewal), deadline.Add(-time.Second), renewal).Scan(&before, &after); err != nil ||
		before != 12500 || after != 62500 {
		t.Fatalf("funding totals before and after the withdrawal window = %d and %d: %v", before, after, err)
	}
	for _, notReady := range []time.Time{initialRenewal.Add(time.Hour), deadline.Add(-time.Second)} {
		*clock = notReady
		if err := b.svc.SyncCardPace(t.Context()); err != nil || len(stripe.calls) != 0 {
			t.Fatalf("the provider received a new price before withdrawal closed: %v", err)
		}
	}
	if status := cardPaceInvoice(t, b, order, initialRenewal, *clock, 12500); status != http.StatusOK ||
		chargeStates(t, b)[monthPeriod(initialRenewal)] != "settled" {
		t.Fatalf("the original price did not fund the renewal postponed by the late receipt: %d", status)
	}
	*clock = renewal.Add(-time.Hour)
	if status, _, _ := b.request(http.MethodPost, receiptPath, fields, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("replayed buyer receipt returned %d", status)
	}
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(stripe.calls) != 1 ||
		!stripe.calls[0].RenewAt.Equal(renewal) || !stripe.calls[0].ReadyAt.Equal(deadline) {
		t.Fatalf("the verified notice did not set the correct Stripe renewal: %v", err)
	}
}

func TestCardPaceExpiredNoticeRequiresFreshReview(t *testing.T) {
	b, recorder, clock, _ := openCardPaceFixture(t)
	order := orderID(t, b)
	expires := orderWithdrawalDeadline(*clock, "card")
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	awaitReceiptFixture(t, order)
	deliverFixtureMail(t, b, mailFixture(t, b))
	path, form := paceReceiptFixture(t, b, order)

	*clock = expires.Add(time.Second)
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("receipt after the unacknowledged offer expired returned %d", status)
	}
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("an expired offer reached the provider: %v", err)
	}
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	var changes, receipts int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_pace_agreements WHERE order_id=$1),
 (SELECT count(*) FROM portal_pace_notice_receipts r JOIN portal_pace_agreements p ON p.id=r.change_id WHERE p.order_id=$1)`,
		order).Scan(&changes, &receipts); err != nil || changes != 2 || receipts != 0 {
		t.Fatalf("starting a fresh review after expiry: changes=%d receipts=%d err=%v", changes, receipts, err)
	}
}

func TestCardPaceUnacknowledgedChangeKeepsRenewalFunding(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	awaitReceiptFixture(t, order)
	deliverFixtureMail(t, b, mailFixture(t, b))
	*clock = renewal.Add(time.Hour)

	// Older billing consumers read the original agreement relation. They must
	// still fund the old-price renewal without seeing the new agreement.
	var gross int64
	var legacyAgreement, legacyIntent, receiptAwareIntent bool
	if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor,
 EXISTS (SELECT 1 FROM portal_pace_changes WHERE order_id=$1),
 EXISTS (SELECT 1 FROM portal_card_pace_intents i
   JOIN portal_pace_changes p ON p.id=i.change_id
   WHERE p.order_id=$1 AND p.effective_month<=$4 AND i.ready_at<=$3),
 EXISTS (SELECT 1 FROM portal_card_pace_intents WHERE order_id=$1)
 FROM public.portal_pace_pricing($1,$2,$3)`, order, monthPeriod(renewal), *clock, renewal).
		Scan(&gross, &legacyAgreement, &legacyIntent, &receiptAwareIntent); err != nil {
		t.Fatal(err)
	}
	if gross != 12500 || legacyAgreement || legacyIntent || !receiptAwareIntent {
		t.Fatalf("old-price renewal during rollout: gross=%d legacy agreement=%t legacy intent=%t receipt-aware intent=%t",
			gross, legacyAgreement, legacyIntent, receiptAwareIntent)
	}

	_, err := b.pool.Exec(t.Context(), `INSERT INTO portal_pace_changes
 (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,issuer,subject,
  lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
 SELECT $2,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,issuer,subject,
  lang,repeat('f',64),terms_sha256,recipient,mail_subject,mail_body
 FROM portal_pace_agreements WHERE order_id=$1`, order, secret())
	var rejected *pgconn.PgError
	if !errors.As(err, &rejected) || rejected.ConstraintName != "new_paid_pace_needs_notice" {
		t.Fatalf("writing a new paid amendment without a receipt requirement returned %v", err)
	}

	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("the provider received a new price without a buyer receipt: %v", err)
	}
	for range 2 {
		if status := cardPaceInvoice(t, b, order, renewal, *clock, 12500); status != http.StatusOK {
			t.Fatalf("the original-price renewal returned %d", status)
		}
	}
	charges := chargeStates(t, b)
	if len(charges) != 1 || charges[monthPeriod(renewal)] != "settled" {
		t.Fatalf("charges after replaying the renewal = %v, want one settled month", charges)
	}
}
