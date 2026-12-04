package identity

import (
	"context"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
)

func parseIntroductionBooking(r *http.Request) (string, booking.Interval, bool) {
	reservation, valid := appointmentFormReservation(r, "start")
	if !valid {
		return "", booking.Interval{}, false
	}
	raw := r.PostForm.Get("start")
	start, err := time.Parse(time.RFC3339, raw)
	if err != nil || start.UTC().Format(time.RFC3339) != raw || start.Second() != 0 {
		return "", booking.Interval{}, false
	}
	return reservation, booking.Interval{Start: start, End: start.Add(introductionDuration)}, true
}

func (b *browser) bookIntroduction(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	s := b.foundation
	ctx, release, snapshot, current := b.captureWorkResponse(r)
	defer release()
	if !current {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	if !s.appointmentBookingReady(ctx) {
		http.NotFound(w, r)
		return
	}
	reservation, slot, valid := parseIntroductionBooking(r)
	if !valid {
		b.render(w, r, http.StatusBadRequest, "appointment-booking-error", "", "")
		return
	}
	b.writeAppointmentChangeResult(w, r, "appointment-booking-error", b.recordIntroductoryBooking(ctx, snapshot, reservation, slot))
}

func (b *browser) recordIntroductoryBooking(ctx context.Context, snapshot durableResponseSnapshot, reservation string, slot booking.Interval) error {
	s := b.foundation
	original := snapshot.original
	p := original.principal
	client, role, err := s.membership(ctx, p)
	if err != nil || role != "client" || p.membershipIncarnation == "" {
		return ErrDenied
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	if _, err := lockAppointmentCalendarTx(ctx, tx); err != nil {
		return err
	}
	if err := s.requireAppointmentWriteMember(ctx, tx, p, client); err != nil {
		return err
	}
	check := func(ctx context.Context, tx pgx.Tx, client string) error {
		if !b.durableSnapshotAllowed(ctx, snapshot, client, "client", tx) {
			return ErrDenied
		}
		return nil
	}
	if err := check(ctx, tx, client); err != nil {
		return err
	}
	prior, err := readLatestAppointmentHold(ctx, tx, reservation, client)
	if err != nil {
		return err
	}
	if prior.IntroductionConfirmed {
		if !prior.Slot.Start.Equal(slot.Start) || prior.IntroductionCancelled {
			return errProposalConflict
		}
	} else {
		hold, err := s.introBooking.append(ctx, tx, reservation, client, 0, slot, appointmentQuoteRef{})
		if err != nil {
			return err
		}
		if _, err := s.introBooking.confirmIntroduction(ctx, tx, reservation, client, hold.Revision); err != nil {
			return err
		}
	}
	if s.previewAuthority != nil {
		// In the isolated preview, the fictional calendar and the reservation
		// commit together. The destination binding is the one set at startup.
		if _, err := tx.Exec(ctx, `INSERT INTO portal_appointment_calendar_observations(reservation_id,outcome,provider_tag)
 SELECT reservation_id,'created','"preview"' FROM portal_appointment_calendar_intents
 WHERE reservation_id=$1 AND calendar_binding=$2 ON CONFLICT (reservation_id) DO NOTHING`,
			reservation, s.introBooking.calendarBinding); err != nil {
			return errTriageStorage
		}
	}
	return s.finishWorkResponse(ctx, p, tx, s.appointmentBookingReady, original.deadline, client, check)
}
