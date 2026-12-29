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
