package identity

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

func TestCustomerAppointmentSlotsCombineCalendarAndDurableHolds(t *testing.T) {
	b := newBrowserFixture(t)
	start, policy := appointmentHoldFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	search := booking.Interval{Start: start, End: start.Add(2 * time.Hour)}
	busy := booking.Interval{Start: start, End: start.Add(30 * time.Minute)}
	held := booking.Interval{Start: start.Add(time.Hour), End: start.Add(90 * time.Minute)}
	reservation := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	seedAppointmentWorkspaces(t, b.pool, "synthetic-other-workspace")

	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackProposalWrite(t.Context(), tx)
	if _, err := tx.Exec(t.Context(), `INSERT INTO portal_appointment_reservations(id,client_id) VALUES($1,'synthetic-other-workspace')`, reservation); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), insertAppointmentRevision, reservation, "synthetic-other-workspace", 1, held.Start, held.End, now.Add(appointmentHoldLifetime)); err != nil {
		t.Fatal(err)
	}
	policy.provider = appointmentBusyFunc(func(_ context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
		return booking.BusySnapshot{Coverage: coverage, ObservedAt: time.Now(), Complete: true, Busy: []booking.Interval{busy}}, nil
	})
	available, _, err := policy.appointmentSlots(t.Context(), tx, "", search, introductionDuration, now)
	if err != nil || len(available) == 0 {
		t.Fatalf("no bookable slots: %v", err)
	}
	for _, unavailable := range []booking.Interval{busy, held} {
		if slices.ContainsFunc(available, func(slot booking.Interval) bool {
			return slot.Start.Before(unavailable.End) && unavailable.Start.Before(slot.End)
		}) {
			t.Fatal("calendar or another customer's hold was offered")
		}
	}
	policy.provider = appointmentBusyFunc(func(context.Context, booking.Interval) (booking.BusySnapshot, error) {
		return booking.BusySnapshot{}, errors.New("private provider failure")
	})
	if slots, _, err := policy.appointmentSlots(t.Context(), tx, "", search, introductionDuration, now); len(slots) != 0 || !errors.Is(err, booking.ErrUnavailable) {
		t.Fatal("incomplete calendar data produced bookable times")
	}
}

func TestCustomerAppointmentSlotDaysUseCopenhagenDates(t *testing.T) {
	first := time.Date(2026, 3, 29, 21, 45, 0, 0, time.UTC)
	second := first.Add(30 * time.Minute)
	week := booking.Interval{
		Start: time.Date(2026, 3, 29, 0, 0, 0, 0, copenhagen),
		End:   time.Date(2026, 4, 1, 0, 0, 0, 0, copenhagen),
	}
	days := groupAppointmentSlots(week, []booking.Interval{
		{Start: first, End: first.Add(introductionDuration)},
		{Start: second, End: second.Add(introductionDuration)},
	}, "en")
	if len(days) != 3 || days[0].Date != "2026-03-29" || days[1].Date != "2026-03-30" {
		t.Fatal("late local slots crossed the wrong date boundary")
	}
	if days[1].Slots[0].Label != "00:15" || days[1].Slots[0].Start != second.Format(time.RFC3339) {
		t.Fatal("booking input or displayed time lost the original instant")
	}
	if days[2].Date != "2026-03-31" || len(days[2].Slots) != 0 {
		t.Fatal("a day without availability was omitted or given a selectable slot")
	}
}
