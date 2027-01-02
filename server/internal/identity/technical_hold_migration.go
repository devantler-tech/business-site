package identity

import "strings"

// Reuse the interval and monthly aggregation rules from the immutable v167
// migration. The existing operator readers keep their signatures and grants.
func technicalHoldTimingMigration() string {
	intervals := paceLeaseRoutine(operatorRequestWaitTimingSchema, "portal_completed_operator_waits",
		"cutoff timestamptz\n)", "cutoff timestamptz, hold_reason text\n)",
		"e.reason = 'operator'", "e.reason = hold_reason")
	intervals = strings.Replace(intervals, "FUNCTION public.portal_completed_operator_waits(",
		"FUNCTION public.portal_completed_work_holds(", 1)
	report := paceLeaseRoutine(operatorRequestWaitTimingSchema, "portal_operator_wait_timing",
		"public.portal_completed_operator_waits(o.request_id,o.client_id,o.placed_at,period_end)",
		"public.portal_completed_work_holds(o.request_id,o.client_id,o.placed_at,period_end,'technology')")
	report = strings.Replace(report, "FUNCTION public.portal_operator_wait_timing(",
		"FUNCTION public.portal_technical_hold_timing(", 1)
	return intervals + "REVOKE ALL ON FUNCTION " + completedWorkHoldsFunction + " FROM PUBLIC;\n" + `
CREATE OR REPLACE FUNCTION public.portal_completed_operator_waits(
    project text, workspace text, order_placed_at timestamptz, cutoff timestamptz
) RETURNS TABLE (starts_at timestamptz, ends_at timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    SELECT starts_at, ends_at
    FROM public.portal_completed_work_holds(project,workspace,order_placed_at,cutoff,'operator')
$$;
` + report + "REVOKE ALL ON FUNCTION " + technicalHoldTimingFunction + " FROM PUBLIC;\n"
}

// Reuse v167's order and operator checks for the technical hold intervals.
func technicalHoldRequestTimingMigration() string {
	timing := paceLeaseRoutine(operatorRequestWaitTimingSchema, "portal_operator_request_wait_minutes",
		"public.portal_completed_operator_waits(o.request_id,o.client_id,o.placed_at,statement_timestamp())",
		"public.portal_completed_work_holds(o.request_id,o.client_id,o.placed_at,statement_timestamp(),'technology')")
	timing = strings.Replace(timing, "FUNCTION public.portal_operator_request_wait_minutes(",
		"FUNCTION public.portal_technical_hold_request_minutes(", 1)
	return timing + "REVOKE ALL ON FUNCTION " + technicalHoldRequestMinutesFunction + " FROM PUBLIC;\n"
}
