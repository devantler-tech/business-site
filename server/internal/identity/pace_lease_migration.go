package identity

import (
	_ "embed"
	"strings"
)

//go:embed pace-lease-authority.sql
var paceLeaseAuthoritySchema string

// Append changes to the immutable historical routines. Their original
// migrations and the permissions on their existing signatures stay intact.
func buildPaceLeaseSchema() string {
	const target = `target := public.portal_work_repository(project,workspace);`
	const claimColumns = `authorization_id,repository,
      queue_revision,actor_key,submission_key,expires_at)
    VALUES(work_class,project,workspace,approval,approval_generation,fix,target,observed_revision,worker,claim_key,`
	const heldRepository = "public.portal_work_repository(held.request_id,held.client_id) IS DISTINCT FROM held.repository"
	const turnEnd = "public.portal_work_turn_end(class,workspace,began),"
	const selectionCheck = "  -- A class without its own authority here, such as pace, is refused."
	const windowCheck = "      AND NEW.expires_at <= r.ends_at"
	const releaseCheck = "AND public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,at)='valid'"

	return paceLeaseAuthoritySchema +
		paceLeaseRoutine(workQueueCallsSchema, "portal_claim_work",
			"  target text;", "  target text;\n  payer text;\n  addon text;\n  period text;",
			target, `IF work_class='pace' THEN
    IF num_nonnulls(fix,approval,approval_generation)<>0 THEN RETURN 'stale'; END IF;
    IF NOT public.portal_lock_work_queue_revision(observed_revision) THEN RETURN 'stale'; END IF;
    SELECT a.repository,a.order_id,a.addon_id,a.charge_period INTO target,payer,addon,period
    FROM public.portal_pace_work_authority(project,workspace,at) a;
  ELSE
    `+target+`
  END IF;`,
			claimColumns, `authorization_id,repository,
      order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,expires_at)
    VALUES(work_class,project,workspace,approval,approval_generation,fix,target,payer,addon,period,observed_revision,worker,claim_key,`) +
		paceLeaseRoutine(workQueueCallsSchema, "portal_renew_work", heldRepository,
			`(CASE WHEN held.class='pace' THEN public.portal_work_pace_lease_end(held,at) IS NULL
          ELSE `+heldRepository+` END)`) +
		paceLeaseRoutine(workQueueCallsSchema, "portal_work_window_end", turnEnd, turnEnd+`
  (SELECT p.ends_at FROM public.portal_pace_work_authority(project,workspace,at) p WHERE class='pace'),`) +
		paceLeaseRoutine(workLeaseClassesSchema, "portal_validate_work_lease_selection", selectionCheck, `  IF NEW.class='pace' THEN
    IF public.portal_work_pace_lease_end(NEW,NEW.acquired_at) IS NULL THEN
      RAISE EXCEPTION 'Pace lease authority is no longer current' USING ERRCODE='55000';
    END IF;
    RETURN NEW;
  END IF;`) +
		paceLeaseRoutine(workLeaseClassesSchema, "portal_validate_work_lease_window", windowCheck, windowCheck+`
    UNION ALL
    SELECT 1 WHERE NEW.class='pace'
      AND NEW.expires_at<=public.portal_work_pace_lease_end(NEW,NEW.acquired_at)`) +
		paceLeaseRoutine(workReadyReleaseSchema, "portal_release_work_checked",
			heldRepository, "(held.class<>'pace' AND "+heldRepository+")",
			releaseCheck, releaseCheck+`
        UNION ALL
        SELECT 1 WHERE held.class='pace' AND public.portal_work_pace_lease_end(held,at) IS NOT NULL`)
}

func paceLeaseRoutine(source, name string, replacements ...string) string {
	signature := "FUNCTION public." + name + "("
	_, tail, found := strings.Cut(source, signature)
	routine, _, ended := strings.Cut(tail, "\n$$;")
	if !found || !ended {
		panic("missing work lease routine: " + name)
	}
	for i := 0; i < len(replacements); i += 2 {
		if strings.Count(routine, replacements[i]) != 1 {
			panic("work lease migration source changed: " + name)
		}
	}
	return "\nCREATE OR REPLACE " + signature + strings.NewReplacer(replacements...).Replace(routine) + "\n$$;\n"
}
