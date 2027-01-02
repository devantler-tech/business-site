package runtimeapp

import (
	"context"
	"os"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
)

// A missing projection key must break the actual projection-to-provider path.
func TestProjectedProductionCapabilitySettings(t *testing.T) {
	unsetPortalEnvironment(t)
	settings := fictionalDependencies()
	settings["PORTAL_IDENTITY_PROFILE"] = "production"
	settings["PORTAL_IDENTITY_FLAG"] = "{\"defaultVariant\":\"on\",\"variants\":[{\"name\":\"on\",\"value\":true}]}"
	productionSettings := []string{
		"PORTAL_CONTACT_VERIFICATION_FLAG", "PORTAL_REQUESTS_FLAG", "PORTAL_TRIAGE_FLAG", "PORTAL_REQUEST_CANCELLATION_FLAG",
		"PORTAL_HOSTING_INTAKE_FLAG", "PORTAL_REPOSITORIES_FLAG",
		"PORTAL_REVIEW_PREFERENCES_FLAG", "PORTAL_REVIEW_INVITATIONS_FLAG", "PORTAL_REVIEW_INVITATION_DISPATCH_FLAG",
		"PORTAL_PROJECT_PROGRESS_FLAG", "PORTAL_PROJECT_CODE_FLAG", "PORTAL_PROJECT_HANDOVER_FLAG", "PORTAL_NEWS_FLAG", "PORTAL_HOSTED_WEBSITE_CHECK_FLAG", "PORTAL_OPENING_HOURS_FLAG", "PORTAL_WEBSITE_MATERIALS_FLAG", "PORTAL_CUSTOMER_INTRODUCTION_FLAG",
		"PORTAL_CHAT_FLAG", "PORTAL_CHAT_AI_FLAG", "PORTAL_CHAT_BOOKINGS_FLAG", "PORTAL_ANNOUNCEMENT_MAIL_FLAG",
		"PORTAL_PROJECT_CONTENT_INVENTORY_FLAG", "PORTAL_PROJECT_SNAPSHOT_FLAG",
		"PORTAL_PROJECT_TECHNICAL_HOLDS_FLAG",
		"PORTAL_HOSTED_APPLICATION_REACHABILITY_FLAG",
		"PORTAL_HOSTED_DOMAIN_FLAG",
		"PORTAL_ISSUE_REPORTS_FLAG", "PORTAL_HOSTING_NOTICES_FLAG", "PORTAL_SIGN_UP_FLAG",
		"PORTAL_ACCOUNT_EXPIRY_FLAG", "PORTAL_ACCOUNT_EXPIRY_WARNING_FLAG", "PORTAL_ACCOUNT_EXPIRY_RECEIPT_FLAG",
		"PORTAL_PROPOSALS_FLAG", "PORTAL_PROPOSAL_SHARING_FLAG", "PORTAL_PROPOSAL_ACCEPTANCE_FLAG",
		"PORTAL_PROPOSAL_DECLINE_FEEDBACK_FLAG",
		"PORTAL_INVOICE_BILLING_FLAG", "PORTAL_CARD_BILLING_FLAG", "PORTAL_EU_SALES_FLAG", "PORTAL_ORDER_INTAKE_PAUSED_FLAG", "PORTAL_DELIVERY_WINDOW_FLAG", "PORTAL_UPDATE_TERMS_FLAG",
		"PORTAL_CARD_PACE_FLAG", "PORTAL_PACE_PURCHASES_FLAG",
		"PORTAL_INTERNAL_ORDERING_FLAG", "PORTAL_INTERNAL_REGISTRATION_FLAG",
		"PORTAL_WORK_APPROVALS_FLAG", "PORTAL_WORK_ELIGIBILITY_FLAG", "PORTAL_HOSTING_PERIODS_FLAG", "PORTAL_INCLUDED_TASKS_FLAG",
		"PORTAL_WORK_QUEUE_FLAG", "PORTAL_PACE_WORK_FLAG", "PORTAL_PACE_UNATTENDED_FLAG", "PORTAL_AGENT_ACTIVITY_FLAG",
	}
	input := settingsText(settings)
	for _, setting := range productionSettings {
		input += setting + "=" + settings["PORTAL_IDENTITY_FLAG"] + "\n"
	}
	if err := ApplyPortalSettingsProjection(projectedIdentityFixture(t, []byte(input), 0440)); err != nil {
		t.Fatal("named production capability settings were refused by the real projection reader")
	}
	cfg, err := ReadConfig(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := IdentityProvider(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(provider.(interface{ Shutdown() }).Shutdown)
	for _, capability := range []string{
		"portal-contact-verification", "portal-requests", "portal-triage", "portal-proposals",
		"portal-hosting-intake", "portal-repositories", "portal-proposal-decline-feedback",
		"portal-proposal-sharing", "portal-proposal-acceptance", "portal-invoice-billing", "portal-card-billing", "portal-eu-sales", "portal-order-intake-paused",
		"portal-card-pace", "portal-pace-purchases",
		"portal-internal-ordering", "portal-internal-registration",
		"portal-work-approvals", "portal-work-eligibility", "portal-hosting-periods", "portal-included-tasks",
		"portal-work-queue", "portal-pace-work", "portal-pace-unattended", "portal-request-cancellation", "portal-agent-activity",
		"portal-project-progress", "portal-project-code", "portal-project-handover", "portal-news", "portal-hosted-website-check", "portal-opening-hours", "portal-website-materials", "portal-customer-introduction",
		"portal-chat", "portal-chat-ai", "portal-chat-bookings", "portal-announcement-mail",
		"portal-project-content-inventory", "portal-project-snapshot",
		"portal-project-technical-holds",
		"portal-hosted-application-reachability",
		"portal-hosted-domain",
		"portal-issue-reports", "portal-hosting-notices", "portal-sign-up",
		"portal-account-expiry", "portal-account-expiry-warning", "portal-account-expiry-receipt",
	} {
		result := provider.BooleanEvaluation(t.Context(), capability, false, openfeature.FlattenedContext{})
		if !result.Value || result.ResolutionDetail().ErrorCode != "" {
			t.Fatalf("%s did not reach the maintained provider from its projection", capability)
		}
	}
	result := provider.BooleanEvaluation(t.Context(), "portal-worker-execution", true, openfeature.FlattenedContext{})
	if result.Value || result.ResolutionDetail().ErrorCode != "" {
		t.Fatal("the capability projection enabled separate worker-execution authority")
	}
}
