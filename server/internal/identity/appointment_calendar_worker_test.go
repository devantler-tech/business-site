package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
)

type introductionCalendarFixture struct {
	calendarCreationFixture
	available bool
	occupied  bool
	busy      booking.Interval
}

func newInMemoryIntroductionCalendar() *introductionCalendarFixture {
	events := map[string]caldav.OwnedEventObservation{}
	return &introductionCalendarFixture{available: true, calendarCreationFixture: calendarCreationFixture{
		create: func(_ context.Context, event caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
			observation := caldav.OwnedEventObservation{Exists: true, ETag: `"fixture-calendar"`}
			events[event.Key] = observation
			return observation, nil
		},
		read: func(_ context.Context, event caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
			return events[event.Key], nil
		},
		remove: func(_ context.Context, event caldav.OwnedEvent, _ string) error {
			delete(events, event.Key)
			return nil
		},
	}}
}

func (p *introductionCalendarFixture) Busy(_ context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
	if !p.available {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	result := booking.BusySnapshot{Coverage: coverage, ObservedAt: time.Now(), Complete: true}
	if p.occupied {
		result.Busy = []booking.Interval{coverage}
	} else if !p.busy.Start.IsZero() && p.busy.Start.Before(coverage.End) && coverage.Start.Before(p.busy.End) {
		result.Busy = []booking.Interval{p.busy}
	}
	return result, nil
}

func TestPrivateIntroductionCalendarRechecksAppointmentBuffers(t *testing.T) {
	for _, position := range []struct {
		name       string
		start, end time.Duration
	}{
		{"before", -10 * time.Minute, -5 * time.Minute},
		{"after", 35 * time.Minute, 40 * time.Minute},
	} {
		t.Run(position.name, func(t *testing.T) {
			b := newBrowserFixture(t)
			reservation, _ := confirmedCalendarIntroduction(t, b.pool)
			start, policy := appointmentHoldFixture(t)
			buffer := 15 * time.Minute
			policy.policy.BufferBefore, policy.policy.BufferAfter = &buffer, &buffer
			policy.calendarBinding = fixtureCalendarDestination
			b.svc.introBooking = &policy
			b.svc.introCalendar = &introductionCalendarFixture{
				available: true,
				busy:      booking.Interval{Start: start.Add(position.start), End: start.Add(position.end)},
				calendarCreationFixture: calendarCreationFixture{
					create: func(context.Context, caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
						return caldav.OwnedEventObservation{Exists: true, ETag: `"fictional-version"`}, nil
					},
				},
			}
			setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history"}, []any{true, true})
			if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); err != nil {
				t.Fatal("calendar reconciliation failed", err)
			}
			var conflict, attempted bool
			if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_appointment_calendar_observations WHERE reservation_id=$1 AND outcome='conflict'),
 EXISTS (SELECT 1 FROM portal_appointment_calendar_attempts WHERE reservation_id=$1)`, reservation).Scan(&conflict, &attempted); err != nil || !conflict || attempted {
				t.Fatalf("buffered conflict = %t, provider attempt = %t, error %v", conflict, attempted, err)
			}
		})
	}
}

func TestIntroductionCalendarReportsNewConflictBeforeWriting(t *testing.T) {
	pool := fixtureDB(t)
	reservation, _ := confirmedCalendarIntroduction(t, pool)
	provider := &introductionCalendarFixture{available: true, occupied: true, calendarCreationFixture: calendarCreationFixture{
		create: func(context.Context, caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
			t.Error("the calendar already had a busy event for this slot")
			return caldav.OwnedEventObservation{}, booking.ErrUnavailable
		},
	}}
	if err := reconcileAppointmentCalendar(t.Context(), pool, reservation, provider, nil); err != nil {
		t.Fatal("the new conflict was not recorded", err)
	}
	var conflict, attempted bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_appointment_calendar_observations WHERE reservation_id=$1 AND outcome='conflict'),
 EXISTS (SELECT 1 FROM portal_appointment_calendar_attempts WHERE reservation_id=$1)`, reservation).Scan(&conflict, &attempted); err != nil || !conflict || attempted {
		t.Fatalf("expected a conflict before any attempt: conflict %t, attempted %t, error %v", conflict, attempted, err)
	}
}

func TestIntroductionCalendarWorkerRecoversAfterAvailabilityOutage(t *testing.T) {
	b, start, policy := introductionBrowserFixture(t)
	form := firstIntroductionForm(t, b, start)
	if status, _, _ := b.request(http.MethodPost, introductionPickerPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("booking returned %d", status)
	}
	writes := 0
	provider := &introductionCalendarFixture{calendarCreationFixture: calendarCreationFixture{
		create: func(_ context.Context, event caldav.OwnedEvent) (caldav.OwnedEventObservation, error) {
			writes++
			if !event.Slot.Start.Equal(start) || event.Slot.End.Sub(start) != 30*time.Minute || event.CalendarBinding != policy.calendarBinding {
				t.Error("the worker wrote outside the selected booking")
			}
			return caldav.OwnedEventObservation{Exists: true, ETag: `"fictional-version"`}, nil
		},
	}}
	b.svc.introCalendar = provider
	if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); !errors.Is(err, booking.ErrUnavailable) {
		t.Fatal("the unavailable calendar was not detected", err)
	}
	var attempts int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_appointment_calendar_attempts`).Scan(&attempts); err != nil || attempts != 0 || writes != 0 {
		t.Fatalf("calendar outage used the first write attempt: attempts %d, writes %d, error %v", attempts, writes, err)
	}
	provider.available = true
	for range 2 {
		if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); err != nil {
			t.Fatal("the calendar write did not recover", err)
		}
	}
	status, body, _ := b.request(http.MethodGet, "/portal/appointments?lang=en", nil, "")
	if writes != 1 || status != http.StatusOK || strings.Contains(body, "Calendar confirmation pending") {
		t.Fatalf("the customer still sees a pending booking or writes were repeated: %d writes, status %d", writes, status)
	}
}

func TestIntroductionCalendarChecksPrivateAvailabilityBeforeWriting(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	stalwart := newInMemoryIntroductionCalendar()
	personal := newInMemoryIntroductionCalendar()
	shared := newInMemoryIntroductionCalendar()
	availability := booking.CombineBusy(stalwart, personal, shared)
	b.svc.introBooking.provider = availability
	b.svc.introCalendar = introductionCalendar{appointmentCalendarProvider: stalwart, BusyProvider: availability}

	form := firstIntroductionForm(t, b, start)
	shared.busy = booking.Interval{Start: start, End: start.Add(30 * time.Minute)}
	path := introductionPickerPath + "?lang=en&date=" + start.Format(time.DateOnly)
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusOK || strings.Contains(body, `value="`+form.Get("start")+`"`) {
		t.Fatalf("the booking page offered the occupied time, status %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, introductionPickerPath, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the occupied slot returned %d, want conflict", status)
	}

	shared.busy = booking.Interval{}
	form = firstIntroductionForm(t, b, start)
	if status, _, _ := b.request(http.MethodPost, introductionPickerPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the available slot returned %d", status)
	}

	personal.available = false
	if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); !errors.Is(err, booking.ErrUnavailable) {
		t.Fatal("a calendar outage did not block the calendar write", err)
	}
	personal.available = true
	personal.busy = booking.Interval{Start: start, End: start.Add(30 * time.Minute)}
	if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); err != nil {
		t.Fatal("the new personal conflict was not recorded", err)
	}
	var conflicts, attempts int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_appointment_calendar_observations WHERE outcome='conflict'),
 (SELECT count(*) FROM portal_appointment_calendar_attempts)`).Scan(&conflicts, &attempts); err != nil || conflicts != 1 || attempts != 0 {
		t.Fatalf("private calendar conflict = %d, attempts = %d, error %v", conflicts, attempts, err)
	}
}
