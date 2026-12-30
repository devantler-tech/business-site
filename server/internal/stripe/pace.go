package stripe

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PaceChange is the accepted before-and-after bill. ReadyAt is the first time
// the portal may change Stripe, after any withdrawal period. RenewAt is the
// first renewal at the changed price. Price is empty when ending Pace.
// TaxRate is empty for a reverse charge subscription, whose lines carry none.
type PaceChange struct {
	Subscription, Order, Agreement, TaxRate string
	ReadyAt, RenewAt                        time.Time
	Price                                   string
	Before, After                           []Line
	// CancelAt is the subscription's already agreed end, if any.
	CancelAt time.Time
	// Undo returns to the bill before a withdrawn change. Stripe can already
	// have that bill, and an overdue payment does not keep the change.
	Undo bool
}

func (c PaceChange) cancelAt() int64 {
	if c.CancelAt.IsZero() {
		return 0
	}
	return c.CancelAt.Unix()
}

// ErrPaceSubscriptionChanged means the provider state no longer matches the
// authorized change, or the portal is outside the authorized renewal window.
var ErrPaceSubscriptionChanged = errors.New("stripe: subscription does not match the Pace agreement")

var pacePriceID = regexp.MustCompile(`^price_[A-Za-z0-9_]{1,250}$`)
var paceItemID = regexp.MustCompile(`^si_[A-Za-z0-9_]{1,250}$`)

// PaceRenewalLeadTime gives an in-flight call and its provider readback room
// before the billing window rolls over.
const PaceRenewalLeadTime = 5 * time.Minute

type pacePrice struct {
	ID            string `json:"id"`
	Lookup        string `json:"lookup_key"`
	Active        bool   `json:"active"`
	LiveMode      *bool  `json:"livemode"`
	Currency      string `json:"currency"`
	Amount        int64  `json:"unit_amount"`
	BillingScheme string `json:"billing_scheme"`
	TaxBehavior   string `json:"tax_behavior"`
	Recurring     struct {
		Interval      string `json:"interval"`
		IntervalCount int    `json:"interval_count"`
		Usage         string `json:"usage_type"`
		TrialDays     int    `json:"trial_period_days"`
	} `json:"recurring"`
	Product struct {
		Metadata map[string]string `json:"metadata"`
	} `json:"product"`
}

func (p pacePrice) valid(live bool) bool {
	return pacePriceID.MatchString(p.ID) && p.LiveMode != nil && *p.LiveMode == live &&
		p.Currency == "dkk" && p.Amount > 0 && p.BillingScheme == "per_unit" &&
		(p.TaxBehavior == "inclusive" || p.TaxBehavior == "unspecified") &&
		p.Recurring.Interval == "month" && p.Recurring.IntervalCount == 1 && p.Recurring.Usage == "licensed" && p.Recurring.TrialDays == 0
}

func (p pacePrice) line() (string, bool) {
	addon := p.Product.Metadata["portal_addon"]
	marker := p.Product.Metadata["portal_line"]
	if addon == "" {
		return "", marker == "order"
	}
	return addon, marker == ""
}

type paceSubscription struct {
	ID                string    `json:"id"`
	Status            string    `json:"status"`
	Currency          string    `json:"currency"`
	Collection        string    `json:"collection_method"`
	Schedule          string    `json:"schedule"`
	LatestInvoice     string    `json:"latest_invoice"`
	LiveMode          *bool     `json:"livemode"`
	Anchor            int64     `json:"billing_cycle_anchor"`
	CancelAt          int64     `json:"cancel_at"`
	CancelAtPeriodEnd bool      `json:"cancel_at_period_end"`
	TrialEnd          int64     `json:"trial_end"`
	Discounts         []string  `json:"discounts"`
	PendingUpdate     *struct{} `json:"pending_update"`
	Pause             *struct{} `json:"pause_collection"`
	AutomaticTax      *struct {
		Enabled bool `json:"enabled"`
	} `json:"automatic_tax"`
	Metadata map[string]string `json:"metadata"`
	Items    struct {
		HasMore bool `json:"has_more"`
		Data    []struct {
			ID        string    `json:"id"`
			Quantity  int       `json:"quantity"`
			PeriodEnd int64     `json:"current_period_end"`
			Price     pacePrice `json:"price"`
			TaxRates  []TaxRate `json:"tax_rates"`
			Discounts []string  `json:"discounts"`
		} `json:"data"`
	} `json:"items"`
}

func (s paceSubscription) matches(change PaceChange, live bool) bool {
	return s.ID == change.Subscription && s.LiveMode != nil && *s.LiveMode == live &&
		s.Metadata["portal_order"] == change.Order && (s.Status == "active" || change.Undo && s.Status == "past_due") && s.Currency == "dkk" &&
		s.Collection == "charge_automatically" && s.Schedule == "" && invoiceID.MatchString(s.LatestInvoice) &&
		s.Anchor > 0 && s.CancelAt == change.cancelAt() && !s.CancelAtPeriodEnd && s.TrialEnd == 0 && s.PendingUpdate == nil && s.Pause == nil &&
		len(s.Discounts) == 0 && s.AutomaticTax != nil && !s.AutomaticTax.Enabled && !s.Items.HasMore
}

type paceLine struct {
	id, price string
}

func (s paceSubscription) matchLines(amounts map[string]int64, rate string, nextRenewal int64, live bool) (map[string]paceLine, bool) {
	if len(s.Items.Data) != len(amounts) {
		return nil, false
	}
	lines := make(map[string]paceLine, len(amounts))
	for _, item := range s.Items.Data {
		name, ok := item.Price.line()
		if !ok || !paceItemID.MatchString(item.ID) || !item.Price.valid(live) || item.Quantity != 1 ||
			item.PeriodEnd != nextRenewal || item.Price.Amount != amounts[name] || lines[name].id != "" ||
			len(item.Discounts) != 0 || !matchesPaceTax(item.TaxRates, rate) {
			return nil, false
		}
		lines[name] = paceLine{id: item.ID, price: item.Price.ID}
	}
	return lines, true
}

func matchesPaceTax(rates []TaxRate, id string) bool {
	if id == "" {
		return len(rates) == 0
	}
	return len(rates) == 1 && rates[0].ID == id && rates[0].Active && rates[0].Inclusive && rates[0].Percentage == 25
}

func paceTier(addon string) bool {
	return addon == "pace-slow" || addon == "pace-medium" || addon == "pace-fast"
}

func paceAmounts(lines []Line) (map[string]int64, string, bool) {
	var tier string
	amounts := make(map[string]int64, len(lines))
	for _, line := range lines {
		if line.AmountMinor <= 0 || !line.Monthly || amounts[line.Addon] != 0 {
			return nil, "", false
		}
		amounts[line.Addon] = line.AmountMinor
		if !paceTier(line.Addon) {
			continue
		}
		if tier != "" {
			return nil, "", false
		}
		tier = line.Addon
	}
	// Keeping a positive base hosting line means this is neither starting a
	// subscription nor transitioning between a free and a paid subscription.
	return amounts, tier, amounts[""] > 0
}

func (c *Client) paceLiveMode() (bool, bool) {
	switch {
	case c.sandbox || strings.HasPrefix(c.key, "rk_test_") || strings.HasPrefix(c.key, "sk_test_"):
		return false, true
	case strings.HasPrefix(c.key, "rk_live_") || strings.HasPrefix(c.key, "sk_live_"):
		return true, true
	default:
		return false, false
	}
}

// ApplyPaceChange changes only the Pace item, in the billing cycle before the
// accepted renewal. It neither prorates the current invoice nor moves the
// billing anchor. The exact agreement marker lets a retry reconcile a lost reply.
func (c *Client) ApplyPaceChange(ctx context.Context, change PaceChange, clock func() time.Time) error {
	before, oldTier, beforeOK := paceAmounts(change.Before)
	after, newTier, afterOK := paceAmounts(change.After)
	live, knownMode := c.paceLiveMode()
	renewal := change.RenewAt.UTC()
	if !beforeOK || !afterOK || !knownMode || clock == nil || !subscriptionID.MatchString(change.Subscription) ||
		(change.TaxRate != "" && !taxRateID.MatchString(change.TaxRate)) || change.Order == "" || change.Agreement == "" || len(change.Agreement) > 100 ||
		before[oldTier] != after[newTier] && oldTier == newTier || !samePaceBase(before, after, oldTier, newTier) || !validPacePriceID(newTier, change.Price) ||
		change.ReadyAt.IsZero() || !change.ReadyAt.Before(renewal.Add(-PaceRenewalLeadTime)) ||
		!renewal.Equal(time.Date(renewal.Year(), renewal.Month(), 1, 0, 0, 0, 0, time.UTC)) {
		return ErrPaceSubscriptionChanged
	}
	path := "/v1/subscriptions/" + change.Subscription
	expand := url.Values{"expand[]": {"items.data.price.product"}}
	var current paceSubscription
	if err := c.call(ctx, http.MethodGet, path, expand, "", &current); err != nil {
		return err
	}
	if !current.matches(change, live) {
		return ErrPaceSubscriptionChanged
	}
	if oldTier == newTier {
		// An ending can supersede an agreement whose Pace line never started, and
		// undoing a later change can already have restored the agreed plan.
		// Verify the bill without changing the subscription.
		now := clock()
		_, ok := current.matchLines(after, change.TaxRate, paceReceiptRenewal(renewal, now).Unix(), live)
		if now.Before(change.ReadyAt) || !ok {
			return ErrPaceSubscriptionChanged
		}
		return nil
	}
	next := renewal.Unix()
	if change.Undo {
		if _, done := current.matchLines(after, change.TaxRate, paceReceiptRenewal(renewal, clock()).Unix(), live); done {
			return nil
		}
	} else if current.Metadata["portal_pace_change"] == change.Agreement {
		return c.verifyPaceReceipt(ctx, current, change, after, newTier, clock(), live)
	}
	lines, ok := current.matchLines(before, change.TaxRate, next, live)
	if !ok || !inPaceWriteWindow(change, clock()) {
		return ErrPaceSubscriptionChanged
	}
	if newTier != "" {
		if err := c.confirmPacePrice(ctx, change.Price, newTier, after[newTier], live); err != nil {
			return err
		}
	}
	if !inPaceWriteWindow(change, clock()) {
		return ErrPaceSubscriptionChanged
	}
	var oldItem string
	if oldTier != "" {
		oldItem = lines[oldTier].id
	}
	form := paceUpdateForm(change, current, oldItem)
	var updated paceSubscription
	if err := c.call(ctx, http.MethodPost, path, form, "portal-pace-"+change.Agreement, &updated); err != nil {
		return err
	}
	if !updated.matches(change, live) || updated.Anchor != current.Anchor || updated.LatestInvoice != current.LatestInvoice {
		return ErrPaceSubscriptionChanged
	}
	updatedLines, ok := updated.matchLines(after, change.TaxRate, next, live)
	if !ok || !samePaceBase(lines, updatedLines, oldTier, newTier) {
		return ErrPaceSubscriptionChanged
	}
	return c.verifyPaceReceipt(ctx, updated, change, after, newTier, clock(), live)
}

// AppliedPaceChange reads which agreement the portal last applied to its own
// subscription, also when the reply to that change was lost. The marker and the
// lines change in one call. It is empty when there is none.
func (c *Client) AppliedPaceChange(ctx context.Context, subscription, order string) (string, error) {
	live, known := c.paceLiveMode()
	if !known || !subscriptionID.MatchString(subscription) || order == "" {
		return "", ErrPaceSubscriptionChanged
	}
	var current paceSubscription
	if err := c.call(ctx, http.MethodGet, "/v1/subscriptions/"+subscription, url.Values{"expand[]": {"items.data.price.product"}}, "", &current); err != nil {
		return "", err
	}
	if current.ID != subscription || current.LiveMode == nil || *current.LiveMode != live || current.Metadata["portal_order"] != order {
		return "", ErrPaceSubscriptionChanged
	}
	return current.Metadata["portal_pace_change"], nil
}

func samePaceBase[V comparable](before, after map[string]V, oldTier, newTier string) bool {
	return maps.Equal(withoutPaceLine(before, oldTier), withoutPaceLine(after, newTier))
}

func withoutPaceLine[V comparable](lines map[string]V, tier string) map[string]V {
	remain := maps.Clone(lines)
	if tier != "" {
		delete(remain, tier)
	}
	return remain
}

func validPacePriceID(tier, price string) bool {
	if tier == "" {
		return price == ""
	}
	return pacePriceID.MatchString(price)
}

func inPaceWriteWindow(change PaceChange, now time.Time) bool {
	return !now.Before(change.ReadyAt) && now.Before(change.RenewAt.Add(-PaceRenewalLeadTime))
}

func (c *Client) confirmPacePrice(ctx context.Context, id, tier string, want int64, live bool) error {
	var price pacePrice
	if err := c.call(ctx, http.MethodGet, "/v1/prices/"+id, url.Values{"expand[]": {"product"}}, "", &price); err != nil {
		return err
	}
	if price.ID != id || !price.matchesPace(tier, want, live) {
		return ErrPaceSubscriptionChanged
	}
	return nil
}

// ResolvePacePrice resolves the already approved catalogue price, and creates it
// when Stripe has none yet. A changed lookup key, product, amount, billing
// interval or mode cannot change a quote. The name is what the customer reads
// on the invoice.
func (c *Client) ResolvePacePrice(ctx context.Context, name, tier string, amount int64) (string, error) {
	live, known := c.paceLiveMode()
	if !known || name == "" || !paceTier(tier) || amount <= 0 {
		return "", ErrPaceSubscriptionChanged
	}
	price, err := c.monthlyPrice(ctx, name, tier, amount, "portal_addon", tier)
	if err != nil {
		return "", err
	}
	if !price.matchesPace(tier, amount, live) {
		return "", ErrPaceSubscriptionChanged
	}
	return price.ID, nil
}

// monthlyPrice finds the active price with the portal's lookup key for this
// amount, or creates it. Stripe refuses a second price with the same lookup key,
// also when the first is switched off, so a repeat is safe. It sends no
// idempotency key: Stripe would answer with the same failure for a day.
func (c *Client) monthlyPrice(ctx context.Context, name, key string, amount int64, marker, value string) (pacePrice, error) {
	lookup := "devantler-portal-" + key + "-dkk-" + strconv.FormatInt(amount, 10)
	form := url.Values{"active": {"true"}, "limit": {"2"}, "lookup_keys[]": {lookup}, "expand[]": {"data.product"}}
	var found struct {
		HasMore bool        `json:"has_more"`
		Data    []pacePrice `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/prices", form, "", &found); err != nil {
		return pacePrice{}, err
	}
	if found.HasMore || len(found.Data) > 1 {
		return pacePrice{}, ErrPaceSubscriptionChanged
	}
	var price pacePrice
	if len(found.Data) == 1 {
		price = found.Data[0]
	} else {
		form = url.Values{
			"currency": {"dkk"}, "unit_amount": {strconv.FormatInt(amount, 10)}, "recurring[interval]": {"month"}, "lookup_key": {lookup},
			"product_data[name]": {name}, "product_data[metadata][" + marker + "]": {value}, "expand[]": {"product"},
		}
		if err := c.call(ctx, http.MethodPost, "/v1/prices", form, "", &price); err != nil {
			return pacePrice{}, err
		}
	}
	if price.Lookup != lookup {
		return pacePrice{}, ErrPaceSubscriptionChanged
	}
	return price, nil
}

func (p pacePrice) matchesPace(tier string, amount int64, live bool) bool {
	name, ok := p.line()
	return ok && name == tier && p.Active && p.valid(live) && p.Amount == amount
}

func paceUpdateForm(change PaceChange, previous paceSubscription, itemID string) url.Values {
	form := url.Values{
		"expand[]": {"items.data.price.product"}, "proration_behavior": {"none"},
		"metadata[portal_pace_change]": {change.Agreement}, "metadata[portal_pace_invoice]": {previous.LatestInvoice},
		"metadata[portal_pace_renewal]": {strconv.FormatInt(change.RenewAt.Unix(), 10)},
	}
	if itemID != "" {
		form.Set("items[0][id]", itemID)
	}
	if change.Price == "" {
		form.Set("items[0][deleted]", "true")
	} else {
		form.Set("items[0][price]", change.Price)
		form.Set("items[0][quantity]", "1")
		if change.TaxRate != "" {
			form.Set("items[0][tax_rates][0]", change.TaxRate)
		}
	}
	return form
}

func paceReceiptRenewal(renewal, now time.Time) time.Time {
	if now.Before(renewal) {
		return renewal
	}
	now = now.UTC()
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func (c *Client) verifyPaceReceipt(ctx context.Context, subscription paceSubscription, change PaceChange, after map[string]int64, newTier string, now time.Time, live bool) error {
	previousInvoice := subscription.Metadata["portal_pace_invoice"]
	if subscription.Metadata["portal_pace_change"] != change.Agreement ||
		subscription.Metadata["portal_pace_renewal"] != strconv.FormatInt(change.RenewAt.Unix(), 10) ||
		!invoiceID.MatchString(previousInvoice) {
		return ErrPaceSubscriptionChanged
	}
	renewal := change.RenewAt.UTC()
	lines, ok := subscription.matchLines(after, change.TaxRate, paceReceiptRenewal(renewal, now).Unix(), live)
	if !ok || (newTier != "" && lines[newTier].price != change.Price) {
		return ErrPaceSubscriptionChanged
	}
	if now.Before(renewal) {
		if subscription.LatestInvoice != previousInvoice {
			return ErrPaceSubscriptionChanged
		}
		return nil
	}
	return c.verifyPaceRenewalInvoices(ctx, change, previousInvoice, subscription.LatestInvoice, live)
}

// Stripe lists invoices newest first. After renewal the subscription no longer
// shows its previous invoice, so check that no invoice appeared between them.
func (c *Client) verifyPaceRenewalInvoices(ctx context.Context, change PaceChange, previous, latest string, live bool) error {
	var result struct {
		Data []struct {
			Invoice
			LiveMode *bool `json:"livemode"`
		} `json:"data"`
	}
	query := url.Values{"subscription": {change.Subscription}, "limit": {"2"}}
	if err := c.call(ctx, http.MethodGet, "/v1/invoices", query, "", &result); err != nil {
		return err
	}
	if len(result.Data) != 2 {
		return ErrPaceSubscriptionChanged
	}
	for _, invoice := range result.Data {
		if invoice.LiveMode == nil || *invoice.LiveMode != live || invoice.SubscriptionID() != change.Subscription || invoice.Currency != "dkk" {
			return ErrPaceSubscriptionChanged
		}
	}
	renewed, prior := result.Data[0], result.Data[1]
	renewal := change.RenewAt.UTC()
	if renewed.ID != latest || prior.ID != previous || renewed.ID == prior.ID || renewed.BillingReason != "subscription_cycle" ||
		renewed.Created < renewal.Unix() || renewed.Created >= renewal.AddDate(0, 1, 0).Unix() || prior.Created <= 0 || prior.Created >= renewal.Unix() {
		return ErrPaceSubscriptionChanged
	}
	return nil
}
