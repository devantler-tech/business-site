ALTER TABLE public.portal_proposals
  ADD COLUMN update_kind text,
  ADD COLUMN update_scope text,
  ADD COLUMN update_days smallint,
  ADD CONSTRAINT portal_proposal_update_terms CHECK(
    CASE
      WHEN update_kind IS NULL THEN num_nonnulls(update_scope,update_days)=0
      WHEN content_format<>2 OR service_kind IS DISTINCT FROM 'software' OR one_time_minor<=0 OR monthly_minor<>0 THEN false
      WHEN update_kind='statutory' THEN num_nonnulls(update_scope,update_days)=0
      WHEN update_kind='included' THEN coalesce(length(update_scope) BETWEEN 1 AND 600
        AND btrim(update_scope)<>'' AND update_days>0,false)
      ELSE false
    END);

ALTER TABLE public.portal_proposals
  DROP CONSTRAINT portal_proposal_service_content,
  ADD CONSTRAINT portal_proposal_service_content CHECK(
    CASE
      WHEN content_format=1 THEN num_nonnulls(content_sha256,delivery_days,service_kind,duration_minutes,
        appointment_terms_sha256,appointment_terms_da,appointment_terms_en)=0
      WHEN content_format=2 THEN coalesce(
        ((service_kind='software' AND coalesce(delivery_days>0,true) AND duration_minutes=0
           AND num_nonnulls(appointment_terms_sha256,appointment_terms_da,appointment_terms_en)=0)
         OR (service_kind='appointment' AND delivery_days IS NULL
           AND appointment_terms_sha256=public.portal_service_terms_hash(appointment_terms_en,appointment_terms_da)
           AND length(btrim(appointment_terms_en))>0 AND length(appointment_terms_en)<=2000
           AND length(btrim(appointment_terms_da))>0 AND length(appointment_terms_da)<=2000
           AND duration_minutes BETWEEN 1 AND 1440))
        AND content_sha256=
          CASE
            WHEN num_nonnulls(delivery_days,update_kind)=0 THEN
              public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,monthly_terms,one_time_minor,
                monthly_minor,service_kind,duration_minutes,appointment_terms_en,appointment_terms_da,appointment_terms_sha256)
            ELSE encode(sha256(convert_to(
              CASE
                WHEN update_kind IS NULL THEN 'portal-delivery-days:'||delivery_days::text||':'
                ELSE 'portal-update-terms:'||update_kind||':'||coalesce(update_days,0)::text||':'||
                  coalesce(delivery_days,0)::text||':'||coalesce(update_scope,'')||':'
              END || public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,monthly_terms,one_time_minor,
                monthly_minor,service_kind,duration_minutes,appointment_terms_en,appointment_terms_da,appointment_terms_sha256),
              'UTF8')),'hex')
          END,false)
      ELSE false
    END);

ALTER TABLE public.portal_orders
  ADD COLUMN update_terms_acknowledged_at timestamptz,
  ADD CONSTRAINT portal_order_update_terms_acknowledgement CHECK(
    update_terms_acknowledged_at IS NULL OR update_terms_acknowledged_at=placed_at);
