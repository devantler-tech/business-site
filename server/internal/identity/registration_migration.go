package identity

import (
	_ "embed"
	"strings"
)

//go:embed registration.sql
var registrationTables string

const applicationBudget = "public.portal_application_budget(text,timestamptz)"
const applicationAuthority = "public.portal_suggestion_registration(text,text,text,uuid,text,text,text,text,text,text)"

// Reuse the registration reader's proof of origin, including the original
// order, automatic takeover, operator, repository and lack of manual edits.
func registrationAuthority() string {
	const from = "FROM public.portal_requests q"
	_, source, ok := strings.Cut(applicationDetailsSchema, from)
	checks, _, end := strings.Cut(source, "AND ((q.title,q.brief)")
	if !ok || !end {
		panic("missing application identity checks")
	}
	return `CREATE FUNCTION public.portal_suggestion_registration(
    project text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    request_key text, offer_key text, share_key text, takeover_key text,
    source_repository text, product_kind text
 ) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT EXISTS (SELECT 1 ` + from + checks + ` AND o.internal_funding_workspace=q.client_id
 AND EXISTS (SELECT 1 FROM public.portal_internal_funding_workspaces g WHERE g.workspace_id=q.client_id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=q.id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_archives WHERE workspace_id=q.client_id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_work_targets other WHERE other.repository=t.repository AND other.client_id<>q.client_id))
$$;
REVOKE ALL ON FUNCTION ` + applicationAuthority + ` FROM PUBLIC;
`
}

const fileFeature = ` FROM public.portal_suggestion_events d
 CROSS JOIN LATERAL public.portal_application_budget(d.project,at_time) a
 WHERE d.feature=$1 AND d.state='build' AND d.client_id='devantler-tech'`

// Only the queue and work facts can read the private company allowance.
// Keep the web role's ordinary funding query unchanged.
func registrationFunding(row string) string {
	return `(WITH declared AS (
  SELECT a.tier,a.payer AS payment_order,a.period` + fileFeature + ` AND d.client_id=` + row + `.client_id)
 SELECT * FROM declared
 UNION ALL SELECT * FROM public.portal_pace_funding(` + row + `.id,` + row + `.client_id,at_time)
 WHERE NOT EXISTS (SELECT 1 FROM declared))`
}

func registrationMigration() string {
	const review = "current_setting('portal.suggestions',true)='on'"
	const price = "price.gross_minor-chosen.monthly_minor"
	const used = "l.client_id=current_item.client_id"
	const filter = ` AND (current_item.client_id<>'devantler-tech' OR EXISTS (
 SELECT 1 FROM public.portal_requests r JOIN public.portal_orders o ON o.id=r.project_order_id
 WHERE r.id=l.request_id AND o.request_id=current_item.project))`
	return registrationTables + registrationAuthority() +
		paceLeaseRoutine(suggestionMigration(), "portal_pace_work_candidate",
			"public.portal_pace_funding(f.id,f.client_id,at_time)", registrationFunding("f")) +
		paceLeaseRoutine(paceReleaseTables, "portal_pace_work_facts",
			"public.portal_pace_funding(q.id,q.client_id,at_time)", registrationFunding("q"),
			price, "coalesce((SELECT a.price"+fileFeature+"),"+price,
			"),0)::bigint,\n  chosen.vat_treatment", "),0)::bigint),\n  chosen.vat_treatment") +
		paceLeaseRoutine(suggestionTables, "portal_suggestion_paid",
			"SELECT EXISTS (", "SELECT (workspace='devantler-tech' AND EXISTS (SELECT 1 FROM public.portal_application_budget(item,statement_timestamp()))) OR EXISTS (") +
		paceLeaseRoutine(automaticMigration(), "portal_suggestion_window", used, used+filter) +
		paceLeaseRoutine(suggestionMigration(), "portal_next_work_review",
			review, review+" AND (f.client_id<>'devantler-tech' OR current_setting('portal.application_suggestions',true)='on')",
			"ORDER BY EXISTS (SELECT 1 FROM public.portal_suggestion_events e WHERE e.feature=f.id),f.submitted_at",
			"ORDER BY EXISTS (SELECT 1 FROM public.portal_suggestion_events e WHERE e.feature=f.id),f.client_id='devantler-tech' AND EXISTS (SELECT 1 FROM public.portal_suggestion_events e WHERE e.feature=f.id),f.submitted_at")
}
