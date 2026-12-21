package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	MovedOccurrence      *booking.Interval              `json:"movedOccurrence,omitempty"`
	AllDay               *booking.Interval              `json:"allDay,omitempty"`
}

type iCloudCalendarConnector func(personalAvailabilityProjection, personalCalendarProjection) (booking.BusyProvider, error)

// VerifyICloudCalendar checks a known past busy interval on one selected collection.
// The same read-only provider is used by booking when it checks availability.
func VerifyICloudCalendar(ctx context.Context, file string) error {
	return verifyICloudCalendar(ctx, file, time.Now(), personalAvailabilityProjection.iCloudSource)
}

func verifyICloudCalendar(ctx context.Context, file string, now time.Time, connect iCloudCalendarConnector) error {
	data, err := readICloudVerificationProjection(ctx, file)
	if err != nil {
		return err
	}
	marker := booking.Interval{Start: data.BusyStart, End: data.BusyEnd}
	if !validShortICloudMarker(marker, now) {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	return verifyICloudMarkers(ctx, data.PersonalAvailability, []booking.Interval{marker}, connect, false)
}

// VerifyICloudCalendarAcceptance checks three isolated, known markers on the selected calendar.
func VerifyICloudCalendarAcceptance(ctx context.Context, file string) error {
	return verifyICloudCalendarAcceptance(ctx, file, time.Now(), personalAvailabilityProjection.iCloudSource)
}

func verifyICloudCalendarAcceptance(ctx context.Context, file string, now time.Time, connect iCloudCalendarConnector) error {
	data, err := readICloudVerificationProjection(ctx, file)
	if err != nil {
		return err
	}
	ordinary := booking.Interval{Start: data.BusyStart, End: data.BusyEnd}
	zone, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil || data.MovedOccurrence == nil || data.AllDay == nil ||
		!validShortICloudMarker(ordinary, now) || !validShortICloudMarker(*data.MovedOccurrence, now) ||
		!validPastICloudMarker(*data.AllDay, now) {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	allDay := *data.AllDay
	year, month, day := allDay.Start.In(zone).Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, zone)
	if !allDay.Start.Equal(midnight) || !allDay.End.Equal(midnight.AddDate(0, 0, 1)) {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}

	markers := []booking.Interval{ordinary, *data.MovedOccurrence, allDay}
	slices.SortFunc(markers, func(a, b booking.Interval) int { return a.Start.Compare(b.Start) })
	for i := 1; i < len(markers); i++ {
		if iCloudMarkerWindow(markers[i]).Start.Before(iCloudMarkerWindow(markers[i-1]).End) {
			return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
		}
	}
	return verifyICloudMarkers(ctx, data.PersonalAvailability, markers, connect, true)
}

func readICloudVerificationProjection(ctx context.Context, file string) (iCloudVerificationProjection, error) {
	var data iCloudVerificationProjection
	if ctx.Err() != nil {
		return data, ErrICloudCalendarVerification
	}
	if !readPrivateJSONProjection(file, &data) {
		return data, fmt.Errorf("%w: credential projection unavailable", ErrICloudCalendarVerification)
	}
	return data, nil
}

func validPastICloudMarker(marker booking.Interval, now time.Time) bool {
	return !marker.Start.IsZero() && marker.Start.Before(marker.End) && marker.End.Before(now) &&
		marker.Start.Nanosecond() == 0 && marker.End.Nanosecond() == 0
}

func validShortICloudMarker(marker booking.Interval, now time.Time) bool {
	duration := marker.End.Sub(marker.Start)
	return validPastICloudMarker(marker, now) && duration >= time.Minute && duration <= 30*time.Minute
}

func iCloudMarkerWindow(marker booking.Interval) booking.Interval {
	return booking.Interval{Start: marker.Start.Add(-time.Minute), End: marker.End.Add(time.Minute)}
}

func verifyICloudMarkers(ctx context.Context, account personalAvailabilityProjection, markers []booking.Interval,
	connect iCloudCalendarConnector, exact bool) error {
	if len(account.Calendars) != 1 || !validCalendarCredential(account.Username, account.Password) {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	source, err := connect(account, account.Calendars[0])
	if err != nil {
		return fmt.Errorf("%w: calendar configuration rejected", ErrICloudCalendarVerification)
	}
	for _, marker := range markers {
		if err := verifyICloudMarker(ctx, source, marker, exact); err != nil {
			return err
		}
	}
	return nil
}

func verifyICloudMarker(ctx context.Context, source booking.BusyProvider, marker booking.Interval, exact bool) error {
	query := &iCloudVerificationQuery{BusyProvider: source}
	snapshot, err := booking.CombineBusy(query).Busy(ctx, iCloudMarkerWindow(marker))
	if err != nil {
		if query.failure != "" {
			return fmt.Errorf("%w: %s", ErrICloudCalendarVerification, query.failure)
		}
		return fmt.Errorf("%w: availability query failed", ErrICloudCalendarVerification)
	}
	if exact {
		// The verification window includes a free minute on each side of the marker.
		if len(snapshot.Busy) == 1 && snapshot.Busy[0].Start.Equal(marker.Start) && snapshot.Busy[0].End.Equal(marker.End) {
			return nil
		}
	} else {
		for _, busy := range snapshot.Busy {
			if !busy.Start.After(marker.Start) && !busy.End.Before(marker.End) {
				return nil
			}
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
