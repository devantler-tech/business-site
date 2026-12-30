package identity

// cspell:words opsagt stoppet stopper fortrudt annulleret

import (
	"strings"
	"time"
)

const addonEndedMail = "addon-ended:"

// queueLeavingMail finds what customers ended themselves. What the operator or Stripe
// ended gives no email. The month is when it stops, not proof of a payment: a card can
// fail. An end before the monthly payments began names no month.
// Pace can be ended and bought again, so its version counts the events of the order.
const queueLeavingMail = `INSERT INTO portal_operator_mails(kind,request_id,version,last_month)
 SELECT 'cancelled',request_id,0,NULL::date FROM portal_request_closures WHERE client_subject IS NOT NULL AND closed_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'hosting-ended',o.request_id,0,CASE WHEN e.last_month>=o.monthly_from THEN e.last_month END
 FROM ` + effectiveOrderEnds + ` e JOIN portal_orders o ON o.id=e.order_id WHERE e.source='client' AND e.recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT '` + addonEndedMail + `'||e.addon_id,o.request_id,0,CASE WHEN e.last_month>=o.monthly_from THEN e.last_month END
 FROM portal_addon_ends e JOIN portal_orders o ON o.id=e.order_id WHERE e.recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'pace-ended',o.request_id,p.version,CASE WHEN p.running AND p.last_month>=o.monthly_from THEN p.last_month END
 FROM (SELECT p.order_id,p.addon_id,p.accepted_at,(p.effective_month-interval '1 month')::date AS last_month,
   row_number() OVER (PARTITION BY p.order_id ORDER BY p.accepted_at,p.id COLLATE "C")::integer AS version,
   coalesce((SELECT e.addon_id FROM portal_pace_agreements e WHERE e.order_id=p.order_id AND e.accepted_at<p.accepted_at AND e.effective_month<p.effective_month
     AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=e.id) ORDER BY e.accepted_at DESC,e.id COLLATE "C" DESC LIMIT 1),
    (SELECT a.addon_id FROM portal_order_addons a WHERE a.order_id=p.order_id AND starts_with(a.addon_id,'pace-') LIMIT 1),'pace-none')<>'pace-none' AS running
  FROM portal_pace_agreements p) p JOIN portal_orders o ON o.id=p.order_id WHERE p.addon_id='pace-none' AND p.accepted_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'pace-withdrawn',o.request_id,w.version,NULL::date
 FROM (SELECT p.order_id,w.withdrawn_at,row_number() OVER (PARTITION BY p.order_id ORDER BY w.withdrawn_at,w.id COLLATE "C")::integer AS version
  FROM portal_pace_withdrawals w JOIN portal_pace_agreements p ON p.id=w.change_id) w JOIN portal_orders o ON o.id=w.order_id WHERE w.withdrawn_at>clock_timestamp()-interval '7 days'
 ON CONFLICT DO NOTHING`

// operatorMailText is the subject and the first lines of an email about one event.
func operatorMailText(kind string, last *time.Time) (subject, text string) {
	if addon, found := strings.CutPrefix(kind, addonEndedMail); found {
		subject, text = "En kunde har opsagt et tilvalg", "En kunde har opsagt "+(orderAddon{ID: addon}).Title("da")+"."
	} else {
		subject, text = operatorMailTexts[kind][0], operatorMailTexts[kind][1]
	}
	if last != nil {
		text += " Det stopper efter " + paceMonthLabel(*last, "da") + "."
	}
	return subject, text
}
