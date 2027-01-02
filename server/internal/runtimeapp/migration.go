package runtimeapp

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrMigration is the entire public diagnostic: private paths, connection values
// and database errors never become command output.
var ErrMigration = errors.New("portal schema migration failed")

// MigrateDatabase runs the existing embedded transaction under a separate,
// constrained role. A nonempty runtimeRole names the existing web login that the
// same transaction grants exactly its runtime privileges; empty grants nothing.
// This explicit job neither serves HTTP nor enables identity. With projected,
// the connection file is a Kubernetes Secret projection for this job's group.
func MigrateDatabase(ctx context.Context, filename, runtimeRole string, projected bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if ctx.Err() != nil || !filepath.IsAbs(filename) || runtimeRole != "" && !identity.ValidRuntimeRoleName(runtimeRole) {
		return ErrMigration
	}
	pool, user, err := openMigrationPool(ctx, filename, projected, "business-site-migration")
	if err != nil || runtimeRole == user {
		return ErrMigration
	}
	defer pool.Close()
	migrate := identity.Migrate
	if runtimeRole != "" {
		migrate = func(ctx context.Context, pool *pgxpool.Pool) error {
			return identity.MigrateWithRuntimeRole(ctx, pool, runtimeRole)
		}
	}
	if !identity.DeliveryVersionsReady() || !identity.SuggestionVersionsReady() || !migrationRoleAllowed(ctx, pool, false) || migrate(ctx, pool) != nil || !migrationRoleAllowed(ctx, pool, true) || identity.CheckMembershipRecorder(ctx, pool) != nil {
		return ErrMigration
	}
	return nil
}

// ErrCompanyWorkspaceGrant is the entire command diagnostic.
var ErrCompanyWorkspaceGrant = errors.New("company workspace grant failed")

// GrantCompanyWorkspace runs the company approval as an explicit migration-owner
// operation after the current embedded schema has been applied.
func GrantCompanyWorkspace(ctx context.Context, filename string, projected bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if ctx.Err() != nil || !filepath.IsAbs(filename) {
		return ErrCompanyWorkspaceGrant
	}
	pool, _, err := openMigrationPool(ctx, filename, projected, "business-site-company-grant")
	if err != nil {
		return ErrCompanyWorkspaceGrant
	}
	defer pool.Close()
	if !migrationRoleAllowed(ctx, pool, true) || identity.CheckSchemaCurrent(ctx, pool) != nil ||
		identity.GrantCompanyWorkspace(ctx, pool) != nil {
		return ErrCompanyWorkspaceGrant
	}
	return nil
}

// openMigrationPool opens one bounded connection as the migration role from its
// confined connection file, or with projected its Kubernetes Secret projection,
// and returns the role's name.
func openMigrationPool(ctx context.Context, filename string, projected bool, application string) (*pgxpool.Pool, string, error) {
	read := migrationConnection
	if projected {
		read = migrationProjectedConnection
	}
	connection, err := read(filename)
	if err != nil {
		return nil, "", err
	}
	cfg, err := migrationConfig(connection)
	if err != nil {
		return nil, "", err
	}
	cfg.MaxConns = 1
	cfg.MinConns = 0
	cfg.MinIdleConns = 0
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	// Do not inherit service/PGOPTIONS startup parameters from the operator host.
	cfg.ConnConfig.RuntimeParams = map[string]string{"search_path": "public", "statement_timeout": "5000", "lock_timeout": "1000", "application_name": application}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	return pool, cfg.ConnConfig.User, nil
}

// ErrRetention is the entire public diagnostic of the retention purge.
var ErrRetention = errors.New("portal retention purge failed")

// PurgeRetention deletes the portal records of every former client whose
// memberships all ended more than identity.RetentionYears ago, and every report
// of illegal content whose case closed identity.HostingReportRetentionYears ago.
// It runs as the migration role, which owns the complete schema, and reports only
// how many clients lost records and how many reports went. Either deletion runs
// when the other fails, and any failure fails the command. With projected, the
// connection file is a Kubernetes Secret projection for this job's group, as for
// MigrateDatabase.
func PurgeRetention(ctx context.Context, filename string, projected bool) (clients, reports int, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil || !filepath.IsAbs(filename) {
		return 0, 0, ErrRetention
	}
	pool, _, err := openMigrationPool(ctx, filename, projected, "business-site-retention")
	if err != nil {
		return 0, 0, ErrRetention
	}
	defer pool.Close()
	if !migrationRoleAllowed(ctx, pool, true) {
		return 0, 0, ErrRetention
	}
	now := time.Now()
	reports, reportErr := identity.PurgeClosedHostingReports(ctx, pool, now)
	clients, clientErr := identity.PurgeExpiredClients(ctx, pool, now)
	if reportErr != nil || clientErr != nil {
		return clients, reports, ErrRetention
	}
	return clients, reports, nil
}

// ErrWeeklyNumbers is the entire public diagnostic of the weekly business numbers.
var ErrWeeklyNumbers = errors.New("weekly business numbers failed")

// WeeklyNumbers reads the business totals as the migration role. A missing relation
// leaves its own number unknown, so the schema need not be complete.
func WeeklyNumbers(ctx context.Context, filename string, projected bool) (identity.WeeklyNumbers, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil || !filepath.IsAbs(filename) {
		return identity.WeeklyNumbers{}, ErrWeeklyNumbers
	}
	pool, _, err := openMigrationPool(ctx, filename, projected, "business-site-weekly-numbers")
	if err != nil {
		return identity.WeeklyNumbers{}, ErrWeeklyNumbers
	}
	defer pool.Close()
	if !migrationRoleAllowed(ctx, pool, false) {
		return identity.WeeklyNumbers{}, ErrWeeklyNumbers
	}
	return identity.ReadWeeklyNumbers(ctx, pool, time.Now()), nil
}

// migrationRoleAllowed checks authority before DDL and a complete owned schema
// afterward. SELECT grants and a current ledger cannot substitute for ownership;
// the portal_ namespace also covers managed indexes and later managed relations.
func migrationRoleAllowed(ctx context.Context, pool *pgxpool.Pool, complete bool) bool {
	var allowed bool
	err := pool.QueryRow(ctx, `SELECT current_user=session_user
 AND NOT r.rolsuper AND NOT r.rolbypassrls AND NOT r.rolcreatedb AND NOT r.rolcreaterole AND NOT r.rolreplication
 AND has_schema_privilege(current_user,'public','CREATE')
 AND NOT EXISTS (SELECT 1 FROM pg_roles other WHERE other.oid<>r.oid AND other.rolname<>'pg_database_owner' AND pg_has_role(current_user,other.oid,'MEMBER'))
 AND NOT EXISTS (SELECT 1 FROM pg_class c WHERE c.relnamespace='public'::regnamespace AND starts_with(c.relname,'portal_') AND c.relowner<>r.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_type t WHERE t.typnamespace='public'::regnamespace AND starts_with(t.typname,'portal_') AND t.typtype='d' AND t.typowner<>r.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.pronamespace='public'::regnamespace AND starts_with(p.proname,'portal_') AND p.proowner<>r.oid)
 AND (NOT $1::boolean OR (
   SELECT bool_and(c.oid IS NOT NULL AND c.relowner=r.oid AND c.relkind='r')
   FROM unnest(ARRAY['portal_account_expiry_warnings','portal_account_expiry_receipts','portal_delivery_checks','portal_delivery_answers','portal_work_notices','portal_question_drafts','portal_question_reviews','portal_work_replies','portal_work_pauses','portal_agent_mails','portal_project_archives','portal_workspace_archives','portal_project_titles','portal_suggestion_events']) managed(name)
   LEFT JOIN pg_class c ON c.relname=managed.name AND c.relnamespace='public'::regnamespace))
 AND (NOT $1::boolean OR (
   SELECT bool_and(c.oid IS NOT NULL AND c.relowner=r.oid AND c.relkind IN ('r','p'))
   FROM unnest(ARRAY['portal_schema_version','portal_hosted_websites','portal_hosted_domains','portal_login_attempts','portal_invitations','portal_memberships','portal_membership_transitions','portal_sessions','portal_contacts','portal_requests','portal_proposals','portal_proposal_visibility','portal_proposal_reviews','portal_proposal_acceptances','portal_invoices','portal_credit_transfers','portal_credit_revisions','portal_work_approvals','portal_work_revocations','portal_work_current','portal_orders','portal_order_charges','portal_numina_contacts','portal_card_checkouts','portal_card_checkout_preparations','portal_stripe_events','portal_company_stripe_checkout_intents','portal_company_stripe_checkouts','portal_company_stripe_invoices','portal_order_ends','portal_card_cancellations','portal_earlier_order_ends','portal_earlier_card_cancellations','portal_charge_reversals','portal_card_money','portal_order_withdrawals','portal_withdrawal_cancellations','portal_order_completions','portal_withdrawal_settlements','portal_mail_outbox','portal_mail_deliveries','portal_invoice_mails','portal_offer_mails','portal_progress_mails','portal_feedback_follow_ups','portal_project_progress_notes','portal_project_progress_answers','portal_asked_kinds','portal_news_sites','portal_news_posts','portal_code_downloads','portal_code_snapshots','portal_code_mails','portal_launch_places','portal_order_addons','portal_request_closures','portal_addon_ends','portal_addon_removals','portal_operator_audit','portal_issue_reports','portal_hosting_notice_receipts','portal_hosting_notice_decisions','portal_hosting_notice_outcomes','portal_hosting_notice_statements','portal_hosting_notice_follow_ups']) managed(name)
   LEFT JOIN pg_class c ON c.relname=managed.name AND c.relnamespace='public'::regnamespace))
 AND (NOT $1::boolean OR (
   SELECT bool_and(c.oid IS NOT NULL AND c.relowner=r.oid AND c.relkind::text=managed.kind)
   FROM (VALUES ('portal_pace_changes','v'),('portal_pace_agreements','r'),('portal_pace_notice_receipts','r'),('portal_pace_releases','r')) managed(name,kind)
   LEFT JOIN pg_class c ON c.relname=managed.name AND c.relnamespace='public'::regnamespace))
 AND (NOT $1::boolean OR (
   SELECT bool_and(t.oid IS NOT NULL AND t.typtype='d' AND t.typowner=r.oid AND t.typbasetype=managed.base::regtype)
   FROM (VALUES ('portal_consent_key','text'),('portal_consent_event','integer'),('portal_consent_hash','text')) managed(name,base)
   LEFT JOIN pg_type t ON t.typname=managed.name AND t.typnamespace='public'::regnamespace))
 FROM pg_roles r WHERE r.rolname=current_user`, complete).Scan(&allowed)
	return err == nil && allowed
}

// migrationConfig admits a complete single-target URI before using pgx's TLS
// parser. Core identity/routing cannot come from environment or query overrides.
func migrationConfig(connection string) (*pgxpool.Config, error) {
	// The command clears ambient settings. Direct internal callers fail closed
	// rather than letting the library read an environment-selected service file.
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" {
		return nil, ErrMigration
	}
	u, err := url.Parse(connection)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.User == nil || u.User.Username() == "" || u.Hostname() == "" || strings.Contains(u.Host, ",") || u.Fragment != "" || strings.Count(u.Path, "/") != 1 || len(u.Path) < 2 {
		return nil, ErrMigration
	}
	password, present := u.User.Password()
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if !present || password == "" || err != nil || port == 0 {
		return nil, ErrMigration
	}
	database := strings.TrimPrefix(u.Path, "/")
	if database == "postgres" || database == "template0" || database == "template1" {
		return nil, ErrMigration
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || query.Get("sslmode") != "verify-full" || !filepath.IsAbs(query.Get("sslrootcert")) {
		return nil, ErrMigration
	}
	for key, values := range query {
		if key != "sslmode" && key != "sslrootcert" || len(values) != 1 {
			return nil, ErrMigration
		}
	}
	certificate, err := migrationCertificate(query.Get("sslrootcert"))
	if err != nil {
		return nil, ErrMigration
	}
	// pgx still owns TLS parsing. Give it our bounded regular-file snapshot,
	// never the projected path again or implicit home-directory client keys.
	ca, err := os.CreateTemp("", "business-site-migration-ca-")
	if err != nil {
		return nil, ErrMigration
	}
	defer func() {
		// This contains only the operator's trust material, no connection values.
		// Best-effort cleanup cannot change the parsed TLS or migration verdict.
		_ = ca.Close()
		_ = os.Remove(ca.Name())
	}()
	if _, err := ca.Write(certificate); err != nil || ca.Close() != nil {
		return nil, ErrMigration
	}
	if _, err := trustedMigrationPath(ca.Name()); err != nil {
		return nil, ErrMigration
	}
	query.Set("sslrootcert", ca.Name())
	query.Set("sslcert", "")
	query.Set("sslkey", "")
	query.Set("sslpassword", "")
	query.Set("target_session_attrs", "any")
	query.Set("sslnegotiation", "postgres")
	u.RawQuery = query.Encode()
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil || cfg.ConnConfig.Host != u.Hostname() || cfg.ConnConfig.Port != uint16(port) || cfg.ConnConfig.Database != database || cfg.ConnConfig.User != u.User.Username() || cfg.ConnConfig.Password != password || cfg.ConnConfig.TLSConfig == nil || cfg.ConnConfig.TLSConfig.InsecureSkipVerify || cfg.ConnConfig.TLSConfig.ServerName != u.Hostname() || len(cfg.ConnConfig.TLSConfig.Certificates) != 0 || len(cfg.ConnConfig.Fallbacks) != 0 {
		return nil, ErrMigration
	}
	return cfg, nil
}

// migrationCertificate reads public trust material, not a credential. Preserve
// the secret reader's same-descriptor/nonblocking confinement while permitting
// ordinary readable certificate permissions and a bounded 64 KiB CA bundle.
func migrationCertificate(filename string) ([]byte, error) {
	return readMigrationInput(filename, 65536, 0022, false)
}
