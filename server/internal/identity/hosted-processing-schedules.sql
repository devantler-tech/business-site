ALTER TABLE public.portal_proposals
  ADD COLUMN processing_schedule_en text,
  ADD COLUMN processing_schedule_da text,
  ADD CONSTRAINT portal_proposals_processing_schedule CHECK (
    num_nonnulls(processing_schedule_en, processing_schedule_da)=0
    OR (num_nonnulls(processing_schedule_en, processing_schedule_da)=2
      AND monthly_minor>0 AND service_kind IS DISTINCT FROM 'appointment'
      AND char_length(processing_schedule_en) BETWEEN 1 AND 2000
      AND char_length(processing_schedule_da) BETWEEN 1 AND 2000
      AND btrim(processing_schedule_en)<>'' AND btrim(processing_schedule_da)<>''));

-- Hosted proposals use the same normalized text encoding in Go and PostgreSQL.
-- A legacy proposal retains the exact commercial digest already recorded.
CREATE FUNCTION public.portal_processing_schedule_hash(base_sha text, english text, danish text) RETURNS text
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp AS $$
  SELECT CASE WHEN english IS NULL AND danish IS NULL THEN base_sha
    ELSE encode(sha256(convert_to('portal-processing-schedule-v1:'||base_sha||':{"English":'||
      public.portal_service_json_text(english)||',"Danish":'||public.portal_service_json_text(danish)||'}', 'UTF8')), 'hex')
  END
$$;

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
        AND content_sha256=public.portal_processing_schedule_hash(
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
          END,processing_schedule_en,processing_schedule_da),false)
      ELSE false
    END);
