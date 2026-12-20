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

func TestICloudCalendarAcceptanceRequiresAllThreeKnownMarkers(t *testing.T) {
	copenhagen, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2025, time.March, 30, 0, 0, 0, 0, copenhagen)
	end := start.AddDate(0, 0, 1)
	valid := iCloudVerificationProjection{
		PersonalAvailability: personalAvailabilityProjection{
			Username: "delegated@example.invalid", Password: "fictional-password",
			Calendars: []personalCalendarProjection{{Origin: "https://caldav.icloud.com", Collection: "/fictional/personal/"}},
		},
		BusyStart:       end.Add(time.Hour),
		BusyEnd:         end.Add(75 * time.Minute),
		MovedOccurrence: &booking.Interval{Start: start.Add(-2 * time.Hour), End: start.Add(-105 * time.Minute)},
		AllDay:          &booking.Interval{Start: start, End: end},
	}
	for _, trial := range []struct {
		name        string
		change      func(*iCloudVerificationProjection)
		faultAt     int
		fault       string
		wantCause   string
		wantQueries int
	}{
		{name: "all markers including the 23-hour day", wantQueries: 3},
		{name: "25-hour autumn day", change: func(p *iCloudVerificationProjection) {
			day := time.Date(2025, time.October, 26, 0, 0, 0, 0, copenhagen)
			p.AllDay = &booking.Interval{Start: day, End: day.AddDate(0, 0, 1)}
		}, wantQueries: 3},
		{name: "moved occurrence omitted", faultAt: 1, fault: "missing", wantCause: "expected busy interval absent", wantQueries: 1},
		{name: "partial all-day marker", faultAt: 2, fault: "partial", wantCause: "expected busy interval absent", wantQueries: 2},
		{name: "coalesced ordinary marker", faultAt: 3, fault: "adjacent", wantCause: "expected busy interval absent", wantQueries: 3},
		{name: "busy minute next to ordinary marker", faultAt: 3, fault: "nearby", wantCause: "expected busy interval absent", wantQueries: 3},
		{name: "access refused on the last read", faultAt: 3, fault: "refused", wantCause: "availability query failed", wantQueries: 3},
		{name: "overlapping verification windows", change: func(p *iCloudVerificationProjection) {
			p.BusyStart, p.BusyEnd = p.MovedOccurrence.Start, p.MovedOccurrence.End
		}, wantCause: "calendar configuration rejected"},
		{name: "missing all-day marker", change: func(p *iCloudVerificationProjection) {
			p.AllDay = nil
		}, wantCause: "calendar configuration rejected"},
		{name: "elapsed day is not a daylight-saving calendar day", change: func(p *iCloudVerificationProjection) {
			p.AllDay = &booking.Interval{Start: p.AllDay.Start, End: p.AllDay.Start.Add(24 * time.Hour)}
		}, wantCause: "calendar configuration rejected"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			data := valid
			if trial.change != nil {
				trial.change(&data)
			}
			file := writeICloudFixture(t, data, 0600)
			queries := 0
			err := verifyICloudCalendarAcceptance(t.Context(), file, time.Now(), func(account personalAvailabilityProjection, selection personalCalendarProjection) (booking.BusyProvider, error) {
				if trial.wantQueries == 0 || account.Username != valid.PersonalAvailability.Username ||
					selection != valid.PersonalAvailability.Calendars[0] {
					t.Fatal("unexpected provider connection")
				}
				ordinary := booking.Interval{Start: data.BusyStart, End: data.BusyEnd}
				markers := []booking.Interval{*data.MovedOccurrence, *data.AllDay, ordinary}
				if ordinary.Start.Before(data.AllDay.Start) {
					markers = []booking.Interval{*data.MovedOccurrence, ordinary, *data.AllDay}
				}
				return calendarAvailabilityFixture(func(_ context.Context, window booking.Interval) (booking.BusySnapshot, error) {
					if queries >= len(markers) {
						t.Fatal("too many provider queries")
					}
					marker := markers[queries]
					queries++
					if !window.Start.Equal(marker.Start.Add(-time.Minute)) || !window.End.Equal(marker.End.Add(time.Minute)) {
						t.Fatal("probe requested a different marker window")
					}
					snapshot := booking.BusySnapshot{Coverage: window, ObservedAt: time.Now(), Complete: true, Busy: []booking.Interval{marker}}
					if queries == trial.faultAt {
						switch trial.fault {
						case "missing":
							snapshot.Busy = nil
						case "partial":
							snapshot.Busy[0].End = marker.End.Add(-time.Minute)
						case "adjacent":
							snapshot.Busy[0].Start = window.Start
						case "nearby":
							snapshot.Busy = append(snapshot.Busy, booking.Interval{
								Start: window.Start, End: window.Start.Add(30 * time.Second),
							})
						case "refused":
							return booking.BusySnapshot{}, errors.New("private provider response")
						}
					}
					return snapshot, nil
				}), nil
			})
			if queries != trial.wantQueries {
				t.Fatalf("queried %d marker windows, want %d", queries, trial.wantQueries)
			}
			if trial.wantCause == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrICloudCalendarVerification) || err.Error() != "could not verify iCloud Calendar free/busy: "+trial.wantCause {
				t.Fatalf("unexpected calendar verification diagnostic: %v", err)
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
