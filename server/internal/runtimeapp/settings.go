package runtimeapp

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/mattermost"
)

// ErrPortalSettings is the entire diagnostic; setting names, values and paths stay private.
var ErrPortalSettings = errors.New("portal settings projection is unavailable")

var portalSettingName = regexp.MustCompile(`^PORTAL_[A-Z][A-Z0-9_]*$`)

var environmentOnlyPortalSettings = []string{"PORTAL_CLIENT_SECRET_FILE", "PORTAL_IDENTITY_LEASE_UNTIL"}

// projectedPortalSettings lists the supported keys installed from a projection.
// Each keeps its existing environment meaning.
var projectedPortalSettings = []string{
	"PORTAL_DATABASE_URL", "PORTAL_OIDC_ISSUER", "PORTAL_OIDC_CLIENT_ID", "PORTAL_CALLBACK_URL",
	"PORTAL_CLIENT_SECRET_PROJECTION_FILE", "PORTAL_IDENTITY_PROFILE", "PORTAL_IDENTITY_FLAG",
	// Independently default-off production capabilities; never staging.
	"PORTAL_CONTACT_VERIFICATION_FLAG", "PORTAL_REQUESTS_FLAG", "PORTAL_TRIAGE_FLAG", "PORTAL_PROPOSALS_FLAG",
	"PORTAL_HOSTING_INTAKE_FLAG", "PORTAL_REPOSITORIES_FLAG",
	"PORTAL_REQUEST_CANCELLATION_FLAG", "PORTAL_PROJECT_PROGRESS_FLAG", "PORTAL_PROJECT_CODE_FLAG", "PORTAL_PROJECT_HANDOVER_FLAG", "PORTAL_NEWS_FLAG",
	"PORTAL_PROJECT_TECHNICAL_HOLDS_FLAG",
	"PORTAL_CHAT_FLAG", "PORTAL_CHAT_AI_FLAG", "PORTAL_CHAT_BOOKINGS_FLAG", "PORTAL_ANNOUNCEMENT_MAIL_FLAG",
	"PORTAL_HOSTED_WEBSITE_CHECK_FLAG", "PORTAL_OPENING_HOURS_FLAG", "PORTAL_WEBSITE_MATERIALS_FLAG",
	"PORTAL_HOSTED_APPLICATION_REACHABILITY_FLAG",
	"PORTAL_HOSTED_DOMAIN_FLAG", "PORTAL_CUSTOMER_INTRODUCTION_FLAG",
	"PORTAL_PROJECT_CONTENT_INVENTORY_FLAG", "PORTAL_PROJECT_SNAPSHOT_FLAG",
	"PORTAL_ISSUE_REPORTS_FLAG", "PORTAL_HOSTING_NOTICES_FLAG", "PORTAL_SIGN_UP_FLAG",
	"PORTAL_ACCOUNT_EXPIRY_FLAG", "PORTAL_ACCOUNT_EXPIRY_WARNING_FLAG", "PORTAL_ACCOUNT_EXPIRY_RECEIPT_FLAG",
	"PORTAL_REVIEW_PREFERENCES_FLAG", "PORTAL_REVIEW_INVITATIONS_FLAG", "PORTAL_REVIEW_INVITATION_DISPATCH_FLAG",
	"PORTAL_PROPOSAL_SHARING_FLAG", "PORTAL_PROPOSAL_ACCEPTANCE_FLAG", "PORTAL_INVOICE_BILLING_FLAG", "PORTAL_CARD_BILLING_FLAG", "PORTAL_EU_SALES_FLAG",
	"PORTAL_PROPOSAL_DECLINE_FEEDBACK_FLAG",
	"PORTAL_CARD_PACE_FLAG", "PORTAL_PACE_PURCHASES_FLAG",
	"PORTAL_INTERNAL_ORDERING_FLAG", "PORTAL_INTERNAL_REGISTRATION_FLAG", "PORTAL_COMPANY_STRIPE_TEST_FLAG",
	"PORTAL_ORDER_INTAKE_PAUSED_FLAG",
	"PORTAL_DELIVERY_WINDOW_FLAG",
	"PORTAL_UPDATE_TERMS_FLAG",
	// The client-work gates (ADR 0032). A setting grants no approval, funding or execution.
	"PORTAL_WORK_APPROVALS_FLAG", "PORTAL_WORK_ELIGIBILITY_FLAG", "PORTAL_HOSTING_PERIODS_FLAG", "PORTAL_INCLUDED_TASKS_FLAG",
	"PORTAL_WORK_QUEUE_FLAG", "PORTAL_WORK_DELIVERY_FLAG", "PORTAL_APPROVED_DELIVERY_RECORD_FLAG", "PORTAL_WORK_QUESTIONS_FLAG", "PORTAL_PACE_SUGGESTIONS_FLAG", "PORTAL_PACE_AUTOMATIC_FLAG", "PORTAL_APPLICATION_SUGGESTIONS_FLAG", "PORTAL_PACE_WORK_FLAG", "PORTAL_PACE_UNATTENDED_FLAG", "PORTAL_AGENT_ACTIVITY_FLAG",
	"PORTAL_APPOINTMENT_HISTORY_FLAG", "PORTAL_APPOINTMENT_BOOKING_FLAG", "PORTAL_APPOINTMENT_CANCELLATION_FLAG", "PORTAL_CALENDAR_CONFLICTS_FLAG",
	// This separate projection keeps the service account and private calendar selection out of the environment.
	"PORTAL_STALWART_BOOKING_PROJECTION_FILE",
	// The optional Numina invoice path (BILLING.md); the key itself stays in its projected file.
	"PORTAL_NUMINA_TOKEN_FILE", "PORTAL_NUMINA_COMPANY_ID", "PORTAL_NUMINA_API_URL", "PORTAL_NUMINA_SALES_ACCOUNT", "PORTAL_NUMINA_VAT_CODE",
	// The optional Stripe card path; its key and webhook secret stay in projected files.
	"PORTAL_STRIPE_KEY_FILE", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE", "PORTAL_STRIPE_API_URL", "PORTAL_STRIPE_TAX_RATE",
	// Company checkout reads its own sandbox keys and always uses Stripe's official API.
	"PORTAL_COMPANY_STRIPE_KEY_FILE", "PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE", "PORTAL_COMPANY_STRIPE_TAX_RATE",
	// The optional sender of the portal's own emails; its credential stays in projected files.
	"PORTAL_SMTP_USERNAME_FILE", "PORTAL_SMTP_PASSWORD_FILE", "PORTAL_SMTP_ADDR", "PORTAL_MAIL_FROM", "PORTAL_OPERATOR_MAIL",
	"PORTAL_SES_REGION", "PORTAL_SES_ROLE_ARN", "PORTAL_SES_TOKEN_FILE",
	"PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE",
	// The optional upstream logout, which ends the identity provider's session too.
	"PORTAL_UPSTREAM_END_SESSION_URL", "PORTAL_UPSTREAM_CLIENT_ID",
	// The optional operators: exact customer Dex subjects.
	"PORTAL_OPERATOR_SUBJECTS",
	// The optional public addresses that customers' own domains point at.
	"PORTAL_HOSTED_ADDRESSES",
	// The customer directory's token stays in its separate rotating projection.
	"PORTAL_ZITADEL_URL", "PORTAL_ZITADEL_ORG_ID", "PORTAL_ZITADEL_TOKEN_PROJECTION_FILE",
	// The token that reads project repositories stays in its own rotating projection.
	"PORTAL_PROJECT_CODE_IDENTITY_PROJECTION_FILE",
	// Our public GitHub App for customers' repositories.
	"PORTAL_GITHUB_APP_PROJECTION_FILE",
	// Permanent removal reads its own confined identity and journal projections.
	"PORTAL_ACCOUNT_REMOVAL_GUARD_PROJECTION_FILE", "PORTAL_ACCOUNT_REMOVAL_WRITER_PROJECTION_FILE",
	"PORTAL_ACCOUNT_REMOVAL_JOURNAL_PROJECTION_FILE",
	// Public machine identities and exact grants; no client secret is read here.
	"PORTAL_AGENT_AUDIENCE", "PORTAL_AGENT_SUBJECTS",
	"PORTAL_WORKER_SUBJECTS", "PORTAL_WORK_PROOF_KEY", "PORTAL_DELIVERY_RECORD_PROJECTS",
}

// inheritedPortalSettings are every setting ReadConfig and the activation
// provider read. With a projection none may also come from the environment,
// so a single source decides the portal's dependencies and activation.
var inheritedPortalSettings = slices.Concat(environmentOnlyPortalSettings, projectedPortalSettings, []string{chatConnection})

// ApplyPortalSettingsProjection reads one confined projected file, using the
// company-disclosure projection's ownership, mode and size checks, and installs
// its values in this process's environment. ReadConfig and the activation
// provider then read them exactly as they read inherited variables; the latter
// re-reads them on every evaluation, so the file is the process's only source.
// A file with no keys keeps the portal's dependencies absent and sign-in off.
// Restart the process to rotate the projection.
func ApplyPortalSettingsProjection(filename string) error {
	_, err := applyPortalSettingsProjection(filename)
	return err
}

const chatConnection = "PORTAL_CHAT_CONNECTION"

// ReadServingConfig takes the private chat record from the same confined snapshot
// as the flags. Never export the bearer credential into the process environment.
func ReadServingConfig(filename string) (Config, error) {
	if filename == "" {
		return ReadConfig(os.Getenv)
	}
	record, err := applyPortalSettingsProjection(filename)
	if err != nil {
		return Config{}, err
	}
	c, err := ReadConfig(os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if record != "" && record != "{}" && c.issuer != "" && os.Getenv("PORTAL_IDENTITY_PROFILE") == "production" {
		c.chat, err = mattermost.New([]byte(record))
		if err != nil {
			slog.Warn("portal: chat is unavailable")
		}
	}
	return c, nil
}

func applyPortalSettingsProjection(filename string) (string, error) {
	if !filepath.IsAbs(filename) || os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return "", ErrPortalSettings
	}
	for _, key := range inheritedPortalSettings {
		if _, inherited := os.LookupEnv(key); inherited {
			return "", ErrPortalSettings
		}
	}
	data, err := projectionSnapshot(filename)
	if err != nil {
		return "", ErrPortalSettings
	}
	settings, err := parsePortalSettings(data)
	if err != nil {
		return "", ErrPortalSettings
	}
	record := settings[chatConnection]
	delete(settings, chatConnection)
	unsupported := len(settings)
	for _, key := range projectedPortalSettings {
		if value, ok := settings[key]; ok {
			if err := os.Setenv(key, value); err != nil {
				return "", ErrPortalSettings
			}
			unsupported--
		}
	}
	if unsupported > 0 {
		slog.Warn("ignored unsupported portal settings", "count", unsupported)
	}
	return record, nil
}

// parsePortalSettings accepts LF-separated KEY=value lines. Blank lines and
// lines starting with # are ignored. Only the portal namespace is accepted.
// Repeat keys, environment-only keys and malformed lines are refused.
func parsePortalSettings(data []byte) (map[string]string, error) {
	text := string(data)
	if !utf8.ValidString(text) || strings.ContainsAny(text, "\r\x00") {
		return nil, ErrPortalSettings
	}
	settings := map[string]string{}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !portalSettingName.MatchString(key) || slices.Contains(environmentOnlyPortalSettings, key) ||
			value == "" || strings.TrimSpace(value) != value {
			return nil, ErrPortalSettings
		}
		if _, repeated := settings[key]; repeated {
			return nil, ErrPortalSettings
		}
		settings[key] = value
	}
	return settings, nil
}
