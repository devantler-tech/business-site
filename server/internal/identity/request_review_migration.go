package identity

import (
	_ "embed"
	"strings"
)

//go:embed request-review.sql
var reviewHistory string

//go:embed reviewed-work.sql
var reviewedWork string

//go:embed work-stops.sql
var workStops string

const requestReviewCalls = "public.portal_next_work_review(text),public.portal_record_work_review(text,text,text,text,text,text)," +
	"public.portal_work_stops(text,text,text,uuid),public.portal_answer_work_stop(text,text,text,uuid,text,bigint,text,text)," +
	"public.portal_customer_work_reply(text,text,text,uuid)"

const reportedFixCandidates = `
  UNION ALL
  SELECT 'maintenance',f.id,f.client_id,NULL,x.state,x.reviewed_at,NULL
  FROM judged JOIN public.portal_requests f ON 'reported'=ANY(served) AND f.project_order_id IS NOT NULL
  CROSS JOIN LATERAL public.portal_reported_fix(f.id,f.client_id,judged.at) x
  WHERE x.repository IS NOT NULL`

// A legacy untyped order still needs the operator's release. Once the order
// has a typed agreement no click can bypass review or reclassify a fix.
const legacyFeature = `EXISTS (SELECT 1 FROM public.portal_orders o
    WHERE (o.id,o.client_id)=(f.project_order_id,f.client_id) AND o.service_content_format IS NULL)`

const reviewedFeature = `(CASE WHEN ` + legacyFeature + ` THEN public.portal_pace_released_at(f.id,f.client_id) IS NOT NULL
    ELSE EXISTS (SELECT 1 FROM public.portal_reviewed_work(f.id,f.client_id,'feature')) END)`

const bindReview = `  IF NEW.class='maintenance' AND NEW.authorization_id IS NULL THEN
    SELECT f.event_id,f.period,f.revision INTO NEW.review_event,NEW.hosting_period,NEW.hosting_revision
    FROM public.portal_reported_fix(NEW.request_id,NEW.client_id,NEW.acquired_at) f
    WHERE f.repository=NEW.repository AND f.reviewer<>NEW.actor_key AND f.state='valid';
    IF NOT FOUND THEN RAISE EXCEPTION 'reported fault is unavailable' USING ERRCODE='55000'; END IF;
  ELSIF NEW.class='pace' THEN
    SELECT x.event_id INTO NEW.review_event FROM public.portal_reviewed_work(NEW.request_id,NEW.client_id,'feature') x
    WHERE x.reviewer<>NEW.actor_key;
    IF NOT FOUND AND NOT EXISTS (SELECT 1 FROM public.portal_requests f WHERE f.id=NEW.request_id AND ` + legacyFeature + `) THEN
      RAISE EXCEPTION 'feature has no independent review' USING ERRCODE='55000';
    END IF;
  END IF;
  IF NEW.review_event IS NOT NULL AND EXISTS (
    SELECT 1 FROM public.portal_work_events prior WHERE prior.request_id=NEW.request_id
      AND prior.seq<NEW.review_event AND prior.reviewer=NEW.actor_key
  ) THEN RAISE EXCEPTION 'worker reviewed earlier text' USING ERRCODE='55000'; END IF;
  IF NEW.turn<>NEW.fence AND NEW.review_event IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM public.portal_work_leases first WHERE first.fence=NEW.turn AND first.review_event=NEW.review_event
      AND first.hosting_period IS NOT DISTINCT FROM NEW.hosting_period AND first.hosting_revision IS NOT DISTINCT FROM NEW.hosting_revision
  ) THEN RAISE EXCEPTION 'turn has different authority' USING ERRCODE='55000'; END IF;
  IF NEW.hosting_period IS NOT NULL THEN RETURN NEW; END IF;
`

// Count separate failures of this item since the last human decision. An
// exact retry is answered from the saved event before counting anything.
const failedAttempt = `  IF outcome='failed' THEN
    IF EXISTS (SELECT 1 FROM public.portal_work_events e
      WHERE (e.request_id,e.client_id)=(held.request_id,held.client_id)
        AND e.authorization_id IS NOT DISTINCT FROM held.authorization_id AND e.failed
        AND NOT EXISTS (SELECT 1 FROM public.portal_work_events a WHERE a.request_id=e.request_id
          AND a.authorization_id IS NOT DISTINCT FROM e.authorization_id AND a.kind='resumed' AND a.seq>e.seq)) THEN
      event_kind := 'held';
      event_reason := 'doubt';
    ELSE
      event_kind := 'paused';
      event_reason := NULL;
    END IF;
  END IF;
`

// Keep one slot, one revision, one ordering and the existing trigger checks.
// Use the immutable previous definitions to generate only the changed routines.
func buildRequestReviewSchema() string {
	const filter = "i.class='pace' OR public.portal_work_repository"
	const pace = "  IF NEW.class='pace' THEN"
	const capWindow = "      AND NEW.expires_at <= r.ends_at"
	const turn = "public.portal_work_turn_end(class,workspace,began),"
	const target = "target := public.portal_work_repository(project,workspace);"
	const held = "public.portal_work_repository(held.request_id,held.client_id) IS DISTINCT FROM held.repository"
	const ready = "SELECT 1 WHERE held.class='pace' AND public.portal_work_pace_lease_end(held,at) IS NOT NULL"
	const event = "  IF public.portal_work_latest_event"
	const release = "public.portal_pace_released_at(f.id,f.client_id) IS NOT NULL"
	const state = "funding.payment_order IS NOT NULL"
	return reviewHistory + strings.NewReplacer("public.portal_order_ends", effectiveOrderEnds,
		"public.portal_card_cancellations", effectiveCardCancellations).Replace(reviewedWork) + workStops +
		paceLeaseRoutine(projectApprovalSchema, "portal_work_candidates",
			"\n)\nSELECT i.class", reportedFixCandidates+"\n)\nSELECT i.class",
			filter, "i.class='pace' OR (i.class='maintenance' AND i.authorization_id IS NULL) OR public.portal_work_repository") +
		paceLeaseRoutine(paceReleasesSchema, "portal_pace_work_candidate", release, reviewedFeature) +
		paceLeaseRoutine(paceReleaseTables, "portal_pace_release_state", state, legacyFeature+" AND "+state) +
		paceLeaseRoutine(paceReleaseTables, "portal_release_pace_feature",
			"f.project_order_id IS NOT NULL", "f.project_order_id IS NOT NULL AND "+legacyFeature) +
		paceLeaseRoutine(paceReviewSchema, "portal_pace_review_state", "d.kind,d.reason", `d.kind,CASE WHEN d.kind='held' AND (d.fence IS NOT NULL OR d.reviewer IS NOT NULL)
      AND d.reason IN ('legal','technology') THEN 'operator' ELSE d.reason END AS reason`) +
		paceLeaseRoutine(paceLeaseSchema, "portal_claim_work", target, `IF work_class='maintenance' AND fix IS NULL THEN
      SELECT f.repository INTO target FROM public.portal_reported_fix(project,workspace,at) f WHERE f.state='valid';
    ELSE
      `+target+`
    END IF;`) +
		paceLeaseRoutine(projectApprovalSchema, "portal_validate_work_lease_selection", pace, bindReview+pace) +
		paceLeaseRoutine(projectApprovalSchema, "portal_validate_work_lease_window", capWindow, capWindow+`
    UNION ALL
    SELECT 1 FROM public.portal_reported_fix(NEW.request_id,NEW.client_id,NEW.acquired_at) f
    WHERE NEW.hosting_period IS NOT NULL AND f.event_id=NEW.review_event AND NEW.expires_at<=f.ends_at`) +
		paceLeaseRoutine(projectApprovalSchema, "portal_work_window_end", turn, turn+`
  (SELECT x.ends_at FROM public.portal_reported_fix(project,workspace,at) x WHERE class='maintenance' AND fix IS NULL),`) +
		paceLeaseRoutine(paceLeaseSchema, "portal_renew_work", "ELSE "+held, `WHEN held.hosting_period IS NOT NULL THEN NOT public.portal_reported_fix_current(held,at)
          ELSE `+held) +
		paceLeaseRoutine(projectApprovalSchema, "portal_release_work_checked", "held.class<>'pace' AND "+held,
			"held.class<>'pace' AND held.hosting_period IS NULL AND "+held,
			ready, ready+`
        UNION ALL
        SELECT 1 WHERE held.hosting_period IS NOT NULL AND public.portal_reported_fix_current(held,at)`,
			"RETURN CASE WHEN (saved.fence,saved.kind", `IF saved.failed OR outcome='failed' THEN
      RETURN CASE WHEN saved.failed AND outcome='failed' AND (saved.fence,saved.note,saved.reference)
        IS NOT DISTINCT FROM (held.fence,release_note,pull_request) THEN 'recorded' ELSE 'changed' END;
    END IF;
    RETURN CASE WHEN (saved.fence,saved.kind`,
			"kind,reason,note,reference)", "kind,reason,note,reference,failed)",
			"release_key,event_kind,event_reason,release_note,pull_request)", "release_key,event_kind,event_reason,release_note,pull_request,outcome='failed')",
			event, failedAttempt+`  IF event_kind='held' AND EXISTS (
    SELECT 1 FROM (SELECT e.kind FROM public.portal_work_events e WHERE e.request_id=held.request_id
      AND e.authorization_id IS NOT DISTINCT FROM held.authorization_id AND e.kind IN ('held','ready','resumed','finished')
      ORDER BY e.seq DESC LIMIT 1) last WHERE last.kind<>'resumed'
  ) THEN RETURN 'stopped'; END IF;
`+event) +
		reviewBriefSchema() + reviewAnswerSchema()
}

func reviewBriefSchema() string {
	const proposal = "LEFT JOIN public.portal_proposals p ON (p.request_id,p.client_id,p.version)=(a.request_id,a.client_id,a.proposal_version)"
	return paceLeaseRoutine(workQueueCallsSchema, "portal_current_work",
		"d.kind,d.task,coalesce(r.scope,p.scope),p.deliverables", `CASE WHEN l.hosting_period IS NOT NULL THEN 'bug-fix' ELSE d.kind END,d.task,
  coalesce(r.scope,p.scope,accepted.scope),coalesce(p.deliverables,accepted.deliverables)`,
		proposal, proposal+`
LEFT JOIN public.portal_work_events review ON review.seq=l.review_event AND review.request_id=l.request_id
LEFT JOIN public.portal_proposal_acceptances agreement ON agreement.id=review.reviewed_acceptance AND agreement.client_id=l.client_id
LEFT JOIN public.portal_proposals accepted ON (accepted.request_id,accepted.client_id,accepted.version)=
  (agreement.request_id,agreement.client_id,agreement.proposal_version)`) +
		paceLeaseRoutine(paceReleaseTables, "portal_pace_read_revision",
			"SELECT r.request_revision FROM public.portal_pace_releases r WHERE r.request_id=feature ORDER BY r.seq DESC LIMIT 1",
			`SELECT coalesce((SELECT max(e.reviewed_revision) FROM public.portal_work_events e WHERE e.request_id=feature),
  (SELECT r.request_revision FROM public.portal_pace_releases r WHERE r.request_id=feature ORDER BY r.seq DESC LIMIT 1))`)
}

func reviewAnswerSchema() string {
	return paceLeaseRoutine(workQueueCallsSchema, "portal_record_work_event",
		"'finished','note'", "'finished','note','declined'",
		"event_kind='note' AND", "event_kind IN ('note','declined') AND",
		"kind,reason,note,operator_issuer,operator_subject)", "kind,reason,note,operator_issuer,operator_subject,customer_reply)",
		"event_key,event_kind,event_reason,event_note,actor_issuer,actor_subject)", `event_key,CASE WHEN event_kind='declined' THEN 'note' ELSE event_kind END,
        event_reason,event_note,actor_issuer,actor_subject,CASE WHEN event_kind='declined' THEN event_note END)`)
}
