package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// ErrCompanyStripeTestVerification is the sanitized failure for the Stripe Test mode check.
var ErrCompanyStripeTestVerification = errors.New("could not verify company Stripe Test mode")

// VerifyCompanyStripeTest reads the configured test tax rate without starting checkout.
func VerifyCompanyStripeTest(ctx context.Context, file string) error {
	return verifyCompanyStripeTest(ctx, file, nil)
}

func verifyCompanyStripeTest(ctx context.Context, file string, transport http.RoundTripper) error {
	client, taxRate, err := companyStripeTestClient(file, transport)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCompanyStripeTestVerification, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.CheckSandboxTaxRate(ctx, taxRate); err != nil {
		return fmt.Errorf("%w: test tax rate unavailable or unsuitable", ErrCompanyStripeTestVerification)
	}
	return nil
}

// ErrCompanyStripeCheckoutVerification identifies a failed payment page check.
var ErrCompanyStripeCheckoutVerification = errors.New("could not verify payment pages in company Stripe Test mode")

// VerifyCompanyStripeCheckout checks the portal's payment pages without paying.
func VerifyCompanyStripeCheckout(ctx context.Context, file string) error {
	return verifyCompanyStripeCheckout(ctx, file, nil)
}

func verifyCompanyStripeCheckout(ctx context.Context, file string, transport http.RoundTripper) error {
	client, rate, err := companyStripeTestClient(file, transport)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCompanyStripeCheckoutVerification, err)
	}
	orders, err := identity.SandboxCheckoutOrders(rate, time.Now())
	if err == nil {
		err = client.CheckSandboxCheckout(ctx, rate, orders)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCompanyStripeCheckoutVerification, err)
	}
	return nil
}

// ErrCompanyStripePaceVerification is the sanitized failure for the Pace renewal check.
var ErrCompanyStripePaceVerification = errors.New("could not verify Pace renewals in company Stripe Test mode")

// VerifyCompanyStripePace runs the portal's own Pace changes through three
// renewals on a Stripe test clock, with the key and tax rate of company checkout.
func VerifyCompanyStripePace(ctx context.Context, file string) error {
	return verifyCompanyStripePace(ctx, file, nil)
}

func verifyCompanyStripePace(ctx context.Context, file string, transport http.RoundTripper) error {
	client, taxRate, err := companyStripeTestClient(file, transport)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCompanyStripePaceVerification, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := client.CheckSandboxPace(ctx, taxRate, 2*time.Second); err != nil {
		return fmt.Errorf("%w: %w", ErrCompanyStripePaceVerification, err)
	}
	return nil
}

func companyStripeTestClient(file string, transport http.RoundTripper) (*stripe.Client, string, error) {
	var projection struct {
		APIKey  string `json:"apiKey"`
		TaxRate string `json:"taxRate"`
	}
	if !readPrivateJSONProjection(file, &projection) {
		return nil, "", errors.New("credential projection unavailable")
	}
	client, err := stripe.NewSandbox(projection.APIKey, transport)
	if err != nil {
		return nil, "", errors.New("restricted test key rejected")
	}
	return client, projection.TaxRate, nil
}
