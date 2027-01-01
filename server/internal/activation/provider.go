// Package activation owns operator-only staging and explicitly selected
// production capability gates. Ordinary application startup remains disabled.
package activation

import (
	"context"
	"errors"
	"os"
	"time"

	environment "github.com/open-feature/go-sdk-contrib/providers/from-env/pkg"
	"github.com/open-feature/go-sdk/openfeature"
)

// ErrInvalid omits private configuration values from every startup diagnostic.
var ErrInvalid = errors.New("portal activation is invalid")

// productionFlags names independent release gates, never work or actor authority.
// Missing capability settings stay off; staging continues to map identity only.
var productionFlags = map[string]string{
	"portal-identity":                   "PORTAL_IDENTITY_FLAG",
	"portal-contact-verification":       "PORTAL_CONTACT_VERIFICATION_FLAG",
	"portal-requests":                   "PORTAL_REQUESTS_FLAG",
	"portal-hosting-intake":             "PORTAL_HOSTING_INTAKE_FLAG",
	"portal-repositories":               "PORTAL_REPOSITORIES_FLAG",
	"portal-triage":                     "PORTAL_TRIAGE_FLAG",
	"portal-proposals":                  "PORTAL_PROPOSALS_FLAG",
	"portal-proposal-sharing":           "PORTAL_PROPOSAL_SHARING_FLAG",
	"portal-proposal-acceptance":        "PORTAL_PROPOSAL_ACCEPTANCE_FLAG",
	"portal-proposal-decline-feedback":  "PORTAL_PROPOSAL_DECLINE_FEEDBACK_FLAG",
	"portal-delivery-window":            "PORTAL_DELIVERY_WINDOW_FLAG",
	"portal-update-terms":               "PORTAL_UPDATE_TERMS_FLAG",
	"portal-request-cancellation":       "PORTAL_REQUEST_CANCELLATION_FLAG",
	"portal-project-progress":           "PORTAL_PROJECT_PROGRESS_FLAG",
	"portal-project-technical-holds":    "PORTAL_PROJECT_TECHNICAL_HOLDS_FLAG",
	"portal-project-code":               "PORTAL_PROJECT_CODE_FLAG",
	"portal-project-handover":           "PORTAL_PROJECT_HANDOVER_FLAG",
	"portal-project-content-inventory":  "PORTAL_PROJECT_CONTENT_INVENTORY_FLAG",
	"portal-project-snapshot":           "PORTAL_PROJECT_SNAPSHOT_FLAG",
	"portal-news":                       "PORTAL_NEWS_FLAG",
	"portal-chat":                       "PORTAL_CHAT_FLAG",
	"portal-chat-ai":                    "PORTAL_CHAT_AI_FLAG",
	"portal-chat-bookings":              "PORTAL_CHAT_BOOKINGS_FLAG",
	"portal-announcement-mail":          "PORTAL_ANNOUNCEMENT_MAIL_FLAG",
	"portal-hosted-website-check":       "PORTAL_HOSTED_WEBSITE_CHECK_FLAG",
	"portal-hosted-domain":              "PORTAL_HOSTED_DOMAIN_FLAG",
	"portal-opening-hours":              "PORTAL_OPENING_HOURS_FLAG",
	"portal-customer-introduction":      "PORTAL_CUSTOMER_INTRODUCTION_FLAG",
	"portal-website-materials":          "PORTAL_WEBSITE_MATERIALS_FLAG",
	"portal-issue-reports":              "PORTAL_ISSUE_REPORTS_FLAG",
	"portal-sign-up":                    "PORTAL_SIGN_UP_FLAG",
	"portal-account-expiry":             "PORTAL_ACCOUNT_EXPIRY_FLAG",
	"portal-account-expiry-warning":     "PORTAL_ACCOUNT_EXPIRY_WARNING_FLAG",
	"portal-account-expiry-receipt":     "PORTAL_ACCOUNT_EXPIRY_RECEIPT_FLAG",
	"portal-hosting-notices":            "PORTAL_HOSTING_NOTICES_FLAG",
	"portal-review-preferences":         "PORTAL_REVIEW_PREFERENCES_FLAG",
	"portal-review-invitations":         "PORTAL_REVIEW_INVITATIONS_FLAG",
	"portal-review-invitation-dispatch": "PORTAL_REVIEW_INVITATION_DISPATCH_FLAG",
	"portal-invoice-billing":            "PORTAL_INVOICE_BILLING_FLAG",
	"portal-internal-ordering":          "PORTAL_INTERNAL_ORDERING_FLAG",
	"portal-internal-registration":      "PORTAL_INTERNAL_REGISTRATION_FLAG",
	"portal-company-stripe-test":        "PORTAL_COMPANY_STRIPE_TEST_FLAG",
	"portal-card-billing":               "PORTAL_CARD_BILLING_FLAG",
	"portal-eu-sales":                   "PORTAL_EU_SALES_FLAG",
	"portal-card-pace":                  "PORTAL_CARD_PACE_FLAG",
	"portal-pace-purchases":             "PORTAL_PACE_PURCHASES_FLAG",
	"portal-order-intake-paused":        "PORTAL_ORDER_INTAKE_PAUSED_FLAG",
	"portal-work-approvals":             "PORTAL_WORK_APPROVALS_FLAG",
	"portal-work-eligibility":           "PORTAL_WORK_ELIGIBILITY_FLAG",
	"portal-hosting-periods":            "PORTAL_HOSTING_PERIODS_FLAG",
	"portal-included-tasks":             "PORTAL_INCLUDED_TASKS_FLAG",
	"portal-application-suggestions":    "PORTAL_APPLICATION_SUGGESTIONS_FLAG",
	"portal-pace-automatic":             "PORTAL_PACE_AUTOMATIC_FLAG",
	"portal-pace-suggestions":           "PORTAL_PACE_SUGGESTIONS_FLAG",
	"portal-work-questions":             "PORTAL_WORK_QUESTIONS_FLAG",
	"portal-work-delivery":              "PORTAL_WORK_DELIVERY_FLAG",
	"portal-approved-delivery-record":   "PORTAL_APPROVED_DELIVERY_RECORD_FLAG",
	"portal-work-queue":                 "PORTAL_WORK_QUEUE_FLAG",
	"portal-agent-activity":             "PORTAL_AGENT_ACTIVITY_FLAG",
	"portal-pace-work":                  "PORTAL_PACE_WORK_FLAG",
	"portal-pace-unattended":            "PORTAL_PACE_UNATTENDED_FLAG",
	"portal-appointment-history":        "PORTAL_APPOINTMENT_HISTORY_FLAG",
	"portal-appointment-booking":        "PORTAL_APPOINTMENT_BOOKING_FLAG",
	"portal-appointment-cancellation":   "PORTAL_APPOINTMENT_CANCELLATION_FLAG",
	"portal-calendar-conflicts":         "PORTAL_CALENDAR_CONFLICTS_FLAG",

	"portal-hosted-application-reachability": "PORTAL_HOSTED_APPLICATION_REACHABILITY_FLAG",
}

type provider struct {
	openfeature.FeatureProvider
	lifetime   context.Context
	cancel     context.CancelFunc
	until      time.Time
	lease      string
	production bool
}

// New uses the maintained JSON decoder behind a ten-minute maximum operator
// lease. It owns no watcher/service; environment rotations require a restart.
func New(ctx context.Context) (openfeature.FeatureProvider, error) {
	lease := os.Getenv("PORTAL_IDENTITY_LEASE_UNTIL")
	until, err := time.Parse(time.RFC3339Nano, lease)
	now := time.Now()
	remaining := until.Sub(now)
	if ctx == nil || ctx.Err() != nil || err != nil || remaining <= 0 || remaining > 10*time.Minute || len(os.Getenv("PORTAL_IDENTITY_FLAG")) > 16384 || os.Getenv("PORTAL_IDENTITY_PROFILE") != "" {
		return nil, ErrInvalid
	}
	// Retain a monotonic deadline even though the operator supplies wall time.
	deadline := now.Add(remaining)
	lifetime, cancel := context.WithDeadline(ctx, deadline)
	return &provider{FeatureProvider: identityEnvironment(), lifetime: lifetime, cancel: cancel, until: deadline, lease: lease}, nil
}

// identityEnvironment uses the existing maintained decoder for one capability;
// no provider-specific authentication or second flag parser is introduced.
func identityEnvironment() openfeature.FeatureProvider {
	return environment.NewProvider(environment.WithFlagToEnvMapper(func(key string) string {
		if key == "portal-identity" {
			return "PORTAL_IDENTITY_FLAG"
		}
		return ""
	}))
}

// NewProduction requires an explicit operator profile and valid typed flag data.
// It inherits process cancellation and has no staging timer. Optional release
// gates require their own settings; identity alone enables none of them.
func NewProduction(ctx context.Context) (openfeature.FeatureProvider, error) {
	if ctx == nil || ctx.Err() != nil || os.Getenv("PORTAL_IDENTITY_PROFILE") != "production" || os.Getenv("PORTAL_IDENTITY_LEASE_UNTIL") != "" || len(os.Getenv("PORTAL_IDENTITY_FLAG")) == 0 || len(os.Getenv("PORTAL_IDENTITY_FLAG")) > 16384 {
		return nil, ErrInvalid
	}
	lifetime, cancel := context.WithCancel(ctx)
	p := &provider{FeatureProvider: environment.NewProvider(environment.WithFlagToEnvMapper(func(key string) string {
		return productionFlags[key]
	})), lifetime: lifetime, cancel: cancel, production: true}
	if err := p.Init(openfeature.NewEvaluationContext("", nil)); err != nil {
		cancel()
		return nil, ErrInvalid
	}
	return p, nil
}

// Init rechecks the selected process lifetime and, in production, the maintained
// decoder's typed result. A false flag is valid closed configuration.
func (p *provider) Init(openfeature.EvaluationContext) error {
	if !p.valid(p.lifetime) {
		return ErrInvalid
	}
	if p.production {
		for key, setting := range productionFlags {
			if os.Getenv(setting) == "" {
				continue
			}
			result := p.FeatureProvider.BooleanEvaluation(p.lifetime, key, false, openfeature.FlattenedContext{})
			if result.ResolutionDetail().ErrorCode != "" || !p.valid(p.lifetime) {
				return ErrInvalid
			}
		}
	}
	return nil
}

// Shutdown revokes the process lease, including clients retained outside the SDK.
func (p *provider) Shutdown() { p.cancel() }

// valid checks request/process lifetime and the unchanged profile boundary. Only
// staging uses a bounded lease. Production uses the process lifetime.
func (p *provider) valid(ctx context.Context) bool {
	if ctx == nil || ctx.Err() != nil || p.lifetime.Err() != nil || len(os.Getenv("PORTAL_IDENTITY_FLAG")) > 16384 {
		return false
	}
	if p.production {
		for _, setting := range productionFlags {
			if len(os.Getenv(setting)) > 16384 {
				return false
			}
		}
		return os.Getenv("PORTAL_IDENTITY_PROFILE") == "production" && os.Getenv("PORTAL_IDENTITY_LEASE_UNTIL") == "" && len(os.Getenv("PORTAL_IDENTITY_FLAG")) > 0
	}
	return os.Getenv("PORTAL_IDENTITY_PROFILE") == "" && time.Now().Before(p.until) && os.Getenv("PORTAL_IDENTITY_LEASE_UNTIL") == p.lease
}

// BooleanEvaluation delegates values to the maintained provider, not a second
// flag parser. Check both sides so cancellation during resolution cannot admit.
func (p *provider) BooleanEvaluation(ctx context.Context, key string, fallback bool, data openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	// A successful explicit false keeps unrelated capabilities closed even if
	// a future caller supplies true as its SDK fallback. Evaluation errors are
	// still denied by the application's false-default/no-error gate.
	if p.production {
		setting, supported := productionFlags[key]
		if !supported || (key != "portal-identity" && os.Getenv(setting) == "") {
			return openfeature.BoolResolutionDetail{Value: false, ProviderResolutionDetail: openfeature.ProviderResolutionDetail{Reason: openfeature.DisabledReason}}
		}
	}
	denied := openfeature.BoolResolutionDetail{Value: false, ProviderResolutionDetail: openfeature.ProviderResolutionDetail{
		Reason: openfeature.ErrorReason, ResolutionError: openfeature.NewGeneralResolutionError("portal activation is unavailable"),
	}}
	if (!p.production && key != "portal-identity") || !p.valid(ctx) {
		return denied
	}
	result := p.FeatureProvider.BooleanEvaluation(ctx, key, fallback, data)
	if !p.valid(ctx) || result.ResolutionDetail().ErrorCode != "" {
		return denied
	}
	return result
}
