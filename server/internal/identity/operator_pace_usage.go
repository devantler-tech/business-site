package identity

import (
	"context"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

type paceUsageSummary struct {
	Month, Worked, Paid, FundedTime, PerHour string
	FeaturesFinished, OpenFeatures           int64
	ShowActivity, CurrentMonth               bool
}

func (b *browser) readPaceUsage(ctx context.Context, page *managementPage, months []string) error {
	if !page.Detail.Manageable || len(months) > 1 {
		return errOperatorInput
	}
	currentMonth := monthPeriod(time.Now().In(copenhagen))
	month := currentMonth
	if len(months) == 1 {
		selected, err := time.Parse("2006-01", months[0])
		if err != nil || selected.Year() == 0 || monthPeriod(selected) != months[0] {
			return errOperatorInput
		}
		month = months[0]
	}
	workspace := page.Detail.ID
	setOperatorTarget(ctx, workspace)
	var micros, gross, fundedMicros int64
	var paceIDs []string
	usage := &page.PaceUsage
	if err := b.foundation.pool.QueryRow(ctx, paceUsageTotals, month, workspace, 100+vatPercent).
		Scan(&micros, &gross, &fundedMicros, &usage.FeaturesFinished, &usage.OpenFeatures, &paceIDs); err != nil {
		return fmt.Errorf("read workspace Pace usage: %w", err)
	}
	page.Title, page.Intro = "Pace usage", page.Detail.Name
	unit := "h"
	if page.Lang == "da" {
		page.Title, unit = "Pace-forbrug", "t"
	}
	usage.Month = month
	page.LanguageURL += "&workspace=" + url.QueryEscape(workspace) + "&view=pace-usage&month=" + month
	usage.ShowActivity = month <= currentMonth
	usage.CurrentMonth = month == currentMonth
	usage.Worked = paceUsageTime(micros, unit)
	if gross > 0 {
		net, _, ok := splitVAT(gross)
		if !ok {
			return errTriageStorage
		}
		paid := new(big.Rat).SetFrac64(net, 100)
		names := make([]string, len(paceIDs))
		for i, id := range paceIDs {
			names[i] = (orderAddon{ID: id}).Title(page.Lang)
		}
		usage.Paid = strings.Join(names, ", ") + " · " + paceAmount(paid, page.Lang)
		if fundedMicros > 0 {
			usage.FundedTime = paceUsageTime(fundedMicros, unit)
			rate := new(big.Rat).SetFrac64(time.Hour.Microseconds(), fundedMicros)
			usage.PerHour = paceAmount(rate.Mul(rate, paid), page.Lang)
		}
	}
	return b.readMonthlyDeliveryTiming(ctx, page)
}

func paceUsageTime(micros int64, unit string) string {
	minutes := micros / time.Minute.Microseconds()
	switch {
	case micros <= 0:
		return ""
	case minutes == 0:
		return "<1 min"
	case minutes < 60:
		return fmt.Sprintf("%d min", minutes)
	case minutes%60 == 0:
		return fmt.Sprintf("%d %s", minutes/60, unit)
	default:
		return fmt.Sprintf("%d %s %d min", minutes/60, unit, minutes%60)
	}
}

func paceAmount(amount *big.Rat, lang string) string {
	formatted := strings.TrimSuffix(amount.FloatString(2), ".00")
	if lang == "da" {
		formatted = strings.Replace(formatted, ".", ",", 1)
	}
	return formatted + " DKK"
}

// Count Pace only within a settled charge that matches the whole accepted
// monthly price, after add-ons ended before that period are removed. A closure
// records either the operator marking a request finished or the client cancelling it.
const paceUsageTotals = `WITH billing_month AS (SELECT ($1::text||'-01')::date AS starts),
 priced AS (
 SELECT c.order_id, c.gross_minor, c.net_minor, o.monthly_minor,
   sum(a.unit_minor * a.quantity) FILTER (WHERE e.last_month < m.starts) AS ended,
   sum(a.unit_minor) FILTER (WHERE option.pace) AS pace,
   array_agg(a.addon_id) FILTER (WHERE option.pace) AS pace_addons
 FROM portal_order_charges c
 JOIN portal_orders o ON o.id=c.order_id
 JOIN portal_order_addons a ON a.order_id=o.id AND a.kind='monthly'
 LEFT JOIN portal_addon_ends e ON (e.order_id,e.addon_id)=(a.order_id,a.addon_id)
 CROSS JOIN billing_month m
 CROSS JOIN LATERAL (SELECT a.quantity=1 AND a.addon_id IN ('pace-fast','pace-medium','pace-slow')
   AND (e.last_month IS NULL OR e.last_month >= m.starts) AS pace) option
 WHERE o.client_id=$2 AND o.collection IN ('invoice','card')
   AND c.period=$1 AND c.state='settled' AND o.monthly_from <= m.starts
   AND c.settled_at<=statement_timestamp() AND nullif(btrim(c.provider_ref),'') IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM portal_charge_reversals r WHERE (r.order_id,r.period)=(c.order_id,c.period))
 GROUP BY c.order_id,c.period,c.gross_minor,c.net_minor,o.monthly_minor
 ), eligible AS (
 SELECT order_id,pace,pace_addons FROM priced
 WHERE pace>0 AND gross_minor=monthly_minor-COALESCE(ended,0) AND gross_minor*100=net_minor*$3
 ), feature_period AS (
 SELECT starts::timestamp AT TIME ZONE 'Europe/Copenhagen' AS starts_at,
   least((starts + interval '1 month') AT TIME ZONE 'Europe/Copenhagen',statement_timestamp()) AS cutoff
 FROM billing_month
 ), feature_activity AS (
 SELECT count(*) FILTER (WHERE c.operator_subject IS NOT NULL AND c.closed_at >= p.starts_at) AS finished,
   count(*) FILTER (WHERE c.request_id IS NULL) AS outstanding
 FROM portal_requests r CROSS JOIN feature_period p
 LEFT JOIN portal_request_closures c ON (c.request_id,c.client_id)=(r.id,r.client_id) AND c.closed_at < p.cutoff
 WHERE r.client_id=$2 AND r.project_order_id IS NOT NULL AND r.submitted_at < p.cutoff
 )
 SELECT COALESCE((SELECT worked FROM public.portal_work_time($1) WHERE client_id=$2 AND class='pace'),0),
  COALESCE((SELECT sum(pace) FROM eligible),0),
  COALESCE((SELECT sum(t.worked) FROM public.portal_pace_funded_time($2,$1) t
    JOIN eligible e ON e.order_id=t.payment_order AND t.pace_addon=ANY(e.pace_addons)),0),
  activity.finished, activity.outstanding,
  ARRAY(SELECT DISTINCT paid.id FROM eligible e
    CROSS JOIN LATERAL unnest(e.pace_addons) AS paid(id) WHERE paid.id IS NOT NULL ORDER BY paid.id)
 FROM feature_activity activity`
