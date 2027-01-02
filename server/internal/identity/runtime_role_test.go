package identity

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Changes live only inside a rolled-back fixture transaction, never in another
// package's runtime session. Real database/role names are refused before connect.
func TestRuntimeDatabasePrivileges(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(os.Getenv("PORTAL_TEST_MIGRATION_DATABASE_URL"))
	if err != nil || cfg.ConnConfig.Database != "portal_identity_test" || cfg.ConnConfig.User != "portal_migrator" {
		t.Fatal("fresh fixture migration URL is required")
	}
	migrator, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if err := MigrateWithRuntimeRole(ctx, migrator, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	ownerCfg := cfg.ConnConfig.Copy()
	ownerCfg.User = "portal_fixture_owner"
	owner, err := pgx.ConnectConfig(ctx, ownerCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.Close(ctx); err != nil {
			t.Error("fixture owner connection cleanup failed")
		}
	}()
	type privilegeCase struct {
		name, setup string
		allowed     bool
	}
	cases := []privilegeCase{
		{"restricted", "SET ROLE portal_runtime", true},
		{"missing website read", "REVOKE SELECT ON portal_hosted_websites FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing website insert", "REVOKE INSERT ON portal_hosted_websites FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing website result update", "REVOKE UPDATE(result) ON portal_hosted_websites FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable website project", "GRANT UPDATE(request_id) ON portal_hosted_websites TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable website", "GRANT DELETE ON portal_hosted_websites TO portal_runtime; SET ROLE portal_runtime", false},
		{"delegated website address", "GRANT UPDATE(address) ON portal_hosted_websites TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"assumable website workspace", "CREATE ROLE portal_fixture_website_editor NOLOGIN; GRANT UPDATE(client_id) ON portal_hosted_websites TO portal_fixture_website_editor; GRANT portal_fixture_website_editor TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing hosted domain read", "REVOKE SELECT ON portal_hosted_domains FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosted domain insert", "REVOKE INSERT ON portal_hosted_domains FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosted domain update", "REVOKE UPDATE(domain) ON portal_hosted_domains FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosted domain state update", "REVOKE UPDATE(www_state) ON portal_hosted_domains FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosted domain project", "GRANT UPDATE(request_id) ON portal_hosted_domains TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable hosted domain", "GRANT DELETE ON portal_hosted_domains TO portal_runtime; SET ROLE portal_runtime", false},
		{"delegated hosted domain", "GRANT UPDATE(domain) ON portal_hosted_domains TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"assumable hosted domain workspace", "CREATE ROLE portal_fixture_domain_editor NOLOGIN; GRANT UPDATE(client_id) ON portal_hosted_domains TO portal_fixture_domain_editor; GRANT portal_fixture_domain_editor TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"readable Pace releases", "GRANT SELECT ON portal_pace_releases TO portal_runtime; SET ROLE portal_runtime", false},
		{"writable Pace releases", "GRANT INSERT ON portal_pace_releases TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing Pace release state", "REVOKE EXECUTE ON FUNCTION portal_pace_release_state(text,text,text,uuid) FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public Pace release", "GRANT EXECUTE ON FUNCTION portal_release_pace_feature(text,text,text,uuid,bigint,integer,text,text) TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated Pace facts", "GRANT EXECUTE ON FUNCTION portal_pace_work_facts(text,timestamptz) TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"unconfined Pace text reader", "ALTER FUNCTION portal_pace_read_revision(text) SET search_path=public,pg_temp; SET ROLE portal_runtime", false},
		{"missing operator request wait reader", "REVOKE EXECUTE ON FUNCTION " + operatorRequestWaitMinutesFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public operator request wait reader", "GRANT EXECUTE ON FUNCTION " + operatorRequestWaitMinutesFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated operator request wait reader", "GRANT EXECUTE ON FUNCTION " + operatorRequestWaitMinutesFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"unconfined operator wait helper", "ALTER FUNCTION " + completedOperatorWaitsFunction + " SET search_path=public,pg_temp; SET ROLE portal_runtime", false},
		{"assumable operator wait helper", "CREATE ROLE portal_fixture_wait_reader NOLOGIN; GRANT EXECUTE ON FUNCTION " + completedOperatorWaitsFunction + " TO portal_fixture_wait_reader; GRANT portal_fixture_wait_reader TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing technical hold report", "REVOKE EXECUTE ON FUNCTION " + technicalHoldTimingFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public technical hold report", "GRANT EXECUTE ON FUNCTION " + technicalHoldTimingFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"missing technical hold request reader", "REVOKE EXECUTE ON FUNCTION " + technicalHoldRequestMinutesFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public technical hold request reader", "GRANT EXECUTE ON FUNCTION " + technicalHoldRequestMinutesFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated technical hold request reader", "GRANT EXECUTE ON FUNCTION " + technicalHoldRequestMinutesFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"readable hold intervals", "GRANT EXECUTE ON FUNCTION " + completedWorkHoldsFunction + " TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting report INSERT", "REVOKE INSERT ON portal_issue_reports FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting report", "GRANT UPDATE(reason) ON portal_issue_reports TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable hosting report", "GRANT DELETE ON portal_issue_reports TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting receipt INSERT", "REVOKE INSERT ON portal_hosting_notice_receipts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting receipt delivery update", "REVOKE UPDATE(sent_at) ON portal_hosting_notice_receipts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting receipt reference", "GRANT UPDATE(report_id) ON portal_hosting_notice_receipts TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable hosting receipt", "GRANT DELETE ON portal_hosting_notice_receipts TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting decision INSERT", "REVOKE INSERT ON portal_hosting_notice_decisions FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting decision", "GRANT UPDATE(facts) ON portal_hosting_notice_decisions TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable hosting decision", "GRANT DELETE ON portal_hosting_notice_decisions TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting follow-up INSERT", "REVOKE INSERT ON portal_hosting_notice_follow_ups FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting follow-up", "GRANT UPDATE(note) ON portal_hosting_notice_follow_ups TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable hosting follow-up", "GRANT DELETE ON portal_hosting_notice_follow_ups TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting outcome delivery update", "REVOKE UPDATE(state) ON portal_hosting_notice_outcomes FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting outcome revision", "GRANT UPDATE(revision) ON portal_hosting_notice_outcomes TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing hosting statement delivery update", "REVOKE UPDATE(state) ON portal_hosting_notice_statements FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting statement recipient", "GRANT UPDATE(recipient_sha256) ON portal_hosting_notice_statements TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable hosting statement text", "GRANT UPDATE(body) ON portal_hosting_notice_statements TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing test checkout state update", "REVOKE UPDATE(state) ON portal_company_stripe_checkouts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing test checkout attempt insert", "REVOKE INSERT(stripe_key) ON portal_company_stripe_checkout_intents FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable test checkout attempt", "GRANT UPDATE(selection) ON portal_company_stripe_checkout_intents TO portal_runtime; SET ROLE portal_runtime", false},
		{"test checkout starting as paid", "GRANT INSERT(paid_at) ON portal_company_stripe_checkouts TO portal_runtime; SET ROLE portal_runtime", false},
		{"test checkout order reassignment", "GRANT UPDATE(order_id) ON portal_company_stripe_checkouts TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable test checkout", "GRANT DELETE ON portal_company_stripe_checkouts TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing test invoice insert", "REVOKE INSERT(billing_month) ON portal_company_stripe_invoices FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable test invoice", "GRANT UPDATE(amount_minor) ON portal_company_stripe_invoices TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable sign-up time", "GRANT UPDATE(signed_up_at) ON portal_workspace_settings TO portal_runtime; SET ROLE portal_runtime", false},
		{"direct content inventory read", "GRANT SELECT ON portal_project_content_inventory TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing customer content reader", "REVOKE EXECUTE ON FUNCTION " + customerProjectContentFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public customer content reader", "GRANT EXECUTE ON FUNCTION " + customerProjectContentFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"missing approved delivery record", "REVOKE EXECUTE ON FUNCTION " + approvedDeliveryRecordFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public approved delivery record", "GRANT EXECUTE ON FUNCTION " + approvedDeliveryRecordFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated approved delivery record", "GRANT EXECUTE ON FUNCTION " + approvedDeliveryRecordFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"public content inventory function", "GRANT EXECUTE ON FUNCTION public.portal_operator_project_content_inventory(text,text,text,text,uuid) TO PUBLIC; SET ROLE portal_runtime", false},
		{"missing customer introduction", "REVOKE INSERT(about) ON portal_customer_introductions FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable customer introduction", "GRANT UPDATE(name) ON portal_customer_introductions TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable customer introduction", "GRANT DELETE ON portal_customer_introductions TO portal_runtime; SET ROLE portal_runtime", false},
		{"supplied customer introduction date", "GRANT INSERT(answered_at) ON portal_customer_introductions TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing repository connection", "REVOKE INSERT(client_id) ON portal_repository_connections FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing repository disconnection", "REVOKE DELETE ON portal_repository_connections FROM portal_runtime; SET ROLE portal_runtime", false},
		{"repository moved to another workspace", "GRANT UPDATE(client_id) ON portal_repository_connections TO portal_runtime; SET ROLE portal_runtime", false},
		{"supplied repository message time", "GRANT INSERT(handled_at) ON portal_repository_messages TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing repository attempt insert", "REVOKE INSERT(app_id) ON portal_repository_check_days FROM portal_runtime; SET ROLE portal_runtime", false},
		{"supplied repository attempt day", "GRANT INSERT(check_day) ON portal_repository_check_days TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable repository attempt", "GRANT DELETE ON portal_repository_check_days TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing website materials update", "REVOKE UPDATE(contact) ON portal_website_materials FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing logo replacement", "REVOKE UPDATE(logo) ON portal_website_materials FROM portal_runtime; SET ROLE portal_runtime", false},
		{"website materials order reassignment", "GRANT UPDATE(order_id) ON portal_website_materials TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable website materials", "GRANT DELETE ON portal_website_materials TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing photo replacement", "REVOKE UPDATE(photo) ON portal_website_photos FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing photo removal", "REVOKE DELETE ON portal_website_photos FROM portal_runtime; SET ROLE portal_runtime", false},
		{"website photo order reassignment", "GRANT UPDATE(order_id) ON portal_website_photos TO portal_runtime; SET ROLE portal_runtime", false},
		{"supplied website photo date", "GRANT INSERT(added_at) ON portal_website_photos TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing website materials confirmation", "REVOKE INSERT(order_id) ON portal_website_materials_completions FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable website materials confirmation", "GRANT UPDATE(completed_at) ON portal_website_materials_completions TO portal_runtime; SET ROLE portal_runtime", false},
		{"supplied website materials confirmation date", "GRANT INSERT(completed_at) ON portal_website_materials_completions TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable sign-up time", "CREATE ROLE portal_fixture_delete_mutator NOLOGIN; GRANT UPDATE(signed_up_at) ON portal_workspace_settings TO portal_fixture_delete_mutator; GRANT portal_fixture_delete_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing expiry warning read", "REVOKE SELECT ON portal_account_expiry_warnings FROM portal_runtime; SET ROLE portal_runtime", false},
		{"erasable expiry receipt", "GRANT DELETE ON portal_account_expiry_receipts TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable provider organization", "GRANT UPDATE(provider_organization) ON portal_customer_deletions TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable provider creation time", "GRANT UPDATE(provider_created_at) ON portal_customer_deletions TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable provider organization", "CREATE ROLE portal_fixture_delete_mutator NOLOGIN; GRANT UPDATE(provider_organization) ON portal_customer_deletions TO portal_fixture_delete_mutator; GRANT portal_fixture_delete_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable provider creation time", "CREATE ROLE portal_fixture_delete_mutator NOLOGIN; GRANT UPDATE(provider_created_at) ON portal_customer_deletions TO portal_fixture_delete_mutator; GRANT portal_fixture_delete_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing review preference INSERT", "REVOKE INSERT ON portal_review_invitation_opt_outs FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable review preference", "GRANT UPDATE(subject) ON portal_review_invitation_opt_outs TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable review preference DELETE", "CREATE ROLE portal_fixture_preference_mutator NOLOGIN; GRANT DELETE ON portal_review_invitation_opt_outs TO portal_fixture_preference_mutator; GRANT portal_fixture_preference_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"public review preference removal", "GRANT EXECUTE ON FUNCTION portal_remove_review_invitation_preference() TO PUBLIC; SET ROLE portal_runtime", false},
		{"readable invitation queue", "GRANT SELECT(subject) ON portal_review_invitation_queue TO portal_runtime; SET ROLE portal_runtime", false},
		{"writable invitation queue", "GRANT INSERT ON portal_review_invitation_queue TO portal_runtime; SET ROLE portal_runtime", false},
		{"public invitation queue trigger", "GRANT EXECUTE ON FUNCTION portal_queue_verified_review_invitation() TO PUBLIC; SET ROLE portal_runtime", false},
		{"missing reviewed handoff queue function", "REVOKE EXECUTE ON FUNCTION " + reviewInvitationQueueFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public reviewed handoff queue function", "GRANT EXECUTE ON FUNCTION " + reviewInvitationQueueFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"missing revision lock", "REVOKE EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint) FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public revision lock", "GRANT EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint) TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated revision lock", "GRANT EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint) TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"revision lock search path", "ALTER FUNCTION public.portal_lock_work_queue_revision(bigint) SET search_path=public,pg_temp; SET ROLE portal_runtime", false},
		{"missing Pace funding reader", "REVOKE EXECUTE ON FUNCTION " + paceFundingFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public Pace funding reader", "GRANT EXECUTE ON FUNCTION " + paceFundingFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated Pace funding reader", "GRANT EXECUTE ON FUNCTION " + paceFundingFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"privileged Pace funding reader", "ALTER FUNCTION " + paceFundingFunction + " SECURITY DEFINER; SET ROLE portal_runtime", false},
		{"missing Pace pricing reader", "REVOKE EXECUTE ON FUNCTION " + pacePricingFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public Pace pricing reader", "GRANT EXECUTE ON FUNCTION " + pacePricingFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated Pace pricing reader", "GRANT EXECUTE ON FUNCTION " + pacePricingFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"privileged Pace pricing reader", "ALTER FUNCTION " + pacePricingFunction + " SECURITY DEFINER; SET ROLE portal_runtime", false},
		{"editable Pace receipt", "GRANT UPDATE(monthly_minor) ON portal_pace_changes TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable Pace notice date", "GRANT UPDATE(acknowledged_at) ON portal_pace_notice_receipts TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing order mail retry update", "REVOKE UPDATE(retry_at) ON portal_order_mail_retries FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable order mail retry source", "GRANT UPDATE(outbox_id) ON portal_order_mail_retries TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable order mail retry", "GRANT DELETE ON portal_order_mail_retries TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable card Pace price", "GRANT UPDATE(price_id) ON portal_card_pace_intents TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable card Pace receipt", "GRANT DELETE ON portal_card_pace_applications TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing funded Pace time reader", "REVOKE EXECUTE ON FUNCTION " + paceFundedTimeFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public funded Pace time reader", "GRANT EXECUTE ON FUNCTION " + paceFundedTimeFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated funded Pace time reader", "GRANT EXECUTE ON FUNCTION " + paceFundedTimeFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"missing checked release", "REVOKE EXECUTE ON FUNCTION " + workReadyReleaseFunction + " FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public checked release", "GRANT EXECUTE ON FUNCTION " + workReadyReleaseFunction + " TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated checked release", "GRANT EXECUTE ON FUNCTION " + workReadyReleaseFunction + " TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"missing workspace INSERT", "REVOKE INSERT ON portal_workspaces FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable workspace", "GRANT UPDATE ON portal_workspaces TO portal_runtime; SET ROLE portal_runtime", false},
		{"deletable workspace", "GRANT DELETE ON portal_workspaces TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing early deletion", "REVOKE EXECUTE ON FUNCTION public.portal_purge_closed_workspace(text,timestamptz,text,text,text) FROM portal_runtime; SET ROLE portal_runtime", false},
		{"public early deletion", "GRANT EXECUTE ON FUNCTION public.portal_purge_closed_workspace(text,timestamptz,text,text,text) TO PUBLIC; SET ROLE portal_runtime", false},
		{"delegated early deletion", "GRANT EXECUTE ON FUNCTION public.portal_purge_closed_workspace(text,timestamptz,text,text,text) TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"public hosting coverage", "GRANT EXECUTE ON FUNCTION public.portal_operator_hosting_coverage(text,text,text,text,uuid) TO PUBLIC; SET ROLE portal_runtime", false},
		{"public hosting period recording", "GRANT EXECUTE ON FUNCTION public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz) TO PUBLIC; SET ROLE portal_runtime", false},
		{"public hosting period list", "GRANT EXECUTE ON FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer) TO PUBLIC; SET ROLE portal_runtime", false},
		{"public hosting period revision", "GRANT EXECUTE ON FUNCTION public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz) TO PUBLIC; SET ROLE portal_runtime", false},
		{"project revision author disabled", "ALTER TABLE portal_request_revisions DISABLE TRIGGER portal_revision_author; SET ROLE portal_runtime", false},
		{"membership recorder disabled", "ALTER TABLE portal_memberships DISABLE TRIGGER portal_membership_transition; SET ROLE portal_runtime", false},
		{"membership incarnation disabled", "ALTER TABLE portal_memberships DISABLE TRIGGER portal_membership_incarnation; SET ROLE portal_runtime", false},
		{"membership recorder conditional", "DROP TRIGGER portal_membership_transition ON portal_memberships; CREATE TRIGGER portal_membership_transition AFTER INSERT OR UPDATE OR DELETE ON portal_memberships FOR EACH ROW WHEN (false) EXECUTE FUNCTION portal_record_membership_transition(); SET ROLE portal_runtime", false},
		{"membership recorder incomplete operations", "DROP TRIGGER portal_membership_transition ON portal_memberships; CREATE TRIGGER portal_membership_transition AFTER INSERT ON portal_memberships FOR EACH ROW EXECUTE FUNCTION portal_record_membership_transition(); SET ROLE portal_runtime", false},
		{"membership recorder search path", "ALTER FUNCTION portal_record_membership_transition() SET search_path=public,pg_temp; SET ROLE portal_runtime", false},
		{"membership TRUNCATE", "GRANT TRUNCATE ON portal_memberships TO portal_runtime; SET ROLE portal_runtime", false},
		{"membership TRIGGER", "GRANT TRIGGER ON portal_memberships TO portal_runtime; SET ROLE portal_runtime", false},
		{"membership MAINTAIN", "GRANT MAINTAIN ON portal_memberships TO portal_runtime; SET ROLE portal_runtime", false},
		{"trigger bypass", "GRANT SET ON PARAMETER session_replication_role TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence INSERT", "GRANT INSERT ON portal_membership_transitions TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence column INSERT", "GRANT INSERT(incarnation) ON portal_membership_transitions TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence UPDATE", "GRANT UPDATE ON portal_membership_transitions TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence DELETE", "GRANT DELETE ON portal_membership_transitions TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence TRUNCATE", "GRANT TRUNCATE ON portal_membership_transitions TO portal_runtime; SET ROLE portal_runtime", false},
		{"evidence SELECT delegation", "GRANT SELECT ON portal_membership_transitions TO portal_runtime WITH GRANT OPTION; SET ROLE portal_runtime", false},
		{"recorder EXECUTE", "GRANT EXECUTE ON FUNCTION portal_record_membership_transition() TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable evidence INSERT", "CREATE ROLE portal_fixture_membership_mutator NOLOGIN; GRANT INSERT ON portal_membership_transitions TO portal_fixture_membership_mutator; GRANT portal_fixture_membership_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable trigger bypass", "CREATE ROLE portal_fixture_membership_mutator NOLOGIN; GRANT SET ON PARAMETER session_replication_role TO portal_fixture_membership_mutator; GRANT portal_fixture_membership_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable recorder EXECUTE", "CREATE ROLE portal_fixture_membership_mutator NOLOGIN; GRANT EXECUTE ON FUNCTION portal_record_membership_transition() TO portal_fixture_membership_mutator; GRANT portal_fixture_membership_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"invoice column UPDATE", "GRANT UPDATE(amount_minor) ON portal_invoices TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing order INSERT", "REVOKE INSERT ON portal_orders FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing charge UPDATE", "REVOKE UPDATE ON portal_order_charges FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable order UPDATE", "GRANT UPDATE(collection) ON portal_orders TO portal_runtime; SET ROLE portal_runtime", false},
		{"Numina contact DELETE", "GRANT DELETE ON portal_numina_contacts TO portal_runtime; SET ROLE portal_runtime", false},
		{"charge DELETE", "GRANT DELETE ON portal_order_charges TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing Checkout UPDATE", "REVOKE UPDATE ON portal_card_checkouts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing checkout preparation UPDATE", "REVOKE UPDATE ON portal_card_checkout_preparations FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing Stripe event INSERT", "REVOKE INSERT ON portal_stripe_events FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable Stripe event UPDATE", "GRANT UPDATE(type) ON portal_stripe_events TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable refund observation UPDATE", "GRANT UPDATE(amount_minor) ON portal_card_refund_observations TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing audit INSERT", "REVOKE INSERT ON portal_operator_audit FROM portal_runtime; SET ROLE portal_runtime", false},
		{"deletable audit log", "GRANT DELETE ON portal_operator_audit TO portal_runtime; SET ROLE portal_runtime", false},
		{"editable audit log", "GRANT UPDATE(outcome) ON portal_operator_audit TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing order end INSERT", "REVOKE INSERT ON portal_order_ends FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing earlier end INSERT", "REVOKE INSERT ON portal_earlier_order_ends FROM portal_runtime; SET ROLE portal_runtime", false},
		{"editable earlier end", "GRANT UPDATE(last_month) ON portal_earlier_order_ends TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing earlier cancellation SELECT", "REVOKE SELECT ON portal_earlier_card_cancellations FROM portal_runtime; SET ROLE portal_runtime", false},
		{"earlier cancellation DELETE", "GRANT DELETE ON portal_earlier_card_cancellations TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable reversal UPDATE", "GRANT UPDATE(reason) ON portal_charge_reversals TO portal_runtime; SET ROLE portal_runtime", false},
		{"cancellation DELETE", "GRANT DELETE ON portal_card_cancellations TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing withdrawal INSERT", "REVOKE INSERT ON portal_order_withdrawals FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable withdrawal UPDATE", "GRANT UPDATE(withdrawn_at) ON portal_order_withdrawals TO portal_runtime; SET ROLE portal_runtime", false},
		{"Checkout DELETE", "GRANT DELETE ON portal_card_checkouts TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable Stripe event DELETE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT DELETE ON portal_stripe_events TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable order UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(one_time_minor) ON portal_orders TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable invoice column UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(reference) ON portal_invoices TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"acceptance column UPDATE", "GRANT UPDATE(content_hash) ON portal_proposal_acceptances TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable acceptance column UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(content_hash) ON portal_proposal_acceptances TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"visibility column UPDATE", "GRANT UPDATE(action) ON portal_proposal_visibility TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable visibility column UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(action) ON portal_proposal_visibility TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"proposal column UPDATE", "GRANT UPDATE(scope) ON portal_proposals TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable proposal column UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(scope) ON portal_proposals TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"request column UPDATE", "GRANT UPDATE(brief) ON portal_requests TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable request column UPDATE", "CREATE ROLE portal_fixture_column_mutator NOLOGIN; GRANT UPDATE(brief) ON portal_requests TO portal_fixture_column_mutator; GRANT portal_fixture_column_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing invoice SELECT", "REVOKE SELECT ON portal_invoices FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing invoice INSERT", "REVOKE INSERT ON portal_invoices FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable invoice UPDATE", "GRANT UPDATE ON portal_invoices TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable invoice DELETE", "GRANT DELETE ON portal_invoices TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable invoice TRUNCATE", "GRANT TRUNCATE ON portal_invoices TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable invoice UPDATE", "CREATE ROLE portal_fixture_invoice_mutator NOLOGIN; GRANT UPDATE ON portal_invoices TO portal_fixture_invoice_mutator; GRANT portal_fixture_invoice_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable invoice DELETE", "CREATE ROLE portal_fixture_invoice_mutator NOLOGIN; GRANT DELETE ON portal_invoices TO portal_fixture_invoice_mutator; GRANT portal_fixture_invoice_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable invoice TRUNCATE", "CREATE ROLE portal_fixture_invoice_mutator NOLOGIN; GRANT TRUNCATE ON portal_invoices TO portal_fixture_invoice_mutator; GRANT portal_fixture_invoice_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"consent domain owner", "GRANT CREATE ON SCHEMA public TO portal_runtime; ALTER DOMAIN portal_consent_key OWNER TO portal_runtime; REVOKE CREATE ON SCHEMA public FROM portal_runtime; SET ROLE portal_runtime", false},
		{"assumable consent domain owner", "CREATE ROLE portal_fixture_domain_owner NOLOGIN; GRANT CREATE ON SCHEMA public TO portal_fixture_domain_owner; ALTER DOMAIN portal_consent_hash OWNER TO portal_fixture_domain_owner; REVOKE CREATE ON SCHEMA public FROM portal_fixture_domain_owner; GRANT portal_fixture_domain_owner TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"mutable acceptance UPDATE", "GRANT UPDATE ON portal_proposal_acceptances TO portal_runtime; SET ROLE portal_runtime", false},
		{"missing acceptance SELECT", "REVOKE SELECT ON portal_proposal_acceptances FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing acceptance INSERT", "REVOKE INSERT ON portal_proposal_acceptances FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable acceptance DELETE", "GRANT DELETE ON portal_proposal_acceptances TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable acceptance TRUNCATE", "GRANT TRUNCATE ON portal_proposal_acceptances TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable acceptance UPDATE", "CREATE ROLE portal_fixture_consent_mutator NOLOGIN; GRANT UPDATE ON portal_proposal_acceptances TO portal_fixture_consent_mutator; GRANT portal_fixture_consent_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable acceptance DELETE", "CREATE ROLE portal_fixture_consent_mutator NOLOGIN; GRANT DELETE ON portal_proposal_acceptances TO portal_fixture_consent_mutator; GRANT portal_fixture_consent_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable acceptance TRUNCATE", "CREATE ROLE portal_fixture_consent_mutator NOLOGIN; GRANT TRUNCATE ON portal_proposal_acceptances TO portal_fixture_consent_mutator; GRANT portal_fixture_consent_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing review SELECT", "REVOKE SELECT ON portal_proposal_reviews FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing review INSERT", "REVOKE INSERT ON portal_proposal_reviews FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing review UPDATE", "REVOKE UPDATE ON portal_proposal_reviews FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable review DELETE", "GRANT DELETE ON portal_proposal_reviews TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable review TRUNCATE", "GRANT TRUNCATE ON portal_proposal_reviews TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable review DELETE", "CREATE ROLE portal_fixture_review_mutator NOLOGIN; GRANT DELETE ON portal_proposal_reviews TO portal_fixture_review_mutator; GRANT portal_fixture_review_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable review TRUNCATE", "CREATE ROLE portal_fixture_review_mutator NOLOGIN; GRANT TRUNCATE ON portal_proposal_reviews TO portal_fixture_review_mutator; GRANT portal_fixture_review_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing visibility SELECT", "REVOKE SELECT ON portal_proposal_visibility FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing visibility INSERT", "REVOKE INSERT ON portal_proposal_visibility FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable visibility UPDATE", "GRANT UPDATE ON portal_proposal_visibility TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable visibility DELETE", "GRANT DELETE ON portal_proposal_visibility TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable visibility TRUNCATE", "GRANT TRUNCATE ON portal_proposal_visibility TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable visibility UPDATE", "CREATE ROLE portal_fixture_visibility_mutator NOLOGIN; GRANT UPDATE ON portal_proposal_visibility TO portal_fixture_visibility_mutator; GRANT portal_fixture_visibility_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable visibility DELETE", "CREATE ROLE portal_fixture_visibility_mutator NOLOGIN; GRANT DELETE ON portal_proposal_visibility TO portal_fixture_visibility_mutator; GRANT portal_fixture_visibility_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable visibility TRUNCATE", "CREATE ROLE portal_fixture_visibility_mutator NOLOGIN; GRANT TRUNCATE ON portal_proposal_visibility TO portal_fixture_visibility_mutator; GRANT portal_fixture_visibility_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing proposal SELECT", "REVOKE SELECT ON portal_proposals FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing proposal INSERT", "REVOKE INSERT ON portal_proposals FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable proposal UPDATE", "GRANT UPDATE ON portal_proposals TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable proposal DELETE", "GRANT DELETE ON portal_proposals TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable proposal TRUNCATE", "GRANT TRUNCATE ON portal_proposals TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable proposal UPDATE", "CREATE ROLE portal_fixture_proposal_mutator NOLOGIN; GRANT UPDATE ON portal_proposals TO portal_fixture_proposal_mutator; GRANT portal_fixture_proposal_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable proposal DELETE", "CREATE ROLE portal_fixture_proposal_mutator NOLOGIN; GRANT DELETE ON portal_proposals TO portal_fixture_proposal_mutator; GRANT portal_fixture_proposal_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable proposal TRUNCATE", "CREATE ROLE portal_fixture_proposal_mutator NOLOGIN; GRANT TRUNCATE ON portal_proposals TO portal_fixture_proposal_mutator; GRANT portal_fixture_proposal_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"missing DELETE", "REVOKE DELETE ON portal_sessions FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing contact UPDATE", "REVOKE UPDATE ON portal_contacts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing request INSERT", "REVOKE INSERT ON portal_requests FROM portal_runtime; SET ROLE portal_runtime", false},
		{"missing request SELECT", "REVOKE SELECT ON portal_requests FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable request UPDATE", "GRANT UPDATE ON portal_requests TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable request DELETE", "GRANT DELETE ON portal_requests TO portal_runtime; SET ROLE portal_runtime", false},
		{"mutable request TRUNCATE", "GRANT TRUNCATE ON portal_requests TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable request UPDATE", "CREATE ROLE portal_fixture_request_mutator NOLOGIN; GRANT UPDATE ON portal_requests TO portal_fixture_request_mutator; GRANT portal_fixture_request_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable request DELETE", "CREATE ROLE portal_fixture_request_mutator NOLOGIN; GRANT DELETE ON portal_requests TO portal_fixture_request_mutator; GRANT portal_fixture_request_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable request TRUNCATE", "CREATE ROLE portal_fixture_request_mutator NOLOGIN; GRANT TRUNCATE ON portal_requests TO portal_fixture_request_mutator; GRANT portal_fixture_request_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"only SELECT", "REVOKE INSERT,UPDATE,DELETE ON portal_login_attempts FROM portal_runtime; SET ROLE portal_runtime", false},
		{"schema creator", "GRANT CREATE ON SCHEMA public TO portal_runtime; SET ROLE portal_runtime", false},
		{"database creator", "GRANT CREATE ON DATABASE portal_identity_test TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable table owner", "CREATE ROLE portal_fixture_table_owner NOLOGIN; ALTER TABLE portal_sessions OWNER TO portal_fixture_table_owner; GRANT portal_fixture_table_owner TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable database creator", "CREATE ROLE portal_fixture_database_creator NOLOGIN; GRANT CREATE ON DATABASE portal_identity_test TO portal_fixture_database_creator; GRANT portal_fixture_database_creator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable database owner", "CREATE ROLE portal_fixture_database_owner NOLOGIN; ALTER DATABASE portal_identity_test OWNER TO portal_fixture_database_owner; GRANT portal_fixture_database_owner TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"server program executor", "GRANT pg_execute_server_program TO portal_runtime; SET ROLE portal_runtime", false},
		{"server file reader", "GRANT pg_read_server_files TO portal_runtime; SET ROLE portal_runtime", false},
		{"server file writer", "GRANT pg_write_server_files TO portal_runtime; SET ROLE portal_runtime", false},
		{"all data reader", "GRANT pg_read_all_data TO portal_runtime; SET ROLE portal_runtime", false},
		{"all data writer", "GRANT pg_write_all_data TO portal_runtime; SET ROLE portal_runtime", false},
		{"monitor", "GRANT pg_monitor TO portal_runtime; SET ROLE portal_runtime", false},
		{"replication", "ALTER ROLE portal_runtime REPLICATION; SET ROLE portal_runtime", false},
		{"assumable replication", "CREATE ROLE portal_fixture_replication NOLOGIN REPLICATION; GRANT portal_fixture_replication TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"indirect predefined privilege", "CREATE ROLE portal_fixture_privileged NOLOGIN; GRANT pg_execute_server_program TO portal_fixture_privileged; GRANT portal_fixture_privileged TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"fixture owner", "", false},
		{"service fulfillment missing insert", "REVOKE INSERT ON portal_service_fulfillments FROM portal_runtime; SET ROLE portal_runtime", false},
		{"service consumer missing select", "REVOKE SELECT ON portal_service_consumers FROM portal_runtime; SET ROLE portal_runtime", false},
		{"mutable service fulfillment", "GRANT UPDATE ON portal_service_fulfillments TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable service consumer deletion", "CREATE ROLE portal_fixture_service_mutator NOLOGIN; GRANT DELETE ON portal_service_consumers TO portal_fixture_service_mutator; GRANT portal_fixture_service_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"appointment revision missing read", "REVOKE SELECT ON portal_appointment_revisions FROM portal_runtime; SET ROLE portal_runtime", false},
		{"project updates missing insert", "REVOKE INSERT ON portal_project_progress FROM portal_runtime; SET ROLE portal_runtime", false},
		{"project updates editable", "GRANT UPDATE ON portal_project_progress TO portal_runtime; SET ROLE portal_runtime", false},
		{"project updates deletable", "GRANT DELETE ON portal_project_progress TO portal_runtime; SET ROLE portal_runtime", false},
		{"assumable appointment revision update", "CREATE ROLE portal_fixture_appointment_mutator NOLOGIN; GRANT UPDATE(starts_at) ON portal_appointment_revisions TO portal_fixture_appointment_mutator; GRANT portal_fixture_appointment_mutator TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"hosting entitlement column read", "GRANT SELECT(client_id) ON portal_hosting_entitlements TO portal_runtime; SET ROLE portal_runtime", false},
		{"hosting revision insert", "GRANT INSERT ON portal_hosting_period_revisions TO portal_runtime; SET ROLE portal_runtime", false},
		{"hosting period head delete", "GRANT DELETE ON portal_hosting_period_heads TO portal_runtime; SET ROLE portal_runtime", false},
		{"public hosting entitlement read", "GRANT SELECT ON portal_hosting_entitlements TO PUBLIC; SET ROLE portal_runtime", false},
		{"inherited hosting period head update", "CREATE ROLE portal_fixture_hosting_reader NOLOGIN; GRANT UPDATE(revision) ON portal_hosting_period_heads TO portal_fixture_hosting_reader; GRANT portal_fixture_hosting_reader TO portal_runtime WITH INHERIT TRUE; SET ROLE portal_runtime", false},
		{"assumable hosting revision update", "CREATE ROLE portal_fixture_hosting_writer NOLOGIN; GRANT UPDATE(scope) ON portal_hosting_period_revisions TO portal_fixture_hosting_writer; GRANT portal_fixture_hosting_writer TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"assumable hosting operator guard execute", "CREATE ROLE portal_fixture_hosting_guard NOLOGIN; GRANT EXECUTE ON FUNCTION portal_guard_hosting_period_operator() TO portal_fixture_hosting_guard; GRANT portal_fixture_hosting_guard TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
		{"public maintenance authorization read", "GRANT SELECT ON portal_maintenance_authorizations TO PUBLIC; SET ROLE portal_runtime", false},
		{"maintenance revocation delete", "GRANT DELETE ON portal_maintenance_revocations TO portal_runtime; SET ROLE portal_runtime", false},
		{"public maintenance authorize execute", "GRANT EXECUTE ON FUNCTION public.portal_authorize_maintenance(text,text,text,uuid,text,text,integer,text,text) TO PUBLIC; SET ROLE portal_runtime", false},
		{"public maintenance list execute", "GRANT EXECUTE ON FUNCTION public.portal_operator_maintenance_authorizations(text,text,text,text,uuid,integer) TO PUBLIC; SET ROLE portal_runtime", false},
		{"assumable maintenance lock execute", "CREATE ROLE portal_fixture_maintenance NOLOGIN; GRANT EXECUTE ON FUNCTION public.portal_lock_maintenance_decision(text,text,text,text,uuid,text,integer) TO portal_fixture_maintenance; GRANT portal_fixture_maintenance TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", false},
	}
	for _, history := range []struct{ table, column string }{
		{"portal_requests", "brief"}, {"portal_proposals", "scope"},
		{"portal_proposal_visibility", "action"}, {"portal_proposal_acceptances", "content_hash"},
		{"portal_invoices", "amount_minor"},
		{"portal_credit_transfers", "reference"}, {"portal_credit_revisions", "amount_minor"},
		{"portal_work_approvals", "evidence"}, {"portal_work_revocations", "reason"},
	} {
		for _, grant := range []struct{ privilege, option string }{
			{"TRIGGER", ""}, {"REFERENCES", ""}, {"REFERENCES(" + history.column + ")", ""}, {"MAINTAIN", ""},
			{"SELECT", " WITH GRANT OPTION"}, {"SELECT(" + history.column + ")", " WITH GRANT OPTION"},
			{"INSERT", " WITH GRANT OPTION"}, {"INSERT(" + history.column + ")", " WITH GRANT OPTION"},
		} {
			name := history.table + "/" + grant.privilege + grant.option
			cases = append(cases,
				privilegeCase{name, fmt.Sprintf("GRANT %s ON %s TO portal_runtime%s; SET ROLE portal_runtime", grant.privilege, history.table, grant.option), false},
				privilegeCase{"assumable/" + name, fmt.Sprintf("CREATE ROLE portal_fixture_history_guard NOLOGIN; GRANT %s ON %s TO portal_fixture_history_guard%s; GRANT portal_fixture_history_guard TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", grant.privilege, history.table, grant.option), false})
		}
		if history.table == "portal_credit_transfers" || history.table == "portal_credit_revisions" || history.table == "portal_work_approvals" || history.table == "portal_work_revocations" {
			for _, privilege := range []string{"SELECT", "INSERT"} {
				cases = append(cases, privilegeCase{history.table + "/missing " + privilege, fmt.Sprintf("REVOKE %s ON %s FROM portal_runtime; SET ROLE portal_runtime", privilege, history.table), false})
			}
			for _, privilege := range []string{"UPDATE", "UPDATE(" + history.column + ")", "DELETE", "TRUNCATE"} {
				cases = append(cases,
					privilegeCase{history.table + "/" + privilege, fmt.Sprintf("GRANT %s ON %s TO portal_runtime; SET ROLE portal_runtime", privilege, history.table), false},
					privilegeCase{"assumable/" + history.table + "/" + privilege, fmt.Sprintf("CREATE ROLE portal_fixture_credit_guard NOLOGIN; GRANT %s ON %s TO portal_fixture_credit_guard; GRANT portal_fixture_credit_guard TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", privilege, history.table), false})
			}
		}
	}
	for _, privilege := range []string{"UPDATE", "UPDATE(request_id)", "UPDATE(client_id)", "DELETE", "TRUNCATE", "TRIGGER", "REFERENCES", "MAINTAIN", "SELECT WITH GRANT OPTION", "INSERT WITH GRANT OPTION", "UPDATE(approval_id) WITH GRANT OPTION"} {
		grant := privilege
		option := ""
		const suffix = " WITH GRANT OPTION"
		if strings.HasSuffix(grant, suffix) {
			grant = strings.TrimSuffix(grant, suffix)
			option = suffix
		}
		cases = append(cases,
			privilegeCase{"work pointer/" + privilege, fmt.Sprintf("GRANT %s ON portal_work_current TO portal_runtime%s; SET ROLE portal_runtime", grant, option), false},
			privilegeCase{"assumable work pointer/" + privilege, fmt.Sprintf("CREATE ROLE portal_fixture_pointer_guard NOLOGIN; GRANT %s ON portal_work_current TO portal_fixture_pointer_guard%s; GRANT portal_fixture_pointer_guard TO portal_runtime WITH INHERIT FALSE; SET ROLE portal_runtime", grant, option), false})
	}
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE(approval_id)", "UPDATE(generation)"} {
		cases = append(cases, privilegeCase{"work pointer/missing " + privilege, fmt.Sprintf("REVOKE %s ON portal_work_current FROM portal_runtime; SET ROLE portal_runtime", privilege), false})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := owner.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := tx.Rollback(ctx); err != nil {
					t.Error("fixture privilege transaction cleanup failed")
				}
			}()
			// TRUNCATE is fixture reset authority, never deployed runtime authority.
			// Remove it within this rolled-back production-role control only.
			if _, err := tx.Exec(ctx, "REVOKE TRUNCATE ON portal_memberships FROM portal_runtime; GRANT SELECT ON portal_membership_transitions TO portal_runtime"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `GRANT SELECT,INSERT ON portal_work_approvals,portal_work_revocations,portal_work_current TO portal_runtime; REVOKE UPDATE,DELETE,TRUNCATE ON portal_work_approvals,portal_work_revocations,portal_work_current FROM portal_runtime; GRANT UPDATE(approval_id,generation) ON portal_work_current TO portal_runtime; GRANT SELECT,INSERT ON portal_orders,portal_numina_contacts TO portal_runtime; GRANT SELECT,INSERT,UPDATE ON portal_order_charges TO portal_runtime; GRANT SELECT,INSERT,UPDATE ON portal_card_checkouts TO portal_runtime; GRANT SELECT,INSERT ON portal_stripe_events TO portal_runtime; GRANT SELECT,INSERT ON portal_order_ends,portal_card_cancellations,portal_charge_reversals,portal_card_money,portal_order_withdrawals,portal_withdrawal_cancellations,portal_order_completions,portal_withdrawal_settlements,portal_mail_outbox,portal_mail_deliveries,portal_launch_places,portal_order_addons,portal_request_closures,portal_addon_ends,portal_addon_removals TO portal_runtime`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "GRANT SELECT,INSERT,UPDATE,DELETE ON portal_login_attempts,portal_invitations,portal_memberships,portal_sessions,portal_contacts TO portal_runtime; GRANT SELECT,INSERT ON portal_requests,portal_proposals,portal_proposal_visibility,portal_proposal_acceptances,portal_invoices,portal_credit_transfers,portal_credit_revisions TO portal_runtime; REVOKE UPDATE,DELETE,TRUNCATE ON portal_requests,portal_proposals,portal_proposal_visibility,portal_proposal_acceptances,portal_invoices,portal_credit_transfers,portal_credit_revisions FROM portal_runtime; GRANT SELECT,INSERT,UPDATE ON portal_proposal_reviews TO portal_runtime; REVOKE DELETE,TRUNCATE ON portal_proposal_reviews FROM portal_runtime"); err != nil {
				t.Fatal(err)
			}
			if tc.setup != "" {
				if _, err := tx.Exec(ctx, tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			if err := CheckRuntimeRole(ctx, tx); (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
}
