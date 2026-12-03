package identity

import (
	"context"
	"fmt"
	"time"
)

type paceUsageSummary struct {
	Month, Worked string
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
	var micros int64
	if err := b.foundation.pool.QueryRow(ctx, `SELECT COALESCE((
 SELECT worked FROM public.portal_work_time($1) WHERE client_id=$2 AND class='pace'),0)`, month, workspace).Scan(&micros); err != nil {
		return fmt.Errorf("read workspace Pace time: %w", err)
	}
	page.Title, page.Intro = "Pace usage", page.Detail.Name
	unit := "h"
	if page.Lang == "da" {
		page.Title, unit = "Pace-forbrug", "t"
	}
	page.PaceUsage.Month = month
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
