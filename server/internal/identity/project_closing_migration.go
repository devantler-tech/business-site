package identity

import (
	_ "embed"
	"strings"
)

//go:embed project-closing.sql
var projectClosingSchema string

// These routines close their body on the line of their last END.
var deletionRoutines = strings.ReplaceAll(projectDeletionSchema, "\nEND $$;", "\nEND\n$$;")

var closingInternals = []string{
	"public.portal_project_paid(text[],text[])",
	"public.portal_order_owed(text)",
}

// replaceSection swaps the text from one marker up to, but not including, the next.
func replaceSection(source, from, until, text string) string {
	before, tail, found := strings.Cut(source, from)
	_, after, ended := strings.Cut(tail, until)
	if !found || !ended || strings.Contains(after, from) {
		panic("project closing source changed: " + from)
	}
	return before + text + until + after
}

// projectClosingMigration lets the operator clear away tests. Only money that
// moved or is still owed, a website we host and work in progress hold a project.
func projectClosingMigration() string {
	const unordered = "WHEN o.id IS NULL THEN ''"
	const running = "l.released_at IS NULL AND l.expires_at>clock_timestamp()) THEN 'agent'"
	closing := paceLeaseRoutine(suggestionMigration(), "portal_project_close_reason",
		running, running+"\n   WHEN o.company_test_checkout THEN ''",
		// Nobody paid for the work, so nothing has to be finished.
		"WHERE h.request_id=q.id) THEN 'work'", "WHERE h.request_id=q.id)\n     AND public.portal_project_paid(ARRAY[q.id],ARRAY[o.id]) THEN 'work'")
	_, payment, _ := strings.Cut(closing, unordered+"\n   WHEN ")
	payment, _, found := strings.Cut(payment, "\n     THEN 'payment'")
	if !found {
		panic("missing payment check")
	}
	helpers := strings.NewReplacer("open_payment", payment, "effective_ends", effectiveOrderEnds).Replace(projectClosingSchema)
	service := replaceSection(paceLeaseRoutine(deletionRoutines, "portal_project_delete_service"),
		"  WHEN EXISTS (SELECT 1 FROM hosting WHERE monthly_minor>0", "    OR EXISTS (SELECT 1 FROM public.portal_hosting_period_heads h",
		`  WHEN EXISTS (SELECT 1 FROM hosting h JOIN public.portal_orders o ON o.id=h.id
      WHERE h.monthly_minor>0 AND NOT o.company_test_checkout
        AND (h.until IS NULL OR h.until>statement_timestamp()
          AND (EXISTS (SELECT 1 FROM public.portal_hosted_websites WHERE request_id=h.request_id)
            OR EXISTS (SELECT 1 FROM public.portal_hosted_domains WHERE request_id=h.request_id))))
`)
	service = replaceSection(service, "  WHEN EXISTS (SELECT 1 FROM public.portal_code_snapshots", "  ELSE '' END", "")
	return helpers + closing + service + projectDeletionPreview() + projectDeletionStatements()
}

func projectDeletionPreview() string {
	preview := replaceSection(paceLeaseRoutine(deletionRoutines, "portal_project_delete_preview",
		"    trouble text;\n", "",
		// A call that is over holds nothing.
		`          AND EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.appointment_reservation_id=a.reservation_id))))
      OR EXISTS (SELECT 1 FROM public.portal_appointment_introductions WHERE reservation_id=ANY(plan.bookings))`,
		`          AND (EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.appointment_reservation_id=a.reservation_id)
            OR EXISTS (SELECT 1 FROM public.portal_appointment_introductions i WHERE i.reservation_id=a.reservation_id
              AND NOT EXISTS (SELECT 1 FROM public.portal_appointment_introduction_cancellations c WHERE c.reservation_id=i.reservation_id))))))`),
		"    -- The agreement must belong to this order.", "    THEN\n      reason := 'records';",
		"    -- An offer or an order alone is no bookkeeping record. Money is.\n    IF public.portal_project_paid(plan.items,plan.purchases)\n")
	preview = replaceSection(preview, "    trouble := public.portal_project_close_reason(item);", "      -- A corrected mistake alone is no conflict.",
		`    IF EXISTS (SELECT 1 FROM unnest(plan.purchases) purchase WHERE public.portal_order_owed(purchase))
      OR EXISTS (SELECT 1 FROM public.portal_card_checkouts WHERE order_id=ANY(plan.purchases)
        AND subscription_id IS NOT NULL AND subscription_ended_at IS NULL)
    THEN reason := 'payment';
    ELSIF EXISTS (SELECT 1 FROM public.portal_work_leases WHERE request_id=ANY(plan.items)
        AND released_at IS NULL AND expires_at>clock_timestamp())
    THEN reason := 'agent';
    -- An open suggestion, or one tied to another project's work, still needs an answer.
    ELSIF public.portal_suggestion_pending(item) THEN reason := 'work';
`)
	preview = replaceSection(preview, "      OR EXISTS (SELECT 1 FROM public.portal_work_targets a JOIN", "      OR (coalesce((SELECT p.paused",
		`    ELSIF EXISTS (SELECT 1 FROM public.portal_work_targets a JOIN public.portal_work_targets b USING(repository)
        WHERE a.request_id=ANY(plan.items) AND b.client_id<>a.client_id
          AND ((public.portal_work_repository(a.request_id,a.client_id)=a.repository
              AND public.portal_work_repository(b.request_id,b.client_id)=b.repository)
            OR EXISTS (SELECT 1 FROM public.portal_work_leases l
              WHERE l.repository=a.repository AND l.client_id=a.client_id)))
    THEN reason := 'shared';
`)
	return replaceSection(strings.NewReplacer(
		"      OR (coalesce((SELECT p.paused", "    ELSIF (coalesce((SELECT p.paused",
		"id<>ALL(plan.items)))\n    THEN reason := 'work';", "id<>ALL(plan.items)))\n    THEN reason := 'paused';",
	).Replace(preview), "    -- Closing accepts a confirmed future end.", "    ELSIF EXISTS (SELECT 1 FROM public.portal_appointment_revisions", "")
}

// projectDeletionStatements follows the retention job's order for the records an unpaid order can leave.
func projectDeletionStatements() string {
	const orders = "    -- Follow retention's dependency order. Only internal orders reach here.\n"
	const addons = "    DELETE FROM public.portal_addon_removals WHERE order_id=ANY(plan.purchases);\n"
	const closures = "    DELETE FROM public.portal_request_closures WHERE request_id=ANY(plan.items);\n"
	remove := func(scope string, tables ...string) string {
		var out strings.Builder
		for _, table := range tables {
			out.WriteString("    DELETE FROM public.portal_" + table + " WHERE " + scope + ";\n")
		}
		return out.String()
	}
	const byOrder, byRequest, byBooking = "order_id=ANY(plan.purchases)", "request_id=ANY(plan.items)", "reservation_id=ANY(plan.bookings)"
	return paceLeaseRoutine(deletionRoutines, "portal_delete_project",
		orders, "    -- Follow retention's dependency order. Nothing paid or owed reaches here.\n"+
			remove(byOrder, "withdrawal_cancellations", "earlier_card_cancellations", "card_cancellations"),
		addons, remove(byOrder, "card_checkouts")+
			"    -- A taken launch place is never reused. It keeps its number and amounts.\n"+
			"    UPDATE public.portal_launch_places SET client_id=NULL,order_id=NULL WHERE order_id=ANY(plan.purchases);\n"+
			remove(byOrder, "invoice_mails", "order_charges")+addons,
		closures, remove(byRequest, "preview_receipts")+
			remove(byBooking, "appointment_introduction_cancellations", "appointment_introductions")+closures)
}
