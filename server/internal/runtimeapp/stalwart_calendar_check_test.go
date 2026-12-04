package runtimeapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
)

func TestStalwartCheckVerifiesAvailabilityAndCleansOnlyItsTestEvent(t *testing.T) {
	first := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	proof := booking.Interval{Start: first, End: first.Add(15 * time.Minute)}
	for _, trial := range []struct {
		name       string
		calls      string
		err        error
		eventStays bool
	}{
		{name: "verified", calls: "read busy create delete"},
		{name: "no busy marker", calls: "read busy", err: ErrStalwartCalendarVerification},
		{name: "access refused", calls: "read busy", err: ErrStalwartCalendarVerification},
		{name: "earlier unfinished test", calls: "read delete", err: ErrStalwartCalendarVerification},
		{name: "unknown create result", calls: "read busy create read delete", err: ErrStalwartCalendarVerification},
		{name: "creation refused", calls: "read busy create read", err: ErrStalwartCalendarVerification},
		{name: "cancelled after creation", calls: "read busy create delete", err: ErrStalwartCalendarVerification},
		{name: "changed event", calls: "read busy create delete", err: errStalwartProbeCleanup, eventStays: true},
		{name: "ambiguous create and denied cleanup read", calls: "read busy create read", err: errStalwartProbeCleanup, eventStays: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calendar := &stalwartProbeFixture{
				t: t, result: trial.name, proof: proof, cancel: cancel,
				exists: trial.name == "earlier unfinished test",
			}
			err := verifyStalwartCalendar(ctx, calendar, proof)
			if !errors.Is(err, trial.err) || strings.Join(calendar.calls, " ") != trial.calls ||
				calendar.exists != trial.eventStays {
				t.Fatalf("Stalwart check reported %v, used %v and left the test event %t", err, calendar.calls, calendar.exists)
			}
		})
	}
}

func TestStalwartCheckRefusesRuntimeSettingsAndUnconfinedFiles(t *testing.T) {
	const past = `"accessProofStart":"2026-12-01T17:00:00Z","accessProofEnd":"2026-12-01T17:15:00Z"`
	const connection = `"origin":"https://calendar.example.invalid","ownedCalendar":"/synthetic/calendar/","accountId":"fixture","principalId":"synthetic","username":"fixture","password":"fictional"`
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	for _, trial := range []struct {
		name, input string
		mode        os.FileMode
		valid       bool
	}{
		{"confined connection", "{" + past + "," + connection + "}", 0600, true},
		{"runtime settings", `{"policy":{},` + past + "," + connection + "}", 0600, false},
		{"future interval", `{"accessProofStart":"2099-12-01T17:00:00Z","accessProofEnd":"2099-12-01T17:15:00Z",` + connection + "}", 0600, false},
		{"shared file", "{" + past + "," + connection + "}", 0644, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "calendar.json")
			if err := os.WriteFile(path, []byte(trial.input), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, trial.mode); err != nil {
				t.Fatal(err)
			}
			client, proof, err := readStalwartProbe(path, now)
			if trial.valid {
				if err != nil || client == nil || proof.End.Sub(proof.Start) != 15*time.Minute {
					t.Fatalf("expected the confined connection and original marker: %v", err)
				}
			} else if !errors.Is(err, ErrStalwartCalendarVerification) || client != nil {
				t.Fatalf("Stalwart check admitted the wrong input: %v", err)
			}
		})
	}
}

type stalwartProbeFixture struct {
	t      *testing.T
	result string
	proof  booking.Interval
	cancel context.CancelFunc
	calls  []string
	event  caldav.OwnedEvent
	exists bool
}

const fakeProbeTag = `"synthetic-event"`

func (*stalwartProbeFixture) OwnedCalendarBinding(context.Context) (string, error) {
	return strings.Repeat("a", 64), nil
}

func (f *stalwartProbeFixture) Busy(_ context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
	f.calls = append(f.calls, "busy")
	if !coverage.Start.Equal(f.proof.Start.Add(-time.Second)) || !coverage.End.Equal(f.proof.End.Add(time.Second)) {
		f.t.Fatal("the test read a different availability interval")
	}
	snapshot := booking.BusySnapshot{Coverage: coverage, Complete: true}
	switch f.result {
	case "access refused":
		return booking.BusySnapshot{}, errors.New("private provider details")
	case "no busy marker":
		return snapshot, nil
	default:
		snapshot.Busy = []booking.Interval{f.proof}
		return snapshot, nil
	}
}

func (f *stalwartProbeFixture) ReadOwnedEvent(_ context.Context, event caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
	f.calls = append(f.calls, "read")
	if f.event.Key == "" {
		f.event = event
	}
	f.checkEvent(event)
	if f.result == "ambiguous create and denied cleanup read" && f.exists {
		return caldav.OwnedEventObservation{}, errors.New("private write state")
	}
	return caldav.OwnedEventObservation{Exists: f.exists, ETag: fakeProbeTag}, nil
}

func (f *stalwartProbeFixture) CreateOwnedEvent(_ context.Context, event caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
	f.calls = append(f.calls, "create")
	f.checkEvent(event)
	f.exists = f.result != "creation refused"
	switch f.result {
	case "unknown create result", "ambiguous create and denied cleanup read", "creation refused":
		return caldav.OwnedEventObservation{}, errors.New("private provider details")
	case "cancelled after creation":
		f.cancel()
	}
	return caldav.OwnedEventObservation{Exists: true, ETag: fakeProbeTag}, nil
}

func (f *stalwartProbeFixture) DeleteOwnedEvent(ctx context.Context, event caldav.OwnedEvent, etag string) error {
	f.calls = append(f.calls, "delete")
	f.checkEvent(event)
	if !f.exists || etag != fakeProbeTag || ctx.Err() != nil {
		f.t.Fatal("cleanup did not use the exact event, a matching tag and an independent deadline")
	}
	if f.result == "changed event" {
		return caldav.ErrOwnedEventConflict
	}
	f.exists = false
	return nil
}

func (f *stalwartProbeFixture) checkEvent(event caldav.OwnedEvent) {
	f.t.Helper()
	if event != f.event || event.Slot != f.proof || len(event.Key) != 64 || event.Revision != 1 ||
		event.CalendarBinding != strings.Repeat("a", 64) {
		f.t.Fatal("probe touched another event or used a different calendar binding")
	}
}
