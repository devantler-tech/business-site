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

-- Preserve the published delivery and update terms formats before adding the schedule.
CREATE FUNCTION public.portal_proposal_terms_hash(base_sha text, delivery smallint, policy text, days smallint, coverage text) RETURNS text
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp AS $$
  SELECT CASE
    WHEN base_sha IS NULL THEN NULL
    WHEN policy IS NOT NULL THEN encode(sha256(convert_to(format('portal-update-terms:%s:%s:%s:%s:%s',
      policy,coalesce(days,0),coalesce(delivery,0),coalesce(coverage,''),base_sha),'UTF8')),'hex')
    WHEN delivery IS NOT NULL THEN encode(sha256(convert_to(format('portal-delivery-days:%s:%s',delivery,base_sha),'UTF8')),'hex')
    ELSE base_sha
  END
$$;

ALTER TABLE public.portal_proposals
  DROP CONSTRAINT portal_proposal_service_content,
  ADD CONSTRAINT portal_proposal_service_content CHECK(
    CASE content_format
      WHEN 1 THEN num_nonnulls(service_kind,duration_minutes,delivery_days,content_sha256,
        appointment_terms_en,appointment_terms_da,appointment_terms_sha256)=0
      WHEN 2 THEN coalesce(
        CASE service_kind
          WHEN 'software' THEN duration_minutes=0 AND (delivery_days IS NULL OR delivery_days>0)
            AND num_nonnulls(appointment_terms_en,appointment_terms_da,appointment_terms_sha256)=0
          WHEN 'appointment' THEN duration_minutes BETWEEN 1 AND 1440 AND delivery_days IS NULL
            AND btrim(appointment_terms_en)<>'' AND btrim(appointment_terms_da)<>''
            AND greatest(length(appointment_terms_en),length(appointment_terms_da))<=2000
            AND public.portal_service_terms_hash(appointment_terms_en,appointment_terms_da)=appointment_terms_sha256
          ELSE false
        END AND content_sha256=public.portal_processing_schedule_hash(public.portal_proposal_terms_hash(
          public.portal_service_quote_hash(scope,deliverables,currency,one_time_terms,monthly_terms,one_time_minor,
            monthly_minor,service_kind,duration_minutes,appointment_terms_en,appointment_terms_da,appointment_terms_sha256),
          delivery_days,update_kind,update_days,update_scope),processing_schedule_en,processing_schedule_da),false)
      ELSE false
    END);
