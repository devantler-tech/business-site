// Package stripe is the portal's small Stripe client for the card path of
// ADR 0030: it creates Checkout Sessions and verifies webhook signatures.
// Errors carry the HTTP status and Stripe's error code, never response text or
// the API key.
package stripe

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is Stripe's API.
const DefaultBaseURL = "https://api.stripe.com"

// APIVersion pins request and response shapes. Create the webhook endpoint
// with the same version so event payloads match what Event parsing expects.
const APIVersion = "2026-10-28.endive"

// integrationIdentifier tags the portal's sessions in the Stripe Dashboard.
const integrationIdentifier = "devantler-portal-qmvhtkzr"

// Client calls Stripe with one API key.
type Client struct {
	baseURL, key string
	http         *http.Client
	sandbox      bool
}

// New returns a client with bounded timeouts that never follows redirects.
func New(baseURL, key string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || key == "" {
		return nil, errors.New("stripe: invalid client configuration")
	}
	return &Client{baseURL: u.String(), key: key, http: &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

var sandboxKey = regexp.MustCompile(`^rk_test_[A-Za-z0-9_]+$`)
var checkoutSessionID = regexp.MustCompile(`^cs_(test|live)_[A-Za-z0-9_]{1,250}$`)
var sandboxSessionID = regexp.MustCompile(`^cs_test_[A-Za-z0-9_]{1,250}$`)

// NewSandbox fixes company checkout to Stripe's official API and restricted test keys.
func NewSandbox(key string, transport http.RoundTripper) (*Client, error) {
	if !sandboxKey.MatchString(key) {
		return nil, errors.New("stripe: sandbox requires a restricted test key")
	}
	client, err := New(DefaultBaseURL, key, transport)
	if err != nil {
		return nil, err
	}
	client.sandbox = true
	return client, nil
}

// IsSandbox reports whether the client admits only a Stripe test credential.
func (c *Client) IsSandbox() bool { return c != nil && c.sandbox }

// Error is a refused or failed call. Code is Stripe's error code, if any.
type Error struct {
	Status int
	Code   string
}

func (e *Error) Error() string { return fmt.Sprintf("stripe: status %d %s", e.Status, e.Code) }

// Line is one Checkout line in DKK minor units, VAT included.
type Line struct {
	Name        string
	AmountMinor int64
	Monthly     bool
	Addon       string // the portal add-on the line charges, kept on its product
}

// Checkout describes one Checkout Session. Mode is "payment" for one-off lines
// or "subscription" for monthly lines only. Payment methods
// are left to the Dashboard: Stripe offers MobilePay only for one-off
// payments, because MobilePay does not support recurring charges.
//
// TaxRate is the Dashboard's inclusive 25% Danish VAT rate. Every line carries
// it, so the invoice Stripe issues for the payment shows the net amount, the
// VAT rate and the VAT amount. A one-off payment asks Stripe for that paid
// invoice; a subscription gets one for every charge anyway. Checkout collects
// the client's address and, for a business, its name and VAT number for it.
type Checkout struct {
	Mode               string
	TaxRate            string
	Lines              []Line
	ClientReference    string
	CustomerEmail      string
	Customer           string // a reverse charge customer from SaveReverseChargeCustomer, instead of TaxRate and CustomerEmail
	InvoiceFooter      string // payment only: printed on the invoice
	Private            bool   // do not ask for a VAT number
	SuccessURL         string
	CancelURL          string
	Locale             string
	BillingCycleAnchor time.Time // subscription only: the first monthly charge
	Metadata           map[string]string
	SessionMetadata    map[string]string // attached to the session in either checkout mode
}

// Session is the subset of a Checkout Session the portal reads.
type Session struct {
	ID                string            `json:"id"`
	URL               string            `json:"url"`
	Mode              string            `json:"mode"`
	Status            string            `json:"status"`
	PaymentStatus     string            `json:"payment_status"`
	AmountTotal       int64             `json:"amount_total"`
	Currency          string            `json:"currency"`
	ExpiresAt         int64             `json:"expires_at"`
	ClientReferenceID string            `json:"client_reference_id"`
	Subscription      string            `json:"subscription"`
	LiveMode          *bool             `json:"livemode"`
	Metadata          map[string]string `json:"metadata"`
}

func (c Checkout) form() (url.Values, error) {
	if (c.Mode != "payment" && c.Mode != "subscription") || len(c.Lines) == 0 {
		return nil, errors.New("stripe: invalid checkout")
	}
	f := url.Values{
		"mode": {c.Mode}, "client_reference_id": {c.ClientReference},
		"success_url": {c.SuccessURL}, "cancel_url": {c.CancelURL},
		"locale": {c.Locale}, "integration_identifier": {integrationIdentifier},
		"billing_address_collection": {"required"},
	}
	switch {
	case c.Customer != "":
		// The address, VAT number and tax status are already on the customer.
		if !customerID.MatchString(c.Customer) || c.TaxRate != "" || c.CustomerEmail != "" {
			return nil, errors.New("stripe: a reverse charge checkout carries no tax rate")
		}
		f.Set("customer", c.Customer)
		f.Set("billing_address_collection", "auto")
	case !taxRateID.MatchString(c.TaxRate):
		return nil, errors.New("stripe: checkout needs a tax rate")
	case !c.Private:
		f.Set("tax_id_collection[enabled]", "true")
	}
	if c.Mode == "payment" {
		f.Set("invoice_creation[enabled]", "true")
		f.Set("invoice_creation[invoice_data][rendering_options][amount_tax_display]", "exclude_tax")
	}
	if c.Mode == "payment" && c.InvoiceFooter != "" {
		f.Set("invoice_creation[invoice_data][footer]", c.InvoiceFooter)
	}
	if c.CustomerEmail != "" {
		f.Set("customer_email", c.CustomerEmail)
	}
	monthly := false
	for i, line := range c.Lines {
		if line.AmountMinor <= 0 || line.Name == "" {
			return nil, errors.New("stripe: invalid checkout line")
		}
		p := fmt.Sprintf("line_items[%d]", i)
		f.Set(p+"[quantity]", "1")
		f.Set(p+"[price_data][currency]", "dkk")
		f.Set(p+"[price_data][unit_amount]", strconv.FormatInt(line.AmountMinor, 10))
		f.Set(p+"[price_data][product_data][name]", line.Name)
		// Every line names what it charges, so an add-on's subscription item
		// is never mistaken for another: see RemoveSubscriptionAddon.
		if line.Addon != "" {
			f.Set(p+"[price_data][product_data][metadata][portal_addon]", line.Addon)
		} else {
			f.Set(p+"[price_data][product_data][metadata][portal_line]", "order")
		}
		if c.TaxRate != "" {
			f.Set(p+"[tax_rates][0]", c.TaxRate)
		}
		if line.Monthly {
			monthly = true
			f.Set(p+"[price_data][recurring][interval]", "month")
		}
	}
	if monthly != (c.Mode == "subscription") {
		return nil, errors.New("stripe: monthly lines need subscription mode")
	}
	if c.Mode == "subscription" {
		for _, line := range c.Lines {
			// Stripe refuses one-time prices without proration.
			if !line.Monthly {
				return nil, errors.New("stripe: a subscription carries only monthly lines")
			}
		}
	}
	target := "metadata"
	if c.Mode == "subscription" {
		target = "subscription_data[metadata]"
		if c.BillingCycleAnchor.IsZero() {
			return nil, errors.New("stripe: subscription needs a billing anchor")
		}
		f.Set("subscription_data[billing_cycle_anchor]", strconv.FormatInt(c.BillingCycleAnchor.Unix(), 10))
		f.Set("subscription_data[proration_behavior]", "none")
	}
	for k, v := range c.Metadata {
		f.Set(target+"["+k+"]", v)
	}
	for k, v := range c.SessionMetadata {
		f.Set("metadata["+k+"]", v)
	}
	return f, nil
}

// CreateCheckout creates a Checkout Session. The key makes a retry within
// Stripe's 24-hour idempotency window return the original session. On a
// rejected sandbox reply, keep only a valid test ID for cleanup.
func (c *Client) CreateCheckout(ctx context.Context, key string, checkout Checkout) (Session, error) {
	form, err := checkout.form()
	if err != nil {
		return Session{}, err
	}
	var s, cleanup Session
	err = c.call(ctx, http.MethodPost, "/v1/checkout/sessions", form, key, &s)
	if c.sandbox && sandboxSessionID.MatchString(s.ID) {
		cleanup.ID = s.ID
	}
	if err != nil {
		return cleanup, err
	}
	if s.ID == "" || !strings.HasPrefix(s.URL, "https://") {
		return cleanup, errors.New("stripe: response malformed")
	}
	if c.sandbox {
		destination, err := url.Parse(s.URL)
		if err != nil || destination.Host != "checkout.stripe.com" || destination.User != nil ||
			s.LiveMode == nil || *s.LiveMode || !sandboxSessionID.MatchString(s.ID) ||
			s.Mode != checkout.Mode || s.ClientReferenceID != checkout.ClientReference {
			return cleanup, errors.New("stripe: sandbox response did not match test checkout")
		}
	}
	return s, nil
}

// ExpireCheckout closes an open Checkout Session, so nobody can pay on it any more.
// Stripe refuses a session that is already paid or expired.
func (c *Client) ExpireCheckout(ctx context.Context, session string) error {
	if !checkoutSessionID.MatchString(session) {
		return errors.New("stripe: invalid session")
	}
	key := ""
	if c.sandbox {
		key = sandboxCheckoutKey("expire")
	}
	var s Session
	if err := c.call(ctx, http.MethodPost, "/v1/checkout/sessions/"+session+"/expire", nil, key, &s); err != nil {
		return err
	}
	if s.ID != session || s.Status != "expired" || c.sandbox && (s.LiveMode == nil || *s.LiveMode) {
		return errors.New("stripe: response malformed")
	}
	return nil
}

// CloseSandboxCheckout expires an open company Checkout or reports the
// subscription attached to a Checkout that completed before the close.
func (c *Client) CloseSandboxCheckout(ctx context.Context, id, order string) (Session, error) {
	if !c.IsSandbox() || !sandboxSessionID.MatchString(id) || order == "" {
		return Session{}, errors.New("stripe: invalid test checkout")
	}
	path := "/v1/checkout/sessions/" + id
	matches := func(session Session) bool {
		return session.ID == id && session.ClientReferenceID == order && session.LiveMode != nil && !*session.LiveMode
	}
	var current Session
	if err := c.call(ctx, http.MethodGet, path, nil, "", &current); err != nil {
		return Session{}, err
	}
	if !matches(current) {
		return Session{}, errors.New("stripe: response malformed")
	}
	switch current.Status {
	case "complete", "expired":
		return current, nil
	case "open":
		var expired Session
		err := c.call(ctx, http.MethodPost, path+"/expire", nil, "portal-company-expire-"+id, &expired)
		if err != nil {
			return Session{}, err
		}
		if matches(expired) && expired.Status == "expired" {
			return expired, nil
		}
	}
	return Session{}, errors.New("stripe: response malformed")
}

var (
	paymentIntentID = regexp.MustCompile(`^pi_[A-Za-z0-9_]{1,250}$`)
	chargeID        = regexp.MustCompile(`^ch_[A-Za-z0-9_]{1,250}$`)
	refundID        = regexp.MustCompile(`^re_[A-Za-z0-9_]{1,250}$`)
	subscriptionID  = regexp.MustCompile(`^sub_[A-Za-z0-9_]{1,250}$`)
	invoiceID       = regexp.MustCompile(`^in_[A-Za-z0-9_]{1,250}$`)
	taxRateID       = regexp.MustCompile(`^txr_[A-Za-z0-9_]{1,250}$`)
	customerID      = regexp.MustCompile(`^cus_[A-Za-z0-9_]{1,250}$`)
)

// GetInvoice reads one invoice, for example to learn whose subscription a
// refunded payment belonged to.
func (c *Client) GetInvoice(ctx context.Context, id string) (Invoice, error) {
	if !invoiceID.MatchString(id) {
		return Invoice{}, errors.New("stripe: invalid invoice")
	}
	var i Invoice
	if err := c.call(ctx, http.MethodGet, "/v1/invoices/"+id, url.Values{}, "", &i); err != nil {
		return Invoice{}, err
	}
	if i.ID != id {
		return Invoice{}, errors.New("stripe: response malformed")
	}
	return i, nil
}

// CheckoutInvoice returns the invoice Stripe made for a paid Checkout Session.
func (c *Client) CheckoutInvoice(ctx context.Context, session string) (string, error) {
	if !checkoutSessionID.MatchString(session) {
		return "", errors.New("stripe: invalid session")
	}
	var s struct {
		ID      string `json:"id"`
		Invoice string `json:"invoice"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/checkout/sessions/"+session, url.Values{}, "", &s); err != nil {
		return "", err
	}
	if s.ID != session || !invoiceID.MatchString(s.Invoice) {
		return "", errors.New("stripe: response malformed")
	}
	return s.Invoice, nil
}

// maxInvoicePDF is far above an invoice of a few lines and keeps an email small
// enough for the sender.
const maxInvoicePDF = 5 << 20

// OwnURL reports whether an address is an HTTPS page of Stripe's own.
func OwnURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.HasSuffix(u.Hostname(), ".stripe.com")
}

// fileStore is the storage Stripe keeps finished invoice files in. Its links come from
// Stripe's answers only, so it is a place to be sent to and never one to start from.
// Any other name at the storage provider can belong to anyone.
const fileStore = "stripe-upload-api.s3.us-west-1.amazonaws.com"

func ownFileStore(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Host == fileStore
}

// FileError says in fixed words why an invoice file could not be read.
type FileError string

func (e FileError) Error() string { return "stripe: invoice file " + string(e) }

// InvoicePDF downloads a finalized invoice. The link carries its own access, so
// the API key is never sent with it, and only Stripe's own hosts and file storage are followed.
func (c *Client) InvoicePDF(ctx context.Context, invoice Invoice) ([]byte, error) {
	allowed := func(u *url.URL) bool { return OwnURL(u.String()) || strings.HasPrefix(u.String(), c.baseURL+"/") }
	u, err := url.Parse(invoice.PDF)
	if err != nil || !allowed(u) {
		return nil, FileError("missing")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, FileError("missing")
	}
	files := *c.http
	files.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return FileError("redirect limit reached")
		}
		if !allowed(next.URL) && !ownFileStore(next.URL) {
			return FileError("redirect destination refused")
		}
		// The link opens the invoice by itself, so the next host doesn't get to see it.
		next.Header.Del("Referer")
		return nil
	}
	resp, err := files.Do(req)
	if err != nil {
		if redirectFailure := FileError(""); errors.As(err, &redirectFailure) {
			return nil, redirectFailure
		}
		return nil, FileError("unreachable")
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxInvoicePDF+1))
	switch {
	case err != nil:
		return nil, FileError("unreachable")
	case resp.StatusCode != http.StatusOK:
		return nil, FileError("refused")
	case len(data) > maxInvoicePDF || !bytes.HasPrefix(data, []byte("%PDF-")):
		return nil, FileError("invalid")
	}
	return data, nil
}

// TaxRate is the subset of a tax rate the portal checks before using it.
type TaxRate struct {
	ID         string  `json:"id"`
	Active     bool    `json:"active"`
	Inclusive  bool    `json:"inclusive"`
	Percentage float64 `json:"percentage"`
}

// GetTaxRate reads one tax rate.
func (c *Client) GetTaxRate(ctx context.Context, id string) (TaxRate, error) {
	if !taxRateID.MatchString(id) {
		return TaxRate{}, errors.New("stripe: invalid tax rate")
	}
	var response struct {
		TaxRate
		LiveMode *bool `json:"livemode"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/tax_rates/"+id, url.Values{}, "", &response); err != nil {
		return TaxRate{}, err
	}
	if response.ID != id || c.sandbox && (response.LiveMode == nil || *response.LiveMode) {
		return TaxRate{}, errors.New("stripe: response malformed")
	}
	return response.TaxRate, nil
}

// CheckSandboxTaxRate requires the VAT-inclusive rate used by company Test mode checkout.
func (c *Client) CheckSandboxTaxRate(ctx context.Context, id string) error {
	if !c.IsSandbox() {
		return errors.New("stripe: company checkout requires Test mode")
	}
	rate, err := c.GetTaxRate(ctx, id)
	if err != nil {
		return err
	}
	if !rate.Active || !rate.Inclusive || rate.Percentage != 25 {
		return errors.New("stripe: invalid company checkout tax rate")
	}
	return nil
}

// endedSubscription reports when a subscription ended that Stripe refuses to change,
// for example one already ended in the Stripe Dashboard. For any other it returns cause.
func (c *Client) endedSubscription(ctx context.Context, subscription string, cause error) (time.Time, error) {
	var s struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		EndedAt  int64  `json:"ended_at"`
		LiveMode *bool  `json:"livemode"`
	}
	if c.call(ctx, http.MethodGet, "/v1/subscriptions/"+subscription, url.Values{}, "", &s) != nil ||
		s.ID != subscription || s.Status != "canceled" || s.EndedAt <= 0 || c.sandbox && (s.LiveMode == nil || *s.LiveMode) {
		return time.Time{}, cause
	}
	return time.Unix(s.EndedAt, 0), nil
}

// CancelSubscriptionNow ends a subscription immediately, without proration,
// and returns when Stripe ended it, also when it had already ended.
func (c *Client) CancelSubscriptionNow(ctx context.Context, subscription string) (time.Time, error) {
	if !subscriptionID.MatchString(subscription) {
		return time.Time{}, errors.New("stripe: invalid subscription")
	}
	var s struct {
		ID         string `json:"id"`
		CanceledAt *int64 `json:"canceled_at"`
		LiveMode   *bool  `json:"livemode"`
	}
	if err := c.call(ctx, http.MethodDelete, "/v1/subscriptions/"+subscription, url.Values{}, "", &s); err != nil {
		return c.endedSubscription(ctx, subscription, err)
	}
	if s.ID != subscription || s.CanceledAt == nil || c.sandbox && (s.LiveMode == nil || *s.LiveMode) {
		return time.Time{}, errors.New("stripe: response malformed")
	}
	return time.Unix(*s.CanceledAt, 0), nil
}

// PaymentReferences returns the Checkout Sessions and invoices a PaymentIntent
// paid for, so a refund or dispute can be matched to the portal's own records.
// A charge in current API versions names only its PaymentIntent.
func (c *Client) PaymentReferences(ctx context.Context, paymentIntent string) ([]string, error) {
	if !paymentIntentID.MatchString(paymentIntent) {
		return nil, errors.New("stripe: invalid payment intent")
	}
	var sessions struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/checkout/sessions", url.Values{"payment_intent": {paymentIntent}, "limit": {"10"}}, "", &sessions); err != nil {
		return nil, err
	}
	var payments struct {
		Data []struct {
			Invoice string `json:"invoice"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/invoice_payments", url.Values{"payment[type]": {"payment_intent"}, "payment[payment_intent]": {paymentIntent}, "limit": {"10"}}, "", &payments); err != nil {
		return nil, err
	}
	var refs []string
	for _, s := range sessions.Data {
		refs = append(refs, s.ID)
	}
	for _, p := range payments.Data {
		refs = append(refs, p.Invoice)
	}
	return refs, nil
}

// CancelSubscriptionAt ends a subscription at the given time without
// proration and returns the time Stripe confirmed, or when it had already ended.
func (c *Client) CancelSubscriptionAt(ctx context.Context, subscription string, at time.Time) (time.Time, error) {
	if !subscriptionID.MatchString(subscription) {
		return time.Time{}, errors.New("stripe: invalid subscription")
	}
	var s struct {
		ID       string `json:"id"`
		CancelAt *int64 `json:"cancel_at"`
		LiveMode *bool  `json:"livemode"`
	}
	form := url.Values{"cancel_at": {strconv.FormatInt(at.Unix(), 10)}, "proration_behavior": {"none"}}
	if err := c.call(ctx, http.MethodPost, "/v1/subscriptions/"+subscription, form, "", &s); err != nil {
		return c.endedSubscription(ctx, subscription, err)
	}
	if s.ID != subscription || s.CancelAt == nil || c.sandbox && (s.LiveMode == nil || *s.LiveMode) {
		return time.Time{}, errors.New("stripe: response malformed")
	}
	return time.Unix(*s.CancelAt, 0), nil
}

// call sends one request: a GET carries form as its query, a POST as its body
// with the idempotency key, if any. Errors carry only status and Stripe's code.
func (c *Client) call(ctx context.Context, method, path string, form url.Values, key string, out any) error {
	target, body := c.baseURL+path, ""
	if method == http.MethodGet || method == http.MethodDelete {
		target += "?" + form.Encode()
	} else {
		body = form.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Stripe-Version", APIVersion)
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("stripe: request failed")
	}
	defer func() {
		// Draining is best-effort; the decoded result or status is the verdict.
		_ = resp.Body.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("stripe: response unreadable")
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &problem)
		code := problem.Error.Code
		if code == "" {
			code = problem.Error.Type
		}
		return &Error{Status: resp.StatusCode, Code: code}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("stripe: response malformed")
	}
	return nil
}

// ErrSignature is any webhook that is not provably from Stripe.
var ErrSignature = errors.New("stripe: invalid webhook signature")

// VerifySignature checks a Stripe-Signature header against the endpoint's
// signing secret: an HMAC-SHA256 of "<t>.<payload>" in any v1 entry, with the
// timestamp no more than five minutes from now.
func VerifySignature(payload []byte, header, secret string, now time.Time) error {
	if secret == "" {
		return ErrSignature
	}
	var timestamp string
	var signatures []string
	for _, part := range strings.Split(header, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case !ok:
		case key == "t":
			timestamp = value
		case key == "v1":
			signatures = append(signatures, value)
		}
	}
	t, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || len(signatures) == 0 {
		return ErrSignature
	}
	if age := now.Sub(time.Unix(t, 0)); age > 5*time.Minute || age < -5*time.Minute {
		return ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(payload)
	want := mac.Sum(nil)
	for _, signature := range signatures {
		got, err := hex.DecodeString(signature)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrSignature
}

// Event is a webhook event with its object kept as raw JSON.
type Event struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	LiveMode *bool  `json:"livemode"`
	Data     struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// VerifySandboxEvent verifies the signature for the dedicated endpoint and
// requires Stripe to mark both the event and its object as test data.
func VerifySandboxEvent(payload []byte, signature, signingSecret string, now time.Time) (Event, error) {
	if err := VerifySignature(payload, signature, signingSecret, now); err != nil {
		return Event{}, err
	}
	var event Event
	if err := json.Unmarshal(payload, &event); err != nil || event.ID == "" || event.Type == "" ||
		event.LiveMode == nil || *event.LiveMode {
		return Event{}, errors.New("stripe: sandbox event is invalid")
	}
	var object struct {
		ID       string `json:"id"`
		LiveMode *bool  `json:"livemode"`
	}
	if err := json.Unmarshal(event.Data.Object, &object); err != nil || object.ID == "" || object.LiveMode == nil || *object.LiveMode {
		return Event{}, errors.New("stripe: sandbox event object is invalid")
	}
	return event, nil
}

// Invoice is the subset of a subscription invoice the portal reads. Current
// API versions name the subscription under parent; older ones at the top.
type Invoice struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	BillingReason string `json:"billing_reason"`
	AmountPaid    int64  `json:"amount_paid"`
	Currency      string `json:"currency"`
	Created       int64  `json:"created"`
	Subscription  string `json:"subscription"`
	Number        string `json:"number"`
	PDF           string `json:"invoice_pdf"`
	Parent        struct {
		SubscriptionDetails struct {
			Subscription string            `json:"subscription"`
			Metadata     map[string]string `json:"metadata"`
		} `json:"subscription_details"`
	} `json:"parent"`
}

// SubscriptionID returns the invoice's subscription in either API shape.
func (i Invoice) SubscriptionID() string {
	if i.Parent.SubscriptionDetails.Subscription != "" {
		return i.Parent.SubscriptionDetails.Subscription
	}
	return i.Subscription
}

// Charge is the subset of a refunded charge the portal reads.
type Charge struct {
	ID             string `json:"id"`
	PaymentIntent  string `json:"payment_intent"`
	AmountRefunded int64  `json:"amount_refunded"`
}

// Refund is the subset shared by refund.failed and the charge's refund list.
type Refund struct {
	ID            string `json:"id"`
	Charge        string `json:"charge"`
	PaymentIntent string `json:"payment_intent"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason"`
}

// ListChargeRefunds reads the refund objects of one charge, including the
// amounts that are still in flight and attempts that failed later.
func (c *Client) ListChargeRefunds(ctx context.Context, charge string) ([]Refund, error) {
	if !chargeID.MatchString(charge) {
		return nil, errors.New("stripe: invalid charge")
	}
	ctx, cancel := context.WithTimeout(ctx, c.http.Timeout)
	defer cancel()
	query := url.Values{"charge": {charge}, "limit": {"100"}}
	var refunds []Refund
	seen := make(map[string]bool)
	for {
		var page struct {
			Data    []Refund `json:"data"`
			HasMore bool     `json:"has_more"`
		}
		if err := c.call(ctx, http.MethodGet, "/v1/refunds", query, "", &page); err != nil {
			return nil, err
		}
		if page.Data == nil || page.HasMore && len(page.Data) == 0 {
			return nil, errors.New("stripe: malformed refund list")
		}
		for _, refund := range page.Data {
			if !refundID.MatchString(refund.ID) || seen[refund.ID] || refund.Charge != charge || refund.Amount <= 0 {
				return nil, errors.New("stripe: malformed refund list")
			}
			seen[refund.ID] = true
		}
		refunds = append(refunds, page.Data...)
		if !page.HasMore {
			return refunds, nil
		}
		query.Set("starting_after", page.Data[len(page.Data)-1].ID)
	}
}

// Dispute is the subset of a dispute the portal reads.
type Dispute struct {
	ID            string `json:"id"`
	PaymentIntent string `json:"payment_intent"`
	Amount        int64  `json:"amount"`
	Status        string `json:"status"`
}

// Subscription is the subset of an ended subscription the portal reads.
type Subscription struct {
	ID       string            `json:"id"`
	EndedAt  int64             `json:"ended_at"`
	Metadata map[string]string `json:"metadata"`
}

// RemoveSubscriptionAddon removes the subscription item that charges one portal
// add-on, without proration: the current month stays paid and the next invoice
// no longer charges it. An add-on already removed is not an error, so a retry
// converges. A subscription with an item that names neither an add-on nor the
// order (one created before lines were named), or with more items than one
// page shows, is refused: its add-on's removal cannot be confirmed.
func (c *Client) RemoveSubscriptionAddon(ctx context.Context, subscription, addon string) error {
	if !subscriptionID.MatchString(subscription) || addon == "" {
		return errors.New("stripe: invalid subscription add-on")
	}
	var s struct {
		ID       string `json:"id"`
		LiveMode *bool  `json:"livemode"`
		Items    struct {
			HasMore bool `json:"has_more"`
			Data    []struct {
				ID    string `json:"id"`
				Price struct {
					Product struct {
						Metadata map[string]string `json:"metadata"`
					} `json:"product"`
				} `json:"price"`
			} `json:"data"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/subscriptions/"+subscription, url.Values{"expand[]": {"items.data.price.product"}}, "", &s); err != nil {
		return err
	}
	if s.ID != subscription || c.sandbox && (s.LiveMode == nil || *s.LiveMode) {
		return errors.New("stripe: response malformed")
	}
	if s.Items.HasMore {
		return errors.New("stripe: subscription has more items than one page")
	}
	for _, item := range s.Items.Data {
		if item.Price.Product.Metadata["portal_addon"] == "" && item.Price.Product.Metadata["portal_line"] == "" {
			return errors.New("stripe: subscription item names no portal line")
		}
	}
	for _, item := range s.Items.Data {
		if item.Price.Product.Metadata["portal_addon"] != addon {
			continue
		}
		var removed struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
		}
		if err := c.call(ctx, http.MethodDelete, "/v1/subscription_items/"+item.ID, url.Values{"proration_behavior": {"none"}}, "", &removed); err != nil {
			return err
		}
		if removed.ID != item.ID || !removed.Deleted {
			return errors.New("stripe: response malformed")
		}
	}
	return nil
}
