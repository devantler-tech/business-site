package identity

// cspell:words bestillingssiden navnet

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/devantler-tech/business-site/server/internal/vies"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// How an order is taxed. A customer in Denmark pays Danish VAT. A customer in
// another EU country without a VAT number does too, while those sales stay under
// the yearly EU limit (momsloven §21 e). A company with a valid VAT number accounts
// for the VAT itself: its order's amounts are without VAT.
const (
	vatDanish    = "danish"
	vatEUPrivate = "eu-private"
	vatEUReverse = "eu-reverse"
)

// euPrivateLimitMinor stops new orders from private EU customers before the
// EUR 10,000 a year, without VAT, above which their own country's VAT applies.
// It leaves room for the exchange rate and for sales made outside the portal.
const euPrivateLimitMinor = 70_000 * 100

// euPrivateLock serializes orders that count towards the limit.
const euPrivateLock = 1869820523

var (
	errVATNumber      = errors.New("the VAT number is not valid")
	errVATUnavailable = errors.New("the VAT number could not be checked")
	errVATLimit       = errors.New("the yearly limit for private EU sales is reached")
	errVATAmount      = errors.New("the price without VAT is not a whole amount")
	errVATCountry     = errors.New("the billing country is not served")
	errVATAssessment  = errors.New("the billing country needs an assessment first")
	errVATChanged     = errors.New("the VAT treatment changed")
)

// saleVAT is the VAT treatment of a sale, with the evidence for reverse charge.
type saleVAT struct {
	Treatment, Country, Number string
	Name, Reference            string
	Checked                    *time.Time
}

// Reverse reports that the amounts are without VAT.
func (v saleVAT) Reverse() bool { return v.Treatment == vatEUReverse }

// Abroad reports a customer in another EU country.
func (v saleVAT) Abroad() bool { return v.Treatment == vatEUPrivate || v.Reverse() }

func (v saleVAT) contactCountry() string {
	if v.Abroad() {
		return v.Country
	}
	return countryDenmark
}

// Note explains a reverse charge sale to the customer.
func (v saleVAT) Note(lang string) string {
	if !v.Reverse() {
		return ""
	}
	if lang == "da" {
		return fmt.Sprintf("Priserne her er uden moms. Omvendt betalingspligt: Din virksomhed (momsnummer %s) afregner selv momsen i sit eget land.", v.Number)
	}
	return fmt.Sprintf("These prices exclude VAT. Reverse charge: your company (VAT number %s) accounts for the VAT in its own country.", v.Number)
}

// offerNote says what the prices of an offer include. An offer is always written
// with VAT. A company that pays without it learns here that the order page shows
// lower prices, unless the offer has no whole prices without VAT to order at.
func (v saleVAT) offerNote(lang string, offer projectProposal, launch *launchPlace) string {
	_, wholeOffer := offer.withoutVAT()
	_, wholeDiscount := launch.withoutVAT()
	orderable := wholeOffer && wholeDiscount
	switch {
	case v.Reverse() && orderable && lang == "da":
		return "Priserne i tilbuddet er inkl. dansk moms. Din virksomhed har et gyldigt momsnummer i et andet EU-land, så på bestillingssiden er priserne uden moms."
	case v.Reverse() && orderable:
		return "The prices in this proposal include Danish VAT. Your company has a valid VAT number in another EU country, so the prices on the order page are without VAT."
	case lang == "da":
		return "Alle priser i tilbuddet er inkl. moms."
	}
	return "All prices in this proposal include VAT."
}

// AmountVAT says what an amount includes, for a sentence about it.
func (v saleVAT) AmountVAT(lang string) string {
	switch {
	case v.Reverse() && lang == "da":
		return "uden moms (omvendt betalingspligt)"
	case v.Reverse():
		return "excluding VAT (reverse charge)"
	case lang == "da":
		return "inkl. moms"
	}
	return "including VAT"
}

// mailSuffix follows each amount in the order confirmation. A reverse charge order
// explains its prices once instead, and an internal order has nothing to pay.
func (v saleVAT) mailSuffix(lang string, internal bool) string {
	if internal || v.Reverse() {
		return ""
	}
	return " " + v.AmountVAT(lang)
}

// split divides a charged amount into its net amount and VAT.
func (v saleVAT) split(gross int64) (int64, int64, bool) {
	if v.Reverse() {
		return gross, 0, gross > 0
	}
	return splitVAT(gross)
}

// withoutVAT takes the VAT out of prices that must stay whole kroner.
func withoutVAT(amounts ...*int64) bool {
	for _, amount := range amounts {
		if *amount == 0 {
			continue
		}
		net, _, ok := splitVAT(*amount)
		if !ok || net%100 != 0 {
			return false
		}
		*amount = net
	}
	return true
}

func (d *priceDiscount) withoutVAT() *priceDiscount {
	if d == nil {
		return nil
	}
	return &priceDiscount{ListMinor: d.ListMinor * 100 / (100 + vatPercent), PriceMinor: d.PriceMinor * 100 / (100 + vatPercent)}
}

func (d projectProposal) withoutVAT() (projectProposal, bool) {
	ok := withoutVAT(&d.OneTimeMinor, &d.MonthlyMinor)
	d.CatalogueOneTimeMinor = d.CatalogueOneTimeMinor * 100 / (100 + vatPercent)
	d.CatalogueMonthlyMinor = d.CatalogueMonthlyMinor * 100 / (100 + vatPercent)
	// A generated quote ends its terms with a sentence about Danish VAT.
	for _, sentence := range offerings.VAT {
		d.OneTimeTerms = strings.TrimSpace(strings.TrimSuffix(d.OneTimeTerms, sentence))
		d.MonthlyTerms = strings.TrimSpace(strings.TrimSuffix(d.MonthlyTerms, sentence))
	}
	return d, ok && !claimsVAT(d.OneTimeTerms) && !claimsVAT(d.MonthlyTerms)
}

var (
	// deniedVAT is wording that agrees with a sale without VAT.
	deniedVAT = regexp.MustCompile(`(?i)\b(?:(?:(?:not|ikke) (?:incl|inkl)\pL*|excl\pL*|ekskl\pL*|without|uden)\.? (?:(?:danish|dansk) )?(?:VAT|moms)|(?:VAT|moms\pL*) (?:is|er) (?:not|ikke) (?:incl|inkl)\pL*)\b`)
	// deniedTwice turns such wording into a claim that VAT is included.
	deniedTwice = regexp.MustCompile(`(?i)\b(?:not|ikke)\b[^.\n]*\b(?:excl|ekskl|without|uden)`)
	namedVAT    = regexp.MustCompile(`(?i)\b(?:VAT|moms\pL*)\b`)
)

// claimsVAT reports terms that may say a price includes VAT. The operator wrote them
// and the customer agreed to them, so a sale without VAT needs a corrected quote.
func claimsVAT(terms string) bool {
	return namedVAT.MatchString(terms) && (deniedTwice.MatchString(terms) || namedVAT.MatchString(deniedVAT.ReplaceAllString(terms, "")))
}

func (l *launchPlace) withoutVAT() (*launchPlace, bool) {
	if l == nil {
		return nil, true
	}
	net := *l
	return &net, withoutVAT(&net.ListMinor, &net.DiscountMinor)
}

func addonsWithoutVAT(addons []orderAddon) ([]orderAddon, bool) {
	result, ok := make([]orderAddon, len(addons)), true
	for i, a := range addons {
		ok = withoutVAT(&a.UnitMinor) && ok
		result[i] = a
	}
	return result, ok
}

// VATChecker answers whether an EU VAT number is valid. An error is no answer.
type VATChecker interface {
	Check(ctx context.Context, vat string) (vies.Result, error)
}

// vatChecks remembers answers for a while, so opening the order page again does
// not ask VIES each time.
type vatChecks struct {
	api   VATChecker
	mu    sync.Mutex
	known map[string]vatAnswer
}

type vatAnswer struct {
	vies.Result
	at time.Time
}

const (
	vatValidFor   = time.Hour
	vatInvalidFor = time.Minute
)

func (c *vatChecks) check(ctx context.Context, vat string) (vatAnswer, error) {
	c.mu.Lock()
	known, ok := c.known[vat]
	c.mu.Unlock()
	keep := vatInvalidFor
	if known.Valid {
		keep = vatValidFor
	}
	if ok && time.Since(known.at) < keep {
		return known, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result, err := c.api.Check(ctx, vat)
	if err != nil {
		log.Printf("portal: a VAT number could not be checked: %v", err)
		return vatAnswer{}, errVATUnavailable
	}
	answer := vatAnswer{Result: result, at: time.Now()}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.known) >= 1000 {
		clear(c.known)
	}
	c.known[vat] = answer
	return answer, nil
}

// EnableEUSales supplies the VAT number check. The false-default portal-eu-sales
// gate still decides whether customers in other EU countries can order.
func (s *Foundation) EnableEUSales(api VATChecker) error {
	if api == nil {
		return errors.New("EU sales are not configured")
	}
	s.vatChecks.Store(&vatChecks{api: api, known: map[string]vatAnswer{}})
	return nil
}

func (s *Foundation) euSalesReady(ctx context.Context) bool {
	if s.vatChecks.Load() == nil || !s.cardBillingReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-eu-sales", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx)
}

// saleFor decides the VAT treatment from the customer's saved billing details.
// It may wait for VIES, so never call it inside a transaction. For Denmark the
// country still has to be confirmed in Numina.
func (s *Foundation) saleFor(ctx context.Context, client string) (saleVAT, error) {
	country, number, err := billingRegion(ctx, s.pool, client)
	if err != nil {
		return saleVAT{}, errTriageStorage
	}
	if country == countryOther {
		// The offer covers Denmark and the EU. Anything else is assessed first.
		return saleVAT{Treatment: vatDanish}, errVATAssessment
	}
	if !euCountry(country) {
		return saleVAT{Treatment: vatDanish}, nil
	}
	sale := saleVAT{Treatment: vatEUPrivate, Country: country}
	if !s.euSalesReady(ctx) {
		return sale, errVATCountry
	}
	if number == "" {
		return sale, nil
	}
	sale.Number = number
	answer, err := s.vatChecks.Load().check(ctx, number)
	if err != nil {
		return sale, err
	}
	if !answer.Valid {
		return sale, errVATNumber
	}
	sale.Treatment, sale.Checked = vatEUReverse, &answer.at
	sale.Name, sale.Reference = boundedText(answer.Name, 300), boundedText(answer.Reference, 100)
	return sale, nil
}

func boundedText(text string, limit int) string {
	runes := []rune(strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), ""))
	return string(runes[:min(len(runes), limit)])
}

// billingRegion reads the saved country and VAT number behind a treatment.
func billingRegion(ctx context.Context, db queryRower, client string) (country, number string, err error) {
	err = db.QueryRow(ctx, `SELECT billing_country,vat_number FROM portal_contacts WHERE client_id=$1`, client).Scan(&country, &number)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return country, number, err
}

// lockBillingRegion also keeps the details as they are until the order commits.
func lockBillingRegion(ctx context.Context, tx pgx.Tx, client string) (country, number string, err error) {
	err = tx.QueryRow(ctx, `SELECT billing_country,vat_number FROM portal_contacts WHERE client_id=$1 FOR SHARE`, client).Scan(&country, &number)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return country, number, err
}

// sameNumber compares with a contact's VAT number, which may lack the prefix.
func (v saleVAT) sameNumber(other string) bool {
	other = strings.ToUpper(strings.NewReplacer(" ", "", ".", "", "-", "").Replace(other))
	return v.Number != "" && (other == v.Number || other == strings.TrimPrefix(v.Number, vatPrefix(v.Country)))
}

// saleOpen reports whether new payments and records for the sale may still start.
func (s *Foundation) saleOpen(ctx context.Context, v saleVAT) bool {
	return !v.Abroad() || s.euSalesReady(ctx)
}

// Key names the treatment in the order form. It is empty for Denmark. The order only
// compares it, so the customer never orders at prices other than those shown.
func (v saleVAT) Key() string {
	if !v.Abroad() {
		return ""
	}
	return strings.TrimSuffix(v.Treatment+":"+v.Country+":"+v.Number, ":")
}

// matches reports that the saved details still are those the treatment was
// decided from.
func (v saleVAT) matches(country, number string) bool {
	if !v.Abroad() {
		return !euCountry(country) && country != countryOther
	}
	return v.Country == country && v.Number == number
}

// lateRenewal finds an ended or withdrawn order o whose subscription can still charge one
// more month: Stripe has not confirmed the end, or a renewal from just before the end may
// still be on its way.
const lateRenewal = `EXISTS (SELECT 1 FROM portal_card_checkouts k WHERE k.order_id=o.id AND k.subscription_id IS NOT NULL
  AND coalesce(k.subscription_ended_at > now()-interval '2 days',true)
  AND NOT EXISTS (SELECT 1 FROM ` + effectiveCardCancellations + ` x WHERE x.subscription_id=k.subscription_id)
  AND NOT EXISTS (SELECT 1 FROM portal_withdrawal_cancellations x WHERE x.subscription_id=k.subscription_id AND x.recorded_at < now()-interval '2 days'))`

// euPrivatePaceRoom keeps the most expensive price that can still be charged.
// A newer agreement releases room when Stripe applies it, and a withdrawal
// releases room when Stripe confirms its reversion.
const euPrivatePaceRoom = `LEFT JOIN LATERAL (
  SELECT greatest(o.monthly_minor,max(p.monthly_minor)) AS monthly_minor
  FROM portal_pace_agreements p
  WHERE p.order_id=o.id
    AND (
      NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id)
      OR (
        NOT EXISTS (SELECT 1 FROM portal_card_pace_reversion_applications r WHERE r.change_id=p.id)
        AND (EXISTS (SELECT 1 FROM portal_card_pace_applications a WHERE a.change_id=p.id)
             OR EXISTS (SELECT 1 FROM portal_card_pace_reversions r WHERE r.change_id=p.id))
      )
    )
    AND NOT EXISTS (
      SELECT 1 FROM portal_pace_agreements newer JOIN portal_card_pace_applications a ON a.change_id=newer.id
      WHERE newer.order_id=p.order_id
        AND (newer.accepted_at,newer.id COLLATE "C") > (p.accepted_at,p.id COLLATE "C")
        AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=newer.id)
    )
) pace ON true`

// euPrivateRoom reports whether one more order keeps private EU sales under the
// limit. It counts more than a year can hold: every one-time price ordered or paid in
// the last twelve months or still payable, a full year of every running monthly price,
// or what was paid if that is more, and every month an ended order was billed or still
// will be, paid or not. An order that was withdrawn or ended keeps its room while Stripe
// can still take a payment for it.
func euPrivateRoom(ctx context.Context, db queryRower, oneTime, monthly int64) error {
	var committed int64
	if err := db.QueryRow(ctx, `SELECT coalesce(sum(
  CASE WHEN o.placed_at > now()-interval '1 year' OR EXISTS (SELECT 1 FROM portal_order_charges c WHERE c.order_id=o.id AND c.period='acceptance' AND c.settled_at > now()-interval '1 year')
    OR NOT EXISTS (SELECT 1 FROM portal_order_charges c WHERE c.order_id=o.id AND c.period='acceptance' AND c.settled_at IS NOT NULL)
      AND (NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id) OR EXISTS (SELECT 1 FROM portal_card_checkouts k WHERE k.order_id=o.id AND k.purpose='one-time' AND k.state IN ('open','processing')))
    THEN o.one_time_minor ELSE 0 END
  + CASE WHEN EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id) OR EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
    THEN coalesce((SELECT sum(c.gross_minor) FROM portal_order_charges c WHERE c.order_id=o.id AND c.period<>'acceptance' AND c.settled_at > now()-interval '1 year'),0)
      + CASE WHEN EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id) THEN 0
        ELSE o.monthly_minor * coalesce((SELECT count(*) FROM `+effectiveOrderEnds+` e, generate_series(greatest(o.monthly_from::timestamp,date_trunc('month',now()::timestamp)-interval '1 year'),e.last_month::timestamp,interval '1 month') AS m(month)
          WHERE e.order_id=o.id AND NOT EXISTS (SELECT 1 FROM portal_order_charges c WHERE c.order_id=o.id AND c.period=to_char(m.month,'YYYY-MM') AND c.settled_at IS NOT NULL)),0) END
      + CASE WHEN `+lateRenewal+` THEN pace.monthly_minor ELSE 0 END
    ELSE greatest(12*pace.monthly_minor,
      coalesce((SELECT sum(c.gross_minor) FROM portal_order_charges c WHERE c.order_id=o.id AND c.period<>'acceptance' AND c.settled_at > now()-interval '1 year'),0)) END),0)::bigint
 FROM portal_orders o `+euPrivatePaceRoom+` WHERE o.vat_treatment='eu-private'`).Scan(&committed); err != nil {
		return errTriageStorage
	}
	total := (committed + oneTime + 12*monthly) * 100 / (100 + vatPercent)
	if total > euPrivateLimitMinor {
		return errVATLimit
	}
	return nil
}

// lockEUPrivateRoom checks the limit so that two orders never share the last room.
func lockEUPrivateRoom(ctx context.Context, tx pgx.Tx, oneTime, monthly int64) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(euPrivateLock)); err != nil {
		return errTriageStorage
	}
	err := euPrivateRoom(ctx, tx, oneTime, monthly)
	if errors.Is(err, errVATLimit) {
		log.Printf("portal: private EU sales have reached the yearly limit; register for the EU One Stop Shop to take more")
	} else if err == nil && errors.Is(euPrivateRoom(ctx, tx, oneTime+euPrivateLimitMinor*(100+vatPercent)/400, monthly), errVATLimit) {
		log.Printf("portal: private EU sales are above three quarters of the yearly limit")
	}
	return err
}

// holdAssessment is the hold that stops every way to pay, not only card.
const holdAssessment = "assessment"

// saleHold names why a customer cannot pay by card, for the order page.
func saleHold(err error) string {
	switch {
	case errors.Is(err, errVATAssessment):
		return holdAssessment
	case errors.Is(err, errVATNumber):
		return "vat-number"
	case errors.Is(err, errVATUnavailable):
		return "vat-unavailable"
	case errors.Is(err, errVATLimit), errors.Is(err, errVATAmount), errors.Is(err, errVATCountry):
		return "contact-us"
	}
	return "country"
}

// euCountryName is a country in both portal languages.
type euCountryName struct{ Code, English, Danish string }

// Name is the country's name in lang.
func (c euCountryName) Name(lang string) string {
	if lang == "da" {
		return c.Danish
	}
	return c.English
}

// euCountries are the other EU countries in the order of their English names.
var euCountries = []euCountryName{
	{"AT", "Austria", "Østrig"}, {"BE", "Belgium", "Belgien"}, {"BG", "Bulgaria", "Bulgarien"}, {"HR", "Croatia", "Kroatien"},
	{"CY", "Cyprus", "Cypern"}, {"CZ", "Czechia", "Tjekkiet"}, {"EE", "Estonia", "Estland"}, {"FI", "Finland", "Finland"},
	{"FR", "France", "Frankrig"}, {"DE", "Germany", "Tyskland"}, {"GR", "Greece", "Grækenland"}, {"HU", "Hungary", "Ungarn"},
	{"IE", "Ireland", "Irland"}, {"IT", "Italy", "Italien"}, {"LV", "Latvia", "Letland"}, {"LT", "Lithuania", "Litauen"},
	{"LU", "Luxembourg", "Luxembourg"}, {"MT", "Malta", "Malta"}, {"NL", "Netherlands", "Holland"}, {"PL", "Poland", "Polen"},
	{"PT", "Portugal", "Portugal"}, {"RO", "Romania", "Rumænien"}, {"SK", "Slovakia", "Slovakiet"}, {"SI", "Slovenia", "Slovenien"},
	{"ES", "Spain", "Spanien"}, {"SE", "Sweden", "Sverige"},
}

func euCountry(code string) bool {
	for _, c := range euCountries {
		if c.Code == code {
			return true
		}
	}
	return false
}

// vatPrefix is how a country's VAT numbers start.
func vatPrefix(country string) string {
	if country == "GR" {
		return "EL"
	}
	return country
}

// agreedDiscount is a quote's discount at the order's own prices.
func (o projectOrder) agreedDiscount(d *priceDiscount) *priceDiscount {
	if o.VAT.Reverse() {
		return d.withoutVAT()
	}
	return d
}

// chargeVAT completes a Checkout with the order's VAT treatment: Danish VAT
// through the confirmed tax rate, or for reverse charge a Stripe customer whose
// invoices carry both VAT numbers and no VAT.
func (s *Foundation) chargeVAT(ctx context.Context, cfg *CardBilling, client string, o projectOrder, lang string, checkout *stripe.Checkout) error {
	if !o.VAT.Reverse() {
		return s.confirmVATRate(ctx, cfg)
	}
	profile, err := readBillingProfile(ctx, s.pool, client)
	if err != nil {
		return err
	}
	if !o.VAT.matches(profile.Billing.Country, profile.Billing.VATNumber) {
		return ErrDenied
	}
	// The order's payments share one customer, brought up to date for a new attempt.
	err = s.pool.QueryRow(ctx, `SELECT coalesce((SELECT customer_id FROM portal_card_checkouts WHERE order_id=$1 AND customer_id<>'' ORDER BY updated_at DESC LIMIT 1),'')`, o.ID).Scan(&checkout.Customer)
	if err != nil {
		return errTriageStorage
	}
	checkout.Customer, err = cfg.Stripe.SaveReverseChargeCustomer(ctx, "portal-"+o.ID+"-customer-"+secret(), checkout.Customer, o.reverseChargeCustomer(profile, lang))
	return err
}

func (o projectOrder) reverseChargeCustomer(profile billingProfile, lang string) stripe.ReverseChargeCustomer {
	return stripe.ReverseChargeCustomer{
		Name: profile.Name, Email: profile.Email, Street: profile.Billing.Street, Zip: profile.Billing.Zip, City: profile.Billing.City,
		Country: o.VAT.Country, VATNumber: o.VAT.Number, Footer: o.VAT.invoiceFooter(lang), Locale: lang,
		Metadata: map[string]string{"portal_order": o.ID},
	}
}

// invoiceFooter is the reverse charge statement an invoice must carry.
func (v saleVAT) invoiceFooter(lang string) string {
	if lang == "da" {
		return "Omvendt betalingspligt (reverse charge): Køberen afregner momsen, jf. artikel 196 i direktiv 2006/112/EF. Købers momsnummer: " + v.Number
	}
	return "Reverse charge: the buyer accounts for the VAT, Article 196 of Directive 2006/112/EC. Buyer's VAT number: " + v.Number
}

// namedBy reports whether an order form names exactly the order's add-ons, at
// their stored prices or, for a reverse charge order, at the catalogue's.
func (o projectOrder) namedBy(values []string) bool {
	if sameAddons(o.OrderedAddons(), values) {
		return true
	}
	if !o.VAT.Reverse() {
		return false
	}
	listed := slices.Clone(o.Addons)
	for i := range listed {
		listed[i].UnitMinor = listed[i].UnitMinor * (100 + vatPercent) / 100
	}
	return sameAddons(listed, values)
}

// withoutPace drops Pace from the offer and order form. It serves customers in Denmark.
func (p *requestPageData) withoutPace() {
	p.AddonChoices = slices.DeleteFunc(slices.Clone(p.AddonChoices), func(c addonChoice) bool { return c.Tier != "" })
	p.OrderAddons, _ = splitPaceChoice(p.OrderAddons)
	p.PricedAddons, _ = splitPaceChoice(p.PricedAddons)
	p.ReviewedAddons, _ = splitPaceChoice(p.ReviewedAddons)
}

// applyVAT shows the order at the prices the VAT treatment gives it.
func (p *requestPageData) applyVAT(ctx context.Context, s *Foundation, sale saleVAT) error {
	switch {
	case sale.Treatment == vatEUPrivate:
		p.VAT = sale
		var launch int64
		if p.Launch != nil {
			launch = p.Launch.DiscountMinor
		}
		one, monthly := addonTotals(p.OrderAddons)
		return euPrivateRoom(ctx, s.pool, one+p.OrderProposal.OneTimeMinor-launch, monthly+p.OrderProposal.MonthlyMinor)
	case !sale.Reverse():
		return nil
	}
	quote, quoteOK := p.OrderProposal.withoutVAT()
	launch, launchOK := p.Launch.withoutVAT()
	addons, addonsOK := addonsWithoutVAT(p.OrderAddons)
	if !quoteOK || !launchOK || !addonsOK {
		return errVATAmount
	}
	p.VAT, p.OrderProposal, p.Launch, p.PricedAddons = sale, &quote, launch, addons
	for i := range p.AddonChoices {
		p.AddonChoices[i].Price = p.AddonChoices[i].Price * 100 / (100 + vatPercent)
	}
	return nil
}

// offeredEUCountries are the choices of the contact form. While EU sales are off
// it still lists the customer's saved country, so an unrelated edit keeps it.
func offeredEUCountries(open bool, saved string) []euCountryName {
	if open {
		return euCountries
	}
	for _, c := range euCountries {
		if c.Code == saved {
			return []euCountryName{c}
		}
	}
	return nil
}

// OperatorNote is the evidence behind an order's treatment, for the operator.
func (v saleVAT) OperatorNote(lang string) string {
	da := lang == "da"
	switch {
	case v.Treatment == vatEUPrivate && da:
		return "EU-kunde uden momsnummer (" + v.Country + "): dansk moms."
	case v.Treatment == vatEUPrivate:
		return "EU customer without a VAT number (" + v.Country + "): Danish VAT."
	case !v.Reverse() || v.Checked == nil:
		return ""
	}
	company, day := v.Number, v.Checked.In(copenhagen).Format(time.DateOnly)
	if v.Name != "" {
		company += ", " + v.Name
	}
	note := fmt.Sprintf("Reverse charge without VAT: %s. Confirmed in VIES %s", company, day)
	if da {
		note = fmt.Sprintf("Omvendt betalingspligt uden moms: %s. Bekræftet i VIES %s", company, day)
	}
	if v.Reference != "" {
		note += " (" + v.Reference + ")"
	}
	// VIES confirms that a number is valid, not that it is this customer's.
	switch {
	case v.Name == "" && da:
		return note + ". VIES oplyser ikke navnet. Få bekræftet, at nummeret er kundens, før arbejdet begynder."
	case v.Name == "":
		return note + ". VIES gives no name. Confirm that the number is the customer's before work starts."
	case da:
		return note + ". Kontrollér, at navnet er kundens virksomhed, før arbejdet begynder."
	}
	return note + ". Check that the name is the customer's company before work starts."
}
