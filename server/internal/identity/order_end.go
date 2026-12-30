package identity

// cspell:words Betales hashtextextended hvilken løber niveau også

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Both queries are also part of migration v138's checksum.
// The original notice and its Stripe reply stay on file. Once the customer
// shortens that notice, only the new month and its own confirmation apply.
const effectiveOrderEnds = `(SELECT e.order_id,coalesce(x.last_month,e.last_month) AS last_month,
 CASE WHEN x.order_id IS NULL THEN e.source ELSE 'client' END AS source,
 coalesce(x.recorded_at,e.recorded_at) AS recorded_at,x.order_id IS NOT NULL AS earlier
 FROM public.portal_order_ends e LEFT JOIN public.portal_earlier_order_ends x ON x.order_id=e.order_id)`

const effectiveCardCancellations = `(SELECT c.subscription_id,c.order_id,c.cancel_at FROM public.portal_card_cancellations c
 WHERE NOT EXISTS (SELECT 1 FROM public.portal_earlier_order_ends x WHERE x.order_id=c.order_id)
 UNION ALL SELECT subscription_id,order_id,cancel_at FROM public.portal_earlier_card_cancellations)`

// orderEnd is an order's last billed month (#591) and, for a card order, the
// subscription end Stripe has confirmed. EndedAt is when Stripe really ended it.
type orderEnd struct {
	LastMonth time.Time
	Source    string
	CancelAt  *time.Time
	EndedAt   *time.Time
}

// Last is the last billed month, as YYYY-MM.
func (e orderEnd) Last() string { return e.LastMonth.Format("2006-01") }

func (o projectOrder) canEndEarlier(last time.Time) bool {
	return o.End == nil || o.End.Source == "operator" && last.Before(o.End.LastMonth)
}

// currentMonth is the first of the current Copenhagen month, as a UTC date.
func currentMonth(now time.Time) time.Time {
	return billingMonth("invoice", now)
}

// billingMonth is the last billed month for an order ended at now. Card
// subscriptions renew at midnight UTC. Invoices use the Copenhagen calendar.
func billingMonth(collection string, now time.Time) time.Time {
	local := now.In(billingLocation(collection))
	return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func billingLocation(collection string) *time.Location {
	if collection == "card" {
		return time.UTC
	}
	return copenhagen
}

// monthlyWording holds the sentences that describe how the portal bills and
// ends a monthly amount. The checkout, each monthly amount and the confirmation
// all read them here, so no second text can drift from the rule.
type monthlyWording struct {
	lead, last, unchanged   string
	invoiceStart, cardStart string
	// Each monthly amount: when it starts (firstOfNextMonth), that it runs until
	// ended, and where and to when it ends (the client's order-end and addon-end
	// routes, effective after the billing month of clientLastBilledMonth).
	// An email has no "this request", so the confirmation names where it is.
	starts, endHere, endAddon, endInMail, endEitherInMail, endAddonInMail, addonFollows string
	// A later Pace end is quoted on the request before the buyer confirms.
	paceUntil, paceEnd, paceEndInMail string
}

var monthlyWordings = map[string]monthlyWording{
	"en": {
		lead:            "Monthly billing continues until you end it.",
		last:            "Billing ends after the month in which you end it.",
		unchanged:       "Existing invoices and payments stay as they are.",
		invoiceStart:    "For invoices, the billing month starts on the 1st at ",
		cardStart:       "For cards, the billing month starts on the 1st at ",
		starts:          "Billed from the month after you order, until you end it.",
		endHere:         "You can end it on this request.",
		endAddon:        "You can end this add-on on its own on this request.",
		endInMail:       `You can end it on the request for this order under "Your project requests".`,
		endEitherInMail: `You can end all monthly billing or an individual monthly add-on on the request for this order under "Your project requests".`,
		endAddonInMail:  `You can end this add-on on its own on the request for this order under "Your project requests".`,
		addonFollows:    "It also ends when you end monthly billing.",
		paceUntil:       "This Pace level runs until you end or change it.",
		paceEnd:         "You can end Pace on this request. Before you confirm, the request shows the month Pace ends from.",
		paceEndInMail:   `You can end Pace on the request for this order under "Your project requests". Before you confirm, the request shows the month Pace ends from.`,
	},
	"da": {
		lead:            "Månedlig betaling fortsætter, indtil du opsiger den.",
		last:            "Betalingen stopper efter den måned, hvor du opsiger.",
		unchanged:       "Fakturaer og betalinger ændres ikke.",
		invoiceStart:    "Ved faktura begynder måneden den 1. ved ",
		cardStart:       "Ved kortbetaling begynder måneden den 1. ved ",
		starts:          "Betales fra måneden efter din bestilling, indtil du opsiger.",
		endHere:         "Du kan opsige her på forespørgslen.",
		endAddon:        "Du kan opsige tilvalget for sig her på forespørgslen.",
		endInMail:       `Du kan opsige på forespørgslen for denne ordre under "Dine projektforespørgsler".`,
		endEitherInMail: `Du kan opsige hele den månedlige betaling eller et enkelt månedligt tilvalg på forespørgslen for denne ordre under "Dine projektforespørgsler".`,
		endAddonInMail:  `Du kan opsige tilvalget for sig på forespørgslen for denne ordre under "Dine projektforespørgsler".`,
		addonFollows:    "Det ophører også, når du opsiger den månedlige betaling.",
		paceUntil:       "Dette Pace-niveau løber, indtil du opsiger eller ændrer det.",
		paceEnd:         "Du kan opsige Pace her på forespørgslen. Før du bekræfter, viser forespørgslen, fra hvilken måned Pace ophører.",
		paceEndInMail:   `Du kan opsige Pace på forespørgslen for denne ordre under "Dine projektforespørgsler". Før du bekræfter, viser forespørgslen, fra hvilken måned Pace ophører.`,
	},
}

func monthlyWordingFor(lang string) monthlyWording {
	if lang == "da" {
		return monthlyWordings["da"]
	}
	return monthlyWordings["en"]
}

// monthlyBillingNotice records the cancellation rule for the chosen payment
// method in the order confirmation.
func monthlyBillingNotice(lang string, invoice, card bool, addons []orderAddon) string {
	w := monthlyWordingFor(lang)
	end := w.endInMail
	if slices.ContainsFunc(addons, orderAddon.Monthly) {
		end = w.endEitherInMail
	}
	return w.lead + " " + end + " " + w.last + " " + monthlyBillingCutoffs(lang, invoice, card)
}

func monthlyBillingCutoffs(lang string, invoice, card bool) string {
	w := monthlyWordingFor(lang)
	text := w.unchanged
	if invoice {
		text += " " + w.invoiceStart + billingMidnight(lang, "invoice") + "."
	}
	if card {
		text += " " + w.cardStart + billingMidnight(lang, "card") + "."
	}
	return text
}

// monthlyAmountTerm is shown beside one monthly amount before the order and in
// the confirmation (Consumer Contracts Act, sections 8(1) and 12(1)): how long it
// runs, and how and to when it can be ended. An add-on can be ended on its own.
func monthlyAmountTerm(lang string, addon, inMail bool) string {
	w := monthlyWordingFor(lang)
	end, endAddon := w.endHere, w.endAddon
	if inMail {
		end, endAddon = w.endInMail, w.endAddonInMail
	}
	if addon {
		return w.starts + " " + endAddon + " " + w.last + " " + w.addonFollows
	}
	return w.starts + " " + end + " " + w.last
}

func billingMidnight(lang, collection string) string {
	if lang == "da" {
		if billingLocation(collection) == time.UTC {
			return "midnat UTC"
		}
		return "midnat dansk tid"
	}
	if billingLocation(collection) == time.UTC {
		return "midnight UTC"
	}
	return "midnight Copenhagen time"
}

// clientLastBilledMonth shares the provider's renewal clock with the receipt
// and both customer cancellation paths.
func (s *Foundation) clientLastBilledMonth(o projectOrder) time.Time {
	return o.renewalMonth(s.orderBillingNow(o))
}

func (s *Foundation) orderBillingNow(o projectOrder) time.Time {
	now := time.Now()
	if o.CompanyTestCheckout {
		if cfg := s.companyStripe.Load(); cfg != nil {
			now = cfg.Now()
		}
	} else if o.Collection == "card" {
		if cfg := s.cardBilling(); cfg != nil {
			now = cfg.Now()
		}
	}
	return now
}

func (o projectOrder) renewalMonth(now time.Time) time.Time {
	if o.CompanyTestCheckout {
		return billingMonth("card", now)
	}
	return billingMonth(o.Collection, now)
}

// EndFrom is the earliest month an operator may choose as the last billed one.
// Earlier months may already be invoiced or charged.
func (o projectOrder) EndFrom() string { return o.renewalMonth(time.Now()).Format("2006-01") }

// parseOrderEndForm admits exactly the operator's end form: the order and a
// last billed month within ten years either way. endMonthlyBilling requires a
// new end to start from the current month; a recorded one can always be retried.
func parseOrderEndForm(r *http.Request, now time.Time) (string, time.Time, bool) {
	if err := r.ParseForm(); err != nil {
		return "", time.Time{}, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return "", time.Time{}, false
		}
		switch name {
		case "csrf_token", "lang", "order", "last_month", "confirmation":
		default:
			return "", time.Time{}, false
		}
	}
	order := r.PostForm.Get("order")
	last, err := time.Parse("2006-01", r.PostForm.Get("last_month"))
	from := currentMonth(now)
	if err != nil || !opaqueRequestID.MatchString(order) || last.Before(from.AddDate(-10, 0, 0)) || last.After(from.AddDate(10, 0, 0)) {
		return "", time.Time{}, false
	}
	return order, last, true
}

// endOrder lets a current operator end an order's monthly billing.
func (b *browser) endOrder(w http.ResponseWriter, r *http.Request) {
	order, last, valid := parseOrderEndForm(r, time.Now())
	if !valid {
		b.render(w, r, 400, "error", "", "")
		return
	}
	err := b.foundation.endMonthlyBilling(r.Context(), b.principal(r.Context()), r.PathValue("id"), order, last, r.PostForm.Get("confirmation") == monthPeriod(last))
	b.proposalMutationResult(w, r, err, "error")
}

func parseWithdrawalForm(r *http.Request) (order, name string, valid bool) {
	if err := r.ParseForm(); err != nil {
		return "", "", false
	}
	for field, values := range r.PostForm {
		if len(values) != 1 {
			return "", "", false
		}
		switch field {
		case "csrf_token", "lang", "order", "name":
		default:
			return "", "", false
		}
	}
	name = r.PostForm.Get("name")
	// An order receipt opened before this field was added can still be submitted.
	if r.PostForm.Has("name") && !contactText(name, 120, true) {
		return "", "", false
	}
	order = r.PostForm.Get("order")
	return order, strings.TrimSpace(name), opaqueRequestID.MatchString(order)
}

// withdrawClientOrder confirms the client's withdrawal from their own receipt.
func (b *browser) withdrawClientOrder(w http.ResponseWriter, r *http.Request) {
	order, name, valid := parseWithdrawalForm(r)
	if !valid {
		b.render(w, r, 400, "error", "", "")
		return
	}
	mail := mailContext{Lang: language(r), Portal: b.origin + b.base()}
	b.clientOrderResult(w, r, b.foundation.withdrawOrder(r.Context(), b.principal(r.Context()), r.PathValue("id"), order, name, mail))
}

// clientEndMonthlyBilling ends the order's monthly billing after the current
// month: the notice is at most the rest of that month, and nothing already
// billed changes. Only a later operator notice can be shortened. A retry
// can still finish scheduling the subscription end.
func (s *Foundation) clientEndMonthlyBilling(ctx context.Context, p Principal, id, orderID string, confirmation billingEndConfirmation) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, o, err := s.orderWrite(ctx, p, id, orderID, s.beginClientProposalWrite, true)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	last := s.clientLastBilledMonth(o)
	if o.canEndEarlier(last) {
		review := reviewBillingEnd(o, nil, last, confirmation.lang)
		if !confirmation.matches(o.ID, review) {
			return errBillingEndChanged
		}
		insert := `INSERT INTO portal_order_ends(order_id,last_month,source,client_issuer,client_subject,client_confirmation)
 VALUES($1,$2,'client',$3,$4,$5) ON CONFLICT(order_id) DO NOTHING`
		if o.End != nil {
			insert = `INSERT INTO portal_earlier_order_ends(order_id,last_month,client_issuer,client_subject,client_confirmation,original_last_month)
 SELECT order_id,$2,$3,$4,$5,last_month FROM portal_order_ends WHERE order_id=$1 ON CONFLICT(order_id) DO NOTHING`
		}
		tag, err := tx.Exec(ctx, insert, o.ID, last, p.issuer, p.subject, review.statement())
		if err != nil {
			return errTriageStorage
		}
		// Stripe may have ended it meanwhile and told the customer.
		if tag.RowsAffected() == 1 {
			if err = (endingMail{order: o, last: last, byClient: true}).queue(ctx, tx, confirmation.lang); err != nil {
				return err
			}
		}
	}
	if err = s.commitOrder(ctx, p, tx, s.pathReady(o.Collection)); err != nil {
		return err
	}
	if o.CompanyTestCheckout {
		return s.endCompanyCheckouts(ctx, o.ID)
	}
	if o.Collection == "card" && s.scheduleCardEnd(ctx, o.ID) != nil {
		// The end is recorded, so the client's form is gone; the operator's
		// page offers to ask Stripe again until it confirms.
		log.Printf("portal: card subscription end not confirmed")
	}
	return nil
}

// orderWrite opens the request's locked write as begin authorizes it and
// reads its order, which must be the one the form named and, for an end of
// monthly billing, bill monthly and not be withdrawn: the withdrawal's own,
// earlier end must stand.
func (s *Foundation) orderWrite(ctx context.Context, p Principal, id, orderID string, begin func(context.Context, Principal, string) (pgx.Tx, string, error), monthly bool) (pgx.Tx, projectOrder, error) {
	return s.orderWriteGuarded(ctx, p, id, orderID, begin, monthly, s.orderReady)
}

func (s *Foundation) orderWriteGuarded(ctx context.Context, p Principal, id, orderID string, begin func(context.Context, Principal, string) (pgx.Tx, string, error), monthly bool, customerReady func(context.Context) bool) (pgx.Tx, projectOrder, error) {
	customerPathReady := customerReady(ctx)
	if !customerPathReady && !s.internalOrderingReady(ctx) {
		return nil, projectOrder{}, ErrDenied
	}
	tx, client, err := begin(ctx, p, id)
	if err != nil {
		return nil, projectOrder{}, err
	}
	o, err := readOrderTx(ctx, tx, id, client)
	if err == nil && (o.Collection == "internal" && !s.internalOrderingReady(ctx) || o.Collection != "internal" && !customerPathReady) {
		err = ErrDenied
	}
	if err == nil && (o.ID != orderID || (monthly && (o.MonthlyMinor == 0 || o.Withdrawn != nil))) {
		err = errProposalConflict
	}
	if err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, projectOrder{}, err
	}
	return tx, o, nil
}

// endMonthlyBilling records the order's last billed month once; the same month
// again is a retry and a different one a conflict. A card order's subscription
// is then asked to end when it would next renew.
func (s *Foundation) endMonthlyBilling(ctx context.Context, p Principal, id, orderID string, last time.Time, confirmed bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, o, err := s.orderWrite(ctx, p, id, orderID, s.beginOperatorWrite, true)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	ready := s.pathReady(o.Collection)
	if o.End == nil && (!confirmed || last.Before(s.clientLastBilledMonth(o))) {
		// Earlier months may already be invoiced or charged.
		return errProposalConflict
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject) VALUES($1,$2,'operator',$3,$4) ON CONFLICT(order_id) DO NOTHING`, o.ID, last, p.issuer, p.subject)
	if err != nil {
		return errTriageStorage
	}
	var recorded time.Time
	if err = tx.QueryRow(ctx, `SELECT last_month FROM portal_order_ends WHERE order_id=$1`, o.ID).Scan(&recorded); err != nil {
		return errTriageStorage
	}
	// Both the original notice and the retry form for the customer's earlier
	// month are safe to replay. Scheduling always reads the effective month.
	if !recorded.Equal(last) && (o.End == nil || !o.End.LastMonth.Equal(last)) {
		return errProposalConflict
	}
	if tag.RowsAffected() == 1 {
		if err = (endingMail{order: o, last: last}).queue(ctx, tx, ""); err != nil {
			return err
		}
	}
	if err = commitProposalWrite(ctx, p, tx, ready); err != nil {
		return err
	}
	if o.CompanyTestCheckout {
		return s.endCompanyCheckouts(ctx, o.ID)
	}
	if o.Collection == "card" {
		// The notice was saved. Show the retry form on a provider refusal.
		if err := s.scheduleCardEnd(ctx, o.ID); !errors.Is(err, errCardEndUnconfirmed) {
			return err
		}
	}
	return nil
}

var errCardEndUnconfirmed = errors.New("card billing: subscription end not confirmed")

// A caller that finds the lock busy has already committed its checkout, end
// or withdrawal. Recheck after releasing the lock so the holder also sees
// work committed between its last read and the release.
func (s *Foundation) scheduleCardEnd(ctx context.Context, order string) error {
	for {
		if !s.cardBillingReady(ctx) {
			return ErrDenied
		}
		var locked bool
		var attempted *monthlyCardEnd
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,1869820539))`, order).Scan(&locked); err != nil {
				return errTriageStorage
			}
			if !locked {
				return nil
			}
			var err error
			attempted, err = pendingMonthlyEnd(ctx, tx, order)
			if err != nil || attempted == nil {
				return err
			}
			return s.scheduleMonthlyEnd(ctx, tx, order, *attempted)
		})
		if !locked {
			return err
		}
		// Never retry a refused date in this loop. A shorter notice that
		// arrived during the refused call still needs its own request.
		if err == nil || errors.Is(err, errCardEndUnconfirmed) {
			next, readErr := pendingMonthlyEnd(ctx, s.pool, order)
			err = errors.Join(err, readErr)
			if next != nil && (err == nil || next.last.Before(attempted.last)) {
				continue
			}
		}
		return errors.Join(err, s.endWithdrawnSubscription(ctx, order))
	}
}

type monthlyCardEnd struct {
	subscription string
	last         time.Time
	earlier      bool
}

func pendingMonthlyEnd(ctx context.Context, db queryRower, order string) (*monthlyCardEnd, error) {
	var end monthlyCardEnd
	err := db.QueryRow(ctx, `SELECT c.subscription_id,e.last_month,e.earlier FROM `+effectiveOrderEnds+` e
 JOIN portal_card_checkouts c ON c.order_id=e.order_id AND c.purpose='monthly' AND c.subscription_id IS NOT NULL
 WHERE e.order_id=$1 AND NOT EXISTS (SELECT 1 FROM `+effectiveCardCancellations+` x WHERE x.subscription_id=c.subscription_id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=e.order_id)
 ORDER BY c.attempt DESC LIMIT 1`, order).Scan(&end.subscription, &end.last, &end.earlier)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &end, nil
}

// End at the first renewal after the agreed last month, without proration.
func (s *Foundation) scheduleMonthlyEnd(ctx context.Context, tx pgx.Tx, order string, end monthlyCardEnd) error {
	// The renewal is on Stripe's clock, 00:00 UTC, an hour or two after
	// Copenhagen's month begins. An end whose last month has just ended in
	// Copenhagen still ends at that renewal, which then charges nothing.
	cfg := s.cardBilling()
	at := end.last.AddDate(0, 1, 0)
	var confirmed time.Time
	var err error
	scheduled := at.After(cfg.Now())
	if scheduled {
		confirmed, err = cfg.Stripe.CancelSubscriptionAt(ctx, end.subscription, at)
	} else {
		// The renewal after the last month has passed unconfirmed: end now.
		// A month it charged never funds the order and is refunded by hand.
		confirmed, err = cfg.Stripe.CancelSubscriptionNow(ctx, end.subscription)
	}
	if err != nil || scheduled && confirmed.After(at) {
		// The operator page keeps offering to ask again.
		log.Print("portal: card subscription end not confirmed")
		return errCardEndUnconfirmed
	}
	// Match the reply to the request we made, even if a shorter end now exists.
	insert := `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`
	if end.earlier {
		insert = `INSERT INTO portal_earlier_card_cancellations(subscription_id,order_id,cancel_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`
	}
	if _, err = tx.Exec(ctx, insert, end.subscription, order, confirmed); err != nil {
		return errTriageStorage
	}
	return nil
}

// readOrderEnd adds the order's end, if any, to an order read in tx.
func readOrderEnd(ctx context.Context, tx pgx.Tx, o *projectOrder) error {
	var e orderEnd
	err := tx.QueryRow(ctx, `SELECT e.last_month,e.source,(SELECT max(x.cancel_at) FROM `+effectiveCardCancellations+` x WHERE x.order_id=e.order_id),
 (SELECT max(c.subscription_ended_at) FROM portal_card_checkouts c WHERE c.order_id=e.order_id) FROM `+effectiveOrderEnds+` e WHERE e.order_id=$1`, o.ID).Scan(&e.LastMonth, &e.Source, &e.CancelAt, &e.EndedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	if e.CancelAt != nil {
		// Stripe's billing clock is UTC. Keep the displayed date independent
		// of the application host's timezone.
		utc := e.CancelAt.UTC()
		e.CancelAt = &utc
	}
	o.End = &e
	return nil
}

// paceChangeTerm is shown beside the new monthly total before a Pace change is
// ordered, and in its confirmation: how long the new Pace runs and how it ends.
// The earliest renewal is displayed separately. The actual first charge
// depends on when the buyer confirms receipt of the written notice.
func paceChangeTerm(lang string, inMail bool) string {
	w := monthlyWordingFor(lang)
	if inMail {
		return w.paceUntil + " " + w.paceEndInMail
	}
	return w.paceUntil + " " + w.paceEnd
}
