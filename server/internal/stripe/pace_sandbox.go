package stripe

// cspell:ignore livemode

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Prices of the Pace check in DKK minor units, VAT included.
const (
	paceCheckHosting = 9900
	paceCheckSlow    = 50000
)

const paceCheckTier = "pace-slow"

// ErrPaceFirstMonth means that every other part of the Pace check passed, but
// Pace cannot start in the month right after the one with the order.
var ErrPaceFirstMonth = errors.New("everything else passed, but Pace cannot start in the month after the order")

var testClockID = regexp.MustCompile(`^clock_[A-Za-z0-9_]{1,70}$`)

type paceCheck struct {
	client                     *Client
	rate, id, customer         string
	hostingPrice, slowPrice    string
	now                        time.Time
	poll                       time.Duration
	hostingLines, withSlowPace []Line
}

// CheckSandboxPace lets a Stripe test clock run through three renewals and
// verifies that ApplyPaceChange starts, repeats, withdraws and ends Pace with
// exactly the agreed bills. The poll interval is the wait between reads while
// the clock advances. Deleting the clock removes its customer and subscriptions.
func (c *Client) CheckSandboxPace(ctx context.Context, taxRate string, poll time.Duration) (err error) {
	if !c.IsSandbox() || poll <= 0 {
		return errors.New("stripe: the Pace check requires Test mode")
	}
	if err := c.CheckSandboxTaxRate(ctx, taxRate); err != nil {
		return paceCheckError("tax rate", err)
	}
	// Mid-month leaves room before the renewal and after it, where Stripe
	// waits about an hour before it collects a new invoice.
	today := time.Now().UTC()
	check := &paceCheck{
		client: c, rate: taxRate, poll: poll,
		now:          time.Date(today.Year(), today.Month()+1, 15, 12, 0, 0, 0, time.UTC),
		hostingLines: []Line{{AmountMinor: paceCheckHosting, Monthly: true}},
	}
	check.withSlowPace = append(slices.Clone(check.hostingLines), Line{Addon: paceCheckTier, AmountMinor: paceCheckSlow, Monthly: true})
	if err := check.createClock(ctx); err != nil {
		return paceCheckError("test clock", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if failed := check.deleteClock(cleanup); failed != nil {
			err = errors.Join(err, paceCheckError("cleanup", failed))
		}
	}()
	return check.run(ctx)
}

// paceCheckError names the step that failed. It carries only Stripe's status
// and error code, like every error of this package.
func paceCheckError(step string, err error) error {
	var refused *Error
	if errors.As(err, &refused) && (refused.Status == http.StatusUnauthorized || refused.Status == http.StatusForbidden) {
		return fmt.Errorf("%s: the key is not permitted: %w", step, err)
	}
	return fmt.Errorf("%s: %w", step, err)
}

func (p *paceCheck) run(ctx context.Context) error {
	if err := p.prepare(ctx); err != nil {
		return err
	}
	var subscriptions [3]string
	for i := range subscriptions {
		id, err := p.subscribe(ctx, i)
		if err != nil {
			return paceCheckError("subscription", err)
		}
		subscriptions[i] = id
	}
	kept, withdrawn, early := subscriptions[0], subscriptions[1], subscriptions[2]

	// The month of the order. Only this start may be refused.
	firstMonth := p.start(early, "early")
	refused := p.client.ApplyPaceChange(ctx, firstMonth, p.clock)
	if refused != nil && !errors.Is(refused, ErrPaceSubscriptionChanged) {
		return paceCheckError("start in the first month", refused)
	}
	const hosting, both = paceCheckHosting, paceCheckHosting + paceCheckSlow
	earlyBill := int64(both)
	if refused != nil {
		earlyBill = hosting
	}
	if err := p.advance(ctx); err != nil {
		return paceCheckError("first renewal", err)
	}
	if err := errors.Join(p.billed(ctx, kept, hosting), p.billed(ctx, withdrawn, hosting), p.billed(ctx, early, earlyBill)); err != nil {
		return paceCheckError("first renewal", err)
	}

	// The next month: start twice with one agreement, and withdraw another start.
	started := p.start(kept, "start")
	undone := p.start(withdrawn, "withdrawn")
	undo := p.end(withdrawn, "undo")
	undo.Undo = true
	for _, step := range []struct {
		name   string
		change PaceChange
	}{{"start", started}, {"repeated start", started}, {"start before withdrawal", undone}, {"withdrawal", undo}, {"repeated withdrawal", undo}} {
		if err := p.client.ApplyPaceChange(ctx, step.change, p.clock); err != nil {
			return paceCheckError(step.name, err)
		}
	}
	if err := p.advance(ctx); err != nil {
		return paceCheckError("second renewal", err)
	}
	if err := errors.Join(p.billed(ctx, kept, hosting, both), p.billed(ctx, withdrawn, hosting, hosting)); err != nil {
		return paceCheckError("second renewal", err)
	}
	if err := p.client.ApplyPaceChange(ctx, started, p.clock); err != nil {
		return paceCheckError("start after its renewal", err)
	}

	ended := p.end(kept, "end")
	if err := p.client.ApplyPaceChange(ctx, ended, p.clock); err != nil {
		return paceCheckError("ending", err)
	}
	if err := p.advance(ctx); err != nil {
		return paceCheckError("third renewal", err)
	}
	if err := p.billed(ctx, kept, hosting, both, hosting); err != nil {
		return paceCheckError("third renewal", err)
	}
	if err := p.client.ApplyPaceChange(ctx, ended, p.clock); err != nil {
		return paceCheckError("ending after its renewal", err)
	}
	if refused != nil {
		return ErrPaceFirstMonth
	}
	return nil
}

func (p *paceCheck) clock() time.Time { return p.now }

func (p *paceCheck) renewal() time.Time {
	return time.Date(p.now.Year(), p.now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func (p *paceCheck) start(subscription, agreement string) PaceChange {
	return PaceChange{
		Subscription: subscription, Order: p.id, Agreement: p.id + "-" + agreement, TaxRate: p.rate,
		ReadyAt: p.now, RenewAt: p.renewal(), Price: p.slowPrice, Before: p.hostingLines, After: p.withSlowPace,
	}
}

func (p *paceCheck) end(subscription, agreement string) PaceChange {
	change := p.start(subscription, agreement)
	change.Price, change.Before, change.After = "", p.withSlowPace, p.hostingLines
	return change
}

type testClock struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Frozen   int64  `json:"frozen_time"`
	LiveMode *bool  `json:"livemode"`
}

func (p *paceCheck) createClock(ctx context.Context) error {
	var created testClock
	form := url.Values{"frozen_time": {strconv.FormatInt(p.now.Unix(), 10)}, "name": {"Portal Pace check"}}
	if err := p.client.call(ctx, http.MethodPost, "/v1/test_helpers/test_clocks", form, "", &created); err != nil {
		return err
	}
	if !testClockID.MatchString(created.ID) || created.LiveMode == nil || *created.LiveMode || created.Frozen != p.now.Unix() {
		return errors.New("stripe: response malformed")
	}
	p.id = created.ID
	return nil
}

func (p *paceCheck) deleteClock(ctx context.Context) error {
	var deleted struct {
		ID      string `json:"id"`
		Deleted bool   `json:"deleted"`
	}
	if err := p.client.call(ctx, http.MethodDelete, "/v1/test_helpers/test_clocks/"+p.id, nil, "", &deleted); err != nil {
		return err
	}
	if deleted.ID != p.id || !deleted.Deleted {
		return errors.New("stripe: response malformed")
	}
	return nil
}

// advance moves the clock to the middle of the next month and waits until
// Stripe has made and collected that month's invoices.
func (p *paceCheck) advance(ctx context.Context) error {
	next := time.Date(p.now.Year(), p.now.Month()+1, 15, 12, 0, 0, 0, time.UTC)
	path := "/v1/test_helpers/test_clocks/" + p.id
	var state testClock
	if err := p.client.call(ctx, http.MethodPost, path+"/advance", url.Values{"frozen_time": {strconv.FormatInt(next.Unix(), 10)}}, "", &state); err != nil {
		return err
	}
	for state.Status == "advancing" {
		select {
		case <-ctx.Done():
			return errors.New("the test clock did not finish in time")
		case <-time.After(p.poll):
		}
		if err := p.client.call(ctx, http.MethodGet, path, nil, "", &state); err != nil {
			return err
		}
	}
	if state.ID != p.id || state.Status != "ready" || state.Frozen != next.Unix() {
		return errors.New("the test clock did not reach the next month")
	}
	p.now = next
	return nil
}

// prepare finds or creates the two prices, which later checks use again, and
// creates a customer on the clock with Stripe's own test card.
func (p *paceCheck) prepare(ctx context.Context) error {
	var err error
	if p.hostingPrice, err = p.price(ctx, "check-hosting", paceCheckHosting, "portal_line", "order"); err != nil {
		return paceCheckError("prices", err)
	}
	if p.slowPrice, err = p.price(ctx, paceCheckTier, paceCheckSlow, "portal_addon", paceCheckTier); err != nil {
		return paceCheckError("prices", err)
	}
	if resolved, err := p.client.ResolvePacePrice(ctx, paceCheckTier, paceCheckSlow); err != nil || resolved != p.slowPrice {
		return paceCheckError("prices", errors.Join(ErrPaceSubscriptionChanged, err))
	}
	var customer struct {
		ID string `json:"id"`
	}
	const card = "pm_card_visa"
	form := url.Values{
		"test_clock": {p.id}, "name": {"Portal Pace check"},
		"payment_method": {card}, "invoice_settings[default_payment_method]": {card},
	}
	if err := p.client.call(ctx, http.MethodPost, "/v1/customers", form, "", &customer); err != nil {
		return paceCheckError("customer", err)
	}
	if !customerID.MatchString(customer.ID) {
		return paceCheckError("customer", errors.New("stripe: response malformed"))
	}
	p.customer = customer.ID
	return nil
}

func (p *paceCheck) price(ctx context.Context, name string, amount int64, marker, value string) (string, error) {
	lookup := "devantler-portal-" + name + "-dkk-" + strconv.FormatInt(amount, 10)
	var found struct {
		Data []pacePrice `json:"data"`
	}
	query := url.Values{"active": {"true"}, "limit": {"1"}, "lookup_keys[]": {lookup}, "expand[]": {"data.product"}}
	if err := p.client.call(ctx, http.MethodGet, "/v1/prices", query, "", &found); err != nil {
		return "", err
	}
	var price pacePrice
	if len(found.Data) == 1 {
		price = found.Data[0]
	} else {
		form := url.Values{
			"currency": {"dkk"}, "unit_amount": {strconv.FormatInt(amount, 10)}, "recurring[interval]": {"month"}, "lookup_key": {lookup},
			"product_data[name]": {"Portal check: " + name}, "product_data[metadata][" + marker + "]": {value}, "expand[]": {"product"},
		}
		if err := p.client.call(ctx, http.MethodPost, "/v1/prices", form, "", &price); err != nil {
			return "", err
		}
	}
	if !price.Active || !price.valid(false) || price.Lookup != lookup || price.Amount != amount || price.Product.Metadata[marker] != value {
		return "", errors.New("a test price does not match the check")
	}
	return price.ID, nil
}

// subscribe creates hosting alone, billed as Checkout.form asks Stripe to: VAT
// included, first charge on the 1st and no proration.
func (p *paceCheck) subscribe(ctx context.Context, number int) (string, error) {
	var created struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		LiveMode *bool  `json:"livemode"`
	}
	form := url.Values{
		"customer": {p.customer}, "items[0][price]": {p.hostingPrice}, "items[0][tax_rates][0]": {p.rate},
		"billing_cycle_anchor": {strconv.FormatInt(p.renewal().Unix(), 10)}, "proration_behavior": {"none"},
		"metadata[portal_order]": {p.id},
	}
	if err := p.client.call(ctx, http.MethodPost, "/v1/subscriptions", form, p.id+"-"+strconv.Itoa(number), &created); err != nil {
		return "", err
	}
	if !subscriptionID.MatchString(created.ID) || created.Status != "active" || created.LiveMode == nil || *created.LiveMode {
		return "", errors.New("stripe: response malformed")
	}
	return created.ID, nil
}

// billed requires exactly these monthly charges, oldest first, each paid in
// full with 25% VAT included. Stripe may also show an empty invoice for the
// time before the first charge.
func (p *paceCheck) billed(ctx context.Context, subscription string, want ...int64) error {
	var result struct {
		HasMore bool `json:"has_more"`
		Data    []struct {
			Invoice
			LiveMode *bool  `json:"livemode"`
			Total    int64  `json:"total"`
			Net      *int64 `json:"total_excluding_tax"`
		} `json:"data"`
	}
	query := url.Values{"subscription": {subscription}, "limit": {"10"}}
	if err := p.client.call(ctx, http.MethodGet, "/v1/invoices", query, "", &result); err != nil {
		return err
	}
	slices.Reverse(result.Data)
	charged := 0
	for _, invoice := range result.Data {
		if invoice.LiveMode == nil || *invoice.LiveMode || invoice.SubscriptionID() != subscription || invoice.Currency != "dkk" {
			return errors.New("an invoice is not from this test")
		}
		if invoice.BillingReason == "subscription_create" && invoice.Total == 0 && invoice.AmountPaid == 0 {
			continue
		}
		if invoice.BillingReason != "subscription_cycle" || charged == len(want) {
			return errors.New("the subscription has an extra charge")
		}
		due := time.Date(p.now.Year(), p.now.Month()-time.Month(len(want)-1-charged), 1, 0, 0, 0, 0, time.UTC)
		amount := want[charged]
		if invoice.Status != "paid" || invoice.AmountPaid != amount || invoice.Total != amount || invoice.Net == nil || *invoice.Net*5 != amount*4 ||
			invoice.Created < due.Unix() || invoice.Created >= due.AddDate(0, 1, 0).Unix() {
			return errors.New("a renewal does not match the agreed bill")
		}
		charged++
	}
	if result.HasMore || charged != len(want) {
		return errors.New("a renewal is missing")
	}
	return nil
}
