package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

type providerCheckOption struct {
	name, description, receipt string
	verify                     func(context.Context, string) error
	refused                    error
	projection                 *string
}

func registerProviderCheckOptions(flags *flag.FlagSet) []providerCheckOption {
	checks := []providerCheckOption{
		{
			name:        "verify-google-calendar-projection",
			description: "verify Google Calendar free/busy access from a confined projection",
			receipt:     "Google Calendar free/busy verified",
			verify:      runtimeapp.VerifyGoogleCalendar,
			refused:     runtimeapp.ErrGoogleCalendarVerification,
		},
		{
			name:        "verify-icloud-calendar-projection",
			description: "verify iCloud Calendar free/busy access from a confined projection",
			receipt:     "iCloud Calendar free/busy verified",
			verify:      runtimeapp.VerifyICloudCalendar,
			refused:     runtimeapp.ErrICloudCalendarVerification,
		},
		{
			name:        "verify-icloud-calendar-acceptance-projection",
			description: "verify all booking availability markers on the selected iCloud calendar",
			receipt:     "iCloud booking availability markers verified",
			verify:      runtimeapp.VerifyICloudCalendarAcceptance,
			refused:     runtimeapp.ErrICloudCalendarVerification,
		},
		{
			name:        "verify-stalwart-calendar-projection",
			description: "verify Stalwart availability and remove a test appointment using a confined projection",
			receipt:     "Stalwart availability, test appointment and cleanup verified",
			verify:      runtimeapp.VerifyStalwartCalendar,
			refused:     runtimeapp.ErrStalwartCalendarVerification,
		},
		{
			name:        "verify-company-stripe-test-projection",
			description: "verify the company Test mode tax rate from a confined projection",
			receipt:     "Company Stripe Test mode tax rate verified",
			verify:      runtimeapp.VerifyCompanyStripeTest,
			refused:     runtimeapp.ErrCompanyStripeTestVerification,
		},
		{
			name:        "verify-company-stripe-checkout-projection",
			description: "open, check and close payment pages in company Stripe Test mode",
			receipt:     "Payment pages verified and closed in company Stripe Test mode",
			verify:      runtimeapp.VerifyCompanyStripeCheckout,
			refused:     runtimeapp.ErrCompanyStripeCheckoutVerification,
		},
		{
			name:        "verify-company-stripe-offer-products-projection",
			description: "check one-time offer products on unpaid company Stripe Test mode pages",
			receipt:     "One-time offer product pages verified and closed in company Stripe Test mode",
			verify:      runtimeapp.VerifyCompanyStripeOfferProducts,
			refused:     runtimeapp.ErrCompanyStripeOfferProductsVerification,
		},
		{
			name:        "verify-company-stripe-pace-projection",
			description: "verify Pace renewals on a company Test mode clock from a confined projection",
			receipt:     "Pace start, renewal, withdrawal and ending verified in company Stripe Test mode",
			verify:      runtimeapp.VerifyCompanyStripePace,
			refused:     runtimeapp.ErrCompanyStripePaceVerification,
		},
		{
			name:        "verify-offer-agent-projection",
			description: "verify read-only offer agent access from a confined projection",
			receipt:     "Assigned offer read verified and wider access refused",
			verify:      runtimeapp.VerifyOfferAgent,
			refused:     runtimeapp.ErrOfferAgentVerification,
		},
		{
			name:        "verify-project-code-projection",
			description: "download the code of every listed project with the portal's identity from a confined projection, and keep none of it",
			receipt:     "project code download: clear",
			verify:      runtimeapp.VerifyProjectCode,
			refused:     runtimeapp.ErrProjectCodeVerification,
		},
	}
	for i := range checks {
		check := &checks[i]
		check.projection = flags.String(check.name, "", check.description)
	}
	return checks
}

func runProviderCheck(ctx context.Context, seen map[string]int, checks []providerCheckOption, output io.Writer) (bool, error) {
	for _, check := range checks {
		count := seen[check.name]
		if count == 0 {
			continue
		}
		if count != 1 || len(seen) != 1 || !validPackageIdentity() || publicProfile != "production-template" {
			return true, check.refused
		}
		if err := check.verify(ctx, *check.projection); err != nil {
			return true, err
		}
		_, err := fmt.Fprintln(output, check.receipt)
		return true, err
	}
	return false, nil
}
