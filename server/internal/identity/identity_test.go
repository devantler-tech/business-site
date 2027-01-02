package identity

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/isolated"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// All keys, accounts, addresses and records in this fixture are synthetic.
type brokerFixture struct {
	broker *Broker
	key    *rsa.PrivateKey
	issuer string
	ctx    context.Context
}

func fixtureBroker(t *testing.T) brokerFixture {
	t.Helper()
	key, err := fixtureSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if err := json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}}); err != nil {
				t.Error("fixture discovery response failed")
			}
		case "/keys":
			if err := json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}}); err != nil {
				t.Error("fixture key response failed")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	issuer = srv.URL
	t.Cleanup(srv.Close)
	ctx := oidc.ClientContext(context.Background(), srv.Client())
	b, err := NewBroker(ctx, issuer, "portal-fixture")
	if err != nil {
		t.Fatalf("discover synthetic broker: %v", err)
	}
	return brokerFixture{b, key, issuer, ctx}
}

// token signs synthetic broker claims, allowing deliberate claim overrides for
// adversarial tests without contacting a real identity provider.
func (f brokerFixture) token(t testing.TB, subject, nonce string, changes map[string]any) string {
	t.Helper()
	claims := map[string]any{"iss": f.issuer, "sub": subject, "aud": "portal-fixture", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": nonce, "email": "same@example.invalid", "groups": []string{"operator"}}
	for k, v := range changes {
		claims[k] = v
	}
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture"}`))
	body, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	unsigned := head + "." + base64.RawURLEncoding.EncodeToString(body)
	hash := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestBrokerRejectsInvalidProofs(t *testing.T) {
	f := fixtureBroker(t)
	if _, err := f.broker.Verify(f.ctx, f.token(t, "client-a", "nonce", nil), "nonce"); err != nil {
		t.Fatalf("valid signed proof: %v", err)
	}
	cases := map[string]map[string]any{
		"issuer": {"iss": "https://wrong.example.invalid"}, "audience": {"aud": "wrong"}, "expiry": {"exp": time.Now().Add(-time.Hour).Unix()}, "subject": {"sub": ""}, "nonce": {"nonce": "wrong"}, "missing nonce": {"nonce": ""}, "authorized party": {"aud": []string{"portal-fixture", "other"}, "azp": "other"}, "missing authorized party": {"aud": []string{"portal-fixture", "other"}},
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := f.broker.Verify(f.ctx, f.token(t, "client-a", "nonce", changes), "nonce"); err == nil {
				t.Fatal("invalid proof accepted")
			}
		})
	}
	raw := f.token(t, "client-a", "nonce", nil)
	parts := strings.Split(raw, ".")
	parts[2] = base64.RawURLEncoding.EncodeToString(make([]byte, 256))
	if _, err := f.broker.Verify(f.ctx, strings.Join(parts, "."), "nonce"); err == nil {
		t.Fatal("forged signature accepted")
	}
	if _, err := f.broker.Verify(f.ctx, raw, ""); err == nil {
		t.Fatal("empty transaction nonce accepted")
	}
	if _, err := NewBroker(context.Background(), "http://broker.example.invalid", "portal-fixture"); err == nil {
		t.Fatal("insecure broker allowed")
	}
}

// The serial reset path owns this pool. Tests never receive a connection
// from it, even when they exercise the migrator or change permissions.
var resetPool *pgxpool.Pool

func TestMain(m *testing.M) {
	m.Run()
	if resetPool != nil {
		resetPool.Close()
	}
}

var fixtureChecksums = sync.OnceValue(func() []string {
	var checksums []string
	for _, migration := range orderedMigrations() {
		checksums = append(checksums, migrationChecksum(migration))
	}
	return checksums
})

// Check the entire ledger under the same lock as Migrate. A newer version
// is an error here, even though a rolling deployment can serve it.
func fixtureSchemaCurrent(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var current bool
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass('portal_schema_version') IS NOT NULL
 FROM pg_advisory_xact_lock(1869820517)`).Scan(&exists); err != nil || !exists {
			return err
		}
		return tx.QueryRow(ctx, `SELECT coalesce(
 array_agg(version ORDER BY version) = ARRAY(SELECT generate_series(1,cardinality($1::text[])))
 AND array_agg(checksum ORDER BY version) = $1::text[], false)
 FROM portal_schema_version`, fixtureChecksums()).Scan(&current)
	})
	return current, err
}

// Always run the real migrations on first use and after a fixture rewind.
func fixtureMigrator(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	cfg := migrationConfig(t)
	if resetPool != nil && resetPool.Config().ConnString() == cfg.ConnString() {
		current, err := fixtureSchemaCurrent(ctx, resetPool)
		if err != nil {
			t.Fatal(err)
		}
		if current {
			return resetPool
		}
	} else {
		if resetPool != nil {
			resetPool.Close()
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		resetPool = pool
	}
	if err := Migrate(ctx, resetPool); err != nil {
		t.Fatalf("migrate actual PostgreSQL: %v", err)
	}
	return resetPool
}

// migrationConfig requires the explicit disposable database and migration role,
// rejecting an absent or differently scoped connection before schema changes.
func migrationConfig(t testing.TB) *pgxpool.Config {
	t.Helper()
	dsn := os.Getenv("PORTAL_TEST_MIGRATION_DATABASE_URL")
	if dsn == "" {
		t.Fatal("PORTAL_TEST_MIGRATION_DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database != "portal_identity_test" || cfg.ConnConfig.User != "portal_migrator" {
		t.Fatal("refusing to migrate a non-fixture database/role")
	}
	return cfg
}

func migrationDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	cfg := migrationConfig(t)
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// fixtureDB migrates and resets only the named disposable database, then returns
// its restricted runtime pool. Callers must not run database fixtures in parallel.
func fixtureDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PORTAL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("PORTAL_TEST_DATABASE_URL is required; database tests must not skip")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database != "portal_identity_test" || cfg.ConnConfig.User != "portal_runtime" {
		t.Fatal("refusing to test against a non-fixture database/role")
	}
	cfg.ConnConfig.RuntimeParams["jit"] = "off" // As in the deployed portal.
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migrator := fixtureMigrator(t)
	// Reset the same grants and rows in one durable transaction. Ordered row
	// deletion avoids recreating twenty-two table files on every serial fixture;
	// membership deletion must record its event before history is cleared.
	if err = pgx.BeginFunc(context.Background(), migrator, func(tx pgx.Tx) error {
		_, resetErr := tx.Exec(context.Background(), `
GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON portal_login_attempts, portal_invitations, portal_memberships, portal_sessions, portal_contacts TO portal_runtime;
GRANT SELECT,INSERT,TRUNCATE ON portal_requests,portal_proposals,portal_proposal_visibility,portal_proposal_acceptances,portal_invoices,portal_credit_transfers,portal_credit_revisions TO portal_runtime;
GRANT SELECT,INSERT ON portal_proposal_declines TO portal_runtime;
GRANT SELECT,INSERT ON portal_earlier_order_ends,portal_earlier_card_cancellations TO portal_runtime;
GRANT SELECT,INSERT ON portal_request_revisions,portal_agent_offer_drafts,portal_project_progress,portal_project_progress_notes,portal_project_progress_answers TO portal_runtime;
GRANT SELECT ON portal_project_handoffs TO portal_runtime;
GRANT SELECT ON portal_project_feedback TO portal_runtime;
GRANT SELECT,INSERT ON portal_feedback_follow_ups,portal_code_downloads,portal_code_snapshots,portal_work_targets TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_project_code(text,text,text,text,uuid) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_project_collection(text,text,text,text,uuid,boolean) TO portal_runtime;
GRANT INSERT ON portal_project_content_inventory TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_operator_project_content_inventory(text,text,text,text,uuid) TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+customerProjectContentFunction+` TO portal_runtime;
GRANT SELECT,INSERT ON portal_review_invitation_opt_outs TO portal_runtime;
GRANT SELECT,INSERT ON portal_issue_reports TO portal_runtime;
GRANT SELECT,INSERT,DELETE ON portal_returned_emails,portal_asked_kinds TO portal_runtime;
GRANT SELECT,INSERT,DELETE,UPDATE(day,texts,version,saved_at,picture,picture_name) ON portal_news_posts TO portal_runtime;
GRANT SELECT,INSERT,UPDATE(languages,website,shown_at,weekly_hours,hours_revision,other_days) ON portal_news_sites TO portal_runtime;
GRANT SELECT,INSERT,UPDATE(revision,business,services,contact,other,logo) ON portal_website_materials TO portal_runtime;
GRANT SELECT,DELETE,INSERT(id,order_id,photo,description),UPDATE(photo,description) ON portal_website_photos TO portal_runtime;
GRANT SELECT,INSERT(order_id) ON portal_website_materials_completions TO portal_runtime;
REVOKE ALL ON portal_application_details FROM portal_runtime;
GRANT SELECT ON portal_application_details TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_refresh_application_details(text,text,text,uuid,text,text,text,text,text,text,text,text) TO portal_runtime;
GRANT SELECT,INSERT,UPDATE(address,revision,checked_at,result,failed_since,down,incident) ON portal_hosted_websites TO portal_runtime;
REVOKE ALL ON portal_hosted_domains FROM portal_runtime;
GRANT SELECT,INSERT,UPDATE(domain,revision,checked_at,state,www_state) ON portal_hosted_domains TO portal_runtime;
GRANT SELECT,INSERT,DELETE,UPDATE(code_digest,confirmed_at,state,failed_attempts,retry_at) ON portal_sign_up_requests TO portal_runtime;
GRANT SELECT,INSERT ON portal_hosting_notice_receipts,portal_hosting_notice_decisions,portal_hosting_notice_outcomes,portal_hosting_notice_statements,portal_hosting_notice_follow_ups TO portal_runtime;
GRANT UPDATE(attempt_count,last_attempt_at,submission_unconfirmed,sent_at) ON portal_hosting_notice_receipts TO portal_runtime;
GRANT UPDATE(attempt_count,state,state_changed_at) ON portal_hosting_notice_outcomes,portal_hosting_notice_statements TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_project_handoff_candidate(text,text,text,text,uuid),public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text) TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+projectHandoffReadyAtFunction+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_confirm_handoff_and_queue_review(text,text,text,text,uuid,bigint,bigint,text,text) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_review_invitation_candidates(text),public.portal_prepare_review_invitation(uuid,text,text,boolean),public.portal_finish_review_invitation(uuid,integer,boolean) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_project_closeout_candidate(text,text,text,text,uuid),public.portal_project_closeout_note(text,text,text,text,uuid),public.portal_record_project_closeout(text,text,text,text,uuid,bigint,text,text,text,boolean) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_project_queue_status(text,text,text,text,uuid) TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+paceReviewFunctions+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+requestReviewCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+agentCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+archiveCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+deletionCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+editCalls+` TO portal_runtime;
GRANT SELECT ON portal_project_titles TO portal_runtime;
GRANT SELECT ON `+archiveTables+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+suggestionCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+automaticCalls+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+applicationAuthority+` TO portal_runtime;
GRANT SELECT,INSERT ON portal_suggestion_events TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+paceReleaseFunctions+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_order_work_start(text,text,text,text,text,uuid) TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+operatorWaitTimingFunction+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+operatorRequestWaitMinutesFunction+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+technicalHoldTimingFunction+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+technicalHoldRequestMinutesFunction+` TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text),public.portal_lock_company_workspace() TO portal_runtime;
GRANT SELECT,INSERT,UPDATE,TRUNCATE ON portal_proposal_reviews TO portal_runtime;
REVOKE TRUNCATE ON portal_memberships FROM portal_runtime;
REVOKE ALL ON portal_membership_transitions FROM portal_runtime;
GRANT SELECT ON portal_membership_transitions TO portal_runtime;
GRANT SELECT,INSERT ON portal_work_approvals,portal_work_revocations,portal_work_current TO portal_runtime;
GRANT UPDATE(approval_id,generation) ON portal_work_current TO portal_runtime;
GRANT SELECT,INSERT ON portal_orders,portal_numina_contacts TO portal_runtime;
GRANT SELECT,INSERT ON portal_pace_changes,portal_pace_agreements,portal_pace_withdrawals,portal_pace_mail_deliveries,portal_pace_notice_receipts TO portal_runtime;
GRANT SELECT,INSERT ON portal_order_mail_retries TO portal_runtime;
GRANT UPDATE(failed_attempts,retry_at) ON portal_order_mail_retries TO portal_runtime;
GRANT SELECT,INSERT ON portal_order_pace_choices,portal_card_pace_intents,portal_card_pace_applications,portal_card_pace_reversions,portal_card_pace_reversion_applications TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_pace_pricing(text,text,timestamptz) TO portal_runtime;
GRANT SELECT,INSERT,UPDATE ON portal_order_charges,portal_card_checkouts,portal_card_checkout_preparations,portal_invoice_mails,portal_offer_mails,portal_progress_mails,portal_code_mails,portal_operator_mails,portal_agent_mails TO portal_runtime;
GRANT SELECT,INSERT ON portal_stripe_events TO portal_runtime;
GRANT SELECT,INSERT ON portal_card_refund_observations TO portal_runtime;
GRANT SELECT, INSERT(order_id,purpose,attempt,stripe_key,selection,expected_minor) ON portal_company_stripe_checkout_intents TO portal_runtime;
GRANT SELECT ON portal_company_stripe_checkouts TO portal_runtime;
GRANT SELECT ON portal_company_stripe_invoices TO portal_runtime;
GRANT INSERT(invoice_id,session_id,billing_month,amount_minor,paid_at) ON portal_company_stripe_invoices TO portal_runtime;
GRANT INSERT(session_id,order_id,purpose,attempt,checkout_url,expires_at,state),
 UPDATE(state,paid_at,subscription_id) ON portal_company_stripe_checkouts TO portal_runtime;
GRANT SELECT,INSERT ON portal_order_ends,portal_card_cancellations,portal_charge_reversals,portal_card_money,portal_order_withdrawals,portal_withdrawal_cancellations,portal_order_completions,portal_withdrawal_settlements,portal_mail_outbox,portal_mail_deliveries,portal_launch_places,portal_order_addons,portal_request_closures,portal_addon_ends,portal_addon_removals TO portal_runtime;
GRANT SELECT,INSERT ON portal_operator_audit,portal_customer_deletions TO portal_runtime;
GRANT UPDATE(confirmed_at) ON portal_customer_deletions TO portal_runtime;
GRANT SELECT,INSERT,UPDATE ON portal_account_expiry_warnings,portal_account_expiry_receipts TO portal_runtime;
GRANT SELECT,INSERT ON portal_workspace_invitation_notices,portal_workspace_invitation_deliveries TO portal_runtime;
GRANT UPDATE(last_attempt_at,attempt_count,submission_unconfirmed,operator_retry) ON portal_workspace_invitation_notices TO portal_runtime;
GRANT SELECT,INSERT ON portal_workspaces TO portal_runtime;
GRANT SELECT ON portal_internal_funding_workspaces TO portal_runtime;
GRANT SELECT,INSERT(client_id,kind,name,company,cvr,website,about) ON portal_customer_introductions TO portal_runtime;
GRANT SELECT,DELETE,INSERT(repository_id,owner_id,installation_id,app_id,client_id) ON portal_repository_connections TO portal_runtime;
GRANT SELECT,INSERT(app_id) ON portal_repository_check_days TO portal_runtime;
GRANT SELECT,DELETE,INSERT(id) ON portal_repository_messages TO portal_runtime;
GRANT SELECT,INSERT,UPDATE(display_name,closed_at) ON portal_workspace_settings TO portal_runtime;
GRANT SELECT,INSERT ON portal_service_fulfillments,portal_service_consumers TO portal_runtime;
GRANT SELECT,INSERT ON portal_appointment_reservations,portal_appointment_revisions,portal_appointment_introductions,portal_appointment_introduction_cancellations,portal_appointment_calendar_intents,portal_appointment_calendar_observations,portal_customer_account_closures,portal_appointment_calendar_attempts,portal_appointment_calendar_removals TO portal_runtime;
GRANT SELECT ON portal_schema_version,portal_work_queue_revision TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_pace_funding(text,text,timestamptz) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_pace_funded_time(text,text) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_workspace_purge_state(text),public.portal_purge_closed_workspace(text,timestamptz,text,text,text) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_operator_hosting_coverage(text,text,text,text,uuid) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_operator_maintenance_authorizations(text,text,text,text,uuid,integer),public.portal_authorize_maintenance(text,text,text,uuid,text,text,integer,text,text),public.portal_revoke_maintenance(text,text,text,uuid,text),public.portal_client_hosting_periods(text,text,text,uuid,integer),public.portal_client_maintenance_authorizations(text,text,text,uuid,integer) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_work_candidates(text[]),public.portal_claim_work(text,text,text,text,text,text,bigint,bigint,bigint),public.portal_renew_work(text,bigint,text,bigint,text,bigint),public.portal_release_work(text,bigint,text,bigint,text,text,text),public.portal_current_work(text),public.portal_work_time(text),public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text) TO portal_runtime;
GRANT EXECUTE ON FUNCTION `+deliveryCalls+","+questionCalls+","+approvedDeliveryRecordFunction+` TO portal_runtime;
GRANT SELECT,INSERT,UPDATE ON portal_work_notices TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint) TO portal_runtime;
GRANT EXECUTE ON FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer),public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz) TO portal_runtime;
REVOKE ALL ON portal_preview_receipts FROM portal_runtime;
DELETE FROM portal_preview_receipts;
DELETE FROM portal_operator_audit;
DELETE FROM portal_issue_reports;
DELETE FROM portal_returned_emails;
DELETE FROM portal_asked_kinds;
DELETE FROM portal_news_posts;
DELETE FROM portal_news_sites;
DELETE FROM portal_hosted_websites;
DELETE FROM portal_sign_up_requests;
DELETE FROM portal_review_invitation_queue;
DELETE FROM portal_review_invitation_opt_outs;
DELETE FROM portal_customer_deletions;
DELETE FROM portal_service_consumers;
DELETE FROM portal_service_fulfillments;
DELETE FROM portal_work_current;
DELETE FROM portal_work_revocations;
DELETE FROM portal_work_approvals;
DELETE FROM portal_credit_revisions;
DELETE FROM portal_credit_transfers;
DELETE FROM portal_invoices;
DELETE FROM portal_card_money;
DELETE FROM portal_charge_reversals;
DELETE FROM portal_earlier_card_cancellations;
DELETE FROM portal_earlier_order_ends;
DELETE FROM portal_card_cancellations;
DELETE FROM portal_order_ends;
DELETE FROM portal_addon_removals;
DELETE FROM portal_addon_ends;
DELETE FROM portal_order_addons;
DELETE FROM portal_request_closures;
DELETE FROM portal_launch_places;
DELETE FROM portal_mail_deliveries;
DELETE FROM portal_mail_outbox;
DELETE FROM portal_withdrawal_settlements;
DELETE FROM portal_order_completions;
DELETE FROM portal_withdrawal_cancellations;
DELETE FROM portal_order_withdrawals;
DELETE FROM portal_card_refund_observations;
DELETE FROM portal_stripe_events;
DELETE FROM portal_company_stripe_invoices;
DELETE FROM portal_company_stripe_checkouts;
DELETE FROM portal_company_stripe_checkout_intents;
DELETE FROM portal_card_checkouts;
DELETE FROM portal_invoice_mails;
DELETE FROM portal_offer_mails;
DELETE FROM portal_progress_mails;
DELETE FROM portal_code_mails;
DELETE FROM portal_operator_mails;
DELETE FROM portal_agent_mails;
DELETE FROM portal_work_pauses;
DELETE FROM portal_order_charges;
DELETE FROM portal_orders;
DELETE FROM portal_numina_contacts;
DELETE FROM portal_maintenance_revocations;
DELETE FROM portal_maintenance_authorizations;
DELETE FROM portal_hosting_period_heads;
DELETE FROM portal_hosting_period_revisions;
DELETE FROM portal_hosting_entitlements;
DELETE FROM portal_proposal_reviews;
DELETE FROM portal_proposal_acceptances;
DELETE FROM portal_proposal_visibility;
DELETE FROM portal_appointment_introduction_cancellations;
DELETE FROM portal_appointment_introductions;
DELETE FROM portal_appointment_reservations;
DELETE FROM portal_workspaces;
DELETE FROM portal_proposals;
DELETE FROM portal_requests;
DELETE FROM portal_memberships;
DELETE FROM portal_membership_transitions;
DELETE FROM portal_login_attempts;
DELETE FROM portal_invitations;
DELETE FROM portal_sessions;
DELETE FROM portal_contacts;
`)
		return resetErr
	}); err != nil {
		t.Fatal(err)
	}
	return pool
}

func enabled(t *testing.T, pool *pgxpool.Pool, f brokerFixture) *Foundation {
	t.Helper()
	return New(pool, f.broker, flagAPI(t, true).NewClient())
}

// flagAPI owns an isolated provider and its cleanup so feature states cannot
// escape this fixture into another test or benchmark.
func flagAPI(t testing.TB, value any) *openfeature.EvaluationAPI {
	t.Helper()
	api := isolated.NewAPI()
	setFlag(t, api, value)
	t.Cleanup(func() { _ = api.Shutdown(context.Background()) })
	return api
}

// setFlag waits for the fixture provider to expose the requested identity gate;
// nil deliberately omits the flag instead of treating absence as enabled.
func setFlag(t testing.TB, api *openfeature.EvaluationAPI, value any) {
	t.Helper()
	flags := map[string]memprovider.InMemoryFlag{}
	if value != nil {
		flags["portal-identity"] = memprovider.InMemoryFlag{Key: "portal-identity", State: memprovider.Enabled, DefaultVariant: "value", Variants: map[string]any{"value": value}}
	}
	if err := api.SetProviderAndWait(context.Background(), memprovider.NewInMemoryProvider(flags)); err != nil {
		t.Fatal(err)
	}
}

func enroll(t *testing.T, svc *Foundation, f brokerFixture, subject, client, role string) Principal {
	t.Helper()
	a := invitedAttempt(t, svc, f, subject, client, role)
	p, err := svc.Complete(f.ctx, a.State, a.BrowserBinding, f.token(t, subject, a.Nonce, nil))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// authenticateExistingMember obtains a fresh verified sign-in after a membership
// transition. It never edits the incarnation carried by an older principal.
func authenticateExistingMember(t *testing.T, b *browserFixture, subject string) Principal {
	t.Helper()
	attempt, err := b.svc.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.svc.Complete(t.Context(), attempt.State, attempt.BrowserBinding, b.f.token(t, subject, attempt.Nonce, nil))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func invitedAttempt(t *testing.T, svc *Foundation, f brokerFixture, subject, client, role string) Attempt {
	t.Helper()
	if err := svc.Invite(f.ctx, Invitation{f.issuer, subject, client, role, time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDurableInvitationAndAuthorization(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	a := enroll(t, svc, f, "account-a", "client-a", "client")
	b := enroll(t, svc, f, "account-b", "client-b", "client")
	op := enroll(t, svc, f, "account-operator", "operations", "operator")
	for _, tc := range []struct {
		name           string
		p              Principal
		client         string
		operator, want bool
	}{
		{"missing record scope", a, "", false, false},
		{"own", a, "client-a", false, true}, {"other client", a, "client-b", false, false}, {"email collision", b, "client-a", false, false}, {"token groups not operator", a, "client-a", true, false}, {"assigned operator", op, "client-b", true, true}, {"zero proof", Principal{}, "client-a", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.Authorize(f.ctx, tc.p, tc.client, tc.operator)
			if (err == nil) != tc.want {
				t.Fatalf("allowed=%v want=%v error=%v", err == nil, tc.want, err)
			}
		})
	}
	expired := a
	expired.expires = time.Now().Add(-time.Minute)
	if err := svc.Authorize(f.ctx, expired, "client-a", false); !errors.Is(err, ErrDenied) {
		t.Fatal("expired principal accepted")
	}
	wrongAudience := a
	wrongAudience.audience = "other-relying-party"
	if err := svc.Authorize(f.ctx, wrongAudience, "client-a", false); !errors.Is(err, ErrDenied) {
		t.Fatal("another relying party accepted")
	}
	if err := svc.Revoke(f.ctx, f.issuer, "account-a"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Authorize(f.ctx, a, "client-a", false); err == nil {
		t.Fatal("revoked identity retained access")
	}
	if err := svc.Authorize(f.ctx, b, "client-b", false); err != nil {
		t.Fatal("unrelated member revoked")
	}
	// A new pool and service prove records are not process/session-memory authority.
	newPool, err := pgxpool.New(f.ctx, os.Getenv("PORTAL_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer newPool.Close()
	restarted := enabled(t, newPool, f)
	if err = restarted.Authorize(f.ctx, b, "client-b", false); err != nil {
		t.Fatalf("membership lost after restart: %v", err)
	}
	if err = Migrate(f.ctx, migrationDB(t)); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	if err = restarted.Authorize(f.ctx, a, "client-a", false); err == nil {
		t.Fatal("restart forgot revocation")
	}
}

func TestAttemptsAndInvitationsAreAtomic(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	a := invitedAttempt(t, svc, f, "atomic", "client-atomic", "client")
	if a.State == a.BrowserBinding || a.State == a.Nonce || a.PKCEVerifier == "" {
		t.Fatal("attempt secrets are missing or reused")
	}
	if _, err := svc.Complete(f.ctx, a.State, "wrong-browser", f.token(t, "atomic", a.Nonce, nil)); err == nil {
		t.Fatal("wrong browser accepted")
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	atomicRaw := f.token(t, "atomic", a.Nonce, nil)
	for range 12 {
		wg.Go(func() {
			if _, err := svc.Complete(f.ctx, a.State, a.BrowserBinding, atomicRaw); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, ErrDenied) {
				t.Errorf("unexpected concurrent error: %v", err)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("callback successful consumers=%d want 1", successes.Load())
	}
	// Independent valid sign-ins of the invited identity race for its invitation:
	// it is consumed once and creates exactly one membership. Later sign-ins of
	// that member then succeed as ordinary members.
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "invite-race", "client-race", "client", time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	successes.Store(0)
	for range 12 {
		attempt, err := svc.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw := f.token(t, "invite-race", attempt.Nonce, nil)
		wg.Go(func() {
			if _, err := svc.Complete(f.ctx, attempt.State, attempt.BrowserBinding, raw); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, ErrDenied) {
				t.Errorf("unexpected invitation error: %v", err)
			}
		})
	}
	wg.Wait()
	var memberships, pending int
	if err := pool.QueryRow(f.ctx, "SELECT (SELECT count(*) FROM portal_memberships WHERE subject='invite-race'), (SELECT count(*) FROM portal_invitations WHERE subject='invite-race')").Scan(&memberships, &pending); err != nil {
		t.Fatal(err)
	}
	if successes.Load() < 1 || memberships != 1 || pending != 0 {
		t.Fatalf("invitation race: successes=%d memberships=%d pending=%d, want >=1, 1, 0", successes.Load(), memberships, pending)
	}
}

func TestRejectedAttemptsAndInvitationBindings(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	for _, kind := range []string{"wrong subject", "expired invitation", "revoked invitation", "expired attempt", "wrong nonce", "used attempt", "revoked member"} {
		t.Run(kind, func(t *testing.T) {
			sub := "subject-" + kind
			expires := time.Now().Add(time.Hour)
			if kind == "revoked member" {
				// A revoked identity cannot be re-invited, and even a leftover
				// invitation cannot revive its membership.
				_ = enroll(t, svc, f, sub, "client-b", "client")
				if err := svc.Revoke(f.ctx, f.issuer, sub); err != nil {
					t.Fatal(err)
				}
				if err := svc.Invite(f.ctx, Invitation{f.issuer, sub, "client-b", "client", expires}); !errors.Is(err, ErrDenied) {
					t.Fatalf("a revoked member was re-invited: %v", err)
				}
				leftoverInvitation(t, pool, f, sub, "client-b")
			} else if err := svc.Invite(f.ctx, Invitation{f.issuer, sub, "client-a", "client", expires}); err != nil {
				t.Fatal(err)
			}
			a, err := svc.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "revoked invitation" {
				_, err = pool.Exec(f.ctx, "UPDATE portal_invitations SET revoked=true WHERE subject=$1", sub)
			}
			if kind == "expired invitation" {
				_, err = pool.Exec(f.ctx, "UPDATE portal_invitations SET expires_at=now()-interval '1 minute' WHERE subject=$1", sub)
			}
			if kind == "expired attempt" {
				_, err = pool.Exec(f.ctx, "UPDATE portal_login_attempts SET expires_at=now()-interval '1 minute'")
			}
			if err != nil {
				t.Fatal(err)
			}
			nonce := a.Nonce
			if kind == "wrong nonce" {
				nonce = "wrong"
			}
			tokenSub := sub
			if kind == "wrong subject" {
				tokenSub = "attacker"
			}
			raw := f.token(t, tokenSub, nonce, nil)
			if kind == "used attempt" {
				if _, err = svc.Complete(f.ctx, a.State, a.BrowserBinding, raw); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = svc.Complete(f.ctx, a.State, a.BrowserBinding, raw); !errors.Is(err, ErrDenied) {
				t.Fatalf("%s not denied: %v", kind, err)
			}
			// A refused sign-in never consumes the invitation for another identity.
			if kind == "wrong subject" || kind == "wrong nonce" || kind == "expired attempt" || kind == "revoked member" {
				var pending int
				if err = pool.QueryRow(f.ctx, "SELECT count(*) FROM portal_invitations WHERE subject=$1", sub).Scan(&pending); err != nil || pending != 1 {
					t.Fatalf("%s consumed the invitation (pending=%d, %v)", kind, pending, err)
				}
			}
		})
	}
}

// leftoverInvitation writes a pending invitation directly, as one created before
// Invite refused members or a second invitation would be, to test sign-in alone.
func leftoverInvitation(t *testing.T, pool *pgxpool.Pool, f brokerFixture, subject, client string) {
	t.Helper()
	if _, err := pool.Exec(f.ctx, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at) VALUES($1,$2,$3,$4,'client',now()+interval '1 hour')`, digest(secret()), f.issuer, subject, client); err != nil {
		t.Fatal(err)
	}
}

// A current member can receive another invitation and keeps their current
// workspace at sign-in. Another membership requires accepting that invitation.
func TestExistingMemberKeepsWorkspaceUntilAcceptingAnotherInvitation(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	_ = enroll(t, svc, f, "member", "client-b", "client")
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "member", "client-a", "client", time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("an existing member could not be invited to another workspace: %v", err)
	}
	a, err := svc.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.Complete(f.ctx, a.State, a.BrowserBinding, f.token(t, "member", a.Nonce, nil))
	if err != nil {
		t.Fatalf("existing member could not sign in: %v", err)
	}
	if err = svc.Authorize(f.ctx, p, "client-b", false); err != nil {
		t.Fatal("existing member lost its own client")
	}
	if err = svc.Authorize(f.ctx, p, "client-a", false); !errors.Is(err, ErrDenied) {
		t.Fatal("existing member gained the invited client")
	}
	var pending int
	if err = pool.QueryRow(f.ctx, "SELECT count(*) FROM portal_invitations WHERE subject='member'").Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("member sign-in consumed another invitation (pending=%d)", pending)
	}
}

// Keep one pending invitation per workspace and avoid choosing between them.
func TestOnePendingInvitationPerWorkspace(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	expires := time.Now().Add(time.Hour)
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "twice", "client-a", "client", expires}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "twice", "client-b", "client", expires}); err != nil {
		t.Fatalf("the second workspace was excluded: %v", err)
	}
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "twice", "client-a", "client", expires}); !errors.Is(err, ErrDenied) {
		t.Fatalf("a duplicate invitation was created: %v", err)
	}
	// Concurrent invitations of one identity serialize: exactly one is created.
	var created atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := svc.Invite(f.ctx, Invitation{f.issuer, "concurrent", "client-a", "client", expires}); err == nil {
				created.Add(1)
			} else if !errors.Is(err, ErrDenied) {
				t.Errorf("unexpected invitation error: %v", err)
			}
		})
	}
	wg.Wait()
	var concurrent int
	if err := pool.QueryRow(f.ctx, "SELECT count(*) FROM portal_invitations WHERE subject='concurrent'").Scan(&concurrent); err != nil || created.Load() != 1 || concurrent != 1 {
		t.Fatalf("concurrent invitations: created=%d stored=%d, want 1 and 1", created.Load(), concurrent)
	}
	// A second pending invitation that exists anyway is refused, not chosen.
	if _, err := signIn(t, svc, f, "twice", nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("sign-in chose between two pending invitations: %v", err)
	}
	var pending, memberships int
	if err := pool.QueryRow(f.ctx, "SELECT (SELECT count(*) FROM portal_invitations WHERE subject='twice'), (SELECT count(*) FROM portal_memberships WHERE subject='twice')").Scan(&pending, &memberships); err != nil || pending != 2 || memberships != 0 {
		t.Fatalf("refused sign-in changed invitations or memberships: pending=%d memberships=%d", pending, memberships)
	}
	// After an invitation expires, the identity can be invited again.
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "expired-once", "client-a", "client", expires}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(f.ctx, "UPDATE portal_invitations SET expires_at=now()-interval '1 minute' WHERE subject='expired-once'"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "expired-once", "client-a", "client", expires}); err != nil {
		t.Fatalf("an expired invitation blocked a new one: %v", err)
	}
}

func TestCustomerMembershipAndOperatorInvitationAreExclusive(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	expires := time.Now().Add(time.Hour)
	_ = enroll(t, svc, f, "member", "client-a", "client")
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "member", "operator-a", "operator", expires}); !errors.Is(err, ErrDenied) {
		t.Fatalf("customer membership allowed an operator invitation: %v", err)
	}
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "pending", "operator-a", "operator", expires}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Invite(f.ctx, Invitation{f.issuer, "pending", "client-a", "client", expires}); !errors.Is(err, ErrDenied) {
		t.Fatalf("pending operator invitation allowed a customer invitation: %v", err)
	}
	// Refuse a role change at redemption too, even if an old row already exists.
	if _, err := pool.Exec(f.ctx, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at)
 VALUES($1,$2,'member','operator-a','operator',$3)`, digest(secret()), f.issuer, expires); err != nil {
		t.Fatal(err)
	}
	p := Principal{issuer: f.issuer, subject: "member", expires: expires}
	if err := svc.redeem(f.ctx, p, "", nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("customer membership allowed operator redemption: %v", err)
	}
}

// An identity with neither membership nor invitation is refused after a valid
// authentication: the portal is invitation-only.
func TestUninvitedIdentityIsRefused(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	if _, err := signIn(t, svc, f, "stranger", nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("uninvited identity was not refused: %v", err)
	}
	var memberships int
	if err := pool.QueryRow(f.ctx, "SELECT count(*) FROM portal_memberships WHERE subject='stranger'").Scan(&memberships); err != nil || memberships != 0 {
		t.Fatal("uninvited identity gained a membership")
	}
}

func TestDisabledAndIncompleteConfiguration(t *testing.T) {
	for _, svc := range []*Foundation{nil, New(nil, nil, nil), New(nil, nil, flagAPI(t, true).NewClient())} {
		if _, err := svc.Begin(context.Background()); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled begin accepted")
		}
		if err := svc.Invite(context.Background(), Invitation{}); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled invite accepted")
		}
		if _, err := svc.Complete(context.Background(), "", "", ""); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled completion accepted")
		}
		if err := svc.Authorize(context.Background(), Principal{}, "client", false); !errors.Is(err, ErrDenied) {
			t.Fatal("disabled authorization accepted")
		}
	}
}

func TestOpenFeatureGateDefaultsOffAndIsReevaluated(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	api := flagAPI(t, true)
	svc := New(pool, f.broker, api.NewClient())
	p := enroll(t, svc, f, "account-a", "client-a", "client")
	for name, value := range map[string]any{"off": false, "missing flag": nil, "wrong type": "true"} {
		t.Run(name, func(t *testing.T) {
			setFlag(t, api, value)
			if _, err := svc.Begin(f.ctx); !errors.Is(err, ErrDenied) {
				t.Fatal("closed flag allowed begin")
			}
			if err := svc.Invite(f.ctx, Invitation{f.issuer, "account-b", "client-b", "client", time.Now().Add(time.Hour)}); !errors.Is(err, ErrDenied) {
				t.Fatal("closed flag allowed invitation")
			}
			if _, err := svc.Complete(f.ctx, "state", "browser", "token"); !errors.Is(err, ErrDenied) {
				t.Fatal("closed flag allowed completion")
			}
			if err := svc.Authorize(f.ctx, p, "client-a", false); !errors.Is(err, ErrDenied) {
				t.Fatal("closed flag retained authorization")
			}
			if err := svc.Revoke(f.ctx, f.issuer, "account-a"); !errors.Is(err, ErrDenied) {
				t.Fatal("closed flag allowed revocation")
			}
			setFlag(t, api, true)
			if err := svc.Authorize(f.ctx, p, "client-a", false); err != nil {
				t.Fatalf("reopened valid flag: %v", err)
			}
		})
	}
	svc.flags = nil
	if _, err := svc.Begin(f.ctx); !errors.Is(err, ErrDenied) {
		t.Fatal("missing client allowed begin")
	}
}

// signIn runs one complete sign-in attempt for subject through the real store,
// with any extra token claims.
func signIn(t *testing.T, svc *Foundation, f brokerFixture, subject string, claims map[string]any) (Principal, error) {
	t.Helper()
	a, err := svc.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return svc.Complete(f.ctx, a.State, a.BrowserBinding, f.token(t, subject, a.Nonce, claims))
}

// Opening the portal starts an attempt, so Begin also removes a bounded batch
// of expired attempts; abandoned ones cannot pile up.
func TestBeginRemovesExpiredAttempts(t *testing.T) {
	f := fixtureBroker(t)
	pool := fixtureDB(t)
	svc := enabled(t, pool, f)
	for range 60 {
		if _, err := svc.Begin(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(f.ctx, "UPDATE portal_login_attempts SET expires_at=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Begin(f.ctx); err != nil {
		t.Fatal(err)
	}
	var expired, current int
	if err := pool.QueryRow(f.ctx, "SELECT count(*) FILTER (WHERE expires_at<now()), count(*) FILTER (WHERE expires_at>now()) FROM portal_login_attempts").Scan(&expired, &current); err != nil {
		t.Fatal(err)
	}
	if expired != 10 || current != 1 {
		t.Fatalf("expired=%d current=%d, want 10 expired left after one bounded batch and 1 current", expired, current)
	}
}
