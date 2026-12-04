package identity

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"
)

type paceUsageSummary struct {
	Month, Worked, Paid, PerHour string
}

func (b *browser) readPaceUsage(ctx context.Context, page *managementPage, months []string) error {
	if !page.Detail.Manageable || len(months) > 1 {
		return errOperatorInput
	}
	month := monthPeriod(time.Now().In(copenhagen))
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
	if err := b.foundation.pool.QueryRow(ctx, paceUsageTotals, month, workspace, 100+vatPercent).Scan(&micros, &gross, &fundedMicros); err != nil {
		return fmt.Errorf("read workspace Pace usage: %w", err)
	}
	page.Title, page.Intro = "Pace usage", page.Detail.Name
	unit := "h"
	if page.Lang == "da" {
		page.Title, unit = "Pace-forbrug", "t"
	}
	page.PaceUsage.Month = month
	if gross > 0 {
		net, _, ok := splitVAT(gross)
		if !ok {
			return errTriageStorage
		}
		paid := new(big.Rat).SetFrac64(net, 100)
		page.PaceUsage.Paid = paceAmount(paid, page.Lang)
		if fundedMicros > 0 {
			rate := new(big.Rat).SetFrac64(time.Hour.Microseconds(), fundedMicros)
			page.PaceUsage.PerHour = paceAmount(rate.Mul(rate, paid), page.Lang)
		}
	}
	if micros > 0 {
		minutes := micros / time.Minute.Microseconds()
		switch {
		case minutes == 0:
			page.PaceUsage.Worked = "<1 min"
		case minutes < 60:
			page.PaceUsage.Worked = fmt.Sprintf("%d min", minutes)
		case minutes%60 == 0:
			page.PaceUsage.Worked = fmt.Sprintf("%d %s", minutes/60, unit)
		default:
			page.PaceUsage.Worked = fmt.Sprintf("%d %s %d min", minutes/60, unit, minutes%60)
		}
	}
	return nil
}

func paceAmount(amount *big.Rat, lang string) string {
	formatted := strings.TrimSuffix(amount.FloatString(2), ".00")
	if lang == "da" {
		formatted = strings.Replace(formatted, ".", ",", 1)
	}
	return formatted + " DKK"
}

// Count Pace only within a settled charge that matches the whole accepted
// monthly price, after add-ons ended before that period are removed.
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
 )
 SELECT COALESCE((SELECT worked FROM public.portal_work_time($1) WHERE client_id=$2 AND class='pace'),0),
  COALESCE((SELECT sum(pace) FROM eligible),0),
  COALESCE((SELECT sum(t.worked) FROM public.portal_pace_funded_time($2,$1) t
    JOIN eligible e ON e.order_id=t.payment_order AND t.pace_addon=ANY(e.pace_addons)),0)`
