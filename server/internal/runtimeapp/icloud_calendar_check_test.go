package runtimeapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

func TestICloudCalendarVerificationRequiresTheKnownBusyInterval(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-time.Hour)
	end := start.Add(15 * time.Minute)
	selection := personalCalendarProjection{Origin: "https://caldav.icloud.com", Collection: "/fictional/personal/"}
	valid := iCloudVerificationProjection{
		PersonalAvailability: personalAvailabilityProjection{
			Username: "delegated@example.invalid", Password: "fictional-password",
			Calendars: []personalCalendarProjection{selection},
		},
		BusyStart: start, BusyEnd: end,
	}
	for _, trial := range []struct {
		name       string
		periods    []booking.Interval
		incomplete bool
		revoked    bool
		wantCause  string
	}{
		{name: "known marker", periods: []booking.Interval{{Start: start, End: end}}},
		{name: "coalesced provider result", periods: []booking.Interval{{Start: start.Add(-time.Minute), End: end}}},
		{name: "successful empty response", wantCause: "expected busy interval absent"},
		{name: "partial marker", periods: []booking.Interval{{Start: start, End: end.Add(-time.Minute)}}, wantCause: "expected busy interval absent"},
		{name: "incomplete coverage", periods: []booking.Interval{{Start: start, End: end}}, incomplete: true, wantCause: "availability query failed"},
		{name: "access revoked", revoked: true, wantCause: "availability query failed"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			file := writeICloudFixture(t, valid, 0600)
			connect := func(account personalAvailabilityProjection, calendar personalCalendarProjection) (booking.BusyProvider, error) {
				if account.Username != valid.PersonalAvailability.Username || calendar != selection {
					t.Fatal("probe received the wrong account or collection")
				}
				return calendarAvailabilityFixture(func(_ context.Context, window booking.Interval) (booking.BusySnapshot, error) {
					if !window.Start.Equal(start.Add(-time.Minute)) || !window.End.Equal(end.Add(time.Minute)) {
						t.Fatal("probe requested a different calendar range")
					}
					if trial.revoked {
						return booking.BusySnapshot{}, errors.New("private provider response")
					}
					return booking.BusySnapshot{Coverage: window, ObservedAt: now, Complete: !trial.incomplete, Busy: trial.periods}, nil
				}), nil
			}
			err := verifyICloudCalendar(t.Context(), file, now, connect)
			if trial.wantCause == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrICloudCalendarVerification) || err.Error() != "could not verify iCloud Calendar free/busy: "+trial.wantCause {
				t.Fatalf("unexpected calendar verification diagnostic: %v", err)
			}
		})
	}
	for _, trial := range []struct {
		name   string
		mode   os.FileMode
		adjust func(*iCloudVerificationProjection)
	}{
		{name: "unconfined projection", mode: 0644},
		{name: "more than one selected calendar", mode: 0600, adjust: func(p *iCloudVerificationProjection) {
			p.PersonalAvailability.Calendars = []personalCalendarProjection{selection, selection}
		}},
		{name: "future marker", mode: 0600, adjust: func(p *iCloudVerificationProjection) {
			p.BusyStart, p.BusyEnd = now.Add(time.Minute), now.Add(15*time.Minute)
		}},
		{name: "invalid credential", mode: 0600, adjust: func(p *iCloudVerificationProjection) {
			p.PersonalAvailability.Password = ""
		}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			data := valid
			if trial.adjust != nil {
				trial.adjust(&data)
			}
			file := writeICloudFixture(t, data, trial.mode)
			if err := verifyICloudCalendar(t.Context(), file, now, func(personalAvailabilityProjection, personalCalendarProjection) (booking.BusyProvider, error) {
				t.Fatal("invalid configuration reached the provider boundary")
				return nil, nil
			}); !errors.Is(err, ErrICloudCalendarVerification) {
				t.Fatalf("invalid configuration was not refused: %v", err)
			}
		})
	}
}

func writeICloudFixture(t *testing.T, data iCloudVerificationProjection, mode os.FileMode) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "icloud-calendar.json")
	contents, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
	return file
}
