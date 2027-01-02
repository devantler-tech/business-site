package identity

// cspell:words smallint

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// rewindContactVerificationFixture reconstructs the pre-v8 columns and floor in
// the disposable fixture before a historical migration test rewinds its ledger.
func rewindContactVerificationFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindAcceptanceFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_login_attempts DROP CONSTRAINT portal_contact_attempt_binding,
 DROP COLUMN purpose, DROP COLUMN verification_issuer, DROP COLUMN verification_subject,
 DROP COLUMN verification_client, DROP COLUMN verification_email, DROP COLUMN verification_revision;
 ALTER TABLE portal_contacts DROP CONSTRAINT portal_contact_verification_provenance,
 DROP COLUMN email_verified_at, ADD CONSTRAINT portal_contacts_email_verified_check CHECK (NOT email_verified);
 DELETE FROM portal_schema_version WHERE version=8`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-confirmation schema", err)
	}
}

func rewindAcceptanceFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindCreditsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_invoices; ALTER TABLE portal_proposal_acceptances DROP CONSTRAINT portal_acceptance_invoice_binding; DELETE FROM portal_schema_version WHERE version=10`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-invoice schema", err)
	}
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_proposal_acceptances; DROP TABLE portal_proposal_reviews; DROP DOMAIN portal_consent_key,portal_consent_event,portal_consent_hash; DELETE FROM portal_schema_version WHERE version=9`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-consent schema", err)
	}
}

// rewindCreditsFixture removes only the disposable v11 fixture before historical controls.
func rewindCreditsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindInvoiceTaxFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_credit_revisions,portal_credit_transfers; ALTER TABLE portal_invoices DROP CONSTRAINT portal_invoice_credit_binding; DELETE FROM portal_schema_version WHERE version=11`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-credit schema", err)
	}
}

// rewindInvoiceTaxFixture reconstructs only the disposable pre-v12 columns.
func rewindInvoiceTaxFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindMembershipHistoryFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_invoices DROP COLUMN net_minor, DROP COLUMN vat_minor; DELETE FROM portal_schema_version WHERE version=12`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-tax-breakdown schema", err)
	}
}

// Only disposable historical fixtures remove v13 before replaying older schema.
func rewindMembershipHistoryFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWorkApprovalFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TRIGGER portal_membership_incarnation ON portal_memberships;
 DROP TRIGGER portal_membership_transition ON portal_memberships;
 DROP FUNCTION portal_assign_membership_incarnation(),portal_record_membership_transition();
 DROP TABLE portal_membership_transitions;
 ALTER TABLE portal_memberships DROP COLUMN incarnation;
 DELETE FROM portal_schema_version WHERE version=13`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-membership-history schema", err)
	}
}

// Rewinds touch only the disposable migrator's synthetic schema, never deployed
// runtime grants or a production rollback. Remove new dependent tables before v13.
func rewindAppointmentReservationsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindHostingPeriodsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_work_leases,portal_work_lease_slot;
 DROP FUNCTION portal_assign_work_lease_fence(),portal_validate_work_lease_selection(),portal_guard_work_lease_release(),portal_require_active_work_lease(),portal_validate_work_lease_window();
 DROP TABLE portal_customer_account_closures;
 DROP FUNCTION portal_guard_customer_account_closure();
 DROP FUNCTION portal_lock_work_queue_revision(bigint);
 DROP FUNCTION portal_record_work_queue_revision() CASCADE;
 DROP TABLE portal_work_queue_revision;
 DROP TABLE portal_appointment_calendar_removals,portal_appointment_calendar_attempts,portal_appointment_calendar_observations,portal_appointment_calendar_intents;
 DROP FUNCTION portal_guard_appointment_calendar_intent();
 DROP TRIGGER portal_paid_appointment_consumer ON portal_service_consumers;
 DROP FUNCTION portal_guard_paid_appointment_consumer();
 ALTER TABLE portal_orders DROP COLUMN appointment_reservation_id,DROP COLUMN appointment_revision;
 ALTER TABLE portal_mail_outbox
  DROP CONSTRAINT portal_mail_outbox_producer_format_check,
  DROP CONSTRAINT portal_mail_complete_producer,
  ADD CONSTRAINT portal_mail_outbox_producer_format_check CHECK(producer_format IN (1,2)),
  ADD CONSTRAINT portal_mail_complete_producer CHECK(
    num_nonnulls(producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256)=0 OR
    (num_nonnulls(producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256)=6
      AND producer_format IN (1,2) AND kind='order-confirmation'));
 DROP TABLE portal_appointment_introduction_cancellations,portal_appointment_introductions,portal_appointment_revisions,portal_appointment_reservations;
 DROP FUNCTION portal_guard_appointment_introduction_cancellation(),portal_guard_appointment_introduction(),portal_guard_appointment_revision();
 DELETE FROM portal_schema_version WHERE version IN (34,35,36,37,38,39,40,41,42,43,44,45,46,47)`); err != nil {
		t.Fatal("historical fixture could not reconstruct the pre-reservation schema", err)
	}
	for _, guard := range []string{"visibility", "order", "confirmation"} {
		restoreFixtureFunction(t, pool, serviceContractsSchema, "public.portal_guard_service_"+guard)
	}
}

func rewindRequestPreferencesFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWorkspaceInvitationDeliveryFixture(t, pool)
	restoreFixtureFunction(t, pool, workQueueCallsSchema, "public.portal_release_work")
	fixtureExec(t, pool, paceFundingCutoffSchema)
	fixtureExec(t, pool, orderConfirmationSizeSchema)
	fixtureExec(t, pool, `DROP TRIGGER portal_lock_review_invitation_objection ON public.portal_review_invitation_opt_outs;
 DROP TRIGGER portal_queue_verified_review_invitation ON public.portal_project_handoffs;
 DROP FUNCTION public.portal_project_closeout_candidate(text,text,text,text,uuid),
 public.portal_project_closeout_note(text,text,text,text,uuid),
 public.portal_record_project_closeout(text,text,text,text,uuid,bigint,text,text,text,boolean);
 DROP FUNCTION public.portal_lock_review_invitation_objection(),
 public.portal_review_invitation_candidates(text),public.portal_prepare_review_invitation(uuid,text,text,boolean),
 public.portal_finish_review_invitation(uuid,integer,boolean),public.portal_review_invitation_pending(public.portal_review_invitation_queue);
 DROP TABLE public.portal_review_invitation_queue;
 DROP FUNCTION public.portal_queue_verified_review_invitation(),
 public.portal_confirm_handoff_and_queue_review(text,text,text,text,uuid,bigint,bigint,text,text);
 DROP TABLE public.portal_project_feedback;
 DROP FUNCTION public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text),
 public.portal_project_queue_status(text,text,text,text,uuid),
 public.portal_project_handoff_candidate(text,text,text,text,uuid),
 public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text);
 DROP TABLE public.portal_project_handoffs;
 DROP FUNCTION public.portal_pace_funded_time(text,text),public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint);
 DROP FUNCTION public.portal_lock_company_workspace();
 ALTER TABLE portal_order_ends DROP COLUMN client_confirmation;
 ALTER TABLE portal_addon_ends DROP COLUMN client_confirmation;
 DROP TRIGGER portal_remove_review_invitation_preference ON public.portal_customer_deletions;
 DROP FUNCTION public.portal_remove_review_invitation_preference();
 DROP TABLE public.portal_review_invitation_opt_outs;
 DROP TABLE public.portal_issue_reports;
 DELETE FROM portal_schema_version WHERE version IN (76,77,78,79,80,81,82,83,84,85,86,87,88);
 ALTER TABLE portal_work_approvals
 DROP CONSTRAINT portal_work_approval_internal_order,
 DROP CONSTRAINT portal_work_approval_one_binding,
 DROP CONSTRAINT portal_work_approval_funded_amount,
 DROP COLUMN internal_funding_workspace,
 ADD CONSTRAINT portal_work_approvals_check CHECK (amount_minor BETWEEN 1 AND 1000000000 AND net_minor+vat_minor=amount_minor),
 ADD CONSTRAINT portal_work_approval_one_binding CHECK (
   (invoice_sequence IS NOT NULL AND order_id IS NULL AND charge_period IS NULL) OR
   (invoice_sequence IS NULL AND order_id IS NOT NULL AND charge_period IS NOT NULL));
 ALTER TABLE portal_orders DROP COLUMN internal_funding_workspace,
 DROP CONSTRAINT portal_orders_collection_check,
 ADD CONSTRAINT portal_orders_collection_check CHECK (collection IN ('invoice','card'));
 DROP TABLE portal_internal_funding_workspaces;
 DELETE FROM portal_schema_version WHERE version=75;
 DROP TABLE portal_project_progress;
 DELETE FROM portal_schema_version WHERE version=74;
 ALTER TABLE portal_proposals DROP COLUMN agent_draft_id;
 DELETE FROM portal_schema_version WHERE version=73;
 DROP TABLE portal_agent_offer_drafts;
 DELETE FROM portal_schema_version WHERE version=72;
 ALTER TABLE portal_proposals DROP COLUMN catalogue_price_key,
 DROP COLUMN catalogue_one_time_minor,DROP COLUMN catalogue_monthly_minor;
 DELETE FROM portal_schema_version WHERE version=71;
 DROP TRIGGER portal_offered_request_revision ON portal_proposal_visibility;
 DROP FUNCTION portal_guard_offered_request_revision();
 ALTER TABLE portal_proposals DROP COLUMN request_revision;
 DROP TABLE portal_request_revisions;
 DELETE FROM portal_schema_version WHERE version=70;
 DROP TRIGGER portal_single_proposal_decision ON portal_proposal_acceptances;
 DROP TABLE portal_proposal_declines;
 DROP FUNCTION portal_guard_single_proposal_decision();
 DELETE FROM portal_schema_version WHERE version=69`)
	fixtureExec(t, pool, `ALTER TABLE portal_requests DROP COLUMN request_hosting,
 DROP COLUMN request_pace, DROP COLUMN request_addons;
 DELETE FROM portal_schema_version WHERE version=68`)
}

// rewindProposalDeliveryFixture reconstructs the disposable v63 schema.
func rewindProposalDeliveryFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindRequestPreferencesFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_proposals DROP CONSTRAINT portal_proposals_monthly_terms_check,
 ADD CONSTRAINT portal_proposals_monthly_terms_check CHECK(char_length(monthly_terms) BETWEEN 1 AND 600),
 DROP COLUMN delivery_days,DROP COLUMN update_kind,DROP COLUMN update_scope,DROP COLUMN update_days;
 ALTER TABLE portal_orders DROP COLUMN update_terms_acknowledged_at;
 DELETE FROM portal_schema_version WHERE version IN (64,65,66,67)`); err != nil {
		t.Fatal("historical fixture could not remove the delivery window", err)
	}
	restoreFixtureFunction(t, pool, paceFundingSchema, "public.portal_pace_funding")
	_, constraint, found := strings.Cut(serviceContractsSchema, "ADD CONSTRAINT portal_proposal_service_content")
	constraint, _, terminated := strings.Cut(constraint, ",\n  ADD CONSTRAINT portal_proposal_service_binding")
	if !found || !terminated {
		t.Fatal("historical fixture could not locate the original proposal content check")
	}
	if _, err := pool.Exec(t.Context(), "ALTER TABLE public.portal_proposals ADD CONSTRAINT portal_proposal_service_content"+constraint); err != nil {
		t.Fatal("historical fixture could not restore the original proposal content check", err)
	}
}

// rewindOrderConfirmationSizeFixture reconstructs the disposable v62 schema.
func rewindOrderConfirmationSizeFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindProposalDeliveryFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_mail_outbox DROP CONSTRAINT portal_mail_outbox_body_check,
 ADD CONSTRAINT portal_mail_outbox_body_check CHECK(char_length(body) BETWEEN 1 AND 20000);
 DELETE FROM portal_schema_version WHERE version=63`); err != nil {
		t.Fatal("historical fixture could not restore the former confirmation size limit", err)
	}
}

// rewindPaceProjectRequestsFixture reconstructs the disposable v60 schema.
func rewindPaceProjectRequestsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOrderConfirmationSizeFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP FUNCTION `+paceFundingFunction+`;
 ALTER TABLE portal_requests DROP COLUMN project_order_id;
 ALTER TABLE portal_orders DROP CONSTRAINT portal_order_project_workspace;
 DELETE FROM portal_schema_version WHERE version IN (61,62)`); err != nil {
		t.Fatal("historical fixture could not remove the Pace project link", err)
	}
}

// rewindRequestCancellationsFixture reconstructs the disposable v59 schema.
func rewindRequestCancellationsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindPaceProjectRequestsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP FUNCTION portal_work_item_open(text,text,text,text);
 ALTER FUNCTION portal_work_item_unfinished(text,text,text,text) RENAME TO portal_work_item_open;
 DELETE FROM portal_request_closures WHERE operator_subject IS NULL;
 ALTER TABLE portal_request_closures DROP CONSTRAINT portal_request_closure_actor,DROP COLUMN client_issuer,DROP COLUMN client_subject,DROP COLUMN agreed_notice,
  ALTER COLUMN operator_issuer SET NOT NULL,ALTER COLUMN operator_subject SET NOT NULL;
 DELETE FROM portal_schema_version WHERE version=60`); err != nil {
		t.Fatal("historical fixture could not remove the request cancellations", err)
	}
}

// rewindWorkQueueCallsFixture removes only the disposable v59 calls and their column.
func rewindWorkQueueCallsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindRequestCancellationsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP FUNCTION `+workQueueCalls+`,public.portal_work_repository(text,text),public.portal_work_latest_event(text,text,text),
  public.portal_work_turn_end(text,text,timestamptz),public.portal_work_window_end(text,text,text,text,text,timestamptz,timestamptz),public.portal_lock_work_slot(text,text,text,text);
 ALTER TABLE portal_work_leases DROP COLUMN repository;
 DELETE FROM portal_schema_version WHERE version=59`); err != nil {
		t.Fatal("historical fixture could not remove the queue calls", err)
	}
}

// rewindWorkLeaseClassesFixture removes only the disposable v58 storage and gives
// the lease guards their earlier definitions back.
func rewindWorkLeaseClassesFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWorkQueueCallsFixture(t, pool)
	// One transaction: a failed restore must not leave the rewound schema behind with
	// the v58 release guard still installed.
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `DROP TABLE portal_work_events,portal_work_targets;
 DROP FUNCTION portal_work_item_open(text,text,text,text);
 DELETE FROM portal_work_leases WHERE class<>'project';
 ALTER TABLE portal_work_leases DROP CONSTRAINT portal_work_lease_request,DROP COLUMN class,DROP COLUMN turn,
  DROP COLUMN authorization_id,DROP COLUMN order_id,DROP COLUMN addon_id,DROP COLUMN charge_period,
  ALTER COLUMN approval_id SET NOT NULL,ALTER COLUMN approval_generation SET NOT NULL;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_order_ends;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_settings;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_hosting_period_revisions;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_hosting_period_heads;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_maintenance_authorizations;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_maintenance_revocations;
 DELETE FROM portal_schema_version WHERE version=58`); err != nil {
		t.Fatal("historical fixture could not reconstruct the single-class lease schema", err)
	}
	restoreFixtureFunction(t, tx, workLeasesSchema, "public.portal_assign_work_lease_fence")
	restoreFixtureFunction(t, tx, workLeaseSelectionSchema, "public.portal_validate_work_lease_selection")
	restoreFixtureFunction(t, tx, workLeaseApprovalWindowSchema, "public.portal_validate_work_lease_window")
	restoreFixtureFunction(t, tx, workLeaseReleaseSchema, "public.portal_guard_work_lease_release")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type fixtureExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// restoreFixtureFunction replaces one function with its definition in an earlier
// embedded migration.
func restoreFixtureFunction(t *testing.T, db fixtureExecer, source, name string) {
	t.Helper()
	_, remainder, found := strings.Cut(source, "CREATE FUNCTION "+name)
	definition, _, terminated := strings.Cut(remainder, "\n$$;")
	if !found || !terminated {
		t.Fatalf("missing function %s", name)
	}
	if _, err := db.Exec(t.Context(), "CREATE OR REPLACE FUNCTION "+name+definition+"\n$$;"); err != nil {
		t.Fatalf("restore function %s: %v", name, err)
	}
}

func rewindHostingPeriodsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWorkLeaseClassesFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP FUNCTION `+maintenanceCalls+","+strings.Join(maintenanceFunctions, ",")+`;
 DROP TABLE portal_maintenance_revocations,portal_maintenance_authorizations;
 DROP FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer),public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz),public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz),portal_operator_hosting_coverage(text,text,text,text,uuid);
 DROP INDEX portal_one_operator_membership,portal_pending_invitation_subject;
 ALTER TABLE portal_memberships DROP CONSTRAINT portal_memberships_pkey,ADD PRIMARY KEY(issuer,subject);
 DROP TABLE portal_workspace_invitation_deliveries,portal_workspace_invitation_notices,portal_customer_deletions;
 DROP FUNCTION portal_purge_closed_workspace(text,timestamptz,text,text,text),portal_workspace_purge_state(text);
 DROP TABLE portal_hosting_period_heads,portal_hosting_period_revisions,portal_hosting_entitlements;
 DROP FUNCTION portal_guard_hosting_period_operator();
 DELETE FROM portal_schema_version WHERE version IN (48,49,50,51,52,53,54,55,56,57)`); err != nil {
		t.Fatal("historical fixture could not remove hosting period storage", err)
	}
}

func TestAppointmentMigrationRefusesChangedServiceGuard(t *testing.T) {
	fixtureDB(t)
	migrator := migrationDB(t)
	rewindAppointmentReservationsFixture(t, migrator)
	ctx := t.Context()
	var original string
	if err := migrator.QueryRow(ctx, `SELECT pg_get_functiondef('public.portal_guard_service_order()'::regprocedure)`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := migrator.Exec(context.Background(), original); err != nil {
			t.Error("restore the fixture guard", err)
			return
		}
		if err := Migrate(context.Background(), migrator); err != nil {
			t.Error("restore the fixture migration", err)
		}
	})
	if _, err := migrator.Exec(ctx, `CREATE OR REPLACE FUNCTION public.portal_guard_service_order()
 RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp
 AS $$ BEGIN RAISE EXCEPTION 'fixture service guard drift'; END; $$`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, migrator); err == nil || !strings.Contains(err.Error(), "unexpected source service guard") {
		t.Fatalf("appointment migration did not refuse unexpected guard source: %v", err)
	}
	var tablesPresent bool
	var version int
	if err := migrator.QueryRow(ctx, `SELECT to_regclass('public.portal_appointment_reservations') IS NOT NULL,
 (SELECT max(version) FROM public.portal_schema_version)`).Scan(&tablesPresent, &version); err != nil ||
		tablesPresent || version != 33 {
		t.Fatalf("refused migration did not roll back: tables=%t version=%d err=%v", tablesPresent, version, err)
	}
}

// rewindServiceContractsFixture removes v33 and later migrations while retaining
// the published v32 state.
func rewindServiceContractsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindAppointmentReservationsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_service_consumers,portal_service_fulfillments;
 DROP TRIGGER portal_service_confirmation ON portal_mail_outbox;
 DROP TRIGGER portal_service_order ON portal_orders;
 DROP TRIGGER portal_service_acceptance ON portal_proposal_acceptances;
 DROP TRIGGER portal_service_visibility ON portal_proposal_visibility;
 DROP FUNCTION portal_guard_service_confirmation(),portal_guard_service_order(),
   portal_guard_service_acceptance(),portal_guard_service_visibility();
 ALTER TABLE portal_orders DROP CONSTRAINT portal_order_service_binding,DROP COLUMN service_content_format;
 ALTER TABLE portal_proposal_acceptances DROP CONSTRAINT portal_acceptance_service_binding,DROP COLUMN client_incarnation;
 ALTER TABLE portal_proposal_visibility DROP COLUMN operator_client,DROP COLUMN operator_incarnation,DROP COLUMN content_hash;
 ALTER TABLE portal_proposals DROP COLUMN content_format,DROP COLUMN service_kind,DROP COLUMN duration_minutes,
   DROP COLUMN appointment_terms_en,DROP COLUMN appointment_terms_da,DROP COLUMN appointment_terms_sha256,DROP COLUMN content_sha256;
 DROP FUNCTION portal_service_quote_hash(text,text,text,text,text,bigint,bigint,text,integer,text,text,text),
   portal_service_terms_hash(text,text),portal_service_json_text(text);
 ALTER TABLE portal_mail_outbox
   DROP CONSTRAINT portal_mail_outbox_producer_format_check,
   DROP CONSTRAINT portal_mail_complete_producer,
   ADD CONSTRAINT portal_mail_outbox_producer_format_check CHECK(producer_format=1),
   ADD CONSTRAINT portal_mail_complete_producer CHECK(
     num_nonnulls(producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256)=0 OR
     (num_nonnulls(producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256)=6 AND
       producer_format=1 AND kind='order-confirmation'));
 DELETE FROM portal_schema_version WHERE version=33`); err != nil {
		t.Fatal("historical fixture could not reconstruct the workspace schema", err)
	}
}

// rewindOriginalConfirmationFixture removes later migrations and the v30 producer
// metadata while preserving the frozen mail, sender receipt and older ledger.
func rewindOriginalConfirmationFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindServiceContractsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_workspace_settings;
 DELETE FROM portal_schema_version WHERE version=32;
 DROP TABLE portal_preview_receipts;
 ALTER TABLE portal_mail_outbox
 DROP CONSTRAINT portal_mail_original_order, DROP CONSTRAINT portal_mail_original_acceptance,
 DROP CONSTRAINT portal_mail_complete_producer, DROP CONSTRAINT portal_mail_body_digest,
 DROP COLUMN producer_format, DROP COLUMN acceptance_id, DROP COLUMN proposal_version,
 DROP COLUMN proposal_sha256, DROP COLUMN terms_sha256, DROP COLUMN body_sha256;
 ALTER TABLE portal_orders DROP CONSTRAINT portal_order_confirmation_binding;
 ALTER TABLE portal_proposal_acceptances DROP CONSTRAINT portal_acceptance_confirmation_binding;
 DELETE FROM portal_schema_version WHERE version IN (30,31)`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-confirmation-proof schema", err)
	}
}

// rewindOperatorAuditFixture removes only the disposable v28 operator audit log.
func rewindOperatorAuditFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOriginalConfirmationFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_workspaces; DELETE FROM portal_schema_version WHERE version=29`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-workspace schema", err)
	}
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_operator_audit;
 DELETE FROM portal_schema_version WHERE version=28`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-audit schema", err)
	}
}

// rewindAddonEndsFixture removes only the disposable v27 add-on ends.
func rewindAddonEndsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOperatorAuditFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_addon_removals,portal_addon_ends;
 DELETE FROM portal_schema_version WHERE version=27`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-add-on-end schema", err)
	}
}

// rewindRequestClosuresFixture removes only the disposable v26 request closures.
func rewindRequestClosuresFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindAddonEndsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_request_closures;
 DELETE FROM portal_schema_version WHERE version=26`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-closure schema", err)
	}
}

// rewindOrderAddonsFixture removes only the disposable v25 order add-ons.
func rewindOrderAddonsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindRequestClosuresFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_order_addons;
 DELETE FROM portal_schema_version WHERE version=25`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-add-on schema", err)
	}
}

// rewindLaunchPlacesFixture removes only the disposable v24 launch places.
func rewindLaunchPlacesFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOrderAddonsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_launch_places;
 DELETE FROM portal_schema_version WHERE version=24`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-launch schema", err)
	}
}

// rewindMailFixture removes only the disposable v23 mail outbox and deliveries.
func rewindMailFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindLaunchPlacesFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_mail_deliveries,portal_mail_outbox;
 DELETE FROM portal_schema_version WHERE version=23`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-mail schema", err)
	}
}

// rewindEarlyStartFixture removes only the disposable v22 early start, completion
// and settlement records.
func rewindEarlyStartFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindMailFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_withdrawal_settlements,portal_order_completions;
 ALTER TABLE portal_orders DROP COLUMN early_start_at;
 DELETE FROM portal_schema_version WHERE version=22`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-early-start schema", err)
	}
}

// rewindWithdrawalsFixture removes only the disposable v21 withdrawal table.
func rewindWithdrawalsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindEarlyStartFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_withdrawal_cancellations,portal_order_withdrawals;
 DELETE FROM portal_schema_version WHERE version=21`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-withdrawal schema", err)
	}
}

// rewindClientOrderEndsFixture removes only the disposable v20 client ends,
// with the synthetic subscription ends that follow them.
func rewindClientOrderEndsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWithdrawalsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DELETE FROM portal_card_cancellations WHERE order_id IN (SELECT order_id FROM portal_order_ends WHERE source='client');
 DELETE FROM portal_order_ends WHERE source='client';
 ALTER TABLE portal_order_ends DROP CONSTRAINT portal_order_end_client, DROP CONSTRAINT portal_order_end_source, DROP COLUMN client_issuer, DROP COLUMN client_subject,
  ADD CONSTRAINT portal_order_ends_source_check CHECK(source IN ('operator','stripe'));
 DELETE FROM portal_schema_version WHERE version=20`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-client-end schema", err)
	}
}

// rewindWorkFundingFixture removes only the disposable v19 funding binding,
// with the synthetic approvals that use it.
func rewindWorkFundingFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindClientOrderEndsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DELETE FROM portal_work_current WHERE approval_id IN (SELECT id FROM portal_work_approvals WHERE order_id IS NOT NULL);
 DELETE FROM portal_work_revocations WHERE approval_id IN (SELECT id FROM portal_work_approvals WHERE order_id IS NOT NULL);
 DELETE FROM portal_work_approvals WHERE order_id IS NOT NULL;
 ALTER TABLE portal_work_approvals DROP CONSTRAINT portal_work_approval_charge, DROP CONSTRAINT portal_work_approval_order, DROP CONSTRAINT portal_work_approval_agreement,
  DROP CONSTRAINT portal_work_approval_one_binding, DROP COLUMN order_id, DROP COLUMN charge_period, ALTER COLUMN invoice_sequence SET NOT NULL;
 ALTER TABLE portal_order_charges DROP CONSTRAINT portal_charge_work_binding;
 ALTER TABLE portal_orders DROP CONSTRAINT portal_order_work_binding;
 DELETE FROM portal_schema_version WHERE version=19`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-work-funding schema", err)
	}
}

// rewindOrderEndsFixture removes only the disposable v18 end and reversal tables.
func rewindOrderEndsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindWorkFundingFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_charge_reversals,portal_card_cancellations,portal_order_ends;
 DELETE FROM portal_schema_version WHERE version=18`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-order-end schema", err)
	}
}

// rewindCardsFixture removes only the disposable v17 card checkout and event tables.
func rewindCardsFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOrderEndsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_card_checkouts,portal_stripe_events;
 DELETE FROM portal_schema_version WHERE version=17`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-card schema", err)
	}
}

// rewindOrdersFixture removes only the disposable v16 order and billing tables.
func rewindOrdersFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindCardsFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_order_charges,portal_orders,portal_numina_contacts;
 DELETE FROM portal_schema_version WHERE version=16`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-order schema", err)
	}
}

func rewindWorkApprovalFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rewindOrdersFixture(t, pool)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE portal_requests DROP CONSTRAINT portal_requests_product_check;
 ALTER TABLE portal_requests ADD CONSTRAINT portal_requests_product_check CHECK(product IN ('website','app','service'));
 DELETE FROM portal_schema_version WHERE version=15`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-other-request schema", err)
	}
	if _, err := pool.Exec(t.Context(), `DROP TABLE portal_work_current,portal_work_revocations,portal_work_approvals;
 ALTER TABLE portal_invoices DROP CONSTRAINT portal_invoice_work_binding;
 DELETE FROM portal_schema_version WHERE version=14`); err != nil {
		t.Fatal("historical fixture could not reconstruct pre-approval schema", err)
	}
}

func TestRuntimeHasNoMigrationAuthority(t *testing.T) {
	pool := fixtureDB(t)
	ctx := context.Background()
	var superuser, bypass, createRole, createDB bool
	if err := pool.QueryRow(ctx, `SELECT rolsuper,rolbypassrls,rolcreaterole,rolcreatedb FROM pg_roles WHERE rolname=current_user`).Scan(&superuser, &bypass, &createRole, &createDB); err != nil {
		t.Fatal(err)
	}
	if superuser || bypass || createRole || createDB {
		t.Fatal("test runtime has privileged database authority")
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE portal_unexpected_runtime_ddl(id integer)`); err == nil {
		t.Fatal("runtime unexpectedly owns schema creation")
	}
	if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET version=999`); err == nil {
		t.Fatal("runtime unexpectedly owns migration ledger")
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("runtime unexpectedly performed a migration")
	}
}

func TestMigrationVersionAndConcurrency(t *testing.T) {
	fixtureDB(t)
	pool := migrationDB(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := Migrate(ctx, pool); err != nil {
				t.Errorf("concurrent repeat migration: %v", err)
			}
		})
	}
	wg.Wait()
	var original string
	if err := pool.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=1`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`UPDATE portal_schema_version SET checksum='changed' WHERE version=1`, `UPDATE portal_schema_version SET version=999 WHERE version=1`} {
		if _, err := pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
		if err := Migrate(ctx, pool); err == nil {
			t.Error("unknown or changed migration accepted")
		}
		if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET version=1,checksum=$1 WHERE version=1 OR version=999`, original); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal("version checks changed durable schema", err)
	}
}

// TestSessionMigrationPreservesIdentity applies later migrations to a real v1
// fixture while preserving revoked authority and refusing altered ledger history.
func TestSessionMigrationPreservesIdentity(t *testing.T) {
	fixtureDB(t)
	pool := migrationDB(t)
	rewindContactVerificationFixture(t, pool)
	ctx := context.Background()
	// Recreate the actual v1 starting point in the disposable fixture only.
	if _, err := pool.Exec(ctx, `DROP TABLE portal_proposal_visibility; DROP TABLE portal_proposals; DROP TABLE portal_requests; DROP TABLE portal_contacts; DROP TABLE portal_sessions; DELETE FROM portal_schema_version WHERE version>=2; INSERT INTO portal_memberships VALUES('https://fixture.invalid','existing','client-existing','client',true)`); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := pool.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=1`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var after, client string
	var revoked bool
	if err := pool.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=1`).Scan(&after); err != nil || before != after {
		t.Fatal("v1 checksum changed", err)
	}
	if err := pool.QueryRow(ctx, `SELECT client_id,revoked FROM portal_memberships WHERE subject='existing'`).Scan(&client, &revoked); err != nil || client != "client-existing" || !revoked {
		t.Fatal("migration changed existing authority", err)
	}
	var checksum string
	if err := pool.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=2`).Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET checksum='changed' WHERE version=2`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("changed v2 migration accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET checksum=$1 WHERE version=2`, checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM portal_schema_version WHERE version=1`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("missing ledger prefix accepted")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO portal_schema_version VALUES(1,$1)`, before); err != nil {
		t.Fatal(err)
	}
}

// TestContactMigrationPreservesIdentityAndSessions starts at actual v2 and checks
// that v3 preserves identity/session bytes and detects changed contact schema.
func TestContactMigrationPreservesIdentityAndSessions(t *testing.T) {
	fixtureDB(t)
	pool := migrationDB(t)
	rewindContactVerificationFixture(t, pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DROP TABLE portal_proposal_visibility; DROP TABLE portal_proposals; DROP TABLE portal_requests; DROP TABLE portal_contacts; DELETE FROM portal_schema_version WHERE version>=3; INSERT INTO portal_memberships VALUES('https://fixture.invalid','existing','client-existing','client',true); INSERT INTO portal_sessions VALUES('synthetic-session',decode('001122','hex'),now()+interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	var identityChecksum, sessionChecksum string
	if err := pool.QueryRow(ctx, "SELECT checksum FROM portal_schema_version WHERE version=1").Scan(&identityChecksum); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT checksum FROM portal_schema_version WHERE version=2").Scan(&sessionChecksum); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_memberships WHERE subject='existing' AND client_id='client-existing' AND revoked) AND EXISTS(SELECT 1 FROM portal_sessions WHERE token='synthetic-session' AND data=decode('001122','hex')) AND EXISTS(SELECT 1 FROM portal_schema_version WHERE version=1 AND checksum=$1) AND EXISTS(SELECT 1 FROM portal_schema_version WHERE version=2 AND checksum=$2)`, identityChecksum, sessionChecksum).Scan(&preserved); err != nil || !preserved {
		t.Fatal("v3 migration changed existing identity/session data", err)
	}
	var checksum string
	if err := pool.QueryRow(ctx, "SELECT checksum FROM portal_schema_version WHERE version=3").Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE portal_schema_version SET checksum='changed' WHERE version=3"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("changed contact migration accepted")
	}
	if _, err := pool.Exec(ctx, "UPDATE portal_schema_version SET checksum=$1 WHERE version=3", checksum); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

func TestRequestMigrationPreservesExistingVersionsAndContacts(t *testing.T) {
	fixtureDB(t)
	pool := migrationDB(t)
	rewindContactVerificationFixture(t, pool)
	ctx := context.Background()
	var before string
	if err := pool.QueryRow(ctx, `SELECT string_agg(version::text||':'||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=3`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE portal_proposal_visibility; DROP TABLE portal_proposals; DROP TABLE portal_requests; DELETE FROM portal_schema_version WHERE version>=4; INSERT INTO portal_contacts(client_id,name,email,company,revision) VALUES('synthetic-existing','Existing','existing@example.invalid','',2)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var after, name, checksum string
	if err := pool.QueryRow(ctx, `SELECT string_agg(version::text||':'||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=3`).Scan(&after); err != nil || before != after {
		t.Fatal("request migration changed earlier checksums", err)
	}
	if err := pool.QueryRow(ctx, `SELECT name FROM portal_contacts WHERE client_id='synthetic-existing' AND revision=2`).Scan(&name); err != nil || name != "Existing" {
		t.Fatal("request migration changed existing profile", err)
	}
	if err := pool.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=4`).Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET checksum='changed' WHERE version=4`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err == nil {
		t.Fatal("changed request migration accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE portal_schema_version SET checksum=$1 WHERE version=4`, checksum); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

func TestPaceFundingCutoffMigrationPreservesTheFunctionAndGrant(t *testing.T) {
	runtime := fixtureDB(t)
	owner := migrationDB(t)
	ctx := t.Context()
	rewindRequestPreferencesFixture(t, owner)
	restoreFixtureFunction(t, owner, paceFundingSchema, "public.portal_pace_funding")
	fixtureExec(t, owner, `DELETE FROM portal_schema_version WHERE version=67`)
	if err := CheckSchemaCurrent(ctx, runtime); err == nil {
		t.Fatal("the current runtime admitted the v66 fixture")
	}

	const function = `SELECT oid::text,proacl::text FROM pg_proc WHERE oid=$1::regprocedure`
	var oldOID, oldGrant string
	if err := owner.QueryRow(ctx, function, paceFundingFunction).Scan(&oldOID, &oldGrant); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := CheckSchemaCurrent(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	var oid, grant string
	if err := owner.QueryRow(ctx, function, paceFundingFunction).Scan(&oid, &grant); err != nil || oid != oldOID || grant != oldGrant {
		t.Fatalf("replacing the funding function changed its identity or grants: %v", err)
	}
}

func rewindPaceEarlyStartFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindEUSalesFixture(t, owner)
	for name, source := range map[string]string{"public.portal_pace_pricing": paceNoticeReceiptsSchema, "public.portal_pace_funding": paceChangesSchema} {
		restoreFixtureFunction(t, owner, strings.Replace(source, "CREATE OR REPLACE FUNCTION "+name, "CREATE FUNCTION "+name, 1), name)
	}
	_, view, found := strings.Cut(paceNoticeReceiptsSchema, "CREATE VIEW ")
	view, _, terminated := strings.Cut(view, ";")
	if !found || !terminated {
		t.Fatal("could not find the v106 Pace view")
	}
	fixtureExec(t, owner, "CREATE OR REPLACE VIEW "+view)
	fixtureExec(t, owner, `DROP TABLE public.portal_order_pace_choices,public.portal_card_pace_reversion_applications,public.portal_card_pace_reversions;
 ALTER TABLE public.portal_pace_agreements DROP COLUMN early_start_at;
 DELETE FROM portal_schema_version WHERE version=109;`)
}

func rewindInvoiceMailFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindPaceEarlyStartFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_invoice_mails;
 ALTER TABLE public.portal_contacts DROP COLUMN invoice_emails, DROP COLUMN invoice_email;
 DELETE FROM portal_schema_version WHERE version=108;`)
}

func rewindContentInventoryFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindHostedDomainsFixture(t, owner)
	fixtureExec(t, owner, `ALTER TABLE public.portal_news_sites DROP COLUMN other_days;
 DROP TABLE public.portal_website_photos;
 DROP TABLE public.portal_website_materials_completions;
 DROP TRIGGER portal_remove_withdrawn_website_materials ON public.portal_order_withdrawals;
 DROP FUNCTION public.portal_remove_withdrawn_website_materials();
 DROP TABLE public.portal_website_materials;
 DROP TABLE public.portal_code_mails;
 DROP TABLE public.portal_code_snapshots;
 DROP FUNCTION public.portal_operator_project_content_inventory(text,text,text,text,uuid);
 DROP TABLE public.portal_project_content_inventory;
 DELETE FROM portal_schema_version WHERE version IN (145,146,147,148,149,150,151,152);`+priorOperatorMailConstraint())
}

func rewindHostedDomainStatesFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `ALTER TABLE public.portal_progress_mails DROP CONSTRAINT portal_progress_mails_kind_check;
 ALTER TABLE public.portal_progress_mails ADD CONSTRAINT portal_progress_mails_event_check CHECK (event>=0),
  ADD CONSTRAINT portal_progress_mails_kind_check CHECK (kind IN ('awaiting-input','ready-for-review','complete','partial')),
  ADD CONSTRAINT portal_progress_mails_check CHECK ((event=0)=(kind IN ('complete','partial')));
 ALTER TABLE public.portal_hosted_domains DROP COLUMN revision;
 DELETE FROM portal_schema_version WHERE version=163;
 ALTER TABLE public.portal_hosted_domains DROP COLUMN checked_at,DROP COLUMN state,DROP COLUMN www_state;
 DELETE FROM portal_schema_version WHERE version=162;`)
}

func rewindAgentActivityFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindSuggestionsFixture(t, owner)
	rewindArchives(t, owner)
	rewindHostedDomainStatesFixture(t, owner)
	fixtureExec(t, owner, paceLeaseRoutine(workStops, "portal_work_item_open")+
		`DROP FUNCTION `+agentCalls+`,public.portal_work_paused(text,text),public.portal_work_pause_scopes(text,text);
 DROP TABLE public.portal_work_pauses,public.portal_agent_mails;
 ALTER TABLE public.portal_operator_mails DROP COLUMN batch_day;
 DELETE FROM portal_schema_version WHERE version IN (160,161);`)
}

func rewindHostedDomainsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindAgentActivityFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_card_checkout_preparations;
 DELETE FROM portal_schema_version WHERE version=159;`)
	fixtureExec(t, owner, paceLeaseRoutine(workStops, "portal_work_stops")+
		paceLeaseRoutine(buildRequestReviewSchema(), "portal_release_work_checked")+`DROP FUNCTION `+questionCalls+","+questionRelease+`;
 DROP TABLE public.portal_work_replies,public.portal_question_reviews,public.portal_question_drafts;
 DELETE FROM portal_schema_version WHERE version=158;`)
	fixtureExec(t, owner, reviewAnswerSchema()+`DROP FUNCTION `+deliveryCalls+","+deliveryEventWriter+`;
 ALTER TABLE public.portal_work_events DROP COLUMN release_transaction;
 DROP TABLE public.portal_delivery_answers,public.portal_delivery_checks,public.portal_work_notices;
 DELETE FROM portal_schema_version WHERE version=157;`)
	rewindRequestReviewFixture(t, owner)
	rewindProjectApprovalFixture(t, owner)
	fixtureExec(t, owner, `DROP FUNCTION public.portal_refresh_application_details(text,text,text,uuid,text,text,text,text,text,text,text,text);
 DROP TABLE public.portal_application_details;
 DROP TABLE public.portal_hosted_domains;
 DELETE FROM portal_schema_version WHERE version IN (153,154);`)
}

func rewindNewsShownFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindContentInventoryFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_hosted_websites;
 ALTER TABLE public.portal_news_sites DROP COLUMN website,DROP COLUMN shown_at,DROP COLUMN weekly_hours,DROP COLUMN hours_revision;
 DELETE FROM portal_schema_version WHERE version IN (141,142,143,144);`)
}

func rewindProjectCollectionFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindNewsShownFixture(t, owner)
	fixtureExec(t, owner, `DROP FUNCTION public.portal_project_collection(text,text,text,text,uuid,boolean);
 ALTER TABLE public.portal_code_downloads DROP COLUMN work_revisions,DROP COLUMN work_omitted;
 DELETE FROM portal_schema_version WHERE version=140;`)
}

func rewindEarlierOrderEndsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindProjectCollectionFixture(t, owner)
	_, actor, found := strings.Cut(requestCancellationsSchema, "ADD CONSTRAINT portal_request_closure_actor")
	actor, _, ended := strings.Cut(actor, ";")
	if !found || !ended {
		t.Fatal("could not find the v60 closure check")
	}
	fixtureExec(t, owner, `DELETE FROM portal_request_closures WHERE ended_project_order IS NOT NULL;
 ALTER TABLE portal_request_closures DROP COLUMN ended_project_order;
 ALTER TABLE portal_requests DROP CONSTRAINT portal_feature_order;
 DELETE FROM portal_schema_version WHERE version=139;
 ALTER TABLE portal_request_closures ADD CONSTRAINT portal_request_closure_actor`+actor)
	fixtureExec(t, owner, buildPaceEarlyStartFunding()+paceLeaseRoutine(paceLeaseAuthoritySchema, "portal_pace_work_authority"))
	fixtureExec(t, owner, endingEmailsSchema+`
 DROP TABLE public.portal_earlier_card_cancellations,public.portal_earlier_order_ends;
 ALTER TABLE public.portal_order_ends DROP CONSTRAINT portal_order_end_original;
 DELETE FROM portal_schema_version WHERE version=138;`)
}

func rewindPaceReleasesFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindEarlierOrderEndsFixture(t, owner)
	restoreFixtureFunction(t, owner, paceQueueCandidateFactsSchema, "public.portal_pace_work_candidate")
	fixtureExec(t, owner, "ALTER FUNCTION "+pacePricingFunction+" ROWS 1000")
	fixtureExec(t, owner, "DROP FUNCTION "+operatorWaitTimingFunction+"; DROP FUNCTION "+paceReleaseFunctions+`,public.portal_pace_released_at(text,text),public.portal_pace_hosting_clear(text,text),public.portal_request_text_revision(text,text);
 DROP TABLE public.portal_card_refund_observations; DROP TABLE public.portal_news_posts; DROP TABLE public.portal_news_sites; DROP TABLE public.portal_project_progress_answers; DROP TABLE public.portal_asked_kinds; DROP TABLE public.portal_project_progress_notes; DROP FUNCTION public.portal_project_code(text,text,text,text,uuid); DROP TABLE public.portal_code_downloads; DROP TABLE public.portal_feedback_follow_ups; DROP TABLE public.portal_progress_mails; DROP TABLE public.portal_hosting_notice_follow_ups; DROP TABLE public.portal_returned_emails;
 DROP TABLE public.portal_pace_releases; DROP TABLE public.portal_operator_mails; DROP TABLE public.portal_sign_up_requests;
 ALTER TABLE public.portal_card_checkouts DROP COLUMN subscription_ended_at;
 ALTER TABLE public.portal_requests DROP COLUMN started_by_operator;
 ALTER TABLE public.portal_workspace_settings DROP COLUMN signed_up_at;
 DELETE FROM portal_schema_version WHERE version IN (113,114,115,116,117,118,119,120,121,122,123,124,125,126,127,128,129,130,131,132,133,134,135,136,137);`)
}

func TestHostedWebsiteSchemaBindsTheProjectAndCheck(t *testing.T) {
	b := newBrowserFixture(t)
	seedTriageRequest(t, b, proposalRequestID, "Fictional website", time.Now())
	const insert = `INSERT INTO portal_hosted_websites(request_id,client_id,address) VALUES($1,$2,$3)`
	const address = "https://fictional.example.invalid"
	_, err := b.pool.Exec(t.Context(), insert, proposalRequestID, "another-client", address)
	refused(t, "23503", "another workspace's website", err)
	_, err = b.pool.Exec(t.Context(), insert, proposalRequestID, "private-client-key", "http://fictional.example.invalid")
	refused(t, "23514", "plain HTTP", err)
	fixtureExec(t, b.pool, insert, proposalRequestID, "private-client-key", address)
	for _, invalid := range []string{
		`UPDATE portal_hosted_websites SET result='answered'`,
		`UPDATE portal_hosted_websites SET result='failed',checked_at=now()`,
		`UPDATE portal_hosted_websites SET down=true,incident=1`,
		`INSERT INTO portal_operator_mails(kind,request_id) SELECT 'website-down',request_id FROM portal_hosted_websites`,
	} {
		_, err = b.pool.Exec(t.Context(), invalid)
		refused(t, "23514", invalid, err)
	}
}

// cspell:words bcher bücher
func TestHostedDomainMigrationBindsOneCanonicalDomainToTheProject(t *testing.T) {
	b := newBrowserFixture(t)
	ctx, owner := t.Context(), migrationDB(t)
	rewindHostedDomainsFixture(t, owner)
	seedTriageRequest(t, b, proposalRequestID, "Fictional website", time.Now())
	const client = "private-client-key"
	fixtureExec(t, b.pool, `INSERT INTO portal_hosted_websites(request_id,client_id,address)
 VALUES($1,$2,'https://fictional.example.invalid')`, proposalRequestID, client)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 152)
	var untouched bool
	if err := b.pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM portal_hosted_domains)
 AND EXISTS(SELECT 1 FROM portal_hosted_websites WHERE request_id=$1 AND client_id=$2
   AND address='https://fictional.example.invalid')`, proposalRequestID, client).Scan(&untouched); err != nil || !untouched {
		t.Fatal("the migration changed the existing website record or filled in a domain", err)
	}

	const insert = `INSERT INTO portal_hosted_domains(request_id,client_id,domain) VALUES($1,$2,$3)`
	const domain = "xn--bcher-kva.example.invalid"
	_, err := b.pool.Exec(ctx, insert, proposalRequestID, "another-client", domain)
	refused(t, "23503", "another workspace's domain", err)
	maxDomain := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("b", 61)
	for _, invalid := range []string{
		"", "invalid", "Example.invalid", "bücher.invalid", "example.invalid.", "example..invalid",
		"-example.invalid", "example-.invalid", "example_site.invalid", "https://example.invalid", "www.example.invalid", "127.0.0.1",
		"example.invalid:443", "example.invalid/path", "example.invalid\n", strings.Repeat("a", 64) + ".invalid",
		maxDomain + "b",
	} {
		_, err := b.pool.Exec(ctx, insert, proposalRequestID, client, invalid)
		refused(t, "23514", invalid, err)
	}
	fixtureExec(t, b.pool, insert, proposalRequestID, client, domain)
	_, err = b.pool.Exec(ctx, insert, proposalRequestID, client, "replacement.example.invalid")
	refused(t, "23505", "a second domain on the project", err)
	fixtureExec(t, b.pool, `UPDATE portal_hosted_domains SET domain=$1 WHERE request_id=$2`, maxDomain, proposalRequestID)
	var saved string
	if err := b.pool.QueryRow(ctx, `SELECT domain FROM portal_hosted_domains WHERE request_id=$1`, proposalRequestID).Scan(&saved); err != nil || saved != maxDomain {
		t.Fatal("the runtime did not save a domain at the hostname length limit", err)
	}
}

func TestEarlierOrderEndMigrationKeepsTheOriginalAndBindsTheSubscription(t *testing.T) {
	b, _ := subscribedCardOrderWith(t, 0)
	ctx, owner, order := t.Context(), migrationDB(t), orderID(t, b)
	rewindEarlierOrderEndsFixture(t, owner)
	fixtureExec(t, b.pool, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,'2027-12-01','operator','https://fixture.invalid','operator')`, order)
	fixtureExec(t, b.pool, `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at)
 VALUES('sub_1',$1,'2028-01-01T00:00:00Z')`, order)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 137)
	if err := CheckRuntimeRole(ctx, b.pool); err != nil {
		t.Fatal(err)
	}
	const earlier = `INSERT INTO portal_earlier_order_ends
 (order_id,original_source,original_last_month,last_month,client_issuer,client_subject,client_confirmation)
 VALUES($1,$2,$3::text::date,$4::text::date,'https://fixture.invalid','client',$5)`
	const receipt = `INSERT INTO portal_earlier_card_cancellations(subscription_id,order_id,cancel_at)
 VALUES($2,$1,'2027-03-01T00:00:00Z')`
	refuse := func(code, query string, args ...any) {
		t.Helper()
		_, err := b.pool.Exec(ctx, query, args...)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("wanted PostgreSQL error %s, got %v", code, err)
		}
	}
	refuse("23503", receipt, order, "sub_1")
	refuse("23514", earlier, order, "client", "2027-12-01", "2027-02-01", "Agreed")
	refuse("23503", earlier, order, "operator", "2027-11-01", "2027-02-01", "Agreed")
	for _, invalid := range []string{"2027-12-01", "2028-01-01", "2027-02-02"} {
		refuse("23514", earlier, order, "operator", "2027-12-01", invalid, "Agreed")
	}
	refuse("23514", earlier, order, "operator", "2027-12-01", "2027-02-01", "")
	fixtureExec(t, b.pool, earlier, order, "operator", "2027-12-01", "2027-02-01", "Agreed")
	refuse("23505", earlier, order, "operator", "2027-12-01", "2027-01-01", "Agreed")
	refuse("23503", receipt, order, "sub_unknown")
	fixtureExec(t, b.pool, receipt, order, "sub_1")
	refuse("23505", receipt, order, "sub_1")
	var intact bool
	if err := b.pool.QueryRow(ctx, `SELECT e.source='operator' AND e.last_month='2027-12-01'
 AND x.cancel_at='2028-01-01T00:00:00Z' AND c.last_month='2027-02-01' AND r.cancel_at='2027-03-01T00:00:00Z'
 FROM portal_order_ends e JOIN portal_card_cancellations x USING(order_id)
 JOIN portal_earlier_order_ends c USING(order_id)
 JOIN portal_earlier_card_cancellations r USING(order_id,subscription_id)
 WHERE e.order_id=$1`, order).Scan(&intact); err != nil || !intact {
		t.Fatal("the customer end did not preserve the operator end and both Stripe confirmations", err)
	}
}

func TestEarlierOrderEndStopsPaceFundingAfterTheCustomersLastMonth(t *testing.T) {
	q := newPaceQueueFixture(t)
	const workspace = "earlier-end-workspace"
	order := q.paceCustomer(t, workspace, "slow", 50_000)
	now := time.Now()
	feature := q.feature(t, order, now.Add(-time.Hour))
	last := currentMonth(now)
	next := last.AddDate(0, 1, 0)
	fixtureExec(t, q.pool, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,$2,'operator','https://fixture.invalid','operator')`, order, next)
	// With the original end, this month's settlement also covers the renewal grace period.
	assertPaceFunding(t, q.browserFixture, feature, workspace, next, "slow", monthPeriod(last))
	fixtureExec(t, q.pool, `INSERT INTO portal_earlier_order_ends
 (order_id,original_last_month,last_month,client_issuer,client_subject,client_confirmation)
 VALUES($1,$2,$3,'https://fixture.invalid','client','Agreed')`, order, next, last)
	assertPaceFunding(t, q.browserFixture, feature, workspace, now, "slow", monthPeriod(last))
	assertPaceFunding(t, q.browserFixture, feature, workspace, next, "", "")
}

func TestMigrationKeepsExistingFeaturesWaitingForReview(t *testing.T) {
	q := newPaceQueueFixture(t)
	ctx := t.Context()
	order := q.paceCustomer(t, "existing-pace-customer", "slow", 50_000)
	feature := q.feature(t, order, time.Now().Add(-time.Hour))
	// Only the row estimate changes. Preserve the existing function, its
	// implementation and the restricted runtime's permission to use it.
	pricing := func(want int) string {
		t.Helper()
		var definition string
		if err := q.pool.QueryRow(ctx, `SELECT oid::text || prosrc FROM pg_proc
 WHERE oid=$1::regprocedure AND prorows=$2 AND has_function_privilege(current_user,oid,'EXECUTE')`,
			pacePricingFunction, want).Scan(&definition); err != nil {
			t.Fatalf("expected a pricing estimate of %d rows: %v", want, err)
		}
		return definition
	}
	rewindPaceReleasesFixture(t, q.owner)
	original := pricing(1000)
	assertPaceQueueCandidate(t, q.browserFixture, feature, 1)
	if CheckSchemaCurrent(ctx, q.pool) == nil || CheckRuntimeRole(ctx, q.pool) == nil {
		t.Fatal("the new runtime accepted an installation without Pace releases")
	}
	if err := MigrateWithRuntimeRole(ctx, q.owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	if err := CheckSchemaCurrent(ctx, q.pool); err != nil {
		t.Fatal(err)
	}
	if err := CheckRuntimeRole(ctx, q.pool); err != nil {
		t.Fatal(err)
	}
	if pricing(1) != original {
		t.Fatal("the queue migration changed the pricing calculation")
	}
	var kept bool
	if err := q.pool.QueryRow(ctx, `SELECT project_order_id=$2 AND title='Fictional feature'
 AND brief='Fictional brief' FROM portal_requests WHERE id=$1`, feature, order).Scan(&kept); err != nil || !kept {
		t.Fatalf("the migration changed a customer's feature or its project: %v", err)
	}
	assertPaceQueueCandidate(t, q.browserFixture, feature, 0)
	q.releaseFeature(t, "recorded", feature, 0)
	assertPaceQueueCandidate(t, q.browserFixture, feature, 1)
}

func rewindEUSalesFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindPaceReleasesFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_offer_mails; ALTER TABLE public.portal_requests DROP COLUMN language;
 DROP TABLE public.portal_card_money; DELETE FROM portal_schema_version WHERE version IN (111,112);`)
	fixtureExec(t, owner, `ALTER TABLE public.portal_card_checkouts DROP COLUMN customer_id;
 ALTER TABLE public.portal_orders DROP CONSTRAINT portal_order_vat, DROP COLUMN vat_treatment, DROP COLUMN vat_country,
  DROP COLUMN vat_number, DROP COLUMN vat_name, DROP COLUMN vat_checked_at, DROP COLUMN vat_check_reference;
 ALTER TABLE public.portal_contacts DROP CONSTRAINT portal_contact_vat_country, DROP CONSTRAINT portal_contact_eu_address, DROP COLUMN vat_number,
  DROP CONSTRAINT portal_contacts_billing_country_check,
  ADD CONSTRAINT portal_contacts_billing_country_check CHECK (billing_country IN ('','DK','other'));
 DELETE FROM portal_schema_version WHERE version=110;`)
}

func rewindContactBillingFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindInvoiceMailFixture(t, owner)
	fixtureExec(t, owner, `ALTER TABLE public.portal_contacts DROP CONSTRAINT portal_contact_danish_address,
 DROP COLUMN billing_country, DROP COLUMN cvr, DROP COLUMN street, DROP COLUMN zip, DROP COLUMN city;
 DELETE FROM portal_schema_version WHERE version=107;`)
}

func rewindPaceNoticeReceiptsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindContactBillingFixture(t, owner)
	restoreFixtureFunction(t, owner, paceChangesSchema, "public.portal_pace_pricing")
	fixtureExec(t, owner, `DROP VIEW public.portal_pace_changes;
 DROP FUNCTION public.portal_insert_legacy_pace_change();
 DROP TABLE public.portal_pace_notice_receipts;
 ALTER TABLE public.portal_pace_agreements RENAME TO portal_pace_changes;
 ALTER TABLE public.portal_pace_changes DROP COLUMN notice_required;
 DELETE FROM portal_schema_version WHERE version=106;`)
}

func rewindWorkspaceInvitationEmailRetryFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindPaceNoticeReceiptsFixture(t, owner)
	restoreFixtureFunction(t, owner, workspaceInvitationDeliverySchema, "public.portal_guard_workspace_invitation_attempt")
	fixtureExec(t, owner, `DROP TABLE public.portal_order_mail_retries;
 ALTER TABLE public.portal_workspace_invitation_notices
 DROP CONSTRAINT portal_workspace_invitation_attempt_limit, DROP COLUMN operator_retry,
 ADD CONSTRAINT portal_workspace_invitation_notices_attempt_count_check CHECK (attempt_count BETWEEN 0 AND 3);
 DELETE FROM portal_schema_version WHERE version IN (104,105);`)
}

func rewindHostingNoticeStatementsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindWorkspaceInvitationEmailRetryFixture(t, owner)
	restoreFixtureFunction(t, owner, reviewInvitationDispatchSchema, "public.portal_review_invitation_pending")
	fixtureExec(t, owner, `DROP TABLE public.portal_hosting_notice_statements;
 DELETE FROM portal_schema_version WHERE version IN (102,103);`)
}

func rewindHostedProcessingScheduleFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindHostingNoticeStatementsFixture(t, owner)
	_, restore, found := strings.Cut(proposalUpdateTermsSchema, "ALTER TABLE public.portal_proposals\n  DROP CONSTRAINT")
	constraint, _, terminated := strings.Cut(restore, "\n\nALTER TABLE public.portal_orders")
	if !found || !terminated {
		t.Fatal("could not find the v66 proposal content check")
	}
	fixtureExec(t, owner, "ALTER TABLE public.portal_proposals\n  DROP CONSTRAINT"+constraint)
	fixtureExec(t, owner, `ALTER TABLE public.portal_proposals
 DROP COLUMN processing_schedule_en, DROP COLUMN processing_schedule_da;
 DROP FUNCTION public.portal_processing_schedule_hash(text,text,text);
 DROP FUNCTION public.portal_proposal_terms_hash(text,smallint,text,smallint,text);
 DELETE FROM portal_schema_version WHERE version=101;`)
}

func rewindPaceAgreementsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindHostedProcessingScheduleFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_hosting_notice_outcomes,public.portal_hosting_notice_decisions,public.portal_hosting_notice_receipts,public.portal_card_pace_applications,public.portal_card_pace_intents;
 ALTER TABLE public.portal_pace_changes DROP CONSTRAINT portal_pace_changes_card_order;
 ALTER TABLE public.portal_card_checkouts DROP CONSTRAINT portal_card_checkouts_pace_order;
 DELETE FROM portal_schema_version WHERE version IN (97,98,99,100);`)
	priorFunding := strings.Replace(companyStripeSchema, "CREATE OR REPLACE FUNCTION public.portal_pace_funding(",
		"CREATE FUNCTION public.portal_pace_funding(", 1)
	restoreFixtureFunction(t, owner, priorFunding, "public.portal_pace_funding")
	fixtureExec(t, owner, `DROP FUNCTION `+pacePricingFunction+`;
 DROP TABLE public.portal_pace_mail_deliveries,public.portal_pace_withdrawals,public.portal_pace_changes;
 DELETE FROM portal_schema_version WHERE version=96;`)
}

func rewindToCompanyStripeFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindPaceAgreementsFixture(t, owner)
	fixtureExec(t, owner, `DROP FUNCTION `+paceReviewFunctions+`,`+projectHandoffReadyAtFunction+`;
 DELETE FROM portal_schema_version WHERE version IN (94,95);`)
}

func rewindInvoiceMailPDFRetries(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `ALTER TABLE public.portal_invoice_mails DROP COLUMN pdf_failed_attempts`)
	fixtureExec(t, owner, `DELETE FROM portal_schema_version WHERE version=183 AND checksum=$1`, migrationChecksum(invoiceMailPDFRetriesSchema))
}

func applyFixtureMigrationsWithRuntimeGrants(t *testing.T, owner, runtime *pgxpool.Pool, priorVersion int) {
	t.Helper()
	ctx := t.Context()
	if err := CheckSchemaCurrent(ctx, runtime); err == nil {
		t.Fatalf("the current runtime admitted the v%d store before migration", priorVersion)
	}
	if err := MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	if err := CheckSchemaCurrent(ctx, runtime); err != nil {
		t.Fatal(err)
	}
}

func TestPaceNoticeMigrationPreservesExistingAgreementAndScheduledOrderEmail(t *testing.T) {
	b := openOrderMailFixture(t)
	ctx := t.Context()
	owner := migrationDB(t)
	rewindPaceNoticeReceiptsFixture(t, owner)

	retryAt := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var outboxID, body string
	if err := owner.QueryRow(ctx, `SELECT id,body FROM portal_mail_outbox WHERE kind='order-confirmation'`).
		Scan(&outboxID, &body); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, owner, `INSERT INTO portal_order_mail_retries(outbox_id,failed_attempts,retry_at) VALUES($1,2,$2)`, outboxID, retryAt)
	legacy := secret()
	fixtureExec(t, owner, `INSERT INTO portal_pace_changes (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
 VALUES ($1,$2,'pace-slow',50000,59900,'2027-01-01','2026-12-10T12:00:00Z',
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture')`, legacy, orderID(t, b))

	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 105)
	if err := CheckRuntimeRole(ctx, b.pool); err != nil {
		t.Fatal(err)
	}
	var same bool
	if err := b.pool.QueryRow(ctx, `SELECT q.body=$2 AND r.failed_attempts=2 AND r.retry_at=$3
 FROM portal_order_mail_retries r JOIN portal_mail_outbox q ON q.id=r.outbox_id WHERE q.id=$1`,
		outboxID, body, retryAt).Scan(&same); err != nil || !same {
		t.Fatalf("the Pace notice migration changed a queued order confirmation or its retry schedule: %v", err)
	}
	if err := b.pool.QueryRow(ctx, `SELECT NOT notice_required AND effective_month='2027-01-01'
 FROM portal_pace_agreements WHERE id=$1`, legacy).Scan(&same); err != nil || !same {
		t.Fatalf("the Pace notice migration changed an existing agreement: %v", err)
	}
}

func TestInvoicePaceMigrationPreservesRenewalPricingForLegacyReaders(t *testing.T) {
	b, current := invoicePaceFixture(t)
	ctx := t.Context()
	owner := migrationDB(t)
	order := orderID(t, b)
	rewindPaceNoticeReceiptsFixture(t, owner)

	conn, err := b.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Conn().Prepare(ctx, "legacy_invoice_pace", `SELECT p.id,p.addon_id,p.addon_minor,p.effective_month,w.withdrawn_at
 FROM portal_pace_changes p LEFT JOIN portal_pace_withdrawals w ON w.change_id=p.id
 WHERE p.order_id=$1 ORDER BY p.accepted_at,p.id COLLATE "C"`); err != nil {
		t.Fatal(err)
	}
	addons, err := readOrderAddons(ctx, conn, order)
	if err != nil {
		t.Fatal(err)
	}
	checkLegacyPrice := func(period time.Time, want int64) {
		t.Helper()
		rows, err := conn.Query(ctx, "legacy_invoice_pace", order)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (orderPaceChange, error) {
			var change orderPaceChange
			err := row.Scan(&change.ID, &change.Addon, &change.AddonMinor, &change.EffectiveMonth, &change.Withdrawn)
			return change, err
		})
		if err != nil {
			t.Fatal(err)
		}
		pricing := projectOrder{MonthlyMinor: 67400, Addons: addons, PaceChanges: changes}
		if got, _ := pricing.monthlyPricing(monthPeriod(period)); got != want {
			t.Fatalf("legacy invoice for %s = %d, want %d", monthPeriod(period), got, want)
		}
	}
	checkLegacyPrice(current, 67400)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 105)

	change := secret()
	offered := current.AddDate(0, -1, 0)
	accepted := offered.AddDate(0, -1, 0)
	fixtureExec(t, owner, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES($1,$2,'pace-medium',150000,167400,$3,$4,
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture',true)`,
		change, order, offered, accepted)
	checkLegacyPrice(current, 67400)

	pendingRenewal := current.AddDate(0, 2, 0)
	fixtureExec(t, owner, `INSERT INTO portal_pace_notice_receipts
 (change_id,acknowledged_at,withdrawal_ends_at,effective_month) VALUES($1,$2,now()+interval '1 day',$3)`,
		change, offered, pendingRenewal)
	checkLegacyPrice(pendingRenewal, 67400)

	fixtureExec(t, owner, `UPDATE portal_pace_notice_receipts SET withdrawal_ends_at=$2,effective_month=$3 WHERE change_id=$1`,
		change, offered.AddDate(0, 0, 14), current)
	checkLegacyPrice(offered, 67400)
	checkLegacyPrice(current, 167400)

	_, err = conn.Exec(ctx, `INSERT INTO portal_pace_changes (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
 SELECT $1,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,
        issuer,subject,lang,repeat('c',64),terms_sha256,recipient,mail_subject,mail_body
 FROM portal_pace_changes WHERE id=$2`, secret(), change)
	var invalidAgreement *pgconn.PgError
	if !errors.As(err, &invalidAgreement) || invalidAgreement.ConstraintName != "new_paid_pace_needs_notice" {
		t.Fatalf("the legacy writer did not reject a paid agreement without a notice: %v", err)
	}
}

func TestCardPaceMigrationKeepsPreparedLegacyReadersOnLegacyAgreements(t *testing.T) {
	b, _, clock, _ := openCardPaceFixture(t)
	ctx := t.Context()
	order := orderID(t, b)
	owner := migrationDB(t)
	rewindPaceNoticeReceiptsFixture(t, owner)

	legacy := secret()
	legacyMonth := billingMonth("card", *clock).AddDate(0, -1, 0)
	fixtureExec(t, owner, `INSERT INTO portal_pace_changes (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
 VALUES($1,$2,'pace-medium',150000,162500,$3,$4,
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture')`,
		legacy, order, legacyMonth, legacyMonth.AddDate(0, -1, 0))
	fixtureExec(t, owner, `INSERT INTO portal_card_pace_intents (change_id,order_id,subscription_id,price_id,ready_at)
 VALUES($1,$2,'sub_pace_fixture','price_legacy',$3)`, legacy, order, legacyMonth.AddDate(0, 0, -1))
	fixtureExec(t, owner, `INSERT INTO portal_card_pace_applications(change_id) VALUES($1)`, legacy)

	conn, err := b.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Conn().Prepare(ctx, "legacy_card_pace_intents", `SELECT count(*), coalesce(bool_and(i.change_id=$2),false)
 FROM portal_card_pace_intents i JOIN portal_pace_changes p ON p.id=i.change_id WHERE p.order_id=$1`); err != nil {
		t.Fatal(err)
	}
	checkLegacy := func() {
		t.Helper()
		var count int
		var onlyLegacy bool
		err := conn.QueryRow(ctx, "legacy_card_pace_intents", order, legacy).Scan(&count, &onlyLegacy)
		if err != nil || count != 1 || !onlyLegacy {
			t.Fatalf("prepared legacy query saw %d intents, only legacy=%t: %v", count, onlyLegacy, err)
		}
	}
	checkLegacy()
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 105)

	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	checkLegacy()
	fixtureExec(t, owner, `INSERT INTO portal_pace_notice_receipts (change_id,acknowledged_at,withdrawal_ends_at,effective_month)
 SELECT id,now()-interval '16 days',now()-interval '1 day',$2 FROM portal_pace_agreements
 WHERE order_id=$1 AND notice_required`, order, legacyMonth.AddDate(0, 2, 0))
	checkLegacy()
	var records, applications int
	if err := b.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM portal_card_pace_intents WHERE order_id=$1),
 (SELECT count(*) FROM portal_card_pace_applications WHERE change_id=$2)`,
		order, legacy).Scan(&records, &applications); err != nil || records != 2 || applications != 1 {
		t.Fatalf("intents and existing provider confirmation after upgrade: records=%d applications=%d err=%v", records, applications, err)
	}

	ending := secret()
	if err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO portal_pace_changes (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
 VALUES($1,$2,'pace-none',0,12500,$3,$4,
 'https://fixture.invalid','fixture-customer','en',repeat('c',64),repeat('d',64),'customer@example.invalid','Fixture','Fixture')`,
			ending, order, legacyMonth.AddDate(0, 2, 0), *clock); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_intents (change_id,order_id,subscription_id,price_id,ready_at)
 VALUES($1,$2,'sub_pace_fixture','',$3)`, ending, order, *clock)
		return err
	}); err != nil {
		t.Fatalf("a legacy runtime could not record an ordinary ending: %v", err)
	}
	var ended bool
	if err := b.pool.QueryRow(ctx, `SELECT i.price_id='' FROM portal_card_pace_intents i
 JOIN portal_pace_agreements p ON p.id=i.change_id WHERE p.id=$1`,
		ending).Scan(&ended); err != nil || !ended {
		t.Fatalf("receipt-aware runtime did not see the legacy ending: %v", err)
	}
}

func upgradePaceReviewFromCompanyCheckout(t *testing.T, b *browserFixture) {
	t.Helper()
	ctx := t.Context()
	owner := migrationDB(t)
	const checkoutLedger = `SELECT checksum FROM portal_schema_version WHERE version=93`
	var before, after string
	if err := owner.QueryRow(ctx, checkoutLedger).Scan(&before); err != nil {
		t.Fatal(err)
	}
	rewindToCompanyStripeFixture(t, owner)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 93)
	if err := CheckRuntimeRole(ctx, b.pool); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, checkoutLedger).Scan(&after); err != nil || after != before {
		t.Fatalf("the Pace review migration changed the company checkout migration: %v", err)
	}
}

func rewindCompanyStripeFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindToCompanyStripeFixture(t, owner)
	previousFunding := strings.Replace(
		internalFundingWorkspacesSchema,
		"CREATE OR REPLACE FUNCTION public.portal_pace_funding",
		"CREATE FUNCTION public.portal_pace_funding",
		1,
	)
	restoreFixtureFunction(t, owner, previousFunding, "public.portal_pace_funding")
	fixtureExec(t, owner, `DROP TABLE public.portal_company_stripe_invoices,public.portal_company_stripe_checkouts,public.portal_company_stripe_checkout_intents;
 ALTER TABLE public.portal_orders DROP COLUMN company_test_checkout;
 DELETE FROM portal_schema_version WHERE version=93;`)
}

func TestMigrationPreservesPaidPaceWhenAddingCompanyCheckout(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	owner := migrationDB(t)
	ctx := t.Context()
	rewindCompanyStripeFixture(t, owner)

	asOf := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	seedPaceSettlement(t, b, order, "2026-03", asOf.Add(-time.Hour), 59_900)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")

	const paceLease = `SELECT checksum, 'public.portal_pace_work_authority(text,text,timestamptz)'::regprocedure::oid
 FROM portal_schema_version WHERE version=92`
	var originalChecksum string
	var originalRoutine uint32
	if err := owner.QueryRow(ctx, paceLease).Scan(&originalChecksum, &originalRoutine); err != nil {
		t.Fatal(err)
	}
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 92)

	var checksum string
	var routine uint32
	if err := owner.QueryRow(ctx, paceLease).Scan(&checksum, &routine); err != nil ||
		checksum != originalChecksum || routine != originalRoutine {
		t.Fatalf("the existing Pace lease migration changed: %v", err)
	}
	var checkoutEnabled bool
	if err := b.pool.QueryRow(ctx, `SELECT company_test_checkout FROM portal_orders WHERE id=$1`, order).
		Scan(&checkoutEnabled); err != nil || checkoutEnabled {
		t.Fatalf("an existing paid order did not retain its billing mode: %v", err)
	}
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")
}

func TestMigrationPreservesPaidPaceWhenAddingAgreements(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	asOf := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	seedPaceSettlement(t, b, order, "2026-03", asOf.Add(-time.Hour), 59_900)
	owner := migrationDB(t)
	rewindPaceAgreementsFixture(t, owner)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 95)
	assertPaceFunding(t, b, request, "private-client-key", asOf, "slow", "2026-03")
	if err := CheckRuntimeRole(t.Context(), b.pool); err != nil {
		t.Fatal(err)
	}
}

func rewindWorkspaceInvitationDeliveryFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindCompanyStripeFixture(t, owner)
	fixtureExec(t, owner, paceLeaseRoutine(workQueueCallsSchema, "portal_claim_work")+
		paceLeaseRoutine(workQueueCallsSchema, "portal_renew_work")+
		paceLeaseRoutine(workQueueCallsSchema, "portal_work_window_end")+
		paceLeaseRoutine(workLeaseClassesSchema, "portal_validate_work_lease_selection")+
		paceLeaseRoutine(workLeaseClassesSchema, "portal_validate_work_lease_window")+
		paceLeaseRoutine(workReadyReleaseSchema, "portal_release_work_checked"))
	fixtureExec(t, owner, `DROP FUNCTION public.portal_work_pace_lease_end(public.portal_work_leases,timestamptz);
 DROP FUNCTION public.portal_pace_work_authority(text,text,timestamptz);
 DELETE FROM portal_schema_version WHERE version=92;`)
	restoreFixtureFunction(t, owner, workQueueCallsSchema, "public.portal_work_candidates")
	fixtureExec(t, owner, `DROP TRIGGER portal_work_queue_revision_changed ON portal_card_cancellations;
 DROP TRIGGER portal_work_queue_revision_changed ON portal_internal_funding_workspaces;
 DROP FUNCTION public.portal_pace_work_candidate(text,text,timestamptz);
 DELETE FROM portal_schema_version WHERE version=91;
 DROP FUNCTION `+orderWorkStartFunction+`;
 DELETE FROM portal_schema_version WHERE version=90;
 DROP TRIGGER portal_guard_workspace_invitation_attempt ON portal_workspace_invitation_notices;
 DROP FUNCTION portal_guard_workspace_invitation_attempt();
 ALTER TABLE portal_workspace_invitation_notices DROP COLUMN attempt_count, DROP COLUMN submission_unconfirmed;
 DELETE FROM portal_schema_version WHERE version=89;`)
}

func TestMigrationHoldsEarlierUnconfirmedWorkspaceInvitationMail(t *testing.T) {
	pool := fixtureDB(t)
	owner := migrationDB(t)
	rewindWorkspaceInvitationDeliveryFixture(t, owner)
	fixtureExec(t, owner, `
 INSERT INTO portal_workspaces(id) VALUES ('mail-fixture-workspace') ON CONFLICT DO NOTHING;
 INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at)
 SELECT decode(repeat(testid,32),'hex'),'https://identity.example.test',testid,'mail-fixture-workspace','client',now()+interval '1 day'
 FROM (VALUES ('01'),('02'),('03'),('04'),('05')) cases(testid);
 INSERT INTO portal_workspace_invitation_notices(invitation_digest,native_setup,recipient,language,sign_in_url,last_attempt_at)
 SELECT token_digest,subject='04',CASE WHEN subject<>'04' THEN 'recipient@example.test' END,'en',
        CASE WHEN subject<>'04' THEN 'https://portal.example.test/portal/sign-in' END,
        CASE WHEN subject IN ('01','02') THEN now() END FROM portal_invitations WHERE subject<>'05';
 INSERT INTO portal_workspace_invitation_deliveries(invitation_digest) VALUES (decode(repeat('02',32),'hex'));`)
	// An older worker could submit the message before its attempt rolled back.
	interrupted, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = interrupted.Rollback(t.Context()) }()
	fixtureExec(t, interrupted, `UPDATE portal_workspace_invitation_notices SET last_attempt_at=clock_timestamp()
 WHERE invitation_digest=decode(repeat('03',32),'hex')`)
	if err := interrupted.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, owner, `INSERT INTO portal_workspace_invitation_notices(invitation_digest,native_setup,recipient,language,sign_in_url)
 VALUES (decode(repeat('05',32),'hex'),false,'recipient@example.test','en','https://portal.example.test/portal/sign-in')`)
	var recorded, sent, interruptedHeld, native, fresh bool
	if err := pool.QueryRow(t.Context(), `SELECT
    (SELECT n.submission_unconfirmed AND n.attempt_count=1 FROM portal_workspace_invitation_notices n
      WHERE n.invitation_digest=decode(repeat('01',32),'hex')),
    (SELECT NOT n.submission_unconfirmed AND n.attempt_count=0 FROM portal_workspace_invitation_notices n
      JOIN portal_workspace_invitation_deliveries d USING (invitation_digest)
      WHERE n.invitation_digest=decode(repeat('02',32),'hex')),
    (SELECT n.submission_unconfirmed AND n.attempt_count=0 AND n.last_attempt_at IS NULL
      FROM portal_workspace_invitation_notices n WHERE n.invitation_digest=decode(repeat('03',32),'hex')),
    (SELECT NOT n.submission_unconfirmed AND n.attempt_count=0 FROM portal_workspace_invitation_notices n
      WHERE n.invitation_digest=decode(repeat('04',32),'hex')),
    (SELECT NOT n.submission_unconfirmed AND n.attempt_count=0 AND n.last_attempt_at IS NULL
      FROM portal_workspace_invitation_notices n WHERE n.invitation_digest=decode(repeat('05',32),'hex'))`).Scan(&recorded, &sent, &interruptedHeld, &native, &fresh); err != nil {
		t.Fatal(err)
	}
	if !recorded || !sent || !interruptedHeld || !native || !fresh {
		t.Fatalf("migration lost invitation state: recorded=%v sent=%v interruptedHeld=%v native=%v fresh=%v", recorded, sent, interruptedHeld, native, fresh)
	}
	_, err = pool.Exec(t.Context(), `UPDATE portal_workspace_invitation_notices SET last_attempt_at=clock_timestamp()
 WHERE invitation_digest=decode(repeat('05',32),'hex')`)
	var outdatedWorker *pgconn.PgError
	if !errors.As(err, &outdatedWorker) || outdatedWorker.Code != "23514" {
		t.Fatalf("outdated worker could send an invitation created during rollout: %v", err)
	}
}

func TestRequestPreferencesMigrationPreservesExistingRequests(t *testing.T) {
	b, form := clientRequestForm(t)
	status, _, headers := b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 303 {
		t.Fatalf("seed request before schema replay: %d", status)
	}
	owner := migrationDB(t)
	rewindRequestPreferencesFixture(t, owner)
	if err := CheckSchemaCurrent(t.Context(), b.pool); err == nil {
		t.Fatal("the current runtime admitted a store without request preferences")
	}
	// As in production, the migration also gives the web role its grants on the new tables.
	if err := MigrateWithRuntimeRole(t.Context(), owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	status, _, rerun := b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 303 || rerun.Get("Location") != headers.Get("Location") {
		t.Fatalf("existing request lost after migration: %d", status)
	}
}
