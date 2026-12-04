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
}

func (p *introductionCalendarFixture) Busy(_ context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
	if !p.available {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	result := booking.BusySnapshot{Coverage: coverage, ObservedAt: time.Now(), Complete: true}
	if p.occupied {
		result.Busy = []booking.Interval{coverage}
	}
	return result, nil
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
	if err := reconcileAppointmentCalendar(t.Context(), pool, reservation, provider); err != nil {
		t.Fatal("the new conflict was not recorded", err)
	}
	var conflict, attempted bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_appointment_calendar_observations WHERE reservation_id=$1 AND outcome='conflict'),
 EXISTS (SELECT 1 FROM portal_appointment_calendar_attempts WHERE reservation_id=$1)`, reservation).Scan(&conflict, &attempted); err != nil || !conflict || attempted {
		t.Fatalf("expected a conflict before any attempt: conflict %t, attempted %t, error %v", conflict, attempted, err)
	}
}

func TestIntroductionCalendarWorkerRecoversAfterAvailabilityOutage(t *testing.T) {
	b := newBrowserFixture(t)
	start, policy := appointmentHoldFixture(t)
	policy.calendarBinding = strings.Repeat("a", 64)
	b.svc.introBooking = &policy
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-booking"}, []any{true, true, true})
	b.as("booking-client")
	b.finish(b.startInvited("booking-client", "booking-workspace", "client"))
	seedAppointmentWorkspaces(t, b.pool, "booking-workspace")
	const path = "/portal/appointments/new"
	status, body, _ := b.request(http.MethodGet, path+"?lang=en&date="+start.Format(time.DateOnly), nil, "")
	if status != http.StatusOK {
		t.Fatalf("picker returned %d", status)
	}
	form := workNativeForm(t, body, "appointments/new")
	form.Set("start", start.UTC().Format(time.RFC3339))
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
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
	status, body, _ = b.request(http.MethodGet, "/portal/appointments?lang=en", nil, "")
	if writes != 1 || status != http.StatusOK || strings.Contains(body, "Calendar confirmation pending") {
		t.Fatalf("the customer still sees a pending booking or writes were repeated: %d writes, status %d", writes, status)
	}
}
