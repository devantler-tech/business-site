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
)

type calendarAvailabilityFixture func(context.Context, booking.Interval) (booking.BusySnapshot, error)

func (f calendarAvailabilityFixture) Busy(ctx context.Context, window booking.Interval) (booking.BusySnapshot, error) {
	return f(ctx, window)
}

func TestGoogleCalendarVerificationOnlyAcceptsCompleteAvailability(t *testing.T) {
	_, data, _ := strings.Cut(fixtureGoogleCalendar(t), ":")
	file := filepath.Join(t.TempDir(), "google-calendar.json")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, trial := range []struct {
		name                string
		incomplete, revoked bool
	}{
		{name: "active free busy grant"},
		{name: "incomplete coverage", incomplete: true},
		{name: "access revoked", revoked: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			connect := func(selection googleAvailabilityProjection) (booking.BusyProvider, error) {
				if selection.CalendarID != "fictional@example.invalid" || len(selection.ServiceAccount) == 0 {
					t.Fatal("probe received the wrong selection")
				}
				return calendarAvailabilityFixture(func(_ context.Context, window booking.Interval) (booking.BusySnapshot, error) {
					if !window.Start.Equal(now.Truncate(time.Minute)) || window.End.Sub(window.Start) != 15*time.Minute {
						t.Fatal("probe requested a calendar range larger than needed")
					}
					if trial.revoked {
						return booking.BusySnapshot{}, errors.New("private provider response")
					}
					return booking.BusySnapshot{Coverage: window, ObservedAt: now, Complete: !trial.incomplete}, nil
				}), nil
			}
			err := verifyGoogleCalendar(t.Context(), file, now, connect)
			if trial.incomplete || trial.revoked {
				if !errors.Is(err, ErrGoogleCalendarVerification) || err.Error() != "could not verify Google Calendar free/busy: availability query failed" {
					t.Fatalf("private or incomplete Google reply escaped the verification boundary: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, trial := range []struct {
		name   string
		change func(*googleAvailabilityProjection)
		want   string
	}{
		{
			name: "calendar display name rather than ID",
			change: func(selection *googleAvailabilityProjection) {
				selection.CalendarID = "private calendar display name"
			},
			want: "could not verify Google Calendar free/busy: calendar ID rejected",
		},
		{
			name: "invalid signing key",
			change: func(selection *googleAvailabilityProjection) {
				selection.ServiceAccount = []byte(strings.Replace(string(selection.ServiceAccount), "BEGIN PRIVATE KEY", "private invalid key", 1))
			},
			want: "could not verify Google Calendar free/busy: service-account key rejected",
		},
	} {
		t.Run(trial.name, func(t *testing.T) {
			err := verifyGoogleCalendar(t.Context(), file, now, func(selection googleAvailabilityProjection) (booking.BusyProvider, error) {
				trial.change(&selection)
				_, err := googleCalendarSource(selection)
				if err == nil {
					t.Fatal("an invalid configuration would reach Google")
				}
				return nil, err
			})
			if !errors.Is(err, ErrGoogleCalendarVerification) || err.Error() != trial.want {
				t.Fatalf("unexpected configuration diagnostic: %v", err)
			}
		})
	}
	if err := verifyGoogleCalendar(t.Context(), file, now, func(googleAvailabilityProjection) (booking.BusyProvider, error) {
		return nil, errors.New("private account details")
	}); !errors.Is(err, ErrGoogleCalendarVerification) || err.Error() != "could not verify Google Calendar free/busy: calendar configuration rejected" {
		t.Fatalf("unexpected configuration diagnostic: %v", err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if err := verifyGoogleCalendar(t.Context(), file, now, func(googleAvailabilityProjection) (booking.BusyProvider, error) {
		t.Fatal("unconfined credential reached the network boundary")
		return nil, nil
	}); !errors.Is(err, ErrGoogleCalendarVerification) || err.Error() != "could not verify Google Calendar free/busy: credential projection unavailable" {
		t.Fatalf("unexpected projection diagnostic: %v", err)
	}
}
