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
	CanWithdraw    bool
	CanAcknowledge bool
	CardAttention  bool
	Previous       string
	// earliest stays put when the customer selects an ending, which moves EffectiveMonth.
	earliest time.Time
}

const endPaceID = "pace-none"

var endPace = addonOffer{
	ID: endPaceID,
	Text: map[string]addonText{
		"en": {Title: "End Pace", Description: "Hosting and your other add-ons continue. Your previous invoices stay as issued."},
		"da": {Title: "Opsig Pace", Description: "Hosting og dine øvrige tilvalg fortsætter. Dine tidligere fakturaer ændres ikke."},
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

func (r paceChangeReview) Fingerprint(order, lang string) string {
	// The run-and-end sentence is part of what the customer reviewed.
	term := ""
	if !r.Ending() {
		term = r.Term(lang)
	}
	facts := fmt.Sprintf("pace-v2\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s",
		order, lang, r.Selected.ID, r.Selected.Price, r.CurrentMinor, r.NewMinor, r.Starts(), r.TermsHash, r.Selected.Description(lang), r.Previous, term)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(facts)))
}

func (p *requestPageData) reviewPaceChange(now time.Time, query url.Values, terms *orderTermsCopy, termsHash string, cardReady, purchasesReady bool, buyer Principal) {
	o := p.Order
	month := o.renewalMonth(now)
	if (o.Collection != "invoice" && o.Collection != "card") || o.MonthlyMinor == 0 || o.MonthlyFrom.After(month) || o.Withdrawn != nil || o.CompanyTestCheckout {
		return
	}
	ready := o.Collection == "invoice" && p.InvoiceOption || o.Collection == "card" && o.Subscribed && cardReady
	if !ready && o.latestPaceChange() == nil {
		return
	}
	cardAttention := o.cardPaceNeedsConfirmation(now)
	canOrder := o.End == nil && ready && terms != nil && !cardAttention
	canEnd := o.End == nil && ready && (canOrder || o.latestPaceChange() != nil)
	review := quotePaceChange(*o, p.Request.Product, now, query["pace"], canOrder && purchasesReady, canEnd)
	if review.Pending == nil && len(review.Options) == 0 && !cardAttention {
		return
	}
	review.Terms, review.TermsHash = terms, termsHash
	if review.Ending() {
		review.TermsHash = endPaceTermsHash
	}
	review.Changed = query.Get("pace-review") == "changed"
	review.CardAttention = cardAttention
	if review.Pending != nil {
		review.CanAcknowledge = review.Pending.AwaitingReceipt() && review.Pending.ConfirmationSent &&
			review.Pending.Issuer == buyer.issuer && review.Pending.Subject == buyer.subject && o.End == nil
	}
	p.PaceChange = &review
	if review.Selected != nil {
		p.LanguageURL += "&" + url.Values{"pace": {review.Selected.ID}}.Encode() + "#pace-review"
	}
}

func (o projectOrder) CardPaceNeedsAttention() bool {
	return o.cardPaceNeedsConfirmation(time.Now())
}

func (o projectOrder) cardPaceNeedsConfirmation(now time.Time) bool {
	change := o.paceChangeAt(o.renewalMonth(now))
	return change != nil && change.AwaitingCardUpdate && o.End == nil && o.Withdrawn == nil
}

// quotePaceChange preserves every already-recorded charge and the current month.
// The monthly total removes only Pace and includes all other recurring add-ons
// still due in the first eligible month.
func quotePaceChange(o projectOrder, product string, now time.Time, choice []string, canOrder, canEnd bool) paceChangeReview {
	month := o.renewalMonth(now)
	next := o.nextPaceRenewal(now)
	effective := o.paceRenewalAfter(now, withdrawalDeadline(now))
	review := paceChangeReview{EffectiveMonth: effective, earliest: effective}
	if pending := o.latestPaceChange(); pending != nil && pending.pendingAt(o, now) {
		review.Pending = pending
		if pending.EffectiveMonth.After(effective) {
			review.earliest = pending.EffectiveMonth
		}
		review.CanWithdraw = !pending.Ending() && now.Before(pending.withdrawalDeadline(o.Collection))
		canOrder = false
	}
	current, _ := o.monthlyPricing(monthPeriod(month))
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
		}
		if existing != "" {
			review.offer(endPace, choice, base, next)
		}
	}
	return review
}

func (o projectOrder) nextPaceRenewal(now time.Time) time.Time {
	next := o.renewalMonth(now).AddDate(0, 1, 0)
	for _, charge := range o.Charges {
		recorded, err := time.Parse("2006-01", charge.Period)
		if err == nil && !recorded.Before(next) {
			next = recorded.AddDate(0, 1, 0)
		}
	}
	if o.Collection == "card" && !now.Before(next.Add(-cardPaceConfirmationLeadTime)) {
		next = next.AddDate(0, 1, 0)
	}
	return next
}

func (o projectOrder) paceRenewalAfter(now, deadline time.Time) time.Time {
	next := o.nextPaceRenewal(now)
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
	if c.AwaitingReceipt() {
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
