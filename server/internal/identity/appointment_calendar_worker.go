package identity

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
	"github.com/jackc/pgx/v5"
)

const introductionCalendarRunLock int64 = 0x6170707463616c
const introductionCalendarBatch = 8

// LinkIntroductionCalendar binds only the portal's free introductory booking
// and its durable calendar queue. Call before starting the portal handlers.
func (s *Foundation) LinkIntroductionCalendar(ctx context.Context, policy booking.Policy, provider *caldav.Client, availability booking.BusyProvider) error {
	if s == nil || s.introBooking != nil || provider == nil || availability == nil || policy.Validate() != nil {
		return booking.ErrUnavailable
	}
	binding, err := provider.OwnedCalendarBinding(ctx)
	if err != nil {
		return booking.ErrUnavailable
	}
	s.introBooking = &appointmentHoldPolicy{policy: policy, provider: availability, calendarBinding: binding}
	s.introCalendar = introductionCalendar{appointmentCalendarProvider: provider, BusyProvider: availability}
	return nil
}

type introductionCalendar struct {
	appointmentCalendarProvider
	booking.BusyProvider
}

// RunIntroductionCalendar reconciles committed introductory appointments even
// when the operator has closed selection of new appointments.
func (s *Foundation) RunIntroductionCalendar(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var after string
	for ctx.Err() == nil {
		pass, cancel := context.WithTimeout(ctx, 30*time.Second)
		next, err := s.syncIntroductionCalendar(pass, after)
		after = next
		if err != nil && ctx.Err() == nil {
			log.Print("portal: introductory calendar reconciliation is incomplete")
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Foundation) syncIntroductionCalendar(ctx context.Context, after string) (string, error) {
	if s.introBooking == nil || s.introCalendar == nil || !s.appointmentHistoryReady(ctx) {
		return after, nil
	}
	next := after
	err := s.withRunLock(ctx, introductionCalendarRunLock, func(conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, `SELECT i.reservation_id
 FROM portal_appointment_introductions i
 JOIN portal_appointment_calendar_intents q USING(reservation_id,revision)
 JOIN portal_appointment_revisions slot USING(reservation_id,revision)
 LEFT JOIN portal_appointment_introduction_cancellations c USING(reservation_id)
 LEFT JOIN portal_appointment_calendar_observations o USING(reservation_id)
 LEFT JOIN portal_appointment_calendar_attempts a USING(reservation_id)
 LEFT JOIN portal_appointment_calendar_removals d USING(reservation_id)
 WHERE q.calendar_binding=$1 AND ($2::text='' OR i.reservation_id>$2)
  AND ((c.reservation_id IS NULL AND o.reservation_id IS NULL AND slot.starts_at>statement_timestamp())
   OR (c.reservation_id IS NOT NULL AND d.reservation_id IS NULL
    AND (o.outcome='created' OR (o.reservation_id IS NULL AND a.reservation_id IS NOT NULL))))
 ORDER BY i.reservation_id LIMIT $3`, s.introBooking.calendarBinding, after, introductionCalendarBatch)
		if err != nil {
			return errTriageStorage
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return errTriageStorage
		}
		var failures error
		for _, id := range ids {
			if !s.appointmentHistoryReady(ctx) {
				return failures
			}
			next = id
			failures = errors.Join(failures, reconcileAppointmentCalendar(ctx, s.pool, id, s.introCalendar, &s.introBooking.policy))
		}
		if len(ids) < introductionCalendarBatch {
			next = ""
		}
		return failures
	})
	return next, err
}
