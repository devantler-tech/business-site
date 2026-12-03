ALTER TABLE public.portal_proposals
  ADD COLUMN delivery_days smallint,
  DROP CONSTRAINT portal_proposal_service_content,
  ADD CONSTRAINT portal_proposal_delivery_days CHECK(
    delivery_days IS NULL OR (
      content_format=2 AND service_kind IS NOT DISTINCT FROM 'software'
      AND delivery_days BETWEEN 1 AND 32767
    )
  ),
  ADD CONSTRAINT portal_proposal_service_content CHECK(
    (content_format=1 AND num_nonnulls(service_kind,duration_minutes,appointment_terms_en,
      appointment_terms_da,appointment_terms_sha256,content_sha256)=0)
    OR (content_format=2 AND service_kind IS NOT NULL AND content_sha256 IS NOT NULL
      AND ((service_kind='software' AND duration_minutes=0
        AND num_nonnulls(appointment_terms_en,appointment_terms_da,appointment_terms_sha256)=0)
      OR (service_kind='appointment' AND duration_minutes BETWEEN 1 AND 1440
        AND num_nonnulls(appointment_terms_en,appointment_terms_da,appointment_terms_sha256)=3
        AND char_length(appointment_terms_en) BETWEEN 1 AND 2000
        AND char_length(appointment_terms_da) BETWEEN 1 AND 2000
        AND btrim(appointment_terms_en)<>'' AND btrim(appointment_terms_da)<>''
        AND appointment_terms_sha256=public.portal_service_terms_hash(appointment_terms_en,appointment_terms_da)))
      AND duration_minutes IS NOT NULL
      AND content_sha256=CASE WHEN delivery_days IS NULL THEN
        public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,
          monthly_terms,one_time_minor,monthly_minor,service_kind,duration_minutes,
          appointment_terms_en,appointment_terms_da,appointment_terms_sha256)
      ELSE encode(sha256(convert_to(
        'portal-delivery-days:'||delivery_days::text||':'||
        public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,
          monthly_terms,one_time_minor,monthly_minor,service_kind,duration_minutes,
          appointment_terms_en,appointment_terms_da,appointment_terms_sha256),
        'UTF8')),'hex') END)
  );
