package identity

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) appointmentBookingReady(ctx context.Context) bool {
	if s.introBooking == nil || s.introBooking.calendarBinding == "" || !s.appointmentHistoryReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-appointment-booking", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && ctx.Err() == nil
}

func (b *browser) appointmentBookingPage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if !b.foundation.appointmentBookingReady(ctx) {
		http.NotFound(w, r)
		return
	}
	client, ok := b.appointmentClient(w, r)
	if !ok {
		return
	}
	snapshot, ok := b.captureDurableResponse(ctx, b.contactAuthority(ctx, client))
	if !ok {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	page := b.data(r, "appointment-booking", "", nosurf.Token(r))
	page.Title, page.Intro = "Book an introduction", "Choose a time for a free 30-minute call. Times are shown in Copenhagen time."
	if page.Lang == "da" {
		page.Title, page.Intro = "Book en indledende samtale", "Vælg et tidspunkt til en gratis samtale på 30 minutter. Tiderne vises i dansk tid."
	}
	config := b.foundation.introBooking
	days, valid := introductionSearchDays(time.Now(), r.URL.Query().Get("date"), config.policy.HorizonDays)
	if !valid {
		http.NotFound(w, r)
		return
	}
	var slots []booking.Interval
	var alreadyBooked bool
	err := pgx.BeginTxFunc(ctx, b.foundation.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		_, alreadyBooked, err = readIntroductionEntitlement(ctx, tx, client)
		if err != nil || alreadyBooked {
			return err
		}
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return errTriageStorage
		}
		slots, _, err = config.appointmentSlots(ctx, tx, "", days, introductionDuration, now)
		return err
	})
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	page.AppointmentSlotDays = groupAppointmentSlots(slots, page.Lang)
	page.RequestID = secret()
	if previous := days.Start.AddDate(0, 0, -7).Format(time.DateOnly); previous >= time.Now().In(copenhagen).Format(time.DateOnly) {
		page.AppointmentPreviousDay = previous
	}
	if next := days.End.Format(time.DateOnly); days.End.Equal(days.Start.AddDate(0, 0, 7)) {
		if _, ok := introductionSearchDays(time.Now(), next, config.policy.HorizonDays); ok {
			page.AppointmentNextDay = next
		}
	}
	var document bytes.Buffer
	if (!alreadyBooked && b.templates().ExecuteTemplate(&document, "portal.html", page) != nil) ||
		!b.foundation.appointmentBookingReady(ctx) ||
		!b.durableSnapshotAllowed(ctx, snapshot, client, "client", b.foundation.pool) {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	if alreadyBooked {
		http.Redirect(w, r, b.base()+"/appointments?lang="+page.Lang, http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(document.Bytes())
}

func introductionSearchDays(now time.Time, date string, horizon int) (booking.Interval, bool) {
	local := now.In(copenhagen)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, copenhagen)
	start := today
	if date != "" {
		var err error
		start, err = time.ParseInLocation(time.DateOnly, date, copenhagen)
		if err != nil {
			return booking.Interval{}, false
		}
	}
	last := today.AddDate(0, 0, horizon)
	if start.Before(today) || !start.Before(last) {
		return booking.Interval{}, false
	}
	end := start.AddDate(0, 0, 7)
	if end.After(last) {
		end = last
	}
	return booking.Interval{Start: start, End: end}, true
}
