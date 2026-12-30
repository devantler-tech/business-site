package identity

// The web signatures and permissions stay unchanged. Operator writes and
// verified transitions share the same writer, lock order, event comparison
// and retry rules. Only the owner can supply an expected workspace.
const deliveryEventWriter = "public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text,text)"

func deliveryMigration() string {
	const start = "  PERFORM 1 FROM public.portal_memberships m"
	const end = "  IF NOT FOUND THEN RETURN 'denied'; END IF;"
	writer := paceLeaseRoutine(reviewAnswerSchema(), "portal_record_work_event",
		"SECURITY DEFINER", "SECURITY INVOKER",
		"event_note text\n)", "event_note text, expected_workspace text\n)",
		start, "  IF expected_workspace IS NULL THEN\n  "+start,
		end, "  "+end+`
  ELSIF expected_workspace IS DISTINCT FROM workspace OR actor_incarnation IS NOT NULL
    OR actor_issuer NOT IN ('urn:portal:delivery','urn:portal:question')
    OR event_kind IN ('note','declined') OR event_note IS NOT NULL THEN RETURN 'denied';
  END IF;`)
	return writer + "REVOKE ALL ON FUNCTION " + deliveryEventWriter + ` FROM PUBLIC;
CREATE OR REPLACE FUNCTION public.portal_record_work_event(
  project text, fix text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  seen bigint, event_key text, event_kind text, event_reason text, event_note text
) RETURNS text LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT public.portal_record_work_event(project,fix,actor_issuer,actor_subject,actor_incarnation,
    seen,event_key,event_kind,event_reason,event_note,NULL::text)
$$;
` + workDeliverySchema + deliveryAnswerSchema + workNoticesSchema
}
