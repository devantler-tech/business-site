package identity

import (
	"bytes"
	"context"
	"errors"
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
	client, snapshot, ok := b.appointmentReadAccess(w, r, http.StatusForbidden, "error")
	if !ok {
		return
	}
	page := b.data(r, "appointment-booking", "", nosurf.Token(r))
	page.ClientTasks = b.clientTasks(ctx, "appointments")
	page.ClientTasks.Current = "location"
	page.Title, page.Intro = "Book an introduction", "Choose a time for a free 30-minute call. Times are shown in Copenhagen time."
	if page.Lang == "da" {
		page.Title, page.Intro = "Book en indledende samtale", "Vælg et tidspunkt til en gratis samtale på 30 minutter. Tiderne vises i dansk tid."
	}
	config := b.foundation.introBooking
	now := time.Now().In(copenhagen)
	query := r.URL.Query()
	requestedDate := query.Get("date")
	weekDate := query.Get("week")
	if query.Has("week") && (query.Has("date") || weekDate == "") {
		http.NotFound(w, r)
		return
	}
	week, valid := introductionSearchWeek(now, requestedDate, weekDate, config.policy.HorizonDays)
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
		slots, _, err = config.appointmentSlots(ctx, tx, "", week.Available, introductionDuration, now)
		return err
	})
	if err != nil && !errors.Is(err, booking.ErrUnavailable) {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	page.AppointmentAvailabilityUnavailable = err != nil
	page.AppointmentSlotDays = groupAppointmentSlots(week.Days, slots, page.Lang)
	page.AppointmentHasSlots = err == nil && len(slots) > 0
	page.AppointmentShowWeek = requestedDate == ""
	page.AppointmentDate = week.displayDate(requestedDate, page.AppointmentSlotDays)
	var selection string
	if weekDate != "" {
		selection = "&week=" + weekDate
	} else if requestedDate != "" {
		selection = "&date=" + page.AppointmentDate
	}
	if page.AppointmentAvailabilityUnavailable {
		page.AppointmentRetryURL = b.visible("/portal/appointments/new") + "?lang=" + page.Lang + selection
	}
	page.LanguageURL += selection
	page.AppointmentFirstDate = now.Format(time.DateOnly)
	page.AppointmentLastDate = now.AddDate(0, 0, config.policy.HorizonDays-1).Format(time.DateOnly)
	page.RequestID = secret()
	if start := week.Days.Start.Format(time.DateOnly); start > page.AppointmentFirstDate {
		page.AppointmentPreviousDay = max(week.Days.Start.AddDate(0, 0, -7).Format(time.DateOnly), page.AppointmentFirstDate)
	}
	if next := week.Days.End.Format(time.DateOnly); next <= page.AppointmentLastDate {
		page.AppointmentNextDay = next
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
	if page.AppointmentAvailabilityUnavailable {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_, _ = w.Write(document.Bytes())
}

type appointmentWeek struct {
	Selected        time.Time
	Days, Available booking.Interval
}

func (week appointmentWeek) displayDate(requestedDate string, days []appointmentSlotDay) string {
	if requestedDate == "" {
		for _, day := range days {
			if len(day.Slots) > 0 {
				return day.Date
			}
		}
	}
	return week.Selected.Format(time.DateOnly)
}

func introductionSearchWeek(now time.Time, date, weekDate string, horizon int) (appointmentWeek, bool) {
	local := now.In(copenhagen)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, copenhagen)
	anchor := date
	if weekDate != "" {
		anchor = weekDate
	}
	selected := today
	if anchor != "" {
		var err error
		selected, err = time.ParseInLocation(time.DateOnly, anchor, copenhagen)
		if err != nil {
			return appointmentWeek{}, false
		}
	}
	last := today.AddDate(0, 0, horizon)
	if weekDate == "" && (selected.Before(today) || !selected.Before(last)) {
		return appointmentWeek{}, false
	}
	monday := selected.AddDate(0, 0, -((int(selected.Weekday()) + 6) % 7))
	sundayEnd := monday.AddDate(0, 0, 7)
	start, end := monday, sundayEnd
	if start.Before(today) {
		start = today
	}
	if end.After(last) {
		end = last
	}
	if !start.Before(end) {
		return appointmentWeek{}, false
	}
	// A week link can outlive its anchor date. Keep the date picker within
	// the portion of the requested week that is still bookable.
	if selected.Before(start) {
		selected = start
	} else if !selected.Before(end) {
		selected = end.AddDate(0, 0, -1)
	}
	return appointmentWeek{
		Selected:  selected,
		Days:      booking.Interval{Start: monday, End: sundayEnd},
		Available: booking.Interval{Start: start, End: end},
	}, true
}
