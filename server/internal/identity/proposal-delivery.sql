ALTER TABLE public.portal_proposals
  ADD COLUMN delivery_days smallint,
  DROP CONSTRAINT portal_proposal_service_content,
  ADD CONSTRAINT portal_proposal_service_content CHECK(CASE content_format
    WHEN 1 THEN num_nonnulls(service_kind,duration_minutes,appointment_terms_en,appointment_terms_da,
      appointment_terms_sha256,content_sha256,delivery_days)=0
    WHEN 2 THEN coalesce(
      CASE service_kind
        WHEN 'software' THEN duration_minutes=0 AND coalesce(delivery_days>0,true)
          AND num_nonnulls(appointment_terms_en,appointment_terms_da,appointment_terms_sha256)=0
        WHEN 'appointment' THEN delivery_days IS NULL
          AND duration_minutes BETWEEN 1 AND 1440
          AND length(appointment_terms_en) BETWEEN 1 AND 2000 AND btrim(appointment_terms_en)<>''
          AND length(appointment_terms_da) BETWEEN 1 AND 2000 AND btrim(appointment_terms_da)<>''
          AND appointment_terms_sha256=public.portal_service_terms_hash(appointment_terms_en,appointment_terms_da)
        ELSE false
      END AND content_sha256=CASE WHEN delivery_days IS NULL THEN
        public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,
          monthly_terms,one_time_minor,monthly_minor,service_kind,duration_minutes,
          appointment_terms_en,appointment_terms_da,appointment_terms_sha256)
      ELSE encode(sha256(convert_to(
        'portal-delivery-days:'||delivery_days::text||':'||
        public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,
          monthly_terms,one_time_minor,monthly_minor,service_kind,duration_minutes,
          appointment_terms_en,appointment_terms_da,appointment_terms_sha256),
        'UTF8')),'hex') END, false)
    ELSE false
  END);
