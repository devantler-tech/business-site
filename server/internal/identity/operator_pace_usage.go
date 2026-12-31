package identity

import (
	"context"
	"fmt"
	"math/big"
	"net/url"
	"strconv"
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
	if err := b.foundation.pool.QueryRow(ctx, paceUsageTotals(b.foundation.deliveryReady(ctx)), month, workspace, 100+vatPercent).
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
	minor, err := strconv.ParseInt(strings.Replace(amount.FloatString(2), ".", "", 1), 10, 64)
	if err != nil {
		return amount.FloatString(2) + " DKK"
	}
	return dkkMinor(lang, minor)
}

// Count Pace only when the settled charge matches the agreement for that
// billing period. The difference from the bill without Pace is the agreed
// Pace price, including any change from the original order. A reverse charge order is
// stored without VAT, so its price is raised to compare with the others.
func paceUsageTotals(delivery bool) string {
	return `WITH billing_month AS (SELECT ($1::text||'-01')::date AS starts),
 eligible AS (
 SELECT c.order_id, pricing.addon_id,
   (c.gross_minor - base.gross_minor) * CASE o.vat_treatment WHEN 'eu-reverse' THEN $3 ELSE 100 END / 100 AS pace
 FROM portal_order_charges c
 JOIN portal_orders o ON o.id=c.order_id
 CROSS JOIN billing_month m
 CROSS JOIN LATERAL public.portal_pace_pricing(o.id,c.period,c.settled_at) pricing
 CROSS JOIN LATERAL (
   SELECT o.monthly_minor - COALESCE(sum(a.unit_minor * a.quantity),0) AS gross_minor
   FROM portal_order_addons a
   LEFT JOIN portal_addon_ends e ON (e.order_id,e.addon_id)=(a.order_id,a.addon_id)
   WHERE a.order_id=o.id AND a.kind='monthly'
     AND (a.addon_id IN ('pace-fast','pace-medium','pace-slow') OR e.last_month < m.starts)
 ) base
 WHERE o.client_id=$2 AND o.collection IN ('invoice','card')
   AND c.period=$1 AND c.state='settled' AND o.monthly_from <= m.starts
   AND c.settled_at<=statement_timestamp() AND nullif(btrim(c.provider_ref),'') IS NOT NULL
   AND pricing.addon_id IS NOT NULL AND c.gross_minor=pricing.gross_minor
   AND c.gross_minor>base.gross_minor AND CASE o.vat_treatment WHEN 'eu-reverse' THEN c.vat_minor=0 ELSE c.gross_minor*100=c.net_minor*$3 END
   AND NOT EXISTS (SELECT 1 FROM portal_charge_reversals r WHERE (r.order_id,r.period)=(c.order_id,c.period))
 ), feature_period AS (
 SELECT starts::timestamp AT TIME ZONE 'Europe/Copenhagen' AS starts_at,
   least((starts + interval '1 month') AT TIME ZONE 'Europe/Copenhagen',statement_timestamp()) AS cutoff
 FROM billing_month
 ), feature_activity AS (
 SELECT count(*) FILTER (WHERE c.finished AND c.closed_at >= p.starts_at) AS finished,
   count(*) FILTER (WHERE c.request_id IS NULL) AS outstanding
 FROM portal_requests q CROSS JOIN feature_period p
 LEFT JOIN LATERAL ` + requestClosures(delivery, true) + ` c ON (c.request_id,c.client_id)=(q.id,q.client_id) AND c.closed_at < p.cutoff
 WHERE q.client_id=$2 AND q.project_order_id IS NOT NULL AND q.submitted_at < p.cutoff AND NOT ` + suggestionFeature + `
 )
 SELECT COALESCE((SELECT worked FROM public.portal_work_time($1) WHERE client_id=$2 AND class='pace'),0),
  COALESCE((SELECT sum(pace) FROM eligible),0),
  COALESCE((SELECT sum(t.worked) FROM public.portal_pace_funded_time($2,$1) t
    JOIN eligible e ON e.order_id=t.payment_order AND t.pace_addon=e.addon_id),0),
  activity.finished, activity.outstanding,
  ARRAY(SELECT DISTINCT addon_id FROM eligible ORDER BY addon_id)
 FROM feature_activity activity`
}
