package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// CheckRuntimeRole requires identity-table DML and SELECT/INSERT on immutable
// request, proposal and invoice history. It refuses mutation or delegated grants, schema and
// database creation, public-table/database ownership and assumable privileged
// roles. It validates runtime access; it never applies migrations.
func CheckRuntimeRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT NOT r.rolsuper AND NOT r.rolbypassrls AND NOT r.rolcreatedb AND NOT r.rolcreaterole AND NOT r.rolreplication
 AND NOT has_schema_privilege(current_user,'public','CREATE')
 AND NOT has_database_privilege(current_user,current_database(),'CREATE')
 AND NOT has_parameter_privilege(current_user,'session_replication_role','SET')
 AND NOT has_table_privilege(current_user,'portal_memberships','TRUNCATE,TRIGGER,MAINTAIN')
 AND has_table_privilege(current_user,'portal_membership_transitions','SELECT')
 AND NOT has_any_column_privilege(current_user,'portal_membership_transitions','INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
 AND NOT has_table_privilege(current_user,'portal_membership_transitions','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND NOT has_function_privilege(current_user,'public.portal_record_membership_transition()','EXECUTE')
 AND NOT has_function_privilege(current_user,'public.portal_assign_membership_incarnation()','EXECUTE')
 AND NOT EXISTS (
   SELECT 1 FROM pg_roles candidate
   WHERE (candidate.rolname=current_user OR pg_has_role(current_user,candidate.oid,'MEMBER'))
     AND (has_function_privilege(candidate.oid,'public.portal_guard_hosting_period_operator()','EXECUTE')
       OR EXISTS (SELECT 1 FROM unnest($1::text[]) AS maintenance(signature)
         WHERE has_function_privilege(candidate.oid,maintenance.signature,'EXECUTE'))
       OR EXISTS (
         SELECT 1 FROM (VALUES ('public.portal_hosting_entitlements'),('public.portal_hosting_period_revisions'),
                               ('public.portal_hosting_period_heads'),('public.portal_maintenance_authorizations'),
                               ('public.portal_maintenance_revocations')) AS hosting(table_name)
         WHERE has_any_column_privilege(candidate.oid,hosting.table_name,'SELECT,INSERT,UPDATE,REFERENCES')
            OR has_table_privilege(candidate.oid,hosting.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))))
 AND NOT EXISTS (SELECT 1 FROM pg_class c WHERE c.relowner=r.oid AND c.relnamespace='public'::regnamespace)
 AND NOT EXISTS (SELECT 1 FROM pg_type t WHERE t.typowner=r.oid AND t.typnamespace='public'::regnamespace AND t.typtype='d')
 AND NOT EXISTS (SELECT 1 FROM pg_database d WHERE d.datname=current_database() AND d.datdba=r.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_roles predefined WHERE starts_with(predefined.rolname,'pg_') AND pg_has_role(current_user,predefined.oid,'MEMBER'))
 AND NOT EXISTS (
   SELECT 1 FROM pg_roles privileged
   WHERE privileged.rolname <> current_user
     AND pg_has_role(current_user,privileged.oid,'MEMBER')
     AND (privileged.rolsuper OR privileged.rolbypassrls OR privileged.rolcreatedb OR privileged.rolcreaterole OR privileged.rolreplication
       OR has_parameter_privilege(privileged.oid,'session_replication_role','SET')
       OR has_table_privilege(privileged.oid,'portal_memberships','TRUNCATE,TRIGGER,MAINTAIN')
       OR has_any_column_privilege(privileged.oid,'portal_membership_transitions','INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
       OR has_table_privilege(privileged.oid,'portal_membership_transitions','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
       OR has_function_privilege(privileged.oid,'public.portal_record_membership_transition()','EXECUTE')
       OR has_function_privilege(privileged.oid,'public.portal_assign_membership_incarnation()','EXECUTE')
       OR has_schema_privilege(privileged.oid,'public','CREATE')
       OR has_database_privilege(privileged.oid,current_database(),'CREATE')
       OR EXISTS (SELECT 1 FROM pg_class c WHERE c.relowner=privileged.oid AND c.relnamespace='public'::regnamespace)
       OR EXISTS (SELECT 1 FROM pg_type t WHERE t.typowner=privileged.oid AND t.typnamespace='public'::regnamespace AND t.typtype='d')
       OR EXISTS (SELECT 1 FROM pg_database d WHERE d.datname=current_database() AND d.datdba=privileged.oid)
       OR EXISTS (
         SELECT 1 FROM unnest(ARRAY['portal_requests','portal_request_revisions','portal_agent_offer_drafts','portal_project_progress','portal_proposals','portal_proposal_visibility','portal_proposal_acceptances','portal_proposal_declines','portal_invoices','portal_credit_transfers','portal_credit_revisions','portal_issue_reports','portal_hosting_notice_decisions','portal_hosting_notice_follow_ups']) AS immutable(table_name)
         WHERE has_any_column_privilege(privileged.oid,immutable.table_name,'UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
            OR has_table_privilege(privileged.oid,immutable.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
       OR has_table_privilege(privileged.oid,'portal_proposal_reviews','DELETE')
       OR has_table_privilege(privileged.oid,'portal_proposal_reviews','TRUNCATE')))
 AND (SELECT bool_and(has_table_privilege(current_user,table_name,privilege))
   FROM unnest(ARRAY['portal_login_attempts','portal_invitations','portal_memberships','portal_sessions','portal_contacts']) table_name
   CROSS JOIN unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE']) privilege)
 AND NOT EXISTS (
   SELECT 1 FROM unnest(ARRAY['portal_requests','portal_request_revisions','portal_agent_offer_drafts','portal_project_progress','portal_proposals','portal_proposal_visibility','portal_proposal_acceptances','portal_proposal_declines','portal_invoices','portal_credit_transfers','portal_credit_revisions','portal_issue_reports','portal_hosting_notice_decisions','portal_hosting_notice_follow_ups']) AS immutable(table_name)
   WHERE has_any_column_privilege(current_user,immutable.table_name,'UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
      OR has_table_privilege(current_user,immutable.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
 AND has_table_privilege(current_user,'portal_requests','SELECT')
 AND has_table_privilege(current_user,'portal_requests','INSERT')
 AND has_table_privilege(current_user,'portal_request_revisions','SELECT')
 AND has_table_privilege(current_user,'portal_request_revisions','INSERT')
 AND has_table_privilege(current_user,'portal_agent_offer_drafts','SELECT')
 AND has_table_privilege(current_user,'portal_agent_offer_drafts','INSERT')
 AND has_table_privilege(current_user,'portal_project_progress','SELECT')
 AND has_table_privilege(current_user,'portal_project_progress','INSERT')
 AND has_table_privilege(current_user,'portal_hosted_websites','SELECT')
 AND has_table_privilege(current_user,'portal_hosted_websites','INSERT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_hosted_websites',field,'UPDATE'))
      FROM unnest(ARRAY['address','revision','checked_at','result','failed_since','down','incident']) fields(field))
 AND has_table_privilege(current_user,'portal_hosted_domains','SELECT')
 AND has_table_privilege(current_user,'portal_hosted_domains','INSERT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_hosted_domains',field,'UPDATE'))
      FROM unnest(ARRAY['domain','revision','checked_at','state','www_state']) fields(field))
 AND NOT EXISTS (
   SELECT 1 FROM pg_roles role
   CROSS JOIN unnest(ARRAY['portal_hosted_websites','portal_hosted_domains']) hosted(table_name)
   WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
     has_any_column_privilege(role.oid,hosted.table_name,'REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
     OR has_table_privilege(role.oid,hosted.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN')
     OR has_column_privilege(role.oid,hosted.table_name,'request_id','UPDATE')
     OR has_column_privilege(role.oid,hosted.table_name,'client_id','UPDATE')))
 AND has_table_privilege(current_user,'portal_project_handoffs','SELECT')
 AND has_table_privilege(current_user,'portal_application_details','SELECT')
 AND has_function_privilege(current_user,'public.portal_refresh_application_details(text,text,text,uuid,text,text,text,text,text,text,text,text)','EXECUTE')
 AND has_table_privilege(current_user,'portal_project_feedback','SELECT')
 AND NOT EXISTS (
   SELECT 1 FROM pg_roles r
   CROSS JOIN unnest(ARRAY['portal_project_handoffs','portal_project_feedback','portal_application_details']) delivery(table_name)
   WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
     has_any_column_privilege(r.oid,delivery.table_name,'INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
     OR has_table_privilege(r.oid,delivery.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND has_table_privilege(current_user,'portal_proposals','SELECT')
 AND has_table_privilege(current_user,'portal_proposals','INSERT')
 AND has_table_privilege(current_user,'portal_proposal_visibility','SELECT')
 AND has_table_privilege(current_user,'portal_proposal_visibility','INSERT')
 AND has_table_privilege(current_user,'portal_proposal_acceptances','SELECT')
 AND has_table_privilege(current_user,'portal_proposal_acceptances','INSERT')
 AND has_table_privilege(current_user,'portal_proposal_declines','SELECT')
 AND has_table_privilege(current_user,'portal_proposal_declines','INSERT')
 AND has_table_privilege(current_user,'portal_proposal_reviews','SELECT')
 AND has_table_privilege(current_user,'portal_invoices','SELECT')
 AND has_table_privilege(current_user,'portal_invoices','INSERT')
 AND has_table_privilege(current_user,'portal_credit_transfers','SELECT')
 AND has_table_privilege(current_user,'portal_credit_transfers','INSERT')
 AND has_table_privilege(current_user,'portal_credit_revisions','SELECT')
 AND has_table_privilege(current_user,'portal_credit_revisions','INSERT')
 AND has_table_privilege(current_user,'portal_issue_reports','SELECT')
 AND has_table_privilege(current_user,'portal_issue_reports','INSERT')
 AND has_table_privilege(current_user,'portal_hosting_notice_receipts','SELECT')
 AND has_table_privilege(current_user,'portal_hosting_notice_receipts','INSERT')
 AND has_table_privilege(current_user,'portal_hosting_notice_decisions','SELECT')
 AND has_table_privilege(current_user,'portal_hosting_notice_decisions','INSERT')
 AND has_table_privilege(current_user,'portal_hosting_notice_follow_ups','SELECT')
 AND has_table_privilege(current_user,'portal_hosting_notice_follow_ups','INSERT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_hosting_notice_receipts',field,'UPDATE'))
      FROM unnest(ARRAY['attempt_count','last_attempt_at','submission_unconfirmed','sent_at']) fields(field))
 AND NOT has_column_privilege(current_user,'portal_hosting_notice_receipts','report_id','UPDATE')
 AND NOT has_any_column_privilege(current_user,'portal_hosting_notice_receipts','REFERENCES,INSERT WITH GRANT OPTION,SELECT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
 AND NOT has_table_privilege(current_user,'portal_hosting_notice_receipts','UPDATE,DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND has_table_privilege(current_user,'portal_hosting_notice_outcomes','SELECT')
 AND has_table_privilege(current_user,'portal_hosting_notice_outcomes','INSERT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_hosting_notice_outcomes',field,'UPDATE'))
      FROM unnest(ARRAY['attempt_count','state','state_changed_at']) fields(field))
 AND NOT (SELECT bool_or(has_column_privilege(current_user,'portal_hosting_notice_outcomes',field,'UPDATE'))
          FROM unnest(ARRAY['report_id','revision']) fields(field))
 AND NOT has_any_column_privilege(current_user,'portal_hosting_notice_outcomes','REFERENCES,INSERT WITH GRANT OPTION,SELECT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
 AND NOT has_table_privilege(current_user,'portal_hosting_notice_outcomes','UPDATE,DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND has_table_privilege(current_user,'portal_hosting_notice_statements','SELECT')
 AND has_table_privilege(current_user,'portal_hosting_notice_statements','INSERT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_hosting_notice_statements',field,'UPDATE'))
      FROM unnest(ARRAY['attempt_count','state','state_changed_at']) fields(field))
 AND NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid='public.portal_hosting_notice_statements'::regclass
     AND a.attnum>0 AND NOT a.attisdropped AND a.attname NOT IN ('attempt_count','state','state_changed_at')
     AND has_column_privilege(current_user,a.attrelid,a.attnum,'UPDATE'))
 AND NOT has_any_column_privilege(current_user,'portal_hosting_notice_statements','REFERENCES,INSERT WITH GRANT OPTION,SELECT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
 AND NOT has_table_privilege(current_user,'portal_hosting_notice_statements','UPDATE,DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 AND has_table_privilege(current_user,'portal_proposal_reviews','INSERT')
 AND has_table_privilege(current_user,'portal_proposal_reviews','UPDATE')
 AND NOT has_table_privilege(current_user,'portal_proposal_reviews','DELETE')
 AND NOT has_table_privilege(current_user,'portal_proposal_reviews','TRUNCATE')
 FROM pg_roles r WHERE r.rolname=current_user`, maintenanceFunctions).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	if err := CheckMembershipRecorder(ctx, pool); err != nil {
		return err
	}
	if err := checkWorkApprovalRole(ctx, pool); err != nil {
		return err
	}
	if err := checkWorkspaceRole(ctx, pool); err != nil {
		return err
	}
	if err := checkBillingRole(ctx, pool); err != nil {
		return err
	}
	return checkCompanyStripeRole(ctx, pool)
}

func checkWorkspaceRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT
 has_table_privilege(current_user,'portal_internal_funding_workspaces','SELECT')
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER'))
    AND (has_any_column_privilege(r.oid,'portal_internal_funding_workspaces','INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
         OR has_table_privilege(r.oid,'portal_internal_funding_workspaces','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND has_table_privilege(current_user,'portal_workspace_settings','SELECT')
 AND has_table_privilege(current_user,'portal_workspace_settings','INSERT')
 AND has_column_privilege(current_user,'portal_workspace_settings','display_name','UPDATE')
 AND has_column_privilege(current_user,'portal_workspace_settings','closed_at','UPDATE')
 AND has_table_privilege(current_user,'portal_project_content_inventory','INSERT')
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_any_column_privilege(r.oid,'portal_project_content_inventory','SELECT,UPDATE,REFERENCES,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_project_content_inventory','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND has_table_privilege(current_user,'portal_customer_introductions','SELECT')
 AND NOT EXISTS (
  SELECT 1 FROM unnest(ARRAY['client_id','kind','name','company','cvr','website','about']) col
  WHERE NOT has_column_privilege(current_user,'portal_customer_introductions',col,'INSERT'))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_column_privilege(r.oid,'portal_customer_introductions','answered_at','INSERT')
   OR has_any_column_privilege(r.oid,'portal_customer_introductions','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_customer_introductions','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND NOT EXISTS (
  SELECT 1 FROM unnest(ARRAY['portal_repository_connections','portal_repository_messages']) a(t)
  WHERE NOT has_table_privilege(current_user,a.t,'SELECT') OR NOT has_table_privilege(current_user,a.t,'DELETE'))
 AND NOT EXISTS (
  SELECT 1 FROM unnest(ARRAY['repository_id','owner_id','installation_id','app_id','client_id']) col
  WHERE NOT has_column_privilege(current_user,'portal_repository_connections',col,'INSERT'))
 AND has_column_privilege(current_user,'portal_repository_messages','id','INSERT')
 AND has_table_privilege(current_user,'portal_repository_check_days','SELECT')
 AND has_column_privilege(current_user,'portal_repository_check_days','app_id','INSERT')
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_column_privilege(r.oid,'portal_repository_check_days','check_day','INSERT')
   OR has_any_column_privilege(r.oid,'portal_repository_check_days','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_repository_check_days','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r CROSS JOIN (VALUES ('portal_repository_connections','connected_at'),('portal_repository_messages','handled_at')) a(t,set_by_database)
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_column_privilege(r.oid,a.t,a.set_by_database,'INSERT')
   OR has_any_column_privilege(r.oid,a.t,'UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,a.t,'DELETE WITH GRANT OPTION,TRUNCATE,TRIGGER,MAINTAIN')))
 AND has_table_privilege(current_user,'portal_website_materials','SELECT')
 AND has_table_privilege(current_user,'portal_website_materials','INSERT')
 AND has_table_privilege(current_user,'portal_website_photos','SELECT')
 AND has_table_privilege(current_user,'portal_website_photos','DELETE')
 AND NOT EXISTS (
  SELECT 1 FROM unnest(ARRAY['id','order_id','photo','description']) col
  WHERE NOT has_column_privilege(current_user,'portal_website_photos',col,'INSERT'))
 AND has_column_privilege(current_user,'portal_website_photos','photo','UPDATE')
 AND has_column_privilege(current_user,'portal_website_photos','description','UPDATE')
 AND has_table_privilege(current_user,'portal_website_materials_completions','SELECT')
 AND has_column_privilege(current_user,'portal_website_materials_completions','order_id','INSERT')
 AND NOT EXISTS (
  SELECT 1 FROM unnest(ARRAY['revision','business','services','contact','other','logo']) col
  WHERE NOT has_column_privilege(current_user,'portal_website_materials',col,'UPDATE'))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_column_privilege(r.oid,'portal_website_materials','order_id','UPDATE')
   OR has_any_column_privilege(r.oid,'portal_website_materials','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_website_materials','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_column_privilege(r.oid,'portal_website_photos','id','UPDATE')
   OR has_column_privilege(r.oid,'portal_website_photos','order_id','UPDATE')
   OR has_column_privilege(r.oid,'portal_website_photos','added_at','INSERT,UPDATE')
   OR has_any_column_privilege(r.oid,'portal_website_photos','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_website_photos','DELETE WITH GRANT OPTION,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_column_privilege(r.oid,'portal_website_materials_completions','completed_at','INSERT')
   OR has_any_column_privilege(r.oid,'portal_website_materials_completions','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_website_materials_completions','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_function_privilege(r.oid,'public.portal_remove_withdrawn_website_materials()','EXECUTE')))
 AND NOT EXISTS (SELECT 1 FROM unnest(ARRAY['portal_project_archives','portal_workspace_archives','portal_project_titles']) a(t)
   WHERE NOT has_table_privilege(current_user,a.t,'SELECT') OR EXISTS (
    SELECT 1 FROM pg_roles r WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
      has_any_column_privilege(r.oid,a.t,'INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
      OR has_table_privilege(r.oid,a.t,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))))
 AND (SELECT count(*)=86
  FROM pg_proc p JOIN pg_class w ON w.oid='public.portal_workspaces'::regclass
  WHERE p.oid IN ('public.portal_workspace_purge_state(text)'::regprocedure,
                 'public.portal_purge_closed_workspace(text,timestamptz,text,text,text)'::regprocedure,
                 'public.portal_operator_hosting_coverage(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz)'::regprocedure,
                 'public.portal_operator_hosting_periods(text,text,text,text,uuid,integer)'::regprocedure,
                 'public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz)'::regprocedure,
                 'public.portal_operator_maintenance_authorizations(text,text,text,text,uuid,integer)'::regprocedure,
                 'public.portal_authorize_maintenance(text,text,text,uuid,text,text,integer,text,text)'::regprocedure,
                 'public.portal_revoke_maintenance(text,text,text,uuid,text)'::regprocedure,
                 'public.portal_client_hosting_periods(text,text,text,uuid,integer)'::regprocedure,
                 'public.portal_client_maintenance_authorizations(text,text,text,uuid,integer)'::regprocedure,
                 'public.portal_automatic_consent(text,text)'::regprocedure,
                 'public.portal_automatic_allowed(text)'::regprocedure,
                 'public.portal_suggestion_registration(text,text,text,uuid,text,text,text,text,text,text)'::regprocedure,
                 'public.portal_suggestion_paid(text,text)'::regprocedure,
                 'public.portal_suggestion_enabled(text,text)'::regprocedure,
                 'public.portal_suggestion_window(text,timestamptz)'::regprocedure,
                 'public.portal_suggestion_pause(text,bigint,text)'::regprocedure,
                 'public.portal_suggestion_notice_current(bigint,boolean)'::regprocedure,
                 'public.portal_question_history()'::regprocedure,
                 'public.portal_pending_question(text)'::regprocedure,
                 'public.portal_review_question(text,bigint,text,text,text,bigint)'::regprocedure,
                 'public.portal_ask_work(text,bigint,text,bigint,text,text,bigint,text)'::regprocedure,
                 'public.portal_answer_question(text,text,text,text,uuid,bigint,text,boolean,text)'::regprocedure,
                 'public.portal_delivery_history(timestamptz)'::regprocedure,
                 'public.portal_apply_delivery(text,bigint,text,text,text,text,text,text,text,text,text,text,text)'::regprocedure,
                 'public.portal_answer_delivery(text,text,text,text,uuid,bigint,text,text,text,text,bigint,bigint)'::regprocedure,
                 'public.portal_work_candidates(text[])'::regprocedure,
                 'public.portal_claim_work(text,text,text,text,text,text,bigint,bigint,bigint)'::regprocedure,
                 'public.portal_renew_work(text,bigint,text,bigint,text,bigint)'::regprocedure,
                 'public.portal_release_work(text,bigint,text,bigint,text,text,text)'::regprocedure,
                 'public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint)'::regprocedure,
                 'public.portal_current_work(text)'::regprocedure,
                 'public.portal_approved_delivery_record(text,bigint)'::regprocedure,
                 'public.portal_work_time(text)'::regprocedure,
                 'public.portal_pace_funded_time(text,text)'::regprocedure,
                 'public.portal_project_handoff_candidate(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid)'::regprocedure,
                 'public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text)'::regprocedure,
                 'public.portal_confirm_handoff_and_queue_review(text,text,text,text,uuid,bigint,bigint,text,text)'::regprocedure,
                 'public.portal_review_invitation_candidates(text)'::regprocedure,
                 'public.portal_prepare_review_invitation(uuid,text,text,boolean)'::regprocedure,
                 'public.portal_finish_review_invitation(uuid,integer,boolean)'::regprocedure,
                 'public.portal_project_closeout_candidate(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_project_closeout_note(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_record_project_closeout(text,text,text,text,uuid,bigint,text,text,text,boolean)'::regprocedure,
                 'public.portal_project_queue_status(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_next_work_review(text)'::regprocedure,
                 'public.portal_record_work_review(text,text,text,text,text,text)'::regprocedure,
                 'public.portal_work_stops(text,text,text,uuid)'::regprocedure,
                 'public.portal_work_pause_state(text,text,text,uuid)'::regprocedure,
                 'public.portal_customer_work_paused(text,text,text,uuid)'::regprocedure,
                 'public.portal_set_work_pause(text,text,text,uuid,text,bigint,text,boolean)'::regprocedure,
                 'public.portal_agent_history(text,text,text,uuid)'::regprocedure,
                 'public.portal_agent_notices()'::regprocedure,
                 'public.portal_answer_work_stop(text,text,text,uuid,text,bigint,text,text)'::regprocedure,
                 'public.portal_customer_work_reply(text,text,text,uuid)'::regprocedure,
                 'public.portal_pace_review_state(text,text,text,uuid)'::regprocedure,
                 'public.portal_record_pace_review(text,text,text,uuid,bigint,text,text,text)'::regprocedure,
                 'public.portal_pace_release_state(text,text,text,uuid)'::regprocedure,
                 'public.portal_release_pace_feature(text,text,text,uuid,bigint,integer,text,text)'::regprocedure,
                 'public.portal_pace_work_facts(text,timestamptz)'::regprocedure,
                 'public.portal_pace_read_revision(text)'::regprocedure,
                 'public.portal_order_work_start(text,text,text,text,text,uuid)'::regprocedure,
                 'public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid)'::regprocedure,
                 'public.portal_operator_request_wait_minutes(text,text,text,text,text,uuid)'::regprocedure,
                 'public.portal_technical_hold_timing(text,timestamptz,timestamptz,text,text,uuid)'::regprocedure,
                 'public.portal_technical_hold_request_minutes(text,text,text,text,text,uuid)'::regprocedure,
                 'public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text)'::regprocedure,
                 'public.portal_project_code(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_project_collection(text,text,text,text,uuid,boolean)'::regprocedure,
                 'public.portal_operator_project_content_inventory(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_customer_project_content(text,text,text,text,uuid)'::regprocedure,
                 'public.portal_project_delete_preview(text,text,text,uuid)'::regprocedure,
                 'public.portal_archive_project(text,text,text,uuid,boolean)'::regprocedure,
                 'public.portal_archive_workspace(text,text,uuid,text,timestamptz)'::regprocedure,
                 'public.portal_lock_workspace_projects(text[])'::regprocedure,
                 'public.portal_lock_project_workspace(text,text)'::regprocedure,
                 'public.portal_confirm_company_end(text,text,timestamptz)'::regprocedure,
                 'public.portal_project_close_reason(text)'::regprocedure,
                 'public.portal_edit_project(text,text,text,uuid,integer,integer,integer,text,text,text,text,text[],text)'::regprocedure,
                 'public.portal_edit_workspace(text,text,uuid,text,text,text,bigint,text,text,text)'::regprocedure,
                 'public.portal_project_delete_state(text,text,text,uuid)'::regprocedure,
                 'public.portal_delete_project(text,text,text,uuid,text)'::regprocedure,
                 'public.portal_lock_company_workspace()'::regprocedure,
                 'public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text)'::regprocedure)
    AND has_function_privilege(current_user,p.oid,'EXECUTE')
    AND p.proowner=w.relowner AND p.prokind='f' AND p.prosecdef
    AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']||
        CASE WHEN p.oid='public.portal_project_collection(text,text,text,text,uuid,boolean)'::regprocedure
             THEN ARRAY['jit=off'] ELSE ARRAY[]::text[] END
    AND NOT EXISTS (SELECT 1 FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
                    WHERE acl.grantee=0 AND acl.privilege_type='EXECUTE')
    AND NOT EXISTS (SELECT 1 FROM pg_roles r
     WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER'))
       AND has_function_privilege(r.oid,p.oid,'EXECUTE WITH GRANT OPTION')))
 AND (SELECT count(*)=2
  FROM pg_proc p JOIN pg_class w ON w.oid='public.portal_work_events'::regclass
  WHERE p.oid IN (
    'public.portal_completed_operator_waits(text,text,timestamptz,timestamptz)'::regprocedure,
    'public.portal_completed_work_holds(text,text,timestamptz,timestamptz,text)'::regprocedure)
    AND p.proowner=w.relowner AND p.prokind='f' AND NOT p.prosecdef AND p.provolatile='s'
    AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp'])
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_column_privilege(r.oid,'portal_workspace_settings','workspace_id','UPDATE')
   OR has_column_privilege(r.oid,'portal_workspace_settings','signed_up_at','UPDATE')
   OR has_any_column_privilege(r.oid,'portal_workspace_settings','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_workspace_settings','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))
 AND has_table_privilege(current_user,'portal_customer_deletions','SELECT')
 AND has_table_privilege(current_user,'portal_customer_deletions','INSERT')
 AND has_column_privilege(current_user,'portal_customer_deletions','confirmed_at','UPDATE')
 AND has_table_privilege(current_user,'portal_review_invitation_opt_outs','SELECT')
 AND has_table_privilege(current_user,'portal_review_invitation_opt_outs','INSERT')
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles r
  WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
   has_any_column_privilege(r.oid,'portal_review_invitation_opt_outs','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_table_privilege(r.oid,'portal_review_invitation_opt_outs','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_any_column_privilege(r.oid,'portal_review_invitation_queue','SELECT,INSERT,UPDATE,REFERENCES')
   OR has_table_privilege(r.oid,'portal_review_invitation_queue','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_function_privilege(r.oid,'public.portal_queue_verified_review_invitation()','EXECUTE')
   OR has_function_privilege(r.oid,'public.portal_lock_review_invitation_objection()','EXECUTE')
   OR has_function_privilege(r.oid,'public.portal_remove_review_invitation_preference()','EXECUTE')))
 AND NOT EXISTS (SELECT 1 FROM pg_roles r
   WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND (
     EXISTS (SELECT 1 FROM information_schema.columns c
       WHERE c.table_schema='public' AND c.table_name='portal_customer_deletions'
         AND c.column_name<>'confirmed_at'
         AND has_column_privilege(r.oid,'public.portal_customer_deletions'::regclass,c.column_name::text,'UPDATE'))
     OR has_any_column_privilege(r.oid,'portal_customer_deletions','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
     OR has_table_privilege(r.oid,'portal_customer_deletions','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))`).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	return nil
}

// Service, billing and audit tables the web runtime only reads and appends to,
// and the billing state tables it also updates. None allows deletion or
// delegation.
var (
	billingFixedTables = []string{"portal_orders", "portal_feedback_follow_ups", "portal_project_progress_notes", "portal_project_progress_answers", "portal_code_downloads", "portal_code_snapshots", "portal_work_targets", "portal_order_pace_choices", "portal_numina_contacts", "portal_stripe_events", "portal_order_ends", "portal_card_cancellations", "portal_earlier_order_ends", "portal_earlier_card_cancellations", "portal_charge_reversals", "portal_card_money", "portal_card_refund_observations", "portal_order_withdrawals", "portal_withdrawal_cancellations", "portal_order_completions", "portal_withdrawal_settlements", "portal_mail_outbox", "portal_mail_deliveries", "portal_workspace_invitation_deliveries", "portal_launch_places", "portal_order_addons", "portal_request_closures", "portal_addon_ends", "portal_addon_removals", "portal_operator_audit", "portal_workspaces", "portal_service_fulfillments", "portal_service_consumers", "portal_appointment_reservations", "portal_appointment_revisions", "portal_appointment_introductions", "portal_appointment_introduction_cancellations", "portal_appointment_calendar_intents", "portal_appointment_calendar_observations", "portal_customer_account_closures", "portal_appointment_calendar_attempts", "portal_appointment_calendar_removals", "portal_pace_changes", "portal_pace_agreements", "portal_pace_withdrawals", "portal_pace_mail_deliveries", "portal_pace_notice_receipts", "portal_card_pace_intents", "portal_card_pace_applications", "portal_card_pace_reversions", "portal_card_pace_reversion_applications"}
	billingStateTables = []string{"portal_account_expiry_warnings", "portal_account_expiry_receipts", "portal_order_charges", "portal_card_checkouts", "portal_card_checkout_preparations", "portal_invoice_mails", "portal_offer_mails", "portal_progress_mails", "portal_code_mails", "portal_operator_mails", "portal_work_notices"}
)

// CheckPreviewReceiptRole denies all access to historical receipts, including
// access through assumable roles.
func CheckPreviewReceiptRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT
 NOT EXISTS (SELECT 1 FROM pg_roles r
    WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER'))
      AND has_any_column_privilege(r.oid,'portal_preview_receipts','SELECT,INSERT'))
 AND NOT EXISTS (SELECT 1 FROM pg_roles r
    WHERE (r.rolname=current_user OR pg_has_role(current_user,r.oid,'MEMBER')) AND
      (has_any_column_privilege(r.oid,'portal_preview_receipts','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
       OR has_table_privilege(r.oid,'portal_preview_receipts','DELETE,TRUNCATE,TRIGGER,MAINTAIN')))`).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	return nil
}

// checkBillingRole requires SELECT/INSERT on every billing table and UPDATE on
// the state tables only. Fixed tables are never changed, and nothing is
// deleted, directly, by delegation or assumable role.
func checkBillingRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT
 (SELECT bool_and(has_table_privilege(current_user,table_name,privilege))
  FROM unnest($1::text[]||$2::text[]) table_name
  CROSS JOIN unnest(ARRAY['SELECT','INSERT']) privilege)
 AND (SELECT bool_and(has_table_privilege(current_user,table_name,'UPDATE')) FROM unnest($2::text[]) table_name)
 AND has_table_privilege(current_user,'portal_workspace_invitation_notices','SELECT')
 AND has_table_privilege(current_user,'portal_workspace_invitation_notices','INSERT')
 AND has_column_privilege(current_user,'portal_workspace_invitation_notices','last_attempt_at','UPDATE')
 AND has_column_privilege(current_user,'portal_workspace_invitation_notices','attempt_count','UPDATE')
 AND has_column_privilege(current_user,'portal_workspace_invitation_notices','submission_unconfirmed','UPDATE')
 AND has_column_privilege(current_user,'portal_workspace_invitation_notices','operator_retry','UPDATE')
 AND has_table_privilege(current_user,'portal_order_mail_retries','SELECT')
 AND has_table_privilege(current_user,'portal_order_mail_retries','INSERT')
 AND has_column_privilege(current_user,'portal_order_mail_retries','failed_attempts','UPDATE')
 AND has_column_privilege(current_user,'portal_order_mail_retries','retry_at','UPDATE')
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles role WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
   has_any_column_privilege(role.oid,'portal_order_mail_retries','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_table_privilege(role.oid,'portal_order_mail_retries','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR EXISTS (SELECT 1 FROM unnest(ARRAY['outbox_id','pace_change_id','pace_withdrawal_id','message_key']) immutable(column_name)
    WHERE has_column_privilege(role.oid,'portal_order_mail_retries',immutable.column_name,'UPDATE'))))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles role WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
   has_any_column_privilege(role.oid,'portal_workspace_invitation_notices','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_table_privilege(role.oid,'portal_workspace_invitation_notices','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR EXISTS (SELECT 1 FROM unnest(ARRAY['invitation_digest','native_setup','recipient','language','sign_in_url']) immutable(column_name)
    WHERE has_column_privilege(role.oid,'portal_workspace_invitation_notices',immutable.column_name,'UPDATE'))))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles role WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
   EXISTS (SELECT 1 FROM unnest($1::text[]) fixed(table_name)
    WHERE has_any_column_privilege(role.oid,fixed.table_name,'UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION'))
   OR EXISTS (SELECT 1 FROM unnest($2::text[]) state(table_name)
    WHERE has_any_column_privilege(role.oid,state.table_name,'REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION'))
   OR EXISTS (SELECT 1 FROM unnest($1::text[]||$2::text[]) billing(table_name)
    WHERE has_table_privilege(role.oid,billing.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))))`, append(billingFixedTables, "portal_suggestion_events"), append(billingStateTables, "portal_agent_mails")).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	return nil
}

func checkCompanyStripeRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT has_table_privilege(current_user,'portal_company_stripe_checkouts','SELECT')
 AND has_table_privilege(current_user,'portal_company_stripe_invoices','SELECT')
 AND has_table_privilege(current_user,'portal_company_stripe_checkout_intents','SELECT')
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_company_stripe_checkouts',column_name,'INSERT')) FROM unnest($1::text[]) column_name)
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_company_stripe_checkouts',column_name,'UPDATE')) FROM unnest($2::text[]) column_name)
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_company_stripe_invoices',column_name,'INSERT')) FROM unnest($3::text[]) column_name)
 AND (SELECT bool_and(has_column_privilege(current_user,'portal_company_stripe_checkout_intents',column_name,'INSERT')) FROM unnest($4::text[]) column_name)
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles role
  WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
   has_table_privilege(role.oid,'portal_company_stripe_checkouts','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_table_privilege(role.oid,'portal_company_stripe_invoices','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_table_privilege(role.oid,'portal_company_stripe_checkout_intents','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_any_column_privilege(role.oid,'portal_company_stripe_checkouts','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_any_column_privilege(role.oid,'portal_company_stripe_invoices','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR has_any_column_privilege(role.oid,'portal_company_stripe_checkout_intents','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
   OR EXISTS (SELECT 1 FROM pg_attribute attr
    WHERE attr.attrelid='public.portal_company_stripe_checkout_intents'::regclass AND attr.attnum>0 AND NOT attr.attisdropped
      AND NOT attr.attname=ANY($4) AND has_column_privilege(role.oid,attr.attrelid,attr.attnum,'INSERT'))
   OR EXISTS (SELECT 1 FROM pg_attribute attr
    WHERE attr.attrelid='public.portal_company_stripe_invoices'::regclass AND attr.attnum>0 AND NOT attr.attisdropped
      AND NOT attr.attname=ANY($3) AND has_column_privilege(role.oid,attr.attrelid,attr.attnum,'INSERT'))
   OR EXISTS (SELECT 1 FROM pg_attribute attr
    WHERE attr.attrelid='public.portal_company_stripe_checkouts'::regclass AND attr.attnum>0 AND NOT attr.attisdropped
      AND ((NOT attr.attname=ANY($1) AND has_column_privilege(role.oid,attr.attrelid,attr.attnum,'INSERT'))
        OR (NOT attr.attname=ANY($2) AND has_column_privilege(role.oid,attr.attrelid,attr.attnum,'UPDATE'))))))`,
		[]string{"session_id", "order_id", "purpose", "attempt", "checkout_url", "expires_at", "state"},
		[]string{"state", "paid_at", "subscription_id"},
		[]string{"invoice_id", "session_id", "billing_month", "amount_minor", "paid_at"},
		[]string{"order_id", "purpose", "attempt", "stripe_key", "selection", "expected_minor"}).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	return nil
}

// checkWorkApprovalRole distinguishes immutable evidence from the two mutable
// pointer columns. Assumable or delegated authority cannot bypass this boundary.
// Nothing here reads work targets and events or adds a target yet. A later release
// that grants those must not stop this one from starting. Adding an event stays
// refused: only the queue's calls add one, under the lease slot.
func checkWorkApprovalRole(ctx context.Context, pool queryRower) error {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT
 (SELECT bool_and(has_table_privilege(current_user,table_name,privilege))
  FROM unnest(ARRAY['portal_work_approvals','portal_work_revocations','portal_work_current']) table_name
  CROSS JOIN unnest(ARRAY['SELECT','INSERT']) privilege)
 AND has_column_privilege(current_user,'portal_work_current','approval_id','UPDATE')
 AND has_column_privilege(current_user,'portal_work_current','generation','UPDATE')
 AND has_table_privilege(current_user,'portal_work_queue_revision','SELECT')
 AND has_function_privilege(current_user,'public.portal_lock_work_queue_revision(bigint)','EXECUTE')
 AND has_function_privilege(current_user,'public.portal_pace_funding(text,text,timestamptz)','EXECUTE')
 AND has_function_privilege(current_user,'public.portal_pace_pricing(text,text,timestamptz)','EXECUTE')
 AND EXISTS (
  SELECT 1 FROM pg_proc p JOIN pg_class revision ON revision.oid='public.portal_work_queue_revision'::regclass
  WHERE p.oid='public.portal_lock_work_queue_revision(bigint)'::regprocedure
   AND p.proowner=revision.relowner AND p.prorettype='boolean'::regtype
   AND p.prokind='f' AND p.prosecdef AND p.provolatile='v'
   AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']
   AND NOT EXISTS (SELECT 1 FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
                   WHERE acl.grantee=0 AND acl.privilege_type='EXECUTE'))
 AND (
  SELECT count(*)=2 FROM (VALUES
    ('public.portal_pace_funding(text,text,timestamptz)'::regprocedure,'TABLE(tier text, payment_order text, period text)'),
    ('public.portal_pace_pricing(text,text,timestamptz)'::regprocedure,'TABLE(addon_id text, gross_minor bigint)')
  ) expected(routine,return_type)
  JOIN pg_proc p ON p.oid=expected.routine
  JOIN pg_class orders ON orders.oid='public.portal_orders'::regclass
  WHERE p.proowner=orders.relowner
   AND pg_get_function_result(p.oid)=expected.return_type
   AND p.prokind='f' AND NOT p.prosecdef AND p.provolatile='s'
   AND p.proconfig=ARRAY['search_path=pg_catalog, pg_temp']
   AND NOT EXISTS (SELECT 1 FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
                   WHERE acl.grantee=0 AND acl.privilege_type='EXECUTE'))
 AND NOT EXISTS (
  SELECT 1 FROM pg_roles role WHERE (role.rolname=current_user OR pg_has_role(current_user,role.oid,'MEMBER')) AND (
   EXISTS (SELECT 1 FROM unnest(ARRAY['portal_work_approvals','portal_work_revocations']) immutable(table_name)
    WHERE has_any_column_privilege(role.oid,immutable.table_name,'UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION')
     OR has_table_privilege(role.oid,immutable.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
   OR has_any_column_privilege(role.oid,'portal_work_current','REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION,UPDATE WITH GRANT OPTION')
   OR has_column_privilege(role.oid,'portal_work_current','request_id','UPDATE')
   OR has_column_privilege(role.oid,'portal_work_current','client_id','UPDATE')
   OR has_table_privilege(role.oid,'portal_work_current','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR has_any_column_privilege(role.oid,'portal_work_queue_revision','INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
   OR has_table_privilege(role.oid,'portal_work_queue_revision','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
   OR EXISTS (SELECT 1 FROM unnest(ARRAY['portal_work_lease_slot','portal_work_leases','portal_pace_releases','portal_delivery_checks','portal_delivery_answers','portal_question_drafts','portal_question_reviews','portal_work_replies','portal_work_pauses']) lease(table_name)
    WHERE has_any_column_privilege(role.oid,lease.table_name,'SELECT,INSERT,UPDATE,REFERENCES')
       OR has_table_privilege(role.oid,lease.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
   OR EXISTS (SELECT 1 FROM (VALUES ('portal_work_targets','UPDATE,REFERENCES,SELECT WITH GRANT OPTION,INSERT WITH GRANT OPTION'),
                                    ('portal_work_events','INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')) work(table_name,refused)
    WHERE has_any_column_privilege(role.oid,work.table_name,work.refused)
       OR has_table_privilege(role.oid,work.table_name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
   OR EXISTS (SELECT 1 FROM unnest($1::text[]) AS lease(signature)
    WHERE has_function_privilege(role.oid,lease.signature,'EXECUTE'))
   OR has_function_privilege(role.oid,'public.portal_lock_work_queue_revision(bigint)','EXECUTE WITH GRANT OPTION')
   OR has_function_privilege(role.oid,'public.portal_pace_funding(text,text,timestamptz)','EXECUTE WITH GRANT OPTION')
   OR has_function_privilege(role.oid,'public.portal_pace_pricing(text,text,timestamptz)','EXECUTE WITH GRANT OPTION')
   OR has_function_privilege(role.oid,'public.portal_record_work_queue_revision()','EXECUTE')))`, ownerOnlyFunctions).Scan(&allowed)
	if err != nil || !allowed {
		return ErrDenied
	}
	return nil
}
