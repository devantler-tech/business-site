package identity

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"
)

type paceChangeReview struct {
	Options        []addonChoice
	Selected       *addonChoice
	CurrentMinor   int64
	NewMinor       int64
	EffectiveMonth time.Time
	Terms          *orderTermsCopy
	TermsHash      string
	Pending        *orderPaceChange
	Changed        bool
	Withdrawn      bool
	Notices        []paceNotice
	CardAttention  bool
	// AwaitingCompletion explains why Pace cannot be ordered yet.
	AwaitingCompletion bool
	// Chosen is the Pace from checkout that waits for the completed project.
	Chosen   *orderAddon
	Previous string
	// earliest stays put when the customer selects an ending, which moves EffectiveMonth.
	earliest time.Time
}

// A running plan and the next one can both still be withdrawn.
type paceNotice struct {
	*orderPaceChange
	Started, CanAcknowledge      bool
	ReceiptNote, AfterWithdrawal string
}

const endPaceID = "pace-none"

var endPace = addonOffer{
	ID: endPaceID,
	Text: map[string]addonText{
		"en": {Title: "End Pace", Description: "Hosting and any other add-ons continue. Your previous invoices stay as issued."},
		"da": {Title: "Opsig Pace", Description: "Hosting og eventuelle øvrige tilvalg fortsætter. Dine tidligere fakturaer ændres ikke."},
	},
}

func (r paceChangeReview) CurrentDKK() int64 { return r.CurrentMinor / 100 }
func (r paceChangeReview) NewDKK() int64     { return r.NewMinor / 100 }
func (r paceChangeReview) Starts() string    { return monthPeriod(r.EffectiveMonth) }
func (r paceChangeReview) Ending() bool      { return r.Selected != nil && r.Selected.ID == endPaceID }
func (r paceChangeReview) OnlyEnd() bool     { return len(r.Options) == 1 && r.Options[0].ID == endPaceID }

// Term states, beside the new monthly total, how long the chosen Pace runs and how it ends.
func (r paceChangeReview) Term(lang string) string { return paceChangeTerm(lang, false) }

func (r paceChangeReview) StartsLabel(lang string) string {
	return paceMonthLabel(r.EffectiveMonth, lang)
}

func paceMonthLabel(month time.Time, lang string) string {
	if lang == "da" {
		months := [...]string{
			"januar", "februar", "marts", "april", "maj", "juni",
			"juli", "august", "september", "oktober", "november", "december",
		}
		return months[month.Month()-1] + " " + strconv.Itoa(month.Year())
	}
	return month.Format("January 2006")
}

// EarliestLabel names the first month a purchase that awaits receipt could still
// start in if the customer confirmed now, which moves on while they wait.
func (r paceChangeReview) EarliestLabel(lang string) string {
	return paceMonthLabel(r.earliest, lang)
}

func (r paceChangeReview) Fingerprint(order, lang string, sale saleVAT) string {
	term := r.Term(lang)
	if r.Ending() {
		term = r.EndConfirmation(lang, sale)
	}
	facts := fmt.Sprintf("pace-v3\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s",
		order, lang, r.Selected.ID, r.Selected.Price, r.CurrentMinor, r.NewMinor, r.Starts(), r.TermsHash, r.Selected.Description(lang), r.Previous, term)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(facts)))
}

func (p *requestPageData) reviewPaceChange(now time.Time, query url.Values, terms *orderTermsCopy, termsHash string, cardReady, purchasesReady bool, buyer Principal) {
	o := p.Order
	if (o.Collection != "invoice" && o.Collection != "card") || o.Withdrawn != nil || o.CompanyTestCheckout {
		return
	}
	// The Pace from checkout can be seen and ended before the first bill.
	chosen := o.PendingPace()
	changeable := o.paceChangeableAt(now)
	if !changeable && chosen == nil {
		return
	}
	ready := changeable && (o.Collection == "invoice" && p.InvoiceOption || o.Collection == "card" && o.Subscribed && cardReady)
	if !ready && o.latestPaceChange() == nil && chosen == nil {
		return
	}
	cardAttention := o.cardPaceNeedsConfirmation(now)
	open := ready && terms != nil && !cardAttention
	canOrder := o.End == nil && open && purchasesReady
	canEnd := o.canEndPace(now) && (chosen != nil || ready && (open || o.latestPaceChange() != nil))
	review := quotePaceChange(*o, p.Request.Product, now, query["pace"], canOrder && o.Completed != nil, canEnd)
	// A later cancellation during notice can reduce or remove the first
	// hosting bill without Pace. Keep the original agreement unchanged.
	if pending := review.Pending; o.End != nil && pending != nil && pending.Ending() {
		review.Pending = nil
		if o.billsIn(pending.EffectiveMonth) {
			ending := *pending
			ending.MonthlyMinor, _ = o.monthlyPricing(monthPeriod(ending.EffectiveMonth))
			review.Pending = &ending
		}
	}
	review.Chosen = chosen
	review.AwaitingCompletion = review.Chosen == nil && canOrder && o.Completed == nil
	for _, change := range []*orderPaceChange{review.Pending, o.withdrawableStartedPace(now)} {
		if change == nil || change.Ending() || !now.Before(change.withdrawalDeadline(o.Collection)) {
			continue
		}
		index := slices.IndexFunc(o.PaceChanges, func(c orderPaceChange) bool { return c.ID == change.ID })
		notice := paceNotice{
			orderPaceChange: change, Started: change != review.Pending,
			AfterWithdrawal: o.paceNoteWithout(index, now, p.Lang),
		}
		if change.AwaitingReceipt() && o.End == nil {
			notice.ReceiptNote = paceReceiptNote(p.Lang, change.EarlyStart != nil)
			notice.CanAcknowledge = change.ConfirmationSent && change.Issuer == buyer.issuer && change.Subject == buyer.subject
		}
		review.Notices = append(review.Notices, notice)
	}
	if review.Pending == nil && len(review.Notices) == 0 && len(review.Options) == 0 && !cardAttention && !review.AwaitingCompletion && review.Chosen == nil {
		return
	}
	review.Terms, review.TermsHash = terms, termsHash
	if review.Ending() {
		review.TermsHash = endPaceTermsHash
	}
	review.Changed = query.Get("pace-review") == "changed"
	review.CardAttention = cardAttention
	p.PaceChange = &review
	if review.Selected != nil {
		p.LanguageURL += "&" + url.Values{"pace": {review.Selected.ID}}.Encode() + "#pace-review"
	}
}

func (o projectOrder) CardPaceNeedsAttention() bool {
	return o.cardPaceNeedsConfirmation(time.Now())
}

func (o projectOrder) cardPaceNeedsConfirmation(now time.Time) bool {
	if o.Withdrawn != nil {
		return false
	}
	month := o.renewalMonth(now)
	next := month.AddDate(0, 1, 0)
	change := o.paceChangeAt(month)
	pending := change != nil && change.AwaitingCardUpdate && (!change.Ending() || !o.lastBillSettled())
	return o.billsIn(month) && pending || slices.ContainsFunc(o.PaceChanges, func(c orderPaceChange) bool {
		return c.RevertMonth != nil && !c.Reverted && !c.RevertMonth.After(next) && o.billsIn(next)
	})
}

// Once the final hosting bill has settled, there is no renewal left to change.
// Any extra Pace charge still needs a refund, even without a Stripe update.
func (o projectOrder) lastBillSettled() bool {
	return o.End != nil && slices.ContainsFunc(o.Charges, func(c orderCharge) bool {
		return c.Period == o.End.Last() && c.State == "settled"
	})
}

// overchargedPace reports whether Stripe still holds money for this withdrawal.
func (o projectOrder) overchargedPace(withdrawn orderPaceChange) bool {
	return slices.ContainsFunc(o.Charges, func(c orderCharge) bool {
		month, err := time.Parse("2006-01", c.Period)
		if err != nil || month.Before(withdrawn.EffectiveMonth) || c.State != "settled" || c.Reversal != "" {
			return false
		}
		price, _ := o.monthlyPricing(c.Period)
		if c.GrossMinor-c.ReturnedMinor <= price {
			return false
		}
		// A customer can order the same tier twice for the same month.
		// Match the original charge to the latest agreement for that tier.
		base, _ := o.withoutPace(month)
		for i := len(o.PaceChanges) - 1; i >= 0; i-- {
			plan := o.PaceChanges[i]
			start := plan.billingMonth()
			if !start.IsZero() && !start.After(month) && base+plan.AddonMinor == c.GrossMinor {
				return plan.ID == withdrawn.ID
			}
		}
		return false
	})
}

// billsIn reports whether the order still bills in month.
func (o projectOrder) billsIn(month time.Time) bool {
	return o.Withdrawn == nil && (o.End == nil || !o.End.LastMonth.Before(month))
}

// paceChangeableAt reports whether the order bills monthly by now. An invoice
// order is also open in the month before its first bill, which then includes
// Pace. Stripe has no invoice to compare with before a card order's first renewal.
func (o projectOrder) paceChangeableAt(now time.Time) bool {
	first := o.renewalMonth(now)
	if o.Collection == "invoice" {
		first = first.AddDate(0, 1, 0)
	}
	return o.MonthlyMinor > 0 && !o.MonthlyFrom.After(first)
}

// quotePaceChange preserves every already-recorded charge and the current month.
// The monthly total removes only Pace and includes all other recurring add-ons
// still due in the first eligible month.
func quotePaceChange(o projectOrder, product string, now time.Time, choice []string, canOrder, canEnd bool) paceChangeReview {
	month := o.renewalMonth(now)
	next := o.nextPaceRenewal(now)
	// The customer asks for Pace to start at the next renewal, inside the
	// withdrawal period. Only an earlier agreement still waits for its own.
	effective := o.paceStart(now)
	review := paceChangeReview{EffectiveMonth: effective, earliest: effective}
	if pending := o.latestPaceChange(); pending != nil && pending.pendingAt(o, now) {
		review.Pending = pending
		review.earliest = o.paceRenewalAfter(now, withdrawalDeadline(now))
		if pending.EffectiveMonth.After(review.earliest) {
			review.earliest = pending.EffectiveMonth
		}
		canOrder = false
	}
	current, _ := o.monthlyPricing(monthPeriod(month))
	if o.MonthlyFrom.After(month) {
		current = 0
	}
	if index := slices.IndexFunc(o.Charges, func(c orderCharge) bool { return c.Period == monthPeriod(month) }); index >= 0 {
		current = o.Charges[index].GrossMinor
	}
	review.CurrentMinor = current
	if len(o.PaceChanges) > 0 {
		previous := o.PaceChanges[len(o.PaceChanges)-1]
		review.Previous, review.Withdrawn = previous.ID, previous.Withdrawn != nil
	}
	// Buying Pace later serves Danish customers. Ending it serves everyone.
	canOrder = canOrder && !o.VAT.Abroad()
	if canOrder {
		base, existing := o.withoutPace(effective)
		if chosen := o.PendingPace(); chosen != nil {
			existing = chosen.ID
		}
		for _, a := range availableAddons(product, true) {
			if a.Tier == "" || a.ID == existing {
				continue
			}
			review.offer(a, choice, base, effective)
		}
	}
	if canEnd {
		base, existing := o.withoutPace(next)
		if review.Pending != nil {
			if review.Pending.Ending() {
				return review
			}
			existing = review.Pending.Addon
		} else if chosen := o.PendingPace(); chosen != nil {
			// Ending a Pace that never started keeps it from starting.
			existing = chosen.ID
		}
		if existing != "" {
			review.offer(endPace, choice, base, next)
		}
	}
	return review
}

// A customer can end Pace during notice if another hosting bill remains.
func (o projectOrder) canEndPace(now time.Time) bool {
	return o.canEndEarlier(o.nextPaceRenewal(now).AddDate(0, -1, 0))
}

func (o projectOrder) nextPaceRenewal(now time.Time) time.Time {
	// Stripe's preparation time does not extend the customer's agreement.
	next := o.renewalMonth(now).AddDate(0, 1, 0)
	for _, charge := range o.Charges {
		recorded, err := time.Parse("2006-01", charge.Period)
		if err == nil && !recorded.Before(next) {
			next = recorded.AddDate(0, 1, 0)
		}
	}
	return next
}

// Starts, changes and reversions need time to reach Stripe. Ending Pace
// still takes effect after the current month, even if the invoice is on its way.
func (o projectOrder) nextEditableRenewal(now time.Time) time.Time {
	next := o.nextPaceRenewal(now)
	if o.Collection == "card" && !now.Before(next.Add(-cardPaceConfirmationLeadTime)) {
		next = next.AddDate(0, 1, 0)
	}
	return next
}

// paceStart is the earliest month a new Pace can start: the next renewal, and
// after the Danish month of completion. Cards renew at midnight UTC.
func (o projectOrder) paceStart(now time.Time) time.Time {
	next := o.nextEditableRenewal(now)
	if o.Completed != nil {
		if after := firstOfNextMonth(*o.Completed); after.After(next) {
			return after
		}
	}
	return next
}

// withdrawableStartedPace is the latest running Pace that started inside its
// withdrawal period. An end does not remove the right to withdraw from it.
func (o projectOrder) withdrawableStartedPace(now time.Time) *orderPaceChange {
	for i := len(o.PaceChanges) - 1; i >= 0; i-- {
		c := &o.PaceChanges[i]
		if c.EarlyStart != nil && c.Withdrawn == nil && !c.pendingAt(o, now) && now.Before(c.withdrawalDeadline(o.Collection)) {
			return c
		}
	}
	return nil
}

// PaceRefunds are the withdrawals that may still need a refund.
func (o projectOrder) PaceRefunds() []orderPaceChange {
	return slices.DeleteFunc(slices.Clone(o.PaceChanges), func(c orderPaceChange) bool {
		if c.Withdrawn == nil {
			return true
		}
		// The portal cannot see a bank transfer back to the customer.
		if o.Collection == "invoice" && c.startedBy(o, *c.Withdrawn) {
			return false
		}
		return !o.overchargedPace(c)
	})
}

func (c orderPaceChange) startedBy(o projectOrder, at time.Time) bool {
	return c.EarlyStart != nil && !c.EffectiveMonth.After(o.renewalMonth(at))
}

func (o projectOrder) paceRenewalAfter(now, deadline time.Time) time.Time {
	next := o.nextEditableRenewal(now)
	lead := time.Duration(0)
	if o.Collection == "card" {
		lead = cardPaceConfirmationLeadTime
	}
	eligible := deadline.Add(lead)
	month := o.renewalMonth(eligible)
	if time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, billingLocation(o.Collection)).Before(eligible) {
		month = month.AddDate(0, 1, 0)
	}
	if next.After(month) {
		return next
	}
	return month
}

func (c orderPaceChange) pendingAt(o projectOrder, now time.Time) bool {
	// A plan that cannot start stays available for withdrawal, never as running Pace.
	if c.AwaitingReceipt() && c.EarlyStart == nil || c.EarlyStart != nil && !c.WithinBillingPeriod(o) {
		return now.Before(c.withdrawalDeadline(o.Collection))
	}
	return c.billingMonth().After(o.renewalMonth(now))
}

func (r *paceChangeReview) offer(offer addonOffer, choice []string, base int64, month time.Time) {
	option := addonChoice{addonOffer: offer, Selected: len(choice) == 1 && choice[0] == offer.ID}
	r.Options = append(r.Options, option)
	if option.Selected {
		r.Selected, r.EffectiveMonth = &option, month
		r.NewMinor = base + offer.Price*100
	}
}

func (o projectOrder) withoutPace(month time.Time) (int64, string) {
	base, items := o.monthlyPricing(monthPeriod(month))
	var existing string
	for _, a := range items {
		if isPaceAddon(a) {
			base -= a.TotalMinor()
			existing = a.ID
		}
	}
	return base, existing
}

func isPaceAddon(addon orderAddon) bool {
	offer, found := findAddon(addon.ID)
	return found && offer.Tier != ""
}

func (o projectOrder) latestPaceChange() *orderPaceChange {
	for i := len(o.PaceChanges) - 1; i >= 0; i-- {
		if o.PaceChanges[i].Withdrawn == nil {
			return &o.PaceChanges[i]
		}
	}
	return nil
}

// monthlyPricing selects the agreement in effect for the invoice's month.
// The original bill and non-Pace add-ons keep their own terms.
func (o projectOrder) monthlyPricing(period string) (int64, []orderAddon) {
	gross := periodMonthly(o.MonthlyMinor, o.Addons, period)
	items := periodAddons(o.Addons, period)
	month, err := time.Parse("2006-01", period)
	if err != nil {
		return gross, items
	}
	change := o.paceChangeAt(month)
	if change == nil {
		return gross, items
	}
	items = slices.DeleteFunc(items, func(addon orderAddon) bool {
		if !isPaceAddon(addon) {
			return false
		}
		gross -= addon.TotalMinor()
		return true
	})
	if change.Ending() {
		return gross, items
	}
	return gross + change.AddonMinor, append(items, orderAddon{ID: change.Addon, Kind: "monthly", Quantity: 1, UnitMinor: change.AddonMinor})
}

func (o projectOrder) paceChangeAt(month time.Time) *orderPaceChange {
	for i := len(o.PaceChanges) - 1; i >= 0; i-- {
		change := &o.PaceChanges[i]
		effective := change.billingMonth()
		if change.Withdrawn == nil && !effective.IsZero() && !effective.After(month) {
			return change
		}
	}
	return nil
}
