package identity

import (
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
}

func (r paceChangeReview) CurrentDKK() int64 { return r.CurrentMinor / 100 }
func (r paceChangeReview) NewDKK() int64     { return r.NewMinor / 100 }
func (r paceChangeReview) Starts() string    { return monthPeriod(r.EffectiveMonth) }

func (r paceChangeReview) StartsLabel(lang string) string {
	if lang == "da" {
		months := [...]string{
			"januar", "februar", "marts", "april", "maj", "juni",
			"juli", "august", "september", "oktober", "november", "december",
		}
		return months[r.EffectiveMonth.Month()-1] + " " + strconv.Itoa(r.EffectiveMonth.Year())
	}
	return r.EffectiveMonth.Format("January 2006")
}

func (p *requestPageData) reviewPaceChange(month time.Time, query url.Values, terms *orderTermsCopy) {
	o := p.Order
	if terms == nil || o.MonthlyMinor == 0 || o.MonthlyFrom.After(month) || o.End != nil || o.Withdrawn != nil || o.CompanyTestCheckout {
		return
	}
	if !(o.Collection == "invoice" && p.InvoiceOption || o.Collection == "card" && p.CardOption && o.Subscribed) {
		return
	}
	review := quotePaceChange(*o, p.Request.Product, month, query["pace"])
	if len(review.Options) == 0 {
		return
	}
	review.Terms = terms
	p.PaceChange = &review
	if review.Selected != nil {
		p.LanguageURL += "&" + url.Values{"pace": {review.Selected.ID}}.Encode() + "#pace-review"
	}
}

// quotePaceChange preserves every already-recorded charge and the current month.
// The monthly total removes only Pace and includes all other recurring add-ons
// still due in the first eligible month.
func quotePaceChange(o projectOrder, product string, month time.Time, choice []string) paceChangeReview {
	effective := month.AddDate(0, 1, 0)
	for _, charge := range o.Charges {
		recorded, err := time.Parse("2006-01", charge.Period)
		if err == nil && !recorded.Before(effective) {
			effective = recorded.AddDate(0, 1, 0)
		}
	}
	current := periodMonthly(o.MonthlyMinor, o.Addons, monthPeriod(month))
	if index := slices.IndexFunc(o.Charges, func(c orderCharge) bool { return c.Period == monthPeriod(month) }); index >= 0 {
		current = o.Charges[index].GrossMinor
	}
	review := paceChangeReview{EffectiveMonth: effective, CurrentMinor: current}
	period := monthPeriod(effective)
	base := periodMonthly(o.MonthlyMinor, o.Addons, period)
	var existing string
	for _, a := range periodAddons(o.Addons, period) {
		if offer, found := findAddon(a.ID); found && offer.Tier != "" {
			base -= a.TotalMinor()
			existing = a.ID
		}
	}
	for _, a := range availableAddons(product, true) {
		if a.Tier == "" || a.ID == existing {
			continue
		}
		option := addonChoice{addonOffer: a, Selected: len(choice) == 1 && choice[0] == a.ID}
		review.Options = append(review.Options, option)
		if option.Selected {
			review.Selected = &option
			review.NewMinor = base + a.Price*100
		}
	}
	return review
}
