package identity

import "testing"

func TestAppointmentWorkerFindsConfirmedPaidConsultation(t *testing.T) {
	b, reservation, _ := confirmedCalendarConsultation(t)
	_, policy := appointmentHoldFixture(t)
	policy.calendarBinding = fixtureCalendarDestination
	b.svc.introBooking = &policy
	b.svc.introCalendar = newInMemoryIntroductionCalendar()
	flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-appointment-history", "portal-paid-appointments")
	for _, enabled := range []bool{false, true, true} {
		setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true, enabled})
		if _, err := b.svc.syncIntroductionCalendar(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		var created bool
		err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_appointment_calendar_observations
 WHERE reservation_id=$1 AND outcome='created')`, reservation).Scan(&created)
		if err != nil || created != enabled {
			t.Fatalf("paid appointments enabled %t, calendar confirmation %t: %v", enabled, created, err)
		}
	}
}
