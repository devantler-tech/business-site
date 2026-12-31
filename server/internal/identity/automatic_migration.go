package identity

import _ "embed"

//go:embed automatic.sql
var automaticTables string

const automaticCalls = "public.portal_automatic_consent(text,text),public.portal_automatic_allowed(text)"

// Check undo, release and consent links in both directions. Deleting a
// project must never cascade into another project's work.
func automaticClosureChecks() string {
	const scope = "WHERE (e.project=item"
	const own = "OR e.feature=item"
	const other = "OR e.feature IN (SELECT id FROM tree)"
	return paceLeaseRoutine(suggestionTables, "portal_suggestion_pending",
		scope, `LEFT JOIN public.portal_work_events original ON original.seq=e.reverses
   LEFT JOIN public.portal_suggestion_events choice ON choice.seq=e.consent
   `+scope,
		own, `OR e.undo_request=item OR e.undo_request NOT IN (SELECT id FROM tree)
     OR (e.reverses IS NOT NULL AND original.request_id IS DISTINCT FROM e.feature)
     OR (e.consent IS NOT NULL AND choice.project IS DISTINCT FROM item)
     `+own,
		other, `OR e.undo_request IN (SELECT id FROM tree) OR original.request_id IN (SELECT id FROM tree)
     OR choice.project=item `+other)
}

// Keep the same cap and payment checks on both routes to a live release.
func automaticMigration() string {
	const manual = "current_item.state NOT IN ('build','accepted')"
	return automaticTables + automaticClosureChecks() +
		paceLeaseRoutine(suggestionMigration(), "portal_project_inventory",
			"OR feature=ANY($1)", "OR feature=ANY($1) OR undo_request=ANY($1)") +
		paceLeaseRoutine(suggestionTables, "portal_suggestion_enabled", "e.feature IS NULL ORDER BY seq DESC", "e.state IN ('enable','disable') ORDER BY seq DESC") +
		paceLeaseRoutine(suggestionTables, "portal_suggestion_window", manual, "("+manual+" AND NOT public.portal_automatic_allowed(item))")
}
