package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
)

// ErrICloudCalendarVerification keeps provider replies and private inputs out of the receipt.
var ErrICloudCalendarVerification = errors.New("could not verify iCloud Calendar free/busy")

type iCloudVerificationProjection struct {
	PersonalAvailability personalAvailabilityProjection `json:"personalAvailability"`
	BusyStart            time.Time                      `json:"busyStart"`
	BusyEnd              time.Time                      `json:"busyEnd"`
}

// VerifyICloudCalendar checks a known past busy interval on one selected collection.
// The same read-only provider is used by booking when it checks availability.
func VerifyICloudCalendar(ctx context.Context, file string) error {
	return verifyICloudCalendar(ctx, file, time.Now(), personalAvailabilityProjection.iCloudSource)
}

func verifyICloudCalendar(ctx context.Context, file string, now time.Time,
	connect func(personalAvailabilityProjection, personalCalendarProjection) (booking.BusyProvider, error)) error {
	var data iCloudVerificationProjection
	if ctx.Err() != nil {
		return ErrICloudCalendarVerification
	}
	if !readPrivateJSONProjection(file, &data) {
		return fmt.Errorf("%w: credential projection unavailable", ErrICloudCalendarVerification)
	}
	account := data.PersonalAvailability
	start, end := data.BusyStart, data.BusyEnd
	duration := end.Sub(start)
	if len(account.Calendars) != 1 || !validCalendarCredential(account.Username, account.Password) ||
		start.IsZero() || !end.Before(now) || duration < time.Minute || duration > 30*time.Minute ||
		start.Nanosecond() != 0 || end.Nanosecond() != 0 {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	source, err := connect(account, account.Calendars[0])
	if err != nil {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	window := booking.Interval{Start: start.Add(-time.Minute), End: end.Add(time.Minute)}
	query := &iCloudVerificationQuery{BusyProvider: source}
	snapshot, err := booking.CombineBusy(query).Busy(ctx, window)
	if err != nil {
		if query.failure != "" {
			return fmt.Errorf("%w: %s", ErrICloudCalendarVerification, query.failure)
		}
		return fmt.Errorf("%w: availability query failed", ErrICloudCalendarVerification)
	}
	for _, busy := range snapshot.Busy {
		if !busy.Start.After(start) && !busy.End.Before(end) {
			return nil
		}
	}
	return fmt.Errorf("%w: expected busy interval absent", ErrICloudCalendarVerification)
}

// Capture the verifier's fixed reason before the shared aggregator reduces errors
// to generic unavailability. The aggregator still validates and merges the intervals.
type iCloudVerificationQuery struct {
	booking.BusyProvider
	failure string
}

func (query *iCloudVerificationQuery) Busy(ctx context.Context, window booking.Interval) (booking.BusySnapshot, error) {
	if query.BusyProvider == nil {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	verifier, ok := query.BusyProvider.(interface {
		VerifyBusy(context.Context, booking.Interval) (booking.BusySnapshot, error)
	})
	if !ok {
		return query.BusyProvider.Busy(ctx, window)
	}
	snapshot, err := verifier.VerifyBusy(ctx, window)
	query.failure = caldav.FreeBusyFailure(err)
	return snapshot, err
}
