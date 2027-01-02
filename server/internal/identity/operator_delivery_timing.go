package identity

// cspell:words teknisk

import (
	"context"
	"fmt"
)

type monthlyDeliveryStage struct {
	Label, Typical string
	Completed      int64
}

type deliveryTimingScope struct {
	Sharing, Orders, Progress bool
}

func (b *browser) deliveryTimingScope(ctx context.Context) deliveryTimingScope {
	sharing := b.foundation.sharingReady(ctx)
	orders := sharing && b.foundation.portalOrdersReady(ctx)
	return deliveryTimingScope{Sharing: sharing, Orders: orders, Progress: orders && b.foundation.projectProgressReady(ctx)}
}

func (b *browser) readMonthlyDeliveryTiming(ctx context.Context, page *managementPage) error {
	bound := humanOperatorAuthority(ctx)
	if bound == nil {
		return ErrDenied
	}
	scope := b.deliveryTimingScope(ctx)
	if scope == (deliveryTimingScope{}) {
		return nil
	}
	// The Customers action still rechecks the exact original durable session.
	// Extend that check for this response to cover any timing it has collected.
	current := bound.current
	bound.current = func(ctx context.Context, query privateResponseQuery) bool {
		return b.deliveryTimingScope(ctx) == scope && current(ctx, query)
	}
	p := bound.principal
	rows, err := b.foundation.pool.Query(ctx, deliveryTimingTotals, page.PaceUsage.Month, page.Detail.ID,
		p.issuer, p.subject, p.membershipIncarnation, scope.Sharing, scope.Orders, scope.Progress)
	if err != nil {
		return fmt.Errorf("read workspace delivery timing: %w", err)
	}
	defer rows.Close()

	labels := [][2]string{
		{"Request to first shared offer", "Fra forespørgsel til første delte tilbud"},
		{"Shared offer to order", "Fra delt tilbud til bestilling"},
		{"Order to work start", "Fra bestilling til opstart"},
		{"Work start to ready for review", "Fra opstart til klar til gennemgang"},
		{"Ready for review to verified handoff", "Fra klar til gennemgang til bekræftet levering"},
		{"Wait for customer input", "Ventetid på svar fra kunden"},
		{"Wait for operator action", "Ventetid hos os"},
		{"Wait on a technical hold", "Ventetid ved teknisk stop"},
	}
	language := 0
	if page.Lang == "da" {
		language = 1
	}
	for rows.Next() {
		var index int
		var minutes int64
		var stage monthlyDeliveryStage
		if err := rows.Scan(&index, &stage.Completed, &minutes); err != nil {
			return err
		}
		stage.Label = labels[index-1][language]
		if stage.Completed > 0 {
			stage.Typical = formatTurnaroundMinutes(minutes, page.Lang)
			page.HasDeliveryTiming = true
		}
		page.DeliveryTiming = append(page.DeliveryTiming, stage)
	}
	return rows.Err()
}

// An input wait ends when the customer answers that revision or the status
// changes, whichever comes first.
const recordedCustomerWaits = `(
 SELECT history.starts_at,finish.ends_at
 FROM (
  SELECT revision,stage,recorded_at AS starts_at,
         lead(recorded_at) OVER (ORDER BY revision) AS next_status_at
  FROM portal_project_progress
  WHERE (request_id,client_id)=(o.request_id,o.client_id)
 ) history
 LEFT JOIN portal_project_progress_answers answer
  ON (answer.request_id,answer.client_id,answer.revision)=(o.request_id,o.client_id,history.revision)
  AND answer.outcome='answer' AND isfinite(answer.received_at) AND answer.received_at>=history.starts_at
 CROSS JOIN LATERAL (
  SELECT least(answer.received_at,CASE
   WHEN isfinite(history.next_status_at) AND history.next_status_at>=history.starts_at
   THEN history.next_status_at END) AS ends_at
 ) finish
 WHERE history.stage='awaiting-input' AND isfinite(history.starts_at)
  AND history.starts_at>=o.placed_at AND finish.ends_at IS NOT NULL
)`

// An interval belongs to the Copenhagen month in which its end was recorded.
// The joins preserve the exact ordered offer and first-authorized work start
// used on request detail. A closeout with no matching review contributes no
// review or handoff interval.
const deliveryTimingTotals = `WITH month_start AS (
 SELECT ($1::text||'-01')::date AS starts
 ), period AS (
 SELECT starts::timestamp AT TIME ZONE 'Europe/Copenhagen' AS starts_at,
        least((starts + interval '1 month') AT TIME ZONE 'Europe/Copenhagen',statement_timestamp()) AS cutoff
 FROM month_start
 ), viewer AS (
 SELECT issuer,subject,incarnation FROM portal_memberships
 WHERE (issuer,subject,incarnation)=($3,$4,$5::uuid) AND role='operator' AND NOT revoked
 ), placed AS MATERIALIZED (
 SELECT o.id,o.request_id,o.client_id,o.acceptance_id,o.placed_at
 FROM portal_orders o CROSS JOIN period m CROSS JOIN viewer
 WHERE ($7 OR $8) AND o.client_id=$2 AND o.placed_at < m.cutoff
 ), progress AS MATERIALIZED (
 SELECT o.placed_at,h.verified_at,
  public.portal_order_work_start(o.id,o.request_id,o.client_id,v.issuer,v.subject,v.incarnation) AS started_at,
  public.portal_project_handoff_ready_at(o.request_id,o.client_id,h.finished_event,v.issuer,v.subject,v.incarnation) AS ready_at
 FROM placed o CROSS JOIN viewer v
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(o.request_id,o.client_id)
 WHERE $8
 ), milestones(stage,starts_at,ends_at) AS (
 SELECT 1,r.submitted_at,s.recorded_at
 FROM portal_requests r CROSS JOIN viewer CROSS JOIN period m
 CROSS JOIN LATERAL (
   SELECT recorded_at FROM portal_proposal_visibility
   WHERE (request_id,client_id)=(r.id,r.client_id) AND action='share'
   ORDER BY event LIMIT 1
 ) s
 WHERE $6 AND r.client_id=$2 AND r.submitted_at<m.cutoff
 UNION ALL
 SELECT 2,s.recorded_at,o.placed_at FROM placed o
 JOIN portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
 JOIN portal_proposal_visibility s ON (s.request_id,s.client_id,s.event,s.proposal_version)=
    (a.request_id,a.client_id,a.visibility_event,a.proposal_version) AND s.action='share'
 WHERE $7 AND a.recorded_at BETWEEN s.recorded_at AND o.placed_at
 UNION ALL
 SELECT 3,placed_at,started_at FROM progress
 UNION ALL
 SELECT 4,started_at,ready_at FROM progress
 UNION ALL
 SELECT 5,ready_at,verified_at FROM progress
 UNION ALL
 SELECT 6,w.starts_at,w.ends_at FROM placed o CROSS JOIN LATERAL ` + recordedCustomerWaits + ` w WHERE $8
 ), samples AS (
 SELECT m.stage,extract(epoch FROM m.ends_at-m.starts_at)::double precision/60 AS minutes
 FROM milestones m CROSS JOIN period p
 WHERE isfinite(m.starts_at) AND m.ends_at>=m.starts_at AND m.ends_at>=p.starts_at AND m.ends_at<p.cutoff
 )
 SELECT s.stage,count(sample.stage),
        coalesce(floor(percentile_cont(0.5) WITHIN GROUP (ORDER BY sample.minutes))::bigint,0)
 FROM (VALUES (1,$6::boolean),(2,$7::boolean),(3,$8::boolean),(4,$8::boolean),(5,$8::boolean),(6,$8::boolean)) s(stage,enabled)
 CROSS JOIN viewer
 LEFT JOIN samples sample ON sample.stage=s.stage
 WHERE s.enabled
 GROUP BY s.stage
 HAVING s.stage<>6 OR count(sample.stage)>0
 UNION ALL
 SELECT 7,w.completed,w.typical_minutes
 FROM period p CROSS JOIN viewer v
 CROSS JOIN LATERAL public.portal_operator_wait_timing($2,p.starts_at,p.cutoff,v.issuer,v.subject,v.incarnation) w
 WHERE $8
 UNION ALL
 SELECT 8,h.completed,h.typical_minutes
 FROM period p CROSS JOIN viewer v
 CROSS JOIN LATERAL public.portal_technical_hold_timing($2,p.starts_at,p.cutoff,v.issuer,v.subject,v.incarnation) h
 WHERE $8
 ORDER BY stage`
