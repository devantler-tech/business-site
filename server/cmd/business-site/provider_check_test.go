package main

import (
	"context"
	"errors"
	"flag"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestProviderVerificationCheckoutReceipt(t *testing.T) {
	configuredPublicArtifact(t)
	current := publicProfile
	publicProfile = "production-template"
	t.Cleanup(func() { publicProfile = current })
	const name = "verify-company-stripe-checkout-projection"
	checks := registerProviderCheckOptions(flag.NewFlagSet("test", flag.ContinueOnError))
	for i := range checks {
		if checks[i].name == name {
			checks[i].verify = func(context.Context, string) error { return nil }
		}
	}
	var output strings.Builder
	handled, err := runProviderCheck(t.Context(), map[string]int{name: 1}, checks, &output)
	if !handled || err != nil || output.String() != "Payment pages verified and closed in company Stripe Test mode\n" {
		t.Fatal("expected one checkout receipt")
	}
}

func TestProviderVerificationRejectsOtherCommands(t *testing.T) {
	configuredPublicArtifact(t)
	current := publicProfile
	publicProfile = "production-template"
	t.Cleanup(func() { publicProfile = current })
	projection := filepath.Join(t.TempDir(), "provider.json")
	assertRefused := func(t *testing.T, want error, args ...string) {
		t.Helper()
		var output strings.Builder
		err := runWithListen(t.Context(), args, &output, func(_, _ string) (net.Listener, error) {
			t.Fatal("provider verification started the public runtime")
			return nil, nil
		})
		if !errors.Is(err, want) || output.Len() != 0 {
			t.Fatalf("failed verification returned output or an unexpected error: %v", err)
		}
	}
	const google = "--verify-google-calendar-projection"
	const iCloud = "--verify-icloud-calendar-projection"
	const iCloudAcceptance = "--verify-icloud-calendar-acceptance-projection"
	const stalwart = "--verify-stalwart-calendar-projection"
	const stripe = "--verify-company-stripe-test-projection"
	const stripePace = "--verify-company-stripe-pace-projection"
	const checkout = "--verify-company-stripe-checkout-projection"
	const offerProducts = "--verify-company-stripe-offer-products-projection"
	const offerAgent = "--verify-offer-agent-projection"
	const projectCode = "--verify-project-code-projection"
	for _, provider := range []struct {
		name string
		flag string
		err  error
	}{
		{"Google", google, runtimeapp.ErrGoogleCalendarVerification},
		{"iCloud", iCloud, runtimeapp.ErrICloudCalendarVerification},
		{"iCloud acceptance", iCloudAcceptance, runtimeapp.ErrICloudCalendarVerification},
		{"Stalwart", stalwart, runtimeapp.ErrStalwartCalendarVerification},
		{"Stripe", stripe, runtimeapp.ErrCompanyStripeTestVerification},
		{"Stripe Pace", stripePace, runtimeapp.ErrCompanyStripePaceVerification},
		{"Stripe Checkout", checkout, runtimeapp.ErrCompanyStripeCheckoutVerification},
		{"Stripe offer products", offerProducts, runtimeapp.ErrCompanyStripeOfferProductsVerification},
		{"Offer agent", offerAgent, runtimeapp.ErrOfferAgentVerification},
		{"Project code", projectCode, runtimeapp.ErrProjectCodeVerification},
	} {
		t.Run(provider.name, func(t *testing.T) {
			assertRefused(t, provider.err, provider.flag, projection)
			assertRefused(t, provider.err, provider.flag, projection, "--listen", "127.0.0.1:0")
			assertRefused(t, provider.err, provider.flag, projection, provider.flag, projection)
			assertRefused(t, provider.err, provider.flag, projection, "--migrate")
			assertRefused(t, provider.err, provider.flag, "relative.json")
		})
	}
	assertRefused(t, runtimeapp.ErrGoogleCalendarVerification, google, projection, iCloud, projection)
	assertRefused(t, runtimeapp.ErrICloudCalendarVerification, iCloud, projection, stalwart, projection)
	assertRefused(t, runtimeapp.ErrICloudCalendarVerification, iCloudAcceptance, projection, iCloud, projection)
	assertRefused(t, runtimeapp.ErrStalwartCalendarVerification, stalwart, projection, stripe, projection)
	assertRefused(t, runtimeapp.ErrCompanyStripeTestVerification, stripe, projection, stripePace, projection)
	assertRefused(t, runtimeapp.ErrCompanyStripeCheckoutVerification, checkout, projection, offerProducts, projection)
	publicProfile = "default"
	assertRefused(t, runtimeapp.ErrCompanyStripePaceVerification, stripePace, projection)
	assertRefused(t, runtimeapp.ErrCompanyStripeCheckoutVerification, checkout, projection)
	assertRefused(t, runtimeapp.ErrCompanyStripeOfferProductsVerification, offerProducts, projection)
	assertRefused(t, runtimeapp.ErrCompanyStripeTestVerification, stripe, projection)
	assertRefused(t, runtimeapp.ErrOfferAgentVerification, offerAgent, projection)
	assertRefused(t, runtimeapp.ErrProjectCodeVerification, projectCode, projection)
}
