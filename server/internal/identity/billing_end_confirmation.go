package identity

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	errBillingEndChanged  = errors.New("billing end review changed")
	billingEndFingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type billingEndReview struct {
	AddonID, Summary, Timing, Price, Effect, Acknowledgment, Button string
}

func (r billingEndReview) statement() string {
	return strings.Join([]string{r.Summary, r.Timing, r.Price, r.Effect, r.Acknowledgment}, "\n")
}

// The fingerprint is a precondition for the displayed facts. The normal route
// and order write still require a current membership and a CSRF-protected session.
func (r billingEndReview) Fingerprint(order, lang string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(order+"\x00"+r.AddonID+"\x00"+lang+"\x00"+r.statement())))
}

type billingEndConfirmation struct{ lang, fingerprint string }

func (c billingEndConfirmation) matches(order string, review billingEndReview) bool {
	return c.fingerprint == review.Fingerprint(order, c.lang)
}

func reviewBillingEnd(o projectOrder, addon *orderAddon, last time.Time, lang string) billingEndReview {
	month := last.Format("2006-01")
	next := last.AddDate(0, 1, 0).Format("2006-01")
	gross, _ := o.monthlyPricing(next)
	current := gross / 100
	amount := current
	r := billingEndReview{
		Summary:        "Review ending hosting",
		Timing:         fmt.Sprintf("Hosting and monthly add-ons run through %s.", month),
		Effect:         "The site's hosting ends. You keep delivered work, and existing invoices and payments still apply.",
		Acknowledgment: "I agree to end hosting and monthly billing as shown above.",
		Button:         "End monthly billing",
	}
	if lang == "da" {
		r.Summary = "Gennemgå opsigelse af hosting"
		r.Timing = fmt.Sprintf("Hosting og månedlige tilvalg fortsætter til og med %s.", month)
		r.Effect = "Hjemmesidens hosting ophører. Du beholder leveret arbejde, og eksisterende fakturaer og betalinger gælder fortsat."
		r.Acknowledgment = "Jeg accepterer at opsige hosting og månedlig betaling som beskrevet ovenfor."
		r.Button = "Opsig månedlig betaling"
	}
	if addon != nil {
		amount = addon.TotalDKK()
		r.AddonID = addon.ID
		name := addon.Title(lang)
		r.Summary = "Review ending " + name
		r.Timing = fmt.Sprintf("%s runs through %s.", name, month)
		r.Effect = "Hosting and any other add-ons continue under their current terms. You keep delivered work, and existing invoices and payments still apply."
		r.Acknowledgment = "I agree to end this add-on as shown above."
		r.Button = "End this add-on after " + month
		if lang == "da" {
			r.Summary = "Gennemgå opsigelse af " + name
			r.Timing = fmt.Sprintf("%s fortsætter til og med %s.", name, month)
			r.Effect = "Hosting og eventuelle øvrige tilvalg fortsætter på de nuværende vilkår. Du beholder leveret arbejde, og eksisterende fakturaer og betalinger gælder fortsat."
			r.Acknowledgment = "Jeg accepterer at opsige dette tilvalg som beskrevet ovenfor."
			r.Button = "Opsig tilvalget efter " + month
		}
	}
	r.Price = fmt.Sprintf("%s per month stops after %s.", dkk(lang, amount), month)
	if lang == "da" {
		r.Price = fmt.Sprintf("%s om måneden bortfalder efter %s.", dkk(lang, amount), month)
	}
	if addon != nil {
		if lang == "da" {
			r.Price += fmt.Sprintf(" Det resterende månedsbeløb er %s.", dkk(lang, current-amount))
		} else {
			r.Price += fmt.Sprintf(" The remaining monthly amount is %s.", dkk(lang, current-amount))
		}
	}
	if o.Collection != "internal" && o.MonthlyFrom.After(last) {
		if lang == "da" {
			r.Timing += fmt.Sprintf(" Ved bekræftelse stopper betalingen for disse ydelser inden den første planlagte opkrævning i %s.", o.MonthlyStart())
		} else {
			r.Timing += fmt.Sprintf(" Confirming ends billing for these services before the first planned charge in %s.", o.MonthlyStart())
		}
	}
	if o.Collection == "internal" {
		r.Price = fmt.Sprintf("Your payment is 0 DKK. The monthly list price for the services ending is %s.", dkk(lang, amount))
		if addon == nil {
			r.Summary, r.Acknowledgment, r.Button = "Review ending monthly services", "I agree to end these services as shown above.", "End monthly services"
		}
		if lang == "da" {
			r.Price = fmt.Sprintf("Du betaler 0 DKK. Den månedlige listepris for de ydelser, der ophører, er %s.", dkk(lang, amount))
			if addon == nil {
				r.Summary, r.Acknowledgment, r.Button = "Gennemgå opsigelse af månedlige ydelser", "Jeg accepterer at opsige disse ydelser som beskrevet ovenfor.", "Opsig månedlige ydelser"
			}
		}
	}
	return r
}

func (p *requestPageData) reviewBillingEnds(last time.Time) {
	o := p.Order
	if o.MonthlyMinor == 0 || !o.canEndEarlier(last) || o.Withdrawn != nil {
		return
	}
	allowed := o.Collection == "internal" && p.InternalOption ||
		o.Collection == "invoice" && p.InvoiceOption || o.Collection == "card" && p.CardOption
	if !allowed {
		return
	}
	p.BillingEndReviews = append(p.BillingEndReviews, reviewBillingEnd(*o, nil, last, p.Lang))
	managePace := o.latestPaceChange() != nil ||
		p.PaceChange != nil && slices.ContainsFunc(p.PaceChange.Options, func(choice addonChoice) bool { return choice.ID == endPaceID })
	for _, a := range o.Addons {
		if a.Monthly() && a.LastMonth == nil && (!managePace || !isPaceAddon(a)) {
			p.BillingEndReviews = append(p.BillingEndReviews, reviewBillingEnd(*o, &a, last, p.Lang))
		}
	}
}

func (b *browser) confirmBillingEnd(addonEnd bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fields := []string{"order", "confirmation", "billing_review"}
		if addonEnd {
			fields = append(fields, "addon")
		}
		if !onlyFields(r, fields...) || r.PostForm.Get("confirmation") != "yes" {
			b.render(w, r, 400, "error", "", "")
			return
		}
		order, addon, fingerprint := r.PostForm.Get("order"), r.PostForm.Get("addon"), r.PostForm.Get("billing_review")
		if !opaqueRequestID.MatchString(order) || !billingEndFingerprint.MatchString(fingerprint) || (addonEnd && !addonID.MatchString(addon)) {
			b.render(w, r, 400, "error", "", "")
			return
		}
		ctx, p, id := r.Context(), b.principal(r.Context()), r.PathValue("id")
		confirmation := billingEndConfirmation{language(r), fingerprint}
		var err error
		if addonEnd {
			err = b.foundation.endOrderAddon(ctx, p, id, order, addon, confirmation)
		} else {
			err = b.foundation.clientEndMonthlyBilling(ctx, p, id, order, confirmation)
		}
		b.clientOrderResult(w, r, err)
	}
}
