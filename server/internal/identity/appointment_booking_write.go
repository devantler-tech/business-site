package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
)

func parseIntroductionBooking(r *http.Request) (string, booking.Interval, bool) {
	if r.ParseForm() != nil {
		return "", booking.Interval{}, false
	}
	for field, values := range r.PostForm {
		if len(values) != 1 {
			return "", booking.Interval{}, false
		}
		switch field {
		case "csrf_token", "lang", "reservation", "start":
		default:
			return "", booking.Interval{}, false
		}
	}
	reservation := r.PostForm.Get("reservation")
	raw := r.PostForm.Get("start")
	start, err := time.Parse(time.RFC3339, raw)
	if !opaqueRequestID.MatchString(reservation) || err != nil || start.UTC().Format(time.RFC3339) != raw || start.Second() != 0 {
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
	err := b.recordIntroductoryBooking(ctx, snapshot, reservation, slot)
	switch {
	case err == nil:
		http.Redirect(w, r, b.base()+"/appointments?lang="+language(r), http.StatusSeeOther)
	case errors.Is(err, errProposalConflict):
		b.render(w, r, http.StatusConflict, "appointment-booking-error", "", "")
	case errors.Is(err, ErrDenied):
		b.render(w, r, http.StatusForbidden, "error", "", "")
	default:
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
	}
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
	if err := s.checkPreviewWrite(ctx, tx, p, client); err != nil {
		return err
	}
	member := workMember{Issuer: p.issuer, Subject: p.subject, Client: client, Role: "client", Incarnation: p.membershipIncarnation}
	if err := requireWorkViewer(ctx, tx, member); err != nil {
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
	return s.finishWorkResponse(ctx, p, tx, s.appointmentBookingReady, original.deadline, client, check)
}
