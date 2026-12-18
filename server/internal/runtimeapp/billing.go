package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/devantler-tech/business-site/server/internal/stripe"
)

var numinaVATCode = regexp.MustCompile(`^[A-Z0-9]{1,10}$`)

var numinaCompanyID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var stripeTaxRate = regexp.MustCompile(`^txr_[A-Za-z0-9_]{1,250}$`)

// numinaInvoiceScopes are the scopes the invoice path calls Numina with:
// contacts and invoices, read and write, and booking and sending invoices.
var numinaInvoiceScopes = []string{"invoices:read", "invoices:write", "invoices:book", "contacts:read", "contacts:write"}

// numinaCredentialTimeout bounds the startup credential check, so a slow or
// unreachable Numina delays startup by at most this long.
var numinaCredentialTimeout = 10 * time.Second

// readBillingConfig reads the optional Numina invoice path. Without
// PORTAL_NUMINA_TOKEN_FILE every other billing setting must be absent. With it,
// PORTAL_NUMINA_COMPANY_ID names the company the key must belong to.
func readBillingConfig(getenv func(string) string) (billingConfig, error) {
	b := billingConfig{tokenFile: getenv("PORTAL_NUMINA_TOKEN_FILE"), baseURL: getenv("PORTAL_NUMINA_API_URL"), vatCode: getenv("PORTAL_NUMINA_VAT_CODE"), companyID: getenv("PORTAL_NUMINA_COMPANY_ID")}
	account := getenv("PORTAL_NUMINA_SALES_ACCOUNT")
	if b.tokenFile == "" {
		if b.baseURL != "" || b.vatCode != "" || b.companyID != "" || account != "" {
			return billingConfig{}, ErrConfig
		}
		return billingConfig{}, nil
	}
	if !filepath.IsAbs(b.tokenFile) || !numinaCompanyID.MatchString(b.companyID) {
		return billingConfig{}, ErrConfig
	}
	if b.baseURL == "" {
		b.baseURL = numina.DefaultBaseURL
	}
	if u, err := url.Parse(b.baseURL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return billingConfig{}, ErrConfig
	}
	if b.vatCode == "" {
		b.vatCode = "U25"
	}
	if !numinaVATCode.MatchString(b.vatCode) {
		return billingConfig{}, ErrConfig
	}
	b.salesAccount = 1000
	if account != "" {
		n, err := strconv.Atoi(account)
		if err != nil || n < 1 || n > 99999 || strconv.Itoa(n) != account {
			return billingConfig{}, ErrConfig
		}
		b.salesAccount = n
	}
	return b, nil
}

// invoiceBillingTarget is the part of the portal foundation the invoice path
// starts, links or withholds.
type invoiceBillingTarget interface {
	LinkBillingContactReader(identity.BillingContactReader)
	RunInvoiceBilling(context.Context, identity.InvoiceBilling, time.Duration)
	WithholdInvoiceBilling()
}

// startInvoiceBilling reads the Numina key from its projected file, checks that
// it belongs to the configured company with every invoice scope, and starts the
// sync loop. The returned function stops it. Nothing is invoiced while the
// portal-invoice-billing gate is off. A key that fails the check withholds the
// invoice path instead of stopping startup: the rest of the site still serves.
func startInvoiceBilling(f invoiceBillingTarget, b billingConfig) (func(), error) {
	if b == (billingConfig{}) {
		return func() {}, nil
	}
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return nil, ErrConfig
	}
	data, err := projectionBytes(b.tokenFile)
	if err != nil {
		return nil, ErrConfig
	}
	token := trimInputLineEnding(string(data))
	client, err := numina.New(b.baseURL, token, nil)
	if err != nil {
		return nil, ErrConfig
	}
	if reason := numinaCredentialRefusal(client, b.companyID); reason != "" {
		f.WithholdInvoiceBilling()
		slog.Warn("portal: invoice billing is off", "reason", reason)
		return func() {}, nil
	}
	f.LinkBillingContactReader(client)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.RunInvoiceBilling(ctx, identity.InvoiceBilling{Numina: client, SalesAccount: b.salesAccount, VATCode: b.vatCode, Now: time.Now}, 15*time.Minute)
	}()
	return func() { cancel(); <-done }, nil
}

// numinaCredentialRefusal asks Numina which company and scopes the key has. It
// returns why the key cannot invoice, or "" when it can. The reason names the
// HTTP status or the missing scopes, never the key or a company.
func numinaCredentialRefusal(client *numina.Client, company string) string {
	ctx, cancel := context.WithTimeout(context.Background(), numinaCredentialTimeout)
	defer cancel()
	me, err := client.Me(ctx)
	var refused *numina.Error
	switch {
	case errors.As(err, &refused):
		return fmt.Sprintf("the Numina credential check returned status %d", refused.Status)
	case err != nil:
		return "the Numina credential check failed or timed out"
	case !strings.EqualFold(me.Company.ID, company):
		return "the Numina key belongs to another company"
	}
	var missing []string
	for _, scope := range numinaInvoiceScopes {
		if !slices.Contains(me.Scopes, scope) {
			missing = append(missing, scope)
		}
	}
	if len(missing) > 0 {
		return "the Numina key lacks the scopes " + strings.Join(missing, ", ")
	}
	return ""
}

// cardConfig is the optional Stripe card path (ADR 0030, #553).
type cardConfig struct {
	keyFile, webhookSecretFile, baseURL, taxRate string
}

type companyStripeConfig struct {
	keyFile, webhookSecretFile, taxRate string
}

func readCompanyStripeConfig(getenv func(string) string, live cardConfig) (companyStripeConfig, error) {
	cfg := companyStripeConfig{
		keyFile:           getenv("PORTAL_COMPANY_STRIPE_KEY_FILE"),
		webhookSecretFile: getenv("PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE"),
		taxRate:           getenv("PORTAL_COMPANY_STRIPE_TAX_RATE"),
	}
	if cfg == (companyStripeConfig{}) {
		return cfg, nil
	}
	if !filepath.IsAbs(cfg.keyFile) || !filepath.IsAbs(cfg.webhookSecretFile) || !stripeTaxRate.MatchString(cfg.taxRate) {
		return companyStripeConfig{}, ErrConfig
	}
	key, webhook := filepath.Clean(cfg.keyFile), filepath.Clean(cfg.webhookSecretFile)
	if key == webhook {
		return companyStripeConfig{}, ErrConfig
	}
	for _, path := range []string{live.keyFile, live.webhookSecretFile} {
		if filepath.Clean(path) == key || filepath.Clean(path) == webhook {
			return companyStripeConfig{}, ErrConfig
		}
	}
	return cfg, nil
}

// readCardConfig reads the optional Stripe card path: both secret files and the
// inclusive 25% VAT tax rate, or none of them. The API URL is optional and
// HTTPS only.
func readCardConfig(getenv func(string) string) (cardConfig, error) {
	c := cardConfig{keyFile: getenv("PORTAL_STRIPE_KEY_FILE"), webhookSecretFile: getenv("PORTAL_STRIPE_WEBHOOK_SECRET_FILE"), baseURL: getenv("PORTAL_STRIPE_API_URL"), taxRate: getenv("PORTAL_STRIPE_TAX_RATE")}
	if c == (cardConfig{}) {
		return c, nil
	}
	if !filepath.IsAbs(c.keyFile) || !filepath.IsAbs(c.webhookSecretFile) || !stripeTaxRate.MatchString(c.taxRate) {
		return cardConfig{}, ErrConfig
	}
	if c.baseURL == "" {
		c.baseURL = stripe.DefaultBaseURL
	}
	if u, err := url.Parse(c.baseURL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return cardConfig{}, ErrConfig
	}
	return c, nil
}

// enableCardBilling reads the Stripe key and webhook secret from their
// projected files. Nothing is charged while portal-card-billing is off.
func enableCardBilling(f *identity.Foundation, c cardConfig) error {
	if c == (cardConfig{}) {
		return nil
	}
	key, secret, err := readStripeCredentials(c.keyFile, c.webhookSecretFile)
	if err != nil {
		return err
	}
	client, err := stripe.New(c.baseURL, key, nil)
	if err != nil {
		return ErrConfig
	}
	return f.EnableCardBilling(identity.CardBilling{Stripe: client, WebhookSecret: secret, TaxRate: c.taxRate, Now: time.Now})
}

func startCardPace(ctx context.Context, f *identity.Foundation, c cardConfig) func() {
	if c == (cardConfig{}) {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.RunCardPace(ctx)
	}()
	return func() { cancel(); <-done }
}

func enableCompanyStripeCheckout(f *identity.Foundation, cfg companyStripeConfig) error {
	if cfg == (companyStripeConfig{}) {
		return nil
	}
	key, secret, err := readStripeCredentials(cfg.keyFile, cfg.webhookSecretFile)
	if err != nil {
		return err
	}
	client, err := stripe.NewSandbox(key, nil)
	if err != nil {
		return ErrConfig
	}
	return f.EnableCompanyStripeCheckout(identity.CompanyStripeCheckout{
		Client: client, SigningSecret: secret, TaxRate: cfg.taxRate, Now: time.Now,
	})
}

func readStripeCredentials(keyFile, secretFile string) (string, string, error) {
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return "", "", ErrConfig
	}
	key, err := projectionBytes(keyFile)
	if err != nil {
		return "", "", ErrConfig
	}
	secret, err := projectionBytes(secretFile)
	if err != nil {
		return "", "", ErrConfig
	}
	return trimInputLineEnding(string(key)), trimInputLineEnding(string(secret)), nil
}
