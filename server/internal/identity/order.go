package identity

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// copenhagen dates billing periods and invoices in the business's own time zone.
var copenhagen = mustLocation("Europe/Copenhagen")

var errOrderIntakePaused = errors.New("new orders are paused")
var (
	errProjectStartRequired = errors.New("the customer must request the project start before ordering")
	errPaceStartRequired    = errors.New("the customer must confirm when Pace starts")
	errTermsNotAccepted     = errors.New("the customer must accept the agreement terms before ordering")
)

func mustLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic("identity: time zone unavailable: " + name)
	}
	return location
}

// projectOrder is an accepted proposal with its one collection path (ADR 0030).
type projectOrder struct {
	ID, Acceptance, Collection string
	Version                    int
	UpdatesAcknowledged        bool
	CompanyTestCheckout        bool
	OneTimeMinor, MonthlyMinor int64
	MonthlyFrom, Placed        time.Time
	FirstPaidCardMonth         string
	Charges                    []orderCharge
	End                        *orderEnd
	Subscribed                 bool       // a card order's monthly subscription exists
	Withdrawn                  *time.Time // when the client withdrew from the order
	EarlyStart                 *time.Time // the client's request to start within the withdrawal period
	Completed                  *time.Time // the operator's record that the work is completely finished
	Approved                   bool       // the client answered that the delivery works
	Owed, Paid                 *int64     // a withdrawal's amount owed for work done, and what was paid
	Mail                       []orderMailState
	WithdrawalEnd              *time.Time     // when Stripe ends a withdrawn order's subscription
	Launch                     *launchPlace   // the launch place whose discount the one-time price includes
	OneTimeDiscount            *priceDiscount // the agreed discount in the one-time price
	MonthlyDiscount            *priceDiscount // the agreed discount in the monthly price
	Addons                     []orderAddon   // the standard add-ons the prices include
	PaceChoice                 *orderAddon    // the Pace chosen at checkout, which starts after completion
	PaceChanges                []orderPaceChange
	VAT                        saleVAT
	appointment                appointmentOrderSelection
	processing                 processingSchedule
	companyAddonRemovalPending bool
	orderedInDanish            bool
	hasEndingAddress           bool
	LaterHosting               *activeHosting // display only, when another order hosts this project
}

type appointmentOrderSelection struct {
	Reservation string
	Revision    int
}

// AddonRemovalPending reports an ended add-on that Stripe may still charge.
func (o projectOrder) AddonRemovalPending() bool {
	if o.CompanyTestCheckout {
		return o.companyAddonRemovalPending
	}
	for _, a := range o.Addons {
		if o.Collection == "card" && a.LastMonth != nil && a.Removed == nil {
			return true
		}
	}
	return false
}

// BaseOneTimeDKK and BaseMonthlyDKK are the order's prices without its add-ons.
func (o projectOrder) BaseOneTimeDKK() int64 {
	one, _ := addonTotals(o.Addons)
	return (o.OneTimeMinor - one) / 100
}
func (o projectOrder) BaseMonthlyDKK() int64 {
	_, monthly := addonTotals(o.Addons)
	return (o.MonthlyMinor - monthly) / 100
}

func (o projectOrder) OneTimeDKK() int64 { return o.OneTimeMinor / 100 }
func (o projectOrder) MonthlyDKK() int64 { return o.MonthlyMinor / 100 }

// CardMonthlyDKK shows the subscription's price for the payment on the receipt.
// The original order keeps the amount agreed at checkout.
func (o projectOrder) CardMonthlyDKK(c orderCheckout) int64 {
	if c.Open() {
		// An open session still has its creation timestamp and its original lines.
		gross := o.MonthlyMinor
		for _, a := range o.Addons {
			if a.Monthly() && a.EndedAt != nil && !a.EndedAt.After(c.UpdatedAt) {
				gross -= a.TotalMinor()
			}
		}
		return gross / 100
	}
	if c.MonthlyPeriod == "" {
		return o.MonthlyDKK()
	}
	gross, _ := o.monthlyPricing(c.MonthlyPeriod)
	return gross / 100
}

// monthlyAmount is what an order charges a month from Month on.
type monthlyAmount struct {
	Month string
	DKK   int64
}

// MonthlyAfterEnds lists the monthly amounts that follow each add-on the client ended,
// as they are billed. MonthlyDKK stays the amount the client ordered.
func (o projectOrder) MonthlyAfterEnds() []monthlyAmount {
	if o.Withdrawn != nil || o.Collection == "internal" {
		return nil
	}
	var months []string
	for _, a := range o.Addons {
		if a.Monthly() && a.LastMonth != nil && o.canEndEarlier(*a.LastMonth) {
			months = append(months, monthPeriod(a.LastMonth.AddDate(0, 1, 0)))
		}
	}
	slices.Sort(months)
	var amounts []monthlyAmount
	for _, month := range slices.Compact(months) {
		gross, _ := o.monthlyPricing(month)
		amounts = append(amounts, monthlyAmount{month, gross / 100})
	}
	return amounts
}

// PlacedDay is the local calendar date on which the client placed the order.
func (o projectOrder) PlacedDay() string { return o.Placed.In(copenhagen).Format(time.DateOnly) }

// MonthlyStart is the earliest billing month agreed in the order, as YYYY-MM.
func (o projectOrder) MonthlyStart() string { return o.MonthlyFrom.Format("2006-01") }

// orderCharge is one billing period's funding record.
type orderCharge struct {
	Period, State, Reference, Identity string
	Number                             *int
	InvoiceMinor                       int64
	InvoiceCurrency                    string
	GrossMinor                         int64
	Sent                               bool
	Reversal                           string // refunded or disputed: no longer funds the order
	ReturnedMinor                      int64  // what Stripe has refunded so far, if recorded
	RefundFailed                       bool   // the bank returned none of it
}

// InvoiceTotal shows the operator which amount differs from the charge.
func (c orderCharge) InvoiceTotal(lang string) string {
	switch c.InvoiceCurrency {
	case "":
		return ""
	case "DKK":
		return dkkMinor(lang, c.InvoiceMinor)
	default:
		return moneyText(c.InvoiceMinor, c.InvoiceCurrency)
	}
}

// PartRefund is what was refunded of a charge the client still paid the rest of, or empty.
func (c orderCharge) PartRefund(lang string) string {
	if c.Reversal == "disputed" || c.ReturnedMinor <= 0 || c.ReturnedMinor >= c.GrossMinor {
		return ""
	}
	return dkkMinor(lang, c.ReturnedMinor)
}

func (c orderCharge) GrossDKK() int64 { return c.GrossMinor / 100 }

// OneTimeCharge is the charge of the one-time price, or a zero one.
func (o projectOrder) OneTimeCharge() orderCharge {
	for _, c := range o.Charges {
		if c.Period == "acceptance" {
			return c
		}
	}
	return orderCharge{}
}

// invoiceBillingReady is the false-default gate for the invoice collection path:
// order placement, order display and the Numina sync. It has no environment mapping.
func (s *Foundation) invoiceBillingReady(ctx context.Context) bool {
	if s == nil || s.invoiceBillingIsWithheld() || !s.acceptanceReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-invoice-billing", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx)
}

// WithholdInvoiceBilling closes the whole invoice path, whatever its gate says,
// until ResumeInvoiceBilling: new invoice orders and the invoice option, Pace
// changes and order or add-on ends on invoice orders, paid appointments on the
// invoice path, and the Numina sync that invoices monthly charges and reads
// payments. Charges for months that passed meanwhile are recorded and invoiced
// once the path resumes. The runtime withholds it from startup until
// Numina confirms the key, and for good when Numina refuses it, so no order is
// confirmed that would never be invoiced and nothing reaches the wrong books.
// Everything else keeps serving.
func (s *Foundation) WithholdInvoiceBilling() {
	s.invoiceBillingWithheld.Store(true)
}

// ResumeInvoiceBilling reopens the invoice path once Numina confirmed the key.
// Its gate still decides whether anything is invoiced.
func (s *Foundation) ResumeInvoiceBilling() {
	s.invoiceBillingWithheld.Store(false)
}

// orderReady reports whether any paid order path is available.
func (s *Foundation) orderReady(ctx context.Context) bool {
	return s.invoiceBillingReady(ctx) || s.cardBillingReady(ctx)
}

func (s *Foundation) portalOrdersReady(ctx context.Context) bool {
	return s.orderReady(ctx) || s.internalOrderingReady(ctx)
}

func (s *Foundation) internalOrderingReady(ctx context.Context) bool {
	if !s.acceptanceReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-internal-ordering", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx) && ctx.Err() == nil
}

// The workspace must already be bound to the current session or request.
func internalFundingAllowed(ctx context.Context, db queryRower, client string) (bool, error) {
	var allowed bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_internal_funding_workspaces WHERE workspace_id=$1)`, client).Scan(&allowed); err != nil {
		return false, errTriageStorage
	}
	return allowed, nil
}

// orderIntakeReady checks the operational pause without changing the existing
// collection gates. An omitted setting preserves their previous behavior.
func (s *Foundation) orderIntakeReady(ctx context.Context) bool {
	result, err := s.flags.BooleanValueDetails(ctx, "portal-order-intake-paused", false, openfeature.NewEvaluationContext("", nil))
	return ctx.Err() == nil && !result.Value && (err == nil || result.ErrorCode == openfeature.FlagNotFoundCode)
}

// pathReady binds collectionReady to one path for a final checkpoint.
func (s *Foundation) pathReady(collection string) func(context.Context) bool {
	return func(ctx context.Context) bool { return s.collectionReady(ctx, collection) }
}

// collectionReady is the gate for one collection path.
func (s *Foundation) collectionReady(ctx context.Context, collection string) bool {
	switch collection {
	case "invoice":
		return s.invoiceBillingReady(ctx)
	case "card":
		return s.cardBillingReady(ctx)
	case "internal":
		return s.internalOrderingReady(ctx)
	}
	return false
}

// firstOfNextMonth is where monthly billing starts for an order placed at t.
func firstOfNextMonth(t time.Time) time.Time {
	local := t.In(copenhagen)
	return time.Date(local.Year(), local.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

// namesPace reports whether an order form chooses Pace.
func namesPace(addonValues []string) bool {
	return slices.ContainsFunc(addonValues, func(value string) bool {
		id, _, _ := strings.Cut(value, ":")
		return isPaceAddon(orderAddon{ID: id})
	})
}

// placeOrder binds the client's current acceptance to one collection path. An
// identical retry returns the existing order; a different path conflicts.
func (s *Foundation) placeOrder(ctx context.Context, p Principal, id, acceptance, collection string, earlyStart, launch, updateAcknowledged bool, addonValues []string, mc mailContext, selection appointmentOrderSelection) (projectOrder, error) {
	if (p.isClientPreview() && !s.isCustomerView()) || !s.collectionReady(ctx, collection) {
		return projectOrder{}, ErrDenied
	}
	appointment := selection != (appointmentOrderSelection{})
	ready := s.pathReady(collection)
	if appointment {
		if collection == "internal" || !opaqueRequestID.MatchString(selection.Reservation) || selection.Revision < 1 || !s.paidAppointmentsReady(ctx) {
			return projectOrder{}, ErrDenied
		}
		ready = func(ctx context.Context) bool {
			return s.collectionReady(ctx, collection) && s.paidAppointmentsReady(ctx)
		}
	}
	sale, saleErr := saleVAT{Treatment: vatDanish}, error(nil)
	if collection != "internal" {
		client, err := s.requestClient(ctx, p)
		if err != nil {
			return projectOrder{}, err
		}
		sale, saleErr = s.saleFor(ctx, client)
	}
	tx, client, err := s.beginClientProposalWrite(ctx, p, id)
	if err != nil {
		return projectOrder{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	internal := client == operatorWorkspace
	if internal != (collection == "internal") {
		return projectOrder{}, ErrDenied
	}
	if internal {
		if err := lockInternalWorkspace(ctx, tx); err != nil {
			return projectOrder{}, err
		}
	}
	history, _, err := proposalAcceptanceHistory(ctx, tx, id, client)
	if err != nil {
		return projectOrder{}, err
	}
	var current *proposalAcceptance
	for i := range history {
		if history[i].ID == acceptance && history[i].Current {
			current = &history[i]
		}
	}
	// Add-ons must exist for the request's offering; monthly ones need hosting.
	existing, err := readOrderTx(ctx, tx, id, client)
	switch {
	case err == nil:
		// A retry names the order's own add-ons; it keeps their stored prices,
		// whatever the catalogue says now. Internal orders keep their stored
		// timing independently of any old checkbox value on a retry.
		if existing.Acceptance != acceptance || existing.Collection != collection || existing.appointment != selection ||
			(!internal && (existing.EarlyStart != nil) != earlyStart) || (existing.Launch != nil) != launch || existing.UpdatesAcknowledged != updateAcknowledged ||
			existing.VAT.Key() != mc.VAT || !existing.namedBy(addonValues) {
			return projectOrder{}, errProposalConflict
		}
		return existing, s.commitOrder(ctx, p, tx, ready)
	case !errors.Is(err, pgx.ErrNoRows):
		return projectOrder{}, err
	}
	if current == nil || (current.Proposal.OneTimeMinor == 0 && current.Proposal.MonthlyMinor == 0) {
		return projectOrder{}, errProposalConflict
	}
	isAppointmentQuote := current.Proposal.ContentFormat == 2 && current.Proposal.Service.Kind == proposalServiceAppointment
	if isAppointmentQuote != appointment {
		return projectOrder{}, ErrDenied
	}
	if !internal {
		// No new order waits for the withdrawal period to end.
		if !mc.TermsAccepted {
			return projectOrder{}, errTermsNotAccepted
		}
		if !earlyStart {
			return projectOrder{}, errProjectStartRequired
		}
	}
	// Every new order starts at once, internal ones without asking. Existing
	// orders keep their stored date, including historical deferrals.
	if !s.orderIntakeReady(ctx) {
		return projectOrder{}, errOrderIntakePaused
	}
	companyTestCheckout := internal && !mc.Registration && s.companyStripeEnabled(ctx)
	if internal && mc.Registration {
		ready = func(ctx context.Context) bool { return s.internalRegistrationReady(ctx) && s.orderIntakeReady(ctx) }
	} else if internal {
		if !s.companyOrderIntakeReady(ctx) {
			return projectOrder{}, errOrderIntakePaused
		}
		baseReady := ready
		ready = func(ctx context.Context) bool {
			return baseReady(ctx) && s.companyOrderIntakeReady(ctx) && s.companyStripeEnabled(ctx) == companyTestCheckout
		}
	}
	ready, err = s.proposalDeliveryGate(ctx, current.Proposal, ready)
	if err != nil {
		return projectOrder{}, err
	}
	ready, err = s.proposalUpdateTermsGate(ctx, current.Proposal, ready)
	if err != nil {
		return projectOrder{}, err
	}
	if current.Proposal.Updates.StatutoryOnly() != updateAcknowledged {
		if updateAcknowledged {
			return projectOrder{}, errUnexpectedUpdateAck
		}
		return projectOrder{}, errUpdateTermsAck
	}
	terms, termsHash := s.termsForOrder(mc.Lang, !internal && current.Proposal.MonthlyMinor > 0, &current.Proposal)
	if terms == nil || s.sender() == nil {
		return projectOrder{}, errOrderConfirmation
	}
	if mc.TermsHash != termsHash {
		return projectOrder{}, errProposalConflict
	}
	if saleErr != nil {
		return projectOrder{}, saleErr
	}
	if country, number, err := lockBillingRegion(ctx, tx, client); err != nil {
		return projectOrder{}, errTriageStorage
	} else if !internal && (!sale.matches(country, number) || sale.Key() != mc.VAT) {
		return projectOrder{}, errVATChanged
	}
	if !internal {
		gaps, err := missingContactDetails(ctx, tx, client)
		if err != nil {
			return projectOrder{}, err
		}
		if gaps.Any() {
			return projectOrder{}, errContactDetailsRequired
		}
	}
	if sale.Abroad() {
		if collection != "card" || appointment || namesPace(addonValues) {
			return projectOrder{}, ErrDenied
		}
		baseReady := ready
		ready = func(ctx context.Context) bool { return baseReady(ctx) && s.euSalesReady(ctx) }
	}
	proposalHash, err := proposalContentHash(current.Proposal)
	if err != nil {
		return projectOrder{}, err
	}
	var placed time.Time
	var heldUntil *time.Time
	if appointment {
		if launch || len(addonValues) != 0 || current.Proposal.OneTimeMinor <= 0 || current.Proposal.MonthlyMinor != 0 {
			return projectOrder{}, errProposalConflict
		}
		placed, err = lockAppointmentCalendarTx(ctx, tx)
		if err != nil {
			return projectOrder{}, err
		}
		hold, err := readLatestAppointmentHold(ctx, tx, selection.Reservation, client)
		if err != nil {
			return projectOrder{}, err
		}
		quote := appointmentQuoteRef{Request: id, Version: current.Proposal.Version, Hash: proposalHash}
		if hold.Revision != selection.Revision || hold.Quote != quote || !hold.HeldUntil.After(placed) {
			return projectOrder{}, errProposalConflict
		}
		heldUntil = &hold.HeldUntil
	}
	// Validate against the same saved offering the customer saw at checkout.
	// Monthly add-ons still require hosting.
	var product string
	if err = tx.QueryRow(ctx, `SELECT `+requestCurrentProduct+` FROM portal_requests q`+requestLatestRevision+`
 WHERE (q.id,q.client_id)=($1,$2)`, id, client).Scan(&product); err != nil {
		return projectOrder{}, errTriageStorage
	}
	addons, valid := parseAddons(addonValues, product, current.Proposal.MonthlyMinor > 0)
	if !valid || slices.ContainsFunc(addons, func(a orderAddon) bool { return !current.Proposal.allowsAddon(a.Kind) }) {
		return projectOrder{}, errProposalConflict
	}
	// A customer's Pace waits for the completed project, outside this price.
	var pace *orderAddon
	if !internal {
		addons, pace = splitPaceChoice(addons)
	}
	if pace != nil && !mc.PaceEarlyStart {
		return projectOrder{}, errPaceStartRequired
	}
	if pace != nil && collection == "card" {
		baseReady := ready
		ready = func(ctx context.Context) bool { return baseReady(ctx) && s.offersCardPace(ctx) }
	}
	// The order takes the client's launch place, if one is open, at the price
	// the client was shown; if the last place went or the offer ended in between, the client
	// sees the new price before ordering again.
	var place *launchPlace
	if !appointment && !internal {
		place, err = lockLaunchPlace(ctx, tx, client, current.Proposal.OneTimeMinor, current.Proposal.MonthlyMinor)
		if err != nil {
			return projectOrder{}, err
		}
	}
	if (place != nil) != launch {
		return projectOrder{}, errLaunchChanged
	}
	// The accepted quote, launch offer and catalogue include VAT. A reverse charge
	// order records and charges the same prices without it.
	quote := current.Proposal
	if sale.Reverse() {
		var pricesOK, placeOK, addonsOK bool
		quote, pricesOK = quote.withoutVAT()
		place, placeOK = place.withoutVAT()
		addons, addonsOK = addonsWithoutVAT(addons)
		if !pricesOK || !placeOK || !addonsOK {
			return projectOrder{}, errVATAmount
		}
	}
	// The launch discount takes off only the proposal's own one-time price.
	oneTime, monthly := addonTotals(addons)
	oneTime += quote.OneTimeMinor
	monthly += quote.MonthlyMinor
	if place != nil {
		oneTime -= place.DiscountMinor
	}
	if sale.Treatment == vatEUPrivate {
		if err = lockEUPrivateRoom(ctx, tx, oneTime, monthly); err != nil {
			return projectOrder{}, err
		}
	}
	// One timestamp dates the order and its first billed month.
	if placed.IsZero() {
		placed = time.Now()
	}
	// Date the express customer request or the internal project's start policy
	// with the order itself.
	var updateAcknowledgedAt *time.Time
	if updateAcknowledged {
		updateAcknowledgedAt = &placed
	}
	orderID := secret()
	var serviceFormat any
	if current.Proposal.ContentFormat == 2 {
		serviceFormat = 2
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from,placed_at,early_start_at,service_content_format,appointment_reservation_id,appointment_revision,update_terms_acknowledged_at,company_test_checkout,vat_treatment,vat_country,vat_number,vat_name,vat_checked_at,vat_check_reference)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''),NULLIF($15,0),$16,$17,$18,$19,$20,$21,$22,$23)`,
		orderID, id, client, current.ID, p.issuer, p.subject, collection, oneTime, monthly, firstOfNextMonth(placed), placed, placed, serviceFormat,
		selection.Reservation, selection.Revision, updateAcknowledgedAt, companyTestCheckout,
		sale.Treatment, sale.Country, sale.Number, sale.Name, sale.Checked, sale.Reference); err != nil {
		if appointment {
			return projectOrder{}, classifyWriteError(err)
		}
		return projectOrder{}, errTriageStorage
	}
	for _, a := range addons {
		if _, err = tx.Exec(ctx, `INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) VALUES($1,$2,$3,$4,$5)`, orderID, a.ID, a.Kind, a.Quantity, a.UnitMinor); err != nil {
			return projectOrder{}, errTriageStorage
		}
	}
	if pace != nil {
		if err = recordPaceChoice(ctx, tx, orderID, *pace, mc, placed); err != nil {
			return projectOrder{}, err
		}
	}
	if place != nil {
		if _, err = tx.Exec(ctx, `INSERT INTO portal_launch_places(place,client_id,order_id,percent,list_minor,discount_minor) VALUES($1,$2,$3,$4,$5,$6)`, place.Place, client, orderID, place.Percent, place.ListMinor, place.DiscountMinor); err != nil {
			return projectOrder{}, errTriageStorage
		}
	}
	// The order's confirmation on a durable medium (section 13), queued with it.
	confirmationFormat := 1
	var delivery, updateCoverage, appointmentStart, appointmentEnd, appointmentTerms string
	if current.Proposal.ContentFormat == 2 {
		source, err := readOrderConfirmationSource(ctx, tx, client, orderID, current.ID)
		if err != nil {
			return projectOrder{}, err
		}
		if source.ContentFormat != 2 || source.Service.Kind != current.Proposal.Service.Kind ||
			source.ProposalVersion != current.Proposal.Version || source.ProposalSHA256 != proposalHash {
			return projectOrder{}, errProposalConflict
		}
		confirmationFormat = source.ProducerFormat
		delivery = deliveryWindow(mc.Lang, source.Service.DeliveryDays, true)
		updateCoverage = source.Updates.Description(mc.Lang)
		if appointment {
			appointmentStart = source.StartsAt.In(copenhagen).Format(time.RFC3339)
			appointmentEnd = source.EndsAt.In(copenhagen).Format(time.RFC3339)
			appointmentTerms = source.Service.AppointmentTermsEN
			if mc.Lang == "da" {
				appointmentTerms = source.Service.AppointmentTermsDA
			}
		}
	}
	when := projectOrder{Collection: collection, Placed: placed, OneTimeMinor: oneTime, MonthlyMinor: monthly, Addons: addons}
	var monthlyNotice, monthlyTerm, addonMonthlyTerm string
	if monthly > 0 && !internal {
		monthlyNotice = monthlyBillingNotice(mc.Lang, collection == "invoice", collection == "card", addons)
		monthlyTerm, addonMonthlyTerm = monthlyAmountTerm(mc.Lang, false, true), monthlyAmountTerm(mc.Lang, true, true)
	}
	if err = s.queueOrderMail(ctx, tx, client, "order-confirmation", mc, orderMail{OrderID: orderID, Request: id, Scope: current.Proposal.Scope, Deliverables: current.Proposal.Deliverables,
		ProducerFormat: confirmationFormat, Acceptance: current.ID, ProposalVersion: current.Proposal.Version, ProposalHash: proposalHash, TermsText: terms.body(), TermsHash: termsHash,
		ProcessingSectionRunes: utf8.RuneCountInString(terms.processingSection()),
		OneTimeTerms:           quote.OneTimeTerms, MonthlyTerms: quote.MonthlyTerms, VATNote: sale.Note(mc.Lang), VATSuffix: sale.mailSuffix(mc.Lang, internal), Collection: collection,
		CardPaymentMethods: cardPaymentMethods(mc.Lang, oneTime, monthly), OneTimeDKK: oneTime / 100, BaseOneTimeDKK: when.BaseOneTimeDKK(), Launch: place,
		OneTimeDiscount: quote.OneTimeDiscount(), MonthlyDiscount: quote.MonthlyDiscount(),
		MonthlyDKK: monthly / 100, BaseMonthlyDKK: when.BaseMonthlyDKK(), Addons: addons, Pace: pace, MonthlyStart: firstOfNextMonth(placed).Format("2006-01"),
		WithdrawUntil: when.WithdrawUntil(), WorkStartsFrom: when.WorkStartsFrom(), Placed: danishTime(placed, mc.Lang), EarlyStart: true,
		MonthlyBillingNotice: monthlyNotice, CompanyTestCheckout: companyTestCheckout,
		MonthlyAmountTerm: monthlyTerm, AddonMonthlyTerm: addonMonthlyTerm, Phone: terms.Phone,
		DeliveryWindow: delivery, UpdateCoverage: updateCoverage, AppointmentStart: appointmentStart, AppointmentEnd: appointmentEnd, AppointmentTerms: appointmentTerms}); err != nil {
		return projectOrder{}, err
	}
	saved, err := readOrderTx(ctx, tx, id, client)
	if err != nil {
		return projectOrder{}, errTriageStorage
	}
	var prepare func() error
	if collection == "card" {
		prepare = func() error { return s.prepareCardOrderContact(ctx, tx, p, client, sale) }
	}
	if err = s.commitNewOrder(ctx, p, tx, ready, heldUntil, prepare); err != nil {
		return saved, err
	}
	if collection == "invoice" {
		// Invoices can be held for missing billing details, so contact
		// preparation can follow the commit on this path.
		logOrderContactError(collection, s.prepareBillingContact(ctx, s.pool, p, client, collection, sale))
	}
	return saved, nil
}

// readOrderTx reads the request's order and its charges inside a scoped,
// request-locked transaction. It grants no authority itself.
func readOrderTx(ctx context.Context, tx pgx.Tx, id, client string) (projectOrder, error) {
	var o projectOrder
	var place *int
	var l launchPlace
	var quote projectProposal
	err := tx.QueryRow(ctx, `SELECT o.id,o.acceptance_id,o.collection,a.proposal_version,o.one_time_minor,o.monthly_minor,o.monthly_from,o.placed_at,o.early_start_at,(SELECT x.completed_at FROM portal_order_completions x WHERE x.order_id=o.id),
 EXISTS (SELECT 1 FROM portal_project_feedback f WHERE (f.request_id,f.client_id)=(o.request_id,o.client_id) AND f.outcome='works'),l.place,coalesce(l.percent,0),coalesce(l.list_minor,0),coalesce(l.discount_minor,0),
 coalesce(o.appointment_reservation_id::text,''),coalesce(o.appointment_revision,0),o.update_terms_acknowledged_at IS NOT NULL,o.company_test_checkout,
 EXISTS (SELECT 1 FROM portal_card_checkouts c WHERE c.order_id=o.id AND c.purpose='monthly' AND c.subscription_id IS NOT NULL),
 coalesce((SELECT min(c.period COLLATE "C") FROM portal_order_charges c
   WHERE o.collection='card' AND c.order_id=o.id AND c.state='settled' AND c.period<>'acceptance'
     AND c.period COLLATE "C" >= to_char(o.monthly_from,'YYYY-MM')),''),
 COALESCE(p.processing_schedule_en,''),COALESCE(p.processing_schedule_da,''),
 COALESCE(p.service_kind,''),COALESCE(p.catalogue_one_time_minor,0),p.one_time_minor,COALESCE(p.catalogue_monthly_minor,0),p.monthly_minor,
 o.vat_treatment,o.vat_country,o.vat_number,o.vat_name,o.vat_checked_at,o.vat_check_reference,
 EXISTS(SELECT 1 FROM portal_mail_outbox m WHERE m.order_id=o.id AND m.kind='order-confirmation' AND m.subject LIKE 'Ordrebekræftelse%'),
 EXISTS(SELECT 1 FROM portal_contacts c WHERE c.client_id=o.client_id AND c.email<>'')
  OR EXISTS(SELECT 1 FROM portal_mail_outbox m WHERE m.order_id=o.id AND m.kind='order-confirmation')
 FROM portal_orders o JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id AND a.request_id=o.request_id AND a.client_id=o.client_id
 JOIN portal_proposals p ON p.request_id=a.request_id AND p.client_id=a.client_id AND p.version=a.proposal_version
 LEFT JOIN portal_launch_places l ON l.order_id=o.id WHERE o.request_id=$1 AND o.client_id=$2`, id, client).
		Scan(&o.ID, &o.Acceptance, &o.Collection, &o.Version, &o.OneTimeMinor, &o.MonthlyMinor, &o.MonthlyFrom, &o.Placed, &o.EarlyStart, &o.Completed, &o.Approved, &place, &l.Percent, &l.ListMinor, &l.DiscountMinor, &o.appointment.Reservation, &o.appointment.Revision, &o.UpdatesAcknowledged, &o.CompanyTestCheckout, &o.Subscribed, &o.FirstPaidCardMonth, &o.processing.English, &o.processing.Danish,
			&quote.Service.Kind, &quote.CatalogueOneTimeMinor, &quote.OneTimeMinor, &quote.CatalogueMonthlyMinor, &quote.MonthlyMinor,
			&o.VAT.Treatment, &o.VAT.Country, &o.VAT.Number, &o.VAT.Name, &o.VAT.Checked, &o.VAT.Reference, &o.orderedInDanish, &o.hasEndingAddress)
	o.OneTimeDiscount, o.MonthlyDiscount = o.agreedDiscount(quote.OneTimeDiscount()), o.agreedDiscount(quote.MonthlyDiscount())
	if place != nil {
		l.Place = *place
		o.Launch = &l
	}
	if err == nil {
		o.Addons, err = readOrderAddons(ctx, tx, o.ID)
	}
	if err == nil {
		o.PaceChanges, err = readPaceChanges(ctx, tx, o.ID)
	}
	if err == nil {
		o.PaceChoice, err = readPaceChoice(ctx, tx, o.ID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return projectOrder{}, err
	}
	if err != nil {
		return projectOrder{}, errTriageStorage
	}
	if o.CompanyTestCheckout {
		if err = tx.QueryRow(ctx, "SELECT EXISTS ("+companyAddonRemovalsQuery+")", o.ID).Scan(&o.companyAddonRemovalPending); err != nil {
			return projectOrder{}, errTriageStorage
		}
	}
	rows, err := tx.Query(ctx, `WITH `+returnedCardMoney+`
 SELECT c.period,c.state,coalesce(c.provider_ref,''),c.identity,c.provider_number,c.gross_minor,c.sent,
  coalesce((SELECT min(v.reason) FROM portal_charge_reversals v WHERE v.order_id=c.order_id AND v.period=c.period),''),
  coalesce(r.minor,0),coalesce(r.minor=0 AND r.failure_reason<>'',false)
 FROM portal_order_charges c LEFT JOIN returned r ON r.reference=c.provider_ref
 WHERE c.order_id=$1 ORDER BY c.period='acceptance' DESC,c.period DESC LIMIT 120`, o.ID)
	if err != nil {
		return projectOrder{}, errTriageStorage
	}
	defer rows.Close()
	for rows.Next() {
		var c orderCharge
		if err = rows.Scan(&c.Period, &c.State, &c.Reference, &c.Identity, &c.Number, &c.GrossMinor, &c.Sent, &c.Reversal, &c.ReturnedMinor, &c.RefundFailed); err != nil {
			return projectOrder{}, errTriageStorage
		}
		c.RefundFailed = c.RefundFailed && c.Reversal != "disputed"
		o.Charges = append(o.Charges, c)
	}
	if rows.Err() != nil {
		return projectOrder{}, errTriageStorage
	}
	rows.Close()
	if err = readOrderEnd(ctx, tx, &o); err != nil {
		return projectOrder{}, err
	}
	if err = readWithdrawal(ctx, tx, &o); err != nil {
		return projectOrder{}, err
	}
	if err = readOrderMail(ctx, tx, &o); err != nil {
		return projectOrder{}, err
	}
	return o, nil
}

// readClientOrder keeps previously placed customer orders readable while
// payment processing is unavailable. Internal orders keep their own gate.
func (s *Foundation) readClientOrder(ctx context.Context, p Principal, id string) (*projectOrder, error) {
	tx, client, err := s.beginClientProposalWrite(ctx, p, id)
	if err != nil {
		return nil, err
	}
	order, err := readOrderFor(ctx, tx, id, client, func() error { return s.commitClientProposal(ctx, p, tx, time.Time{}) })
	if order != nil && order.Collection == "internal" && !s.internalOrderingReady(ctx) {
		return nil, err
	}
	return order, err
}

// readOperatorOrder returns a request's order for a current operator, and the
// client's pace with whether this request is finished.
func (s *Foundation) readOperatorOrder(ctx context.Context, p Principal, id string) (*projectOrder, *featureState, error) {
	if !s.portalOrdersReady(ctx) || s.proposalOperator(ctx, p) != nil {
		return nil, nil, ErrDenied
	}
	tx, client, err := s.beginProposalWrite(ctx, p, id)
	if err != nil {
		return nil, nil, err
	}
	var feature *featureState
	o, err := readOrderFor(ctx, tx, id, client, func() error {
		var err error
		if feature, err = s.readFeature(ctx, tx, client, id); err != nil {
			return err
		}
		return commitProposalWrite(ctx, p, tx, s.portalOrdersReady)
	})
	if err == nil && o != nil && o.Collection == "invoice" {
		s.heldInvoiceTotals(ctx, o.Charges)
		err = s.proposalOperator(ctx, p)
	}
	return o, feature, err
}

// commitOrder is the final checkpoint for order writes and reads: the billing
// gate, not only the acceptance gates, must still be open, along with the
// principal's expiry and the request's cancellation.
func (s *Foundation) commitOrder(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool) error {
	return s.commitOrderGuarded(ctx, p, tx, ready, nil)
}

// A new order and its confirmation need open intake and, for appointments,
// a live hold. A retry of a committed order uses commitOrder.
func (s *Foundation) commitNewOrder(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool, heldUntil *time.Time, prepare func() error) error {
	checkpoint := func() error {
		if !s.orderIntakeReady(ctx) {
			return errOrderIntakePaused
		}
		if !ready(ctx) {
			return ErrDenied
		}
		return checkPaidOrderHold(ctx, tx, heldUntil)
	}
	return s.commitClientProposalGuarded(ctx, p, tx, time.Time{}, func() error {
		if err := checkpoint(); err != nil || prepare == nil {
			return err
		}
		if err := prepare(); err != nil {
			return err
		}
		return checkpoint()
	})
}

func (s *Foundation) commitOrderGuarded(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool, guard func() error) error {
	return s.commitClientProposalGuarded(ctx, p, tx, time.Time{}, func() error {
		if guard != nil && !s.orderIntakeReady(ctx) {
			return errOrderIntakePaused
		}
		if !ready(ctx) {
			return ErrDenied
		}
		if guard == nil {
			return nil
		}
		return guard()
	})
}

func checkPaidOrderHold(ctx context.Context, tx pgx.Tx, heldUntil *time.Time) error {
	if heldUntil == nil {
		return nil
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT $1::timestamptz > clock_timestamp()`, *heldUntil).Scan(&active); err != nil {
		return errTriageStorage
	}
	if !active {
		return errProposalConflict
	}
	return nil
}

// readOrderFor reads the order in an already scoped, request-locked transaction
// and finishes through the caller's own final authorization checkpoint.
func readOrderFor(ctx context.Context, tx pgx.Tx, id, client string, commit func() error) (*projectOrder, error) {
	defer rollbackProposalWrite(ctx, tx)
	o, err := readOrderTx(ctx, tx, id, client)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, commit()
	}
	if err != nil {
		return nil, err
	}
	if err := o.readLaterHosting(ctx, tx, client); err != nil {
		return nil, err
	}
	return &o, commit()
}

// parseOrderForm admits only the acceptance, the chosen path and form plumbing.
func parseOrderForm(r *http.Request) (acceptance, collection string, earlyStart, launch, valid bool) {
	if err := r.ParseForm(); err != nil {
		return "", "", false, false, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 && (name != "addon" || len(values) > len(offerings.Addons)) {
			return "", "", false, false, false
		}
		switch name {
		case "csrf_token", "lang", "acceptance", "collection", "addon", "terms_hash", "vat":
		case "early_start", "pace_early_start", "terms_accepted", "launch", "update_acknowledged":
			// Accept only the explicit affirmative value of these controls.
			if values[0] != "yes" {
				return "", "", false, false, false
			}
		default:
			return "", "", false, false, false
		}
	}
	acceptance, collection = r.PostForm.Get("acceptance"), r.PostForm.Get("collection")
	return acceptance, collection, r.PostForm.Has("early_start"), r.PostForm.Has("launch"), opaqueRequestID.MatchString(acceptance) && collection != ""
}

// submitOrder places the client's order and returns to the receipt.
func (b *browser) submitOrder(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.portalOrdersReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	acceptance, collection, earlyStart, launch, valid := parseOrderForm(r)
	if !valid {
		b.render(w, r, 400, "error", "", "")
		return
	}
	order, err := b.foundation.placeOrder(r.Context(), b.principal(r.Context()), r.PathValue("id"), acceptance, collection, earlyStart, launch, r.PostForm.Has("update_acknowledged"), r.PostForm["addon"], mailContext{Lang: language(r), Portal: b.origin + b.base(), TermsHash: r.PostForm.Get("terms_hash"), VAT: r.PostForm.Get("vat"), TermsAccepted: r.PostForm.Has("terms_accepted"), PaceEarlyStart: r.PostForm.Has("pace_early_start")}, appointmentOrderSelection{})
	if err == nil && order.Collection == "card" {
		// The receipt offers to start the payment again if this fails.
		if checkoutErr := b.foundation.ensureCheckouts(r.Context(), order.ID, b.origin+b.base(), language(r)); checkoutErr != nil {
			log.Printf("portal: card checkout not created")
		}
	}
	if err == nil && order.CompanyTestCheckout {
		if checkoutErr := b.foundation.ensureCompanyStripeCheckouts(r.Context(), order.ID, b.origin+b.base(), language(r)); checkoutErr != nil {
			log.Print("portal: company test checkout not created")
		}
	}
	b.orderResult(w, r, err)
}

// orderResult separates the refusals that are known to come before the save from
// a failure that may follow it.
func (b *browser) orderResult(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errOrderIntakePaused) || errors.Is(err, errOrderConfirmation) {
		b.render(w, r, http.StatusServiceUnavailable, "error", "", "")
		return
	}
	b.clientOrderResult(w, r, err)
}

// clientOrderResult answers a client's order form and returns to the receipt.
func (b *browser) clientOrderResult(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errDeliveryWindowRequired):
		b.renderDeliveryOrderError(w, r)
	case errors.Is(err, errUpdateTermsRequired):
		b.renderUpdateTermsError(w, r, "update-terms-missing")
	case errors.Is(err, errUpdateTermsAck):
		b.renderUpdateTermsError(w, r, "update-terms-acknowledgement")
	case errors.Is(err, errUnexpectedUpdateAck):
		b.renderUpdateTermsError(w, r, "update-terms-mismatch")
	case errors.Is(err, errTermsNotAccepted):
		b.renderRequests(w, r, http.StatusConflict, "terms-not-accepted", projectRequest{ID: r.PathValue("id")}, nil, "")
	case errors.Is(err, errProjectStartRequired):
		b.renderRequests(w, r, http.StatusConflict, "project-start-required", projectRequest{ID: r.PathValue("id")}, nil, "")
	case errors.Is(err, errPaceStartRequired):
		b.renderRequests(w, r, http.StatusConflict, "checkout-pace-start", projectRequest{ID: r.PathValue("id")}, nil, "")
	case errors.Is(err, errLaunchChanged):
		b.returnToOrder(w, r, "launch=ended")
	case errors.Is(err, errContactDetailsRequired), errors.Is(err, errVATChanged), errors.Is(err, errVATNumber),
		errors.Is(err, errVATUnavailable), errors.Is(err, errVATLimit), errors.Is(err, errVATAmount),
		errors.Is(err, errVATCountry), errors.Is(err, errVATAssessment):
		b.returnToOrder(w, r, "vat=changed")
	case errors.Is(err, errBillingEndChanged):
		http.Redirect(w, r, "/portal/requests/"+r.PathValue("id")+"?lang="+language(r)+"&billing-end=changed#billing-end", http.StatusSeeOther)
	case errors.Is(err, errProposalConflict):
		b.render(w, r, 409, "error", "", "")
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, ErrDenied):
		b.render(w, r, 403, "error", "", "")
	case err != nil:
		b.render(w, r, 503, "unavailable", "", "")
	default:
		http.Redirect(w, r, "/portal/requests/"+r.PathValue("id")+"?lang="+language(r), http.StatusSeeOther)
	}
}
