package runtimeapp

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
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
	if ctx.Err() != nil || !readPrivateJSONProjection(file, &data) {
		return ErrICloudCalendarVerification
	}
	account := data.PersonalAvailability
	start, end := data.BusyStart, data.BusyEnd
	duration := end.Sub(start)
	if len(account.Calendars) != 1 || !validCalendarCredential(account.Username, account.Password) ||
		start.IsZero() || !end.Before(now) || duration < time.Minute || duration > 30*time.Minute ||
		start.Nanosecond() != 0 || end.Nanosecond() != 0 {
		return ErrICloudCalendarVerification
	}
	source, err := connect(account, account.Calendars[0])
	if err != nil {
		return ErrICloudCalendarVerification
	}
	window := booking.Interval{Start: start.Add(-time.Minute), End: end.Add(time.Minute)}
	snapshot, err := booking.CombineBusy(source).Busy(ctx, window)
	if err != nil {
		return ErrICloudCalendarVerification
	}
	for _, busy := range snapshot.Busy {
		if !busy.Start.After(start) && !busy.End.Before(end) {
			return nil
		}
	}
	return ErrICloudCalendarVerification
}
