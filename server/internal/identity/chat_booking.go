package identity

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mattermost"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) chatBookingsReady(ctx context.Context) bool {
	if !s.chatReady(ctx) || !s.appointmentHistoryReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-chat-bookings", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// Only committed appointments from the same sources as appointment history.
// No provisional holds, payment details, personal calendar data or free/busy
// intervals. Replaying a pass after a restart reads the current state again.
const chatBookingsSQL = `WITH eligible AS (` + chatWorkspaces + `), meetings AS (
 SELECT i.client_id,i.reservation_id,i.revision,false AS paid,i.confirmed_at AS since,c.cancelled_at
 FROM portal_appointment_introductions i
 LEFT JOIN portal_appointment_introduction_cancellations c USING(reservation_id)
 UNION ALL
 SELECT o.client_id,o.appointment_reservation_id,o.appointment_revision,true,r.created_at,NULL::timestamptz
 FROM portal_orders o
 JOIN portal_service_fulfillments f ON f.order_id=o.id AND f.client_id=o.client_id AND f.service_kind='appointment'
 JOIN portal_service_consumers c ON c.fulfillment_id=f.id AND c.service_kind=f.service_kind
 AND c.aggregate_id=o.appointment_reservation_id::text
 JOIN portal_appointment_reservations r ON r.id=o.appointment_reservation_id AND r.client_id=o.client_id
 WHERE $4
)
SELECT m.client_id,e.workspace_name,e.created_at,m.reservation_id,m.paid,v.starts_at,v.ends_at,
 coalesce(m.cancelled_at,o.observed_at,m.since),
 CASE WHEN m.cancelled_at IS NOT NULL THEN 'Cancelled'
 WHEN o.outcome='conflict' THEN 'Time under review'
 WHEN o.outcome='created' OR q.reservation_id IS NULL THEN 'Confirmed'
 ELSE 'Calendar confirmation pending' END
FROM meetings m JOIN eligible e ON e.id=m.client_id
JOIN portal_appointment_revisions v USING(reservation_id,client_id,revision)
LEFT JOIN portal_appointment_calendar_intents q USING(reservation_id,revision)
LEFT JOIN portal_appointment_calendar_observations o USING(reservation_id)
WHERE v.ends_at>statement_timestamp() AND ($5='' OR m.reservation_id=$5)
ORDER BY v.starts_at,m.reservation_id`

type chatBooking struct {
	Client, Label     string
	Created           time.Time
	Reservation       string
	Paid              bool
	Start, End, Since time.Time
	State             string
}

func (m chatBooking) notification() mattermost.Booking {
	kind := "Introductory call"
	if m.Paid {
		kind = "Consultation"
	}
	text := fmt.Sprintf("%s · %s · %s–%s", kind, m.State, m.Start.In(copenhagen).Format("02 Jan 2006 15:04"), m.End.In(copenhagen).Format("15:04 MST"))
	key := sha256.Sum256([]byte(m.Reservation + "\n" + m.State))
	return mattermost.Booking{Key: fmt.Sprintf("%x", key), Text: text, Since: m.Since}
}

func (s *Foundation) syncChatBookings(ctx context.Context) error {
	if !s.chatBookingsReady(ctx) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	// The session lock serializes replicas without holding a SQL transaction.
	return s.withRunLock(ctx, 0x6368617463616c, func(conn *pgx.Conn) error {
		read := func(reservation string) ([]chatBooking, error) {
			rows, err := conn.Query(ctx, chatBookingsSQL, operatorWorkspace, previewWorkspace, s.broker.issuer, s.paidAppointmentsReady(ctx), reservation)
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, pgx.RowToStructByPos[chatBooking])
		}
		batch, err := read("")
		if err != nil {
			return err
		}
		var failure error
		for _, m := range batch {
			if !s.chatBookingsReady(ctx) {
				return ErrDenied
			}
			w := mattermost.Workspace{ID: m.Client, Label: m.Label, Created: m.Created}
			allowed := func() bool {
				fresh, err := read(m.Reservation)
				return err == nil && len(fresh) == 1 && m == fresh[0] && s.chatBookingsReady(ctx)
			}
			if err := s.chat.Notify(ctx, w, m.notification(), allowed); err != nil {
				failure = err
			}
		}
		return failure
	})
}
