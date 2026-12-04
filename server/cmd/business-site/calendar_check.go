package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

type calendarCheckOption struct {
	name, description, receipt string
	verify                     func(context.Context, string) error
	refused                    error
	projection                 *string
}

func registerCalendarCheckOptions(flags *flag.FlagSet) []calendarCheckOption {
	checks := []calendarCheckOption{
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
			name:        "verify-stalwart-calendar-projection",
			description: "verify Stalwart availability and remove a test appointment using a confined projection",
			receipt:     "Stalwart availability, test appointment and cleanup verified",
			verify:      runtimeapp.VerifyStalwartCalendar,
			refused:     runtimeapp.ErrStalwartCalendarVerification,
		},
	}
	for i := range checks {
		check := &checks[i]
		check.projection = flags.String(check.name, "", check.description)
	}
	return checks
}

func runCalendarCheck(ctx context.Context, seen map[string]int, checks []calendarCheckOption, output io.Writer) (bool, error) {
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
