package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/google"
)

// ErrGoogleCalendarVerification keeps private credential and upstream details out of the receipt.
var ErrGoogleCalendarVerification = errors.New("could not verify Google Calendar free/busy")

// VerifyGoogleCalendar checks only the selected Google calendar's availability.
// Serving and booking do not need to be active for this check.
func VerifyGoogleCalendar(ctx context.Context, file string) error {
	return verifyGoogleCalendar(ctx, file, time.Now(), googleCalendarSource)
}

func googleCalendarSource(selection googleAvailabilityProjection) (booking.BusyProvider, error) {
	return google.NewBusy(selection.CalendarID, selection.ServiceAccount)
}

func verifyGoogleCalendar(ctx context.Context, file string, now time.Time,
	connect func(googleAvailabilityProjection) (booking.BusyProvider, error)) error {
	var data googleAvailabilityProjection
	if ctx.Err() != nil {
		return ErrGoogleCalendarVerification
	}
	if !readPrivateJSONProjection(file, &data) {
		return fmt.Errorf("%w: credential projection unavailable", ErrGoogleCalendarVerification)
	}
	source, err := connect(data)
	switch {
	case errors.Is(err, google.ErrCalendarID):
		return fmt.Errorf("%w: calendar ID rejected", ErrGoogleCalendarVerification)
	case errors.Is(err, google.ErrServiceAccount):
		return fmt.Errorf("%w: service-account key rejected", ErrGoogleCalendarVerification)
	case err != nil:
		return fmt.Errorf("%w: calendar configuration rejected", ErrGoogleCalendarVerification)
	}
	start := now.UTC().Truncate(time.Minute)
	if _, err := booking.CombineBusy(source).Busy(ctx, booking.Interval{Start: start, End: start.Add(15 * time.Minute)}); err != nil {
		return fmt.Errorf("%w: availability query failed", ErrGoogleCalendarVerification)
	}
	return nil
}
