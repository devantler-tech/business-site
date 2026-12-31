package identity

import (
	_ "embed"
	"strings"
)

//go:embed suggestions.sql
var suggestionSchema string

// Closing a project uses the same hosting query as the archive.
var suggestionTables = strings.Replace(suggestionSchema, "project_hosting", archivedHosting, 1)

const suggestionCalls = "public.portal_suggestion_paid(text,text),public.portal_suggestion_enabled(text,text)," +
	"public.portal_suggestion_window(text,timestamptz),public.portal_suggestion_pause(text,bigint,text)," +
	"public.portal_suggestion_notice_current(bigint,boolean)"
const suggestionFunding = "public.portal_suggestion_funding(text,text,timestamptz)"

// v166 renamed the original inventory and wrapped it to include project
// titles. Extract the definition after that rename, including the titles.
func projectInventoryBeforeSuggestions() string {
	_, source, _ := strings.Cut(projectEditSchema, "RENAME TO portal_project_inventory_v165;")
	return paceLeaseRoutine(source, "portal_project_inventory")
}

// Reuse the effective end dates, exact settled amounts and reversal checks.
// The first choice precedes the feature, so resolve its parent order directly.
func suggestionMigration() string {
	funding := paceLeaseRoutine(earlierOrderEndsSchema, "portal_pace_funding",
		"JOIN public.portal_requests f ON (f.project_order_id,f.client_id)=(project.id,workspace)",
		"JOIN public.portal_orders parent ON parent.id=project.id JOIN public.portal_requests f ON (f.id,f.client_id)=(parent.request_id,workspace)",
		"s.closed_at IS NULL AND c.request_id IS NULL", "s.closed_at IS NULL AND c.client_subject IS NULL AND parent.service_content_format=2")
	funding = strings.Replace(funding, "public.portal_pace_funding(", "public.portal_suggestion_funding(", 1)
	const allowed = "public.portal_suggestion_window(feature,judged_at)"
	const review = "WHERE actor ~"
	const queued = "EXISTS (SELECT 1 FROM public.portal_suggestion_events e WHERE e.feature=f.id)"
	return funding + "REVOKE ALL ON FUNCTION " + suggestionFunding + " FROM PUBLIC;\n" + suggestionTables +
		paceLeaseRoutine(projectInventoryBeforeSuggestions(), "portal_project_inventory",
			"UNION ALL SELECT 'portal_project_titles'", "UNION ALL SELECT 'portal_suggestion_events','work','project=ANY($1) OR feature=ANY($1)'\n UNION ALL SELECT 'portal_project_titles'") +
		paceLeaseRoutine(projectArchive(), "portal_project_close_reason",
			"WHEN o.id IS NULL", "WHEN public.portal_suggestion_pending(item) THEN 'work'\n   WHEN o.id IS NULL",
			"WHERE f.project_order_id=o.id", "WHERE f.project_order_id=o.id AND NOT EXISTS (SELECT 1 FROM public.portal_suggestion_events s WHERE s.feature=f.id)") +
		paceLeaseRoutine(buildRequestReviewSchema(), "portal_pace_work_candidate",
			"AND target.repository IS NOT NULL", "AND target.repository IS NOT NULL AND public.portal_suggestion_window(feature,at_time) IS NOT NULL") +
		paceLeaseRoutine(earlierOrderEndsSchema, "portal_pace_work_authority",
			"least((months.local_month", "least("+allowed+",(months.local_month",
			"AS ends_at) grace", "AS ends_at) grace WHERE "+allowed+" IS NOT NULL") +
		paceLeaseRoutine(reviewHistory, "portal_next_work_review",
			review, "WHERE (NOT "+queued+" OR (current_setting('portal.suggestions',true)='on' AND public.portal_suggestion_window(f.id,clock_timestamp()) IS NOT NULL)) AND actor ~",
			"ORDER BY f.submitted_at", "ORDER BY "+queued+",f.submitted_at") +
		paceLeaseRoutine(reviewHistory, "portal_record_work_review",
			"IF NOT FOUND OR fresh.token", "IF choice='fix' AND EXISTS (SELECT 1 FROM public.portal_suggestion_events WHERE feature=selected.item) THEN RETURN 'conflict'; END IF;\n  IF NOT FOUND OR fresh.token")
}
