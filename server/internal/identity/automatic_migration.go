package identity

import _ "embed"

//go:embed automatic.sql
var automaticTables string

const automaticCalls = "public.portal_automatic_consent(text,text),public.portal_automatic_allowed(text)"

// Keep the same cap and payment checks on both routes to a live release.
func automaticMigration() string {
	const manual = "current_item.state NOT IN ('build','accepted')"
	return automaticTables +
		paceLeaseRoutine(suggestionTables, "portal_suggestion_enabled", "e.feature IS NULL ORDER BY seq DESC", "e.state IN ('enable','disable') ORDER BY seq DESC") +
		paceLeaseRoutine(suggestionTables, "portal_suggestion_window", manual, "("+manual+" AND NOT public.portal_automatic_allowed(item))")
}
