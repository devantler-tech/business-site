package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type orderPaceChange struct {
	ID, Addon, ReviewHash    string
	AddonMinor, MonthlyMinor int64
	EffectiveMonth, Accepted time.Time
	Withdrawn                *time.Time
	AwaitingCardUpdate       bool
	NoticeRequired           bool
	NoticeReceived           *time.Time
	WithdrawalEnds           *time.Time
	RenewalMonth             *time.Time
	ConfirmationSent         bool
	Issuer, Subject          string
	EarlyStart               *time.Time // the customer's request to start within the withdrawal period
	RevertMonth              *time.Time // the renewal where Stripe must stop charging a withdrawn change
	Reverted                 bool
}

func (c orderPaceChange) Ending() bool             { return c.Addon == endPaceID }
func (c orderPaceChange) Title(lang string) string { return (orderAddon{ID: c.Addon}).Title(lang) }
func (c orderPaceChange) MonthlyDKK() int64        { return c.MonthlyMinor / 100 }
func (c orderPaceChange) PaceDKK() int64           { return c.AddonMinor / 100 }

// WithinBillingPeriod excludes changes after the last bill. An older plan
// still awaiting receipt cannot be confirmed once monthly billing has an end.
func (c orderPaceChange) WithinBillingPeriod(o projectOrder) bool {
	month := c.billingMonth()
	return o.End == nil || !month.IsZero() && o.billsIn(month)
}

// AfterEndDKK leaves out any other add-ons ended since the Pace confirmation.
func (c orderPaceChange) AfterEndDKK(o projectOrder) int64 {
	gross, _ := o.monthlyPricing(monthPeriod(c.billingMonth()))
	return gross / 100
}

func (c orderPaceChange) StartsLabel(lang string) string {
	month := c.billingMonth()
	if month.IsZero() {
		month = c.EffectiveMonth
	}
	return paceMonthLabel(month, lang)
}

func (c orderPaceChange) billingMonth() time.Time {
	if !c.NoticeRequired || c.EarlyStart != nil {
		return c.EffectiveMonth
	}
	if c.RenewalMonth == nil {
		return time.Time{}
	}
	return *c.RenewalMonth
}

func (c orderPaceChange) withdrawalDeadline(collection string) time.Time {
	if !c.NoticeRequired {
		return withdrawalDeadline(c.Accepted)
	}
	if c.WithdrawalEnds == nil {
		return orderWithdrawalDeadline(c.Accepted, collection)
	}
	return *c.WithdrawalEnds
}

func (c orderPaceChange) WithdrawBy() *time.Time {
	if c.NoticeRequired && c.WithdrawalEnds == nil {
		return nil
	}
	lastDay := c.withdrawalDeadline("invoice").In(copenhagen).AddDate(0, 0, -1)
	return &lastDay
}

func (c orderPaceChange) WithdrawByLabel(lang string) string {
	lastDay := c.WithdrawBy()
	if lastDay == nil {
		return ""
	}
	return longDate(*lastDay, lang)
}

func (c orderPaceChange) AwaitingReceipt() bool {
	return c.NoticeRequired && c.NoticeReceived == nil
}

func readPaceChanges(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, order string) ([]orderPaceChange, error) {
	rows, err := db.Query(ctx, `SELECT p.id,p.addon_id,p.review_sha256,p.addon_minor,p.monthly_minor,p.effective_month,p.accepted_at,w.withdrawn_at,
 i.change_id IS NOT NULL AND a.change_id IS NULL,
 p.notice_required,n.acknowledged_at,n.withdrawal_ends_at,n.effective_month,
 EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=p.id AND d.kind='confirmation'),p.issuer,p.subject,
 p.early_start_at,r.renew_month,ra.change_id IS NOT NULL
 FROM portal_pace_agreements p LEFT JOIN portal_pace_withdrawals w ON w.change_id=p.id
 LEFT JOIN portal_pace_notice_receipts n ON n.change_id=p.id
 LEFT JOIN portal_card_pace_intents i ON i.change_id=p.id
 LEFT JOIN portal_card_pace_applications a ON a.change_id=i.change_id
 LEFT JOIN portal_card_pace_reversions r ON r.change_id=p.id
 LEFT JOIN portal_card_pace_reversion_applications ra ON ra.change_id=p.id
 WHERE p.order_id=$1 ORDER BY p.accepted_at,p.id COLLATE "C"`, order)
	if err != nil {
		return nil, errTriageStorage
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[orderPaceChange])
	if err != nil {
		return nil, errTriageStorage
	}
	return result, nil
}

var errPaceReviewChanged = errors.New("pace price review changed")
var endPaceTermsHash = fmt.Sprintf("%x", digest("portal-pace-end-v1"))

func (s *Foundation) pacePurchasesReady(ctx context.Context) bool {
	enabled, err := s.flags.BooleanValue(ctx, "portal-pace-purchases", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && ctx.Err() == nil
}

// Only an original contact can prove that a blank country was never cleared.
// Every contact edit increments the revision, even when the address is removed.
const paceBillingColumns = `c.billing_country,c.vat_number,
 c.revision=1 AND EXISTS (SELECT 1 FROM portal_numina_contacts n WHERE n.client_id=c.client_id)`

func (v saleVAT) allowsPace(country, number string, originalLinked bool) bool {
	return !v.Abroad() && v.matches(country, number) && (country == countryDenmark || country == "" && originalLinked)
}

func (s *Foundation) customerPaceCountryAllowed(ctx context.Context, p Principal, sale saleVAT) bool {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return false
	}
	var country, number string
	var originalLinked bool
	err = s.pool.QueryRow(ctx, `SELECT `+paceBillingColumns+` FROM portal_contacts c WHERE c.client_id=$1`, client).
		Scan(&country, &number, &originalLinked)
	return err == nil && sale.allowsPace(country, number, originalLinked)
}

func (s *Foundation) confirmOrderPace(ctx context.Context, p Principal, request, order, addon, fingerprint, lang, portal string, termsAccepted, earlyStart bool) error {
	tx, o, err := s.orderWrite(ctx, p, request, order, s.beginClientProposalWrite, false)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if (o.Collection != "invoice" && o.Collection != "card") || o.CompanyTestCheckout {
		return ErrDenied
	}
	// A Pace from checkout that never started is no part of any bill yet.
	waiting := addon == endPaceID && o.PendingPace() != nil
	ready := s.invoiceBillingReady
	if waiting {
		ready = s.acceptanceReady
	} else if o.Collection == "card" {
		if !o.Subscribed {
			return ErrDenied
		}
		ready = s.cardPaceReady
	}
	for _, change := range o.PaceChanges {
		if change.ReviewHash == fingerprint && change.Addon == addon {
			return s.commitOrder(ctx, p, tx, ready)
		}
	}
	ending := addon == endPaceID
	if !ready(ctx) {
		return ErrDenied
	}
	now := s.orderBillingNow(o)
	canOrder := s.usesPaceOffer() && s.orderIntakeReady(ctx) && !o.cardPaceNeedsConfirmation(now)
	canPurchase := canOrder && s.pacePurchasesReady(ctx)
	if !ending && !canPurchase {
		return ErrDenied
	}
	if o.End != nil && (!ending || !o.canEndPace(now)) {
		return errProposalConflict
	}
	if o.Withdrawn != nil || !waiting && !o.paceChangeableAt(now) || !ending && o.Completed == nil {
		return errProposalConflict
	}
	// Keep the address used for this new agreement stable until commit. Ending
	// Pace and replaying a recorded decision do not require a Danish address.
	var product, recipient, country, number string
	var originalLinked bool
	err = tx.QueryRow(ctx, `SELECT `+requestCurrentProduct+`,c.email,`+paceBillingColumns+`
 FROM portal_requests q`+requestLatestRevision+` JOIN portal_contacts c ON c.client_id=q.client_id
 WHERE q.id=$1 FOR SHARE OF c`, request).Scan(&product, &recipient, &country, &number, &originalLinked)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOrderConfirmation
	}
	if err != nil {
		return errTriageStorage
	}
	// Only direct the customer to a consent field if the review is available.
	if !ending && !o.VAT.allowsPace(country, number, originalLinked) {
		return errVATChanged
	}
	if !ending && !termsAccepted {
		return errTermsNotAccepted
	}
	if !ending && !earlyStart {
		return errPaceStartRequired
	}
	quote := quotePaceChange(o, product, now, []string{addon}, canPurchase, canOrder || waiting || o.latestPaceChange() != nil)
	quote.Terms, quote.TermsHash = s.termsForPace(lang, o)
	if ending {
		quote.TermsHash = endPaceTermsHash
	}
	if (!ending && quote.Terms == nil) || quote.Selected == nil || quote.Fingerprint(order, lang, o.VAT) != fingerprint {
		return errPaceReviewChanged
	}
	if !ending && recipient != "" && !contactEmail(recipient) {
		return errContactDetailsRequired
	}
	subject, body := paceConfirmationMail(quote, o.VAT, lang, portal, request)
	if (!ending && s.sender() == nil) || recipient == "" || portal == "" || utf8.RuneCountInString(body) > orderConfirmationMaxRunes {
		return errOrderConfirmation
	}
	changeID := secret()
	if _, err = tx.Exec(ctx, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required,early_start_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,CASE WHEN $16 THEN $7::timestamptz END)`,
		changeID, order, addon, quote.Selected.Price*100, quote.NewMinor, quote.EffectiveMonth,
		now, p.issuer, p.subject, lang, fingerprint, quote.TermsHash, recipient, subject, body, !ending); err != nil {
		return errTriageStorage
	}
	// If Stripe is already preparing the last hosting bill, there is no
	// future renewal to change. Reconcile any excess on the paid invoice.
	finalBill := ending && !o.billsIn(quote.EffectiveMonth.AddDate(0, 1, 0)) &&
		!now.Before(quote.EffectiveMonth.Add(-stripe.PaceRenewalLeadTime))
	if o.Collection == "card" && !waiting && !finalBill {
		if err := s.recordCardPaceIntent(ctx, tx, order, changeID, quote, now); err != nil {
			return err
		}
	}
	if ending {
		return s.commitOrder(ctx, p, tx, ready)
	}
	return s.commitOrderGuarded(ctx, p, tx, ready, func() error {
		if !s.pacePurchasesReady(ctx) {
			return ErrDenied
		}
		_, termsHash := s.termsForPace(lang, o)
		if !s.usesPaceOffer() || termsHash != quote.TermsHash {
			return errPaceReviewChanged
		}
		return nil
	})
}

func confirmedPaceOrder(r *http.Request, actionFields ...string) (string, bool) {
	order := r.PostForm.Get("order")
	return order, onlyFields(r, append([]string{"order", "confirmation"}, actionFields...)...) &&
		r.PostForm.Get("confirmation") == "yes" && opaqueRequestID.MatchString(order)
}

func (b *browser) confirmPaceChange(w http.ResponseWriter, r *http.Request) {
	order, confirmed := confirmedPaceOrder(r, "pace", "pace_review", "terms_accepted", "early_start")
	addon, fingerprint := r.PostForm.Get("pace"), r.PostForm.Get("pace_review")
	offer, valid := findAddon(addon)
	if !confirmed || !billingEndFingerprint.MatchString(fingerprint) ||
		(addon != endPaceID && (!valid || offer.Tier == "")) {
		b.render(w, r, 400, "error", "", "")
		return
	}
	ctx := r.Context()
	err := b.foundation.confirmOrderPace(ctx, b.principal(ctx), r.PathValue("id"), order, addon, fingerprint, language(r), b.origin+b.base(), r.PostForm.Get("terms_accepted") == "yes", r.PostForm.Get("early_start") == "yes")
	b.paceMutationResult(w, r, addon, err)
}

func (b *browser) paceMutationResult(w http.ResponseWriter, r *http.Request, addon string, err error) {
	query := url.Values{"lang": {language(r)}}
	switch {
	case errors.Is(err, errTermsNotAccepted):
		b.renderRequests(w, r, http.StatusConflict, "pace-change-terms", projectRequest{ID: r.PathValue("id")}, nil, "")
		return
	case errors.Is(err, errPaceStartRequired):
		b.renderRequests(w, r, http.StatusConflict, "pace-change-start", projectRequest{ID: r.PathValue("id")}, nil, "")
		return
	case errors.Is(err, errPaceReviewChanged):
		query.Set("pace", addon)
		query.Set("pace-review", "changed")
	case errors.Is(err, errContactDetailsRequired):
		// The page says what to correct before the customer can buy Pace.
		http.Redirect(w, r, "/portal/contact?lang="+language(r), http.StatusSeeOther)
		return
	case errors.Is(err, errVATChanged):
		b.renderRequests(w, r, http.StatusConflict, "pace-country", projectRequest{ID: r.PathValue("id")}, nil, "")
		return
	case err == nil:
	default:
		b.clientOrderResult(w, r, err)
		return
	}
	http.Redirect(w, r, "/portal/requests/"+r.PathValue("id")+"?"+query.Encode()+"#pace-review", http.StatusSeeOther)
}

// EndConfirmation is shown before the customer submits and stored verbatim
// in the agreement's confirmation email.
func (r paceChangeReview) EndConfirmation(lang string, sale saleVAT) string {
	wording := "Pace ends from %s. %s Your monthly total from then is %s %s."
	if lang == "da" {
		wording = "Pace ophører fra %s. %s Din samlede månedspris fra da af er %s %s."
	}
	return fmt.Sprintf(wording, r.StartsLabel(lang), endPace.text(lang).Description, dkk(lang, r.NewDKK()), sale.AmountVAT(lang))
}

// cspell:words fornyelse modtagelsen mulige bedt begyndt
func paceConfirmationMail(quote paceChangeReview, sale saleVAT, lang, portal, request string) (string, string) {
	project := strings.TrimRight(portal, "/") + "/requests/" + request + "?lang=" + lang + "#pace-review"
	if quote.Ending() {
		subject := "Pace cancellation confirmation"
		if lang == "da" {
			subject = "Bekræftelse af opsigelse af Pace"
		}
		return subject, quote.EndConfirmation(lang, sale) + "\n\n" + project + "\n\n" + mailContact(lang)
	}
	if lang == "da" {
		return "Bekræftelse af ændring af Pace", fmt.Sprintf(
			"%s koster %s om måneden inkl. moms. Med dine nuværende tilvalg er den samlede månedspris %s inkl. moms.\n\n"+
				"Aftalen begynder i %s. Du har bedt om, at den begynder, selv om fortrydelsesfristen ikke er udløbet. Indtil da fortsætter din nuværende aftale. Du kan fortryde i portalen. Fortryder du, efter at Pace er begyndt, betaler du for det arbejde, der er udført inden da, og får resten af betalingen for Pace tilbage.\n\n%s\n\n%s\n%s\n\n%s\n\n%s",
			quote.Selected.Title(lang), dkk(lang, quote.Selected.Price), dkk(lang, quote.NewDKK()), quote.StartsLabel(lang), paceReceiptNote(lang, true), paceChangeTerm(lang, true), project, mailContact(lang), quote.Terms.body())
	}
	return "Pace change confirmation", fmt.Sprintf(
		"%s costs %s a month including VAT. With your current add-ons, the monthly total is %s including VAT.\n\n"+
			"The agreement begins in %s. You asked for it to begin even if the withdrawal period has not ended. Your current plan continues until then. You can withdraw in the portal. If you withdraw after Pace has begun, you pay for the work done before then and get back the rest of what you paid for Pace.\n\n%s\n\n%s\n%s\n\n%s\n\n%s",
		quote.Selected.Title(lang), dkk(lang, quote.Selected.Price), dkk(lang, quote.NewDKK()), quote.StartsLabel(lang), paceReceiptNote(lang, true), paceChangeTerm(lang, true), project, mailContact(lang), quote.Terms.body())
}
