package runtimeapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
)

var (
	// ErrStalwartCalendarVerification omits provider replies and private inputs.
	ErrStalwartCalendarVerification = errors.New("could not verify Stalwart booking calendar")
	errStalwartProbeCleanup         = errors.New("could not confirm cleanup of the Stalwart test appointment")
)

type stalwartCalendarProbe interface {
	booking.BusyProvider
	OwnedCalendarBinding(context.Context) (string, error)
	ReadOwnedEvent(context.Context, caldav.OwnedEvent) (caldav.OwnedEventObservation, error)
	CreateOwnedEvent(context.Context, caldav.OwnedEvent) (caldav.OwnedEventObservation, error)
	DeleteOwnedEvent(context.Context, caldav.OwnedEvent, string) error
}

// VerifyStalwartCalendar proves the configured availability read and a reversible
// write to the dedicated calendar, without loading the portal or contacting customers.
func VerifyStalwartCalendar(ctx context.Context, file string) error {
	if ctx.Err() != nil {
		return ErrStalwartCalendarVerification
	}
	client, proof, err := readStalwartProbe(file, time.Now())
	if err != nil {
		return err
	}
	return verifyStalwartCalendar(ctx, client, proof)
}

func readStalwartProbe(file string, now time.Time) (*caldav.Client, booking.Interval, error) {
	var connection stalwartCalendarConnection
	if !readPrivateJSONProjection(file, &connection) {
		return nil, booking.Interval{}, ErrStalwartCalendarVerification
	}
	client, err := connection.stalwartClient(now)
	if err != nil {
		return nil, booking.Interval{}, ErrStalwartCalendarVerification
	}
	return client, connection.accessProof(), nil
}

func verifyStalwartCalendar(ctx context.Context, calendar stalwartCalendarProbe, proof booking.Interval) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	binding, err := calendar.OwnedCalendarBinding(ctx)
	if err != nil {
		return ErrStalwartCalendarVerification
	}
	// The separate namespace and past interval identify one synthetic event
	// across retries without borrowing the identity of a customer appointment.
	key := sha256.Sum256([]byte("devantler.tech/stalwart-check/v1\x00" + binding + "\x00" +
		proof.Start.UTC().Format(time.RFC3339) + "\x00" + proof.End.UTC().Format(time.RFC3339)))
	event := caldav.OwnedEvent{
		Key: hex.EncodeToString(key[:]), CalendarBinding: binding, Slot: proof, Revision: 1,
	}
	prior, err := calendar.ReadOwnedEvent(ctx, event)
	if err != nil {
		return ErrStalwartCalendarVerification
	}
	if prior.Exists {
		// Clean up a previously interrupted check without claiming a fresh write.
		if err := cleanStalwartProbe(ctx, calendar, event, prior); err != nil {
			return err
		}
		return ErrStalwartCalendarVerification
	}
	window := booking.Interval{Start: proof.Start.Add(-time.Second), End: proof.End.Add(time.Second)}
	snapshot, err := calendar.Busy(ctx, window)
	if err != nil || !snapshot.Complete || !snapshot.Coverage.Start.Equal(window.Start) || !snapshot.Coverage.End.Equal(window.End) ||
		!slices.ContainsFunc(snapshot.Busy, func(busy booking.Interval) bool {
			return !busy.Start.After(proof.Start) && !busy.End.Before(proof.End)
		}) {
		return ErrStalwartCalendarVerification
	}
	created, err := calendar.CreateOwnedEvent(ctx, event)
	if err != nil {
		created = caldav.OwnedEventObservation{}
	}
	if cleanupErr := cleanStalwartProbe(ctx, calendar, event, created); cleanupErr != nil {
		return cleanupErr
	}
	if err != nil || !created.Exists || ctx.Err() != nil {
		return ErrStalwartCalendarVerification
	}
	return nil
}

func cleanStalwartProbe(parent context.Context, calendar stalwartCalendarProbe, event caldav.OwnedEvent, observed caldav.OwnedEventObservation) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 25*time.Second)
	defer cancel()
	if !observed.Exists {
		// A failed write may have reached the server. Observe only its exact
		// synthetic resource and delete it only with its matching strong tag.
		var err error
		observed, err = calendar.ReadOwnedEvent(ctx, event)
		if err != nil {
			return errStalwartProbeCleanup
		}
	}
	if observed.Exists && calendar.DeleteOwnedEvent(ctx, event, observed.ETag) != nil {
		return errStalwartProbeCleanup
	}
	return nil
}
