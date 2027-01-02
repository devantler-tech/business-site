package identity

import (
	_ "embed"
	"strings"
)

//go:embed project-archive.sql
var projectArchiveSchema string

const archiveTables = "portal_project_archives,portal_workspace_archives"
const archiveCalls = "public.portal_archive_project(text,text,text,uuid,boolean),public.portal_project_close_reason(text),public.portal_archive_workspace(text,text,uuid,text,timestamptz)," +
	"public.portal_lock_workspace_projects(text[]),public.portal_lock_project_workspace(text,text)," +
	"public.portal_confirm_company_end(text,text,timestamptz)"
const cleanupOperator = "public.portal_cleanup_operator(text,text,uuid)"

var archivedHosting = strings.ReplaceAll(projectHosting, "FROM portal_", "FROM public.portal_")

// projectArchive fills in the hosting query and the effective ends. A later step
// that extends one of these routines has to start from this text.
func projectArchive() string {
	return strings.NewReplacer(
		"effective_ends", effectiveOrderEnds,
		"effective_cancellations", effectiveCardCancellations,
		"project_hosting", archivedHosting,
	).Replace(projectArchiveSchema)
}

// Reuse the exact earlier routines, preserving their original checksums.
// The hosting query and effective ends are now also inputs to v164.
func archiveMigration() string {
	const workspaceLockSQL = "PERFORM pg_advisory_xact_lock(1869820525,hashtext(workspace));"
	const projectFirst = "PERFORM public.portal_lock_project_workspace(project,workspace);"
	const requestRow = "  PERFORM 1 FROM public.portal_requests q WHERE (q.id,q.client_id)=(project,workspace) FOR KEY SHARE;"
	const approvalRow = "  PERFORM 1 FROM public.portal_work_approvals a"
	return projectArchive() + workspaceArchiveSchema +
		paceLeaseRoutine(workspaceEarlyDeletionSchema, "portal_purge_closed_workspace", workspaceLockSQL, "IF NOT public.portal_lock_workspace_projects(ARRAY[workspace]) THEN RETURN false; END IF;",
			"  PERFORM 1 FROM public.portal_requests WHERE client_id=workspace FOR UPDATE;", "") +
		paceLeaseRoutine(hostingPeriodRecordSchema, "portal_record_hosting_period", workspaceLockSQL, projectFirst) +
		paceLeaseRoutine(hostingPeriodReviseSchema, "portal_revise_hosting_period", workspaceLockSQL, projectFirst) +
		paceLeaseRoutine(maintenanceAuthorizationsSchema, "portal_lock_maintenance_decision", workspaceLockSQL, projectFirst) +
		paceLeaseRoutine(workQueueCallsSchema, "portal_lock_work_slot", requestRow, "", approvalRow,
			"  PERFORM pg_advisory_xact_lock(1869820518,hashtext(project));\n"+requestRow+"\n"+approvalRow)
}
