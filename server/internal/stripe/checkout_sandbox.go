package stripe

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// SandboxOrder holds the pages for one fictional order. The one-time and
// monthly pages of a reverse charge order share a customer.
type SandboxOrder struct {
	Name     string
	Pages    []Checkout
	Customer *ReverseChargeCustomer
}

func sandboxCheckoutKey(step string) string {
	return "portal-check-" + step + "-" + rand.Text()
}

// CheckSandboxCheckout opens, reads and expires each page before trying the
// next. Reserve the last ten seconds for closing the one outstanding page.
func (c *Client) CheckSandboxCheckout(ctx context.Context, taxRate string, orders []SandboxOrder) error {
	if !c.IsSandbox() || len(orders) == 0 {
		return errors.New("stripe: checkout check requires test orders and a sandbox key")
	}
	until := time.Now().Add(80 * time.Second)
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	var failures []error
	if err := c.CheckSandboxTaxRate(ctx, taxRate); err != nil {
		failures = append(failures, checkoutStepError("tax rate", err))
		// Still check the other permissions if the key cannot read rates.
		// A known unsuitable rate must never be used.
		if !checkoutPermissionDenied(err) {
			return failures[0]
		}
	}
	for _, order := range orders {
		if ctx.Err() != nil {
			break
		}
		if len(order.Pages) == 0 {
			failures = append(failures, fmt.Errorf("%s: no payment pages", order.Name))
			continue
		}
		customer := ""
		if order.Customer != nil {
			id, err := c.SaveReverseChargeCustomer(ctx, sandboxCheckoutKey("customer"), "", *order.Customer)
			if err != nil {
				failures = append(failures, checkoutStepError(order.Name+" customer", err))
				continue
			}
			customer = id
		}
		for _, page := range order.Pages {
			if ctx.Err() != nil {
				break
			}
			page.Customer = customer
			if err := c.checkPage(ctx, until, order.Name+" "+page.Mode, page); err != nil {
				failures = append(failures, err)
			}
		}
	}
	if ctx.Err() != nil {
		failures = append(failures, ctx.Err())
	}
	return errors.Join(failures...)
}

// Once creation starts, let Stripe return the ID even if the caller cancels.
// Reading uses the caller's context. Closing has its own bounded lifetime.
func (c *Client) checkPage(ctx context.Context, until time.Time, label string, page Checkout) (err error) {
	create, cancel := context.WithDeadline(context.WithoutCancel(ctx), until)
	defer cancel()
	key := sandboxCheckoutKey("create")
	session, err := c.CreateCheckout(create, key, page)
	// If the reply was lost, replay the identical request once to recover
	// the ID for cleanup. Never retry a refusal or hide the first failure.
	var refused *Error
	if err != nil && session.ID == "" && !errors.As(err, &refused) {
		var retry error
		session, retry = c.CreateCheckout(create, key, page)
		if session.ID == "" {
			return errors.Join(checkoutStepError(label+": create", err), checkoutStepError(label+": cannot confirm closure", retry))
		}
	}
	if session.ID != "" {
		defer func() {
			closeCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer done()
			if failed := c.ExpireCheckout(closeCtx, session.ID); failed != nil {
				err = errors.Join(err, checkoutStepError(label+": close", failed))
			}
		}()
	}
	if err != nil {
		return checkoutStepError(label+": create", err)
	}
	if ctx.Err() != nil {
		return nil // The caller reports cancellation once, after cleanup.
	}
	if err := c.readSandboxCheckout(ctx, session.ID, page); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return nil
}

func (c *Client) readSandboxCheckout(ctx context.Context, id string, page Checkout) error {
	var got struct {
		ID, Status, Currency, Mode string
		Reference                  string `json:"client_reference_id"`
		Live                       *bool  `json:"livemode"`
		Total                      *int64 `json:"amount_total"`
		Items                      struct {
			More *bool `json:"has_more"`
			Data []struct {
				Quantity int64
				Price    struct {
					Amount   int64 `json:"unit_amount"`
					Currency string
					Product  json.RawMessage
				}
			}
		} `json:"line_items"`
	}
	var due int64
	var product string
	for _, line := range page.Lines {
		due += line.AmountMinor
		if line.ProductID != "" {
			product = line.ProductID
		}
	}
	query := url.Values{}
	if page.Mode == "subscription" || product != "" {
		query.Set("expand[]", "line_items")
	}
	if err := c.call(ctx, http.MethodGet, "/v1/checkout/sessions/"+id, query, "", &got); err != nil {
		return checkoutStepError("read", err)
	}
	if got.ID != id || got.Live == nil || *got.Live || got.Status != "open" ||
		got.Currency != "dkk" || got.Mode != page.Mode || got.Reference != page.ClientReference {
		return errors.New("read: unexpected checkout session")
	}
	if page.Mode == "subscription" {
		// No proration: nothing is due yet. Check the future monthly
		// amount separately, using Stripe's prices on the open session.
		var monthly int64
		for _, item := range got.Items.Data {
			if item.Price.Currency != "dkk" || item.Quantity != 1 || item.Price.Amount <= 0 {
				return errors.New("read: unexpected monthly line")
			}
			monthly += item.Price.Amount
		}
		if got.Items.More != nil && *got.Items.More || len(got.Items.Data) != len(page.Lines) || monthly != due {
			return errors.New("read: unexpected monthly amount")
		}
		due = 0
	} else if product != "" {
		if len(page.Lines) != 1 || got.Items.More == nil || *got.Items.More || len(got.Items.Data) != 1 {
			return errors.New("read: expected one catalogue line")
		}
		item := got.Items.Data[0]
		var priceProduct string
		if err := json.Unmarshal(item.Price.Product, &priceProduct); err != nil || priceProduct != product ||
			item.Quantity != 1 || item.Price.Currency != "dkk" || item.Price.Amount != due {
			return errors.New("read: unexpected catalogue price")
		}
	}
	if got.Total == nil || *got.Total != due {
		return errors.New("read: unexpected amount due")
	}
	return nil
}

func checkoutPermissionDenied(err error) bool {
	var refused *Error
	return errors.As(err, &refused) && (refused.Status == http.StatusUnauthorized || refused.Status == http.StatusForbidden)
}

// Never forward a provider-supplied code, message or URL to the operator.
func checkoutStepError(step string, err error) error {
	var refused *Error
	if errors.As(err, &refused) {
		if checkoutPermissionDenied(err) {
			return fmt.Errorf("%s: the key is not permitted (HTTP %d)", step, refused.Status)
		}
		return fmt.Errorf("%s: Stripe returned HTTP %d", step, refused.Status)
	}
	return fmt.Errorf("%s: Stripe request or reply failed", step)
}
