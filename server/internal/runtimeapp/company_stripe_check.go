package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// ErrCompanyStripeTestVerification is the sanitized failure for the Stripe Test mode check.
var ErrCompanyStripeTestVerification = errors.New("could not verify company Stripe Test mode")

// VerifyCompanyStripeTest reads the configured test tax rate without starting checkout.
func VerifyCompanyStripeTest(ctx context.Context, file string) error {
	return verifyCompanyStripeTest(ctx, file, nil)
}

func verifyCompanyStripeTest(ctx context.Context, file string, transport http.RoundTripper) error {
	var projection struct {
		APIKey  string `json:"apiKey"`
		TaxRate string `json:"taxRate"`
	}
	if !readPrivateJSONProjection(file, &projection) {
		return fmt.Errorf("%w: credential projection unavailable", ErrCompanyStripeTestVerification)
	}
	client, err := stripe.NewSandbox(projection.APIKey, transport)
	if err != nil {
		return fmt.Errorf("%w: restricted test key rejected", ErrCompanyStripeTestVerification)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.CheckSandboxTaxRate(ctx, projection.TaxRate); err != nil {
		return fmt.Errorf("%w: test tax rate unavailable or unsuitable", ErrCompanyStripeTestVerification)
	}
	return nil
}
