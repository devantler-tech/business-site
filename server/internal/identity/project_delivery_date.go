package identity

import "time"

// agreedDeliveryDate is the last day of the delivery window in the ordered offer. The
// window counts calendar days in Denmark from the day the customer ordered.
const agreedDeliveryDate = `(SELECT (o.placed_at AT TIME ZONE 'Europe/Copenhagen')::date+offer.delivery_days
 FROM portal_orders o
 JOIN portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
 JOIN portal_proposals offer ON (offer.request_id,offer.client_id,offer.version)=(a.request_id,a.client_id,a.proposal_version)
 WHERE (o.request_id,o.client_id)=($1,$2))`

// DeliverBy is the agreed delivery date while the project is still being delivered.
func (p projectProgressPage) DeliverBy(lang string) string {
	if !p.open || p.deliverBy == nil {
		return ""
	}
	return longDate(*p.deliverBy, lang)
}

// DeliveryLate is true from the day after the agreed delivery date.
func (p projectProgressPage) DeliveryLate() bool {
	return p.open && p.deliverBy != nil &&
		p.deliverBy.Format(time.DateOnly) < time.Now().In(copenhagen).Format(time.DateOnly)
}

func longDate(day time.Time, lang string) string {
	if lang == "da" {
		return day.Format("2. ") + paceMonthLabel(day, lang)
	}
	return day.Format("2 January 2006")
}

// lateDeliveries finds the projects whose agreed date is at most three days away or has
// passed, however long ago. The customer gets nothing: only the operator knows when the
// project will be ready.
const lateDeliveries = `SELECT CASE WHEN due<today THEN 'delivery-late' ELSE 'delivery-near' END,request_id,0
 FROM (SELECT o.request_id,(o.placed_at AT TIME ZONE 'Europe/Copenhagen')::date+offer.delivery_days AS due,
   (clock_timestamp() AT TIME ZONE 'Europe/Copenhagen')::date AS today
  FROM ` + weeklyOrders + `
  JOIN portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
  JOIN portal_proposals offer ON (offer.request_id,offer.client_id,offer.version)=(a.request_id,a.client_id,a.proposal_version)
  WHERE NOT EXISTS (SELECT 1 FROM portal_project_handoffs h WHERE (h.request_id,h.client_id)=(o.request_id,o.client_id))
   AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(o.request_id,o.client_id))
   AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives a WHERE a.request_id=o.request_id)
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
   AND NOT EXISTS (SELECT 1 FROM portal_order_completions c WHERE c.order_id=o.id)
   AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings x WHERE x.workspace_id=o.client_id AND x.closed_at IS NOT NULL)) open_orders
 WHERE due<=today+3`

// queueDeliveryMail queues one email when the date comes close and one when it has passed.
const queueDeliveryMail = `INSERT INTO portal_operator_mails(kind,request_id,version)
 ` + lateDeliveries + `
 ON CONFLICT DO NOTHING`
