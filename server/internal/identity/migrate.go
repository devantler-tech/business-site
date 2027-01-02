package identity

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed work-pauses.sql
var workPausesSchema string

//go:embed agent_history.sql
var agentHistorySchema string

//go:embed agent-notices.sql
var agentNoticesSchema string

const workPauseCalls = "public.portal_work_pause_state(text,text,text,uuid),public.portal_customer_work_paused(text,text,text,uuid)," +
	"public.portal_set_work_pause(text,text,text,uuid,text,bigint,text,boolean)"
const agentHistoryCall = "public.portal_agent_history(text,text,text,uuid)"
const agentNoticeCall = "public.portal_agent_notices()"
const agentCalls = workPauseCalls + "," + agentHistoryCall + "," + agentNoticeCall

//go:embed schema.sql
var schema string

//go:embed sessions.sql
var sessionsSchema string

//go:embed contacts.sql
var contactsSchema string

//go:embed requests.sql
var requestsSchema string

//go:embed triage-index.sql
var triageIndexSchema string

//go:embed proposals.sql
var proposalsSchema string

//go:embed proposal-visibility.sql
var proposalVisibilitySchema string

//go:embed contact-verification.sql
var contactVerificationSchema string

//go:embed proposal-acceptance.sql
var proposalAcceptanceSchema string

//go:embed invoices.sql
var invoicesSchema string

//go:embed credits.sql
var creditsSchema string

//go:embed invoice-tax.sql
var invoiceTaxSchema string

//go:embed membership-history.sql
var membershipHistorySchema string

//go:embed work-approvals.sql
var workApprovalsSchema string

//go:embed other-requests.sql
var otherRequestsSchema string

//go:embed orders.sql
var ordersSchema string

//go:embed cards.sql
var cardsSchema string

//go:embed order-ends.sql
var orderEndsSchema string

//go:embed work-funding.sql
var workFundingSchema string

//go:embed client-order-ends.sql
var clientOrderEndsSchema string

//go:embed order-withdrawals.sql
var orderWithdrawalsSchema string

//go:embed early-start.sql
var earlyStartSchema string

//go:embed mail.sql
var mailSchema string

//go:embed launch-places.sql
var launchPlacesSchema string

//go:embed order-addons.sql
var orderAddonsSchema string

//go:embed request-closures.sql
var requestClosuresSchema string

//go:embed hosting-end-features.sql
var hostingEndFeaturesSchema string

//go:embed addon-ends.sql
var addonEndsSchema string

//go:embed operator-audit.sql
var operatorAuditSchema string

//go:embed workspaces.sql
var workspacesSchema string

//go:embed original-confirmation.sql
var originalConfirmationSchema string

//go:embed preview-receipts.sql
var previewReceiptsSchema string

//go:embed workspace-management.sql
var workspaceManagementSchema string

//go:embed service-contracts.sql
var serviceContractsSchema string

//go:embed appointment-reservations.sql
var appointmentReservationsSchema string

//go:embed appointment-calendar-intents.sql
var appointmentCalendarIntentsSchema string

//go:embed work-queue-revision.sql
var workQueueRevisionSchema string

//go:embed appointment-calendar-observations.sql
var appointmentCalendarObservationsSchema string

//go:embed customer-account-closures.sql
var customerAccountClosuresSchema string

//go:embed work-queue-revision-lock.sql
var workQueueRevisionLockSchema string

//go:embed work-leases.sql
var workLeasesSchema string

//go:embed member-account-closures.sql
var memberAccountClosuresSchema string

//go:embed work-lease-selection.sql
var workLeaseSelectionSchema string

//go:embed appointment-calendar-attempts.sql
var appointmentCalendarAttemptsSchema string

//go:embed appointment-calendar-removals.sql
var appointmentCalendarRemovalsSchema string

//go:embed work-lease-release.sql
var workLeaseReleaseSchema string

//go:embed work-lease-open.sql
var workLeaseOpenSchema string

//go:embed work-lease-approval-window.sql
var workLeaseApprovalWindowSchema string

//go:embed hosting-periods.sql
var hostingPeriodsSchema string

//go:embed workspace-early-deletion.sql
var workspaceEarlyDeletionSchema string

//go:embed workspace-invitation-mail.sql
var workspaceInvitationMailSchema string

//go:embed hosting-coverage.sql
var hostingCoverageSchema string

//go:embed customer-workspace-membership.sql
var customerWorkspaceMembershipSchema string

//go:embed hosting-period-record.sql
var hostingPeriodRecordSchema string

//go:embed hosting-period-revise.sql
var hostingPeriodReviseSchema string

//go:embed maintenance-authorizations.sql
var maintenanceAuthorizationsSchema string

//go:embed customer-account-deletion.sql
var customerAccountDeletionSchema string

//go:embed client-maintenance.sql
var clientMaintenanceSchema string

//go:embed work-lease-classes.sql
var workLeaseClassesSchema string

//go:embed proposal-delivery.sql
var proposalDeliverySchema string

//go:embed work-queue-calls.sql
var workQueueCallsSchema string

//go:embed request-cancellations.sql
var requestCancellationsSchema string

//go:embed pace-project-requests.sql
var paceProjectRequestsSchema string

//go:embed order-confirmation-size.sql
var orderConfirmationSizeSchema string

//go:embed pace-funding.sql
var paceFundingSchema string

//go:embed quote-monthly-terms.sql
var quoteMonthlyTermsSchema string

//go:embed proposal-update-terms.sql
var proposalUpdateTermsSchema string

//go:embed request-preferences.sql
var requestPreferencesSchema string

//go:embed proposal-declines.sql
var proposalDeclinesSchema string

//go:embed request-revisions.sql
var requestRevisionsSchema string

//go:embed proposal-price-feedback.sql
var proposalPriceFeedbackSchema string

//go:embed agent-offer-drafts.sql
var agentOfferDraftsSchema string

//go:embed agent-offer-review.sql
var agentOfferReviewSchema string

//go:embed project-progress.sql
var projectProgressSchema string

//go:embed project-handoffs.sql
var projectHandoffsSchema string

//go:embed project-queue-status.sql
var projectQueueStatusSchema string

//go:embed project-feedback.sql
var projectFeedbackSchema string

//go:embed hosted-order-confirmation-size.sql
var hostedOrderConfirmationSizeSchema string

//go:embed company-workspace-lock.sql
var companyWorkspaceLockSchema string

//go:embed billing-end-confirmation.sql
var billingEndConfirmationSchema string

//go:embed review-invitation-preferences.sql
var reviewInvitationPreferencesSchema string

//go:embed review-invitation-queue.sql
var reviewInvitationQueueSchema string

//go:embed review-invitation-dispatch.sql
var reviewInvitationDispatchSchema string

//go:embed project-closeouts.sql
var projectCloseoutSchema string

//go:embed issue-reports.sql
var issueReportsSchema string

//go:embed workspace-invitation-delivery.sql
var workspaceInvitationDeliverySchema string

//go:embed workspace-invitation-email-retry.sql
var workspaceInvitationEmailRetrySchema string

//go:embed order-mail-retries.sql
var orderMailRetriesSchema string

//go:embed contact-billing.sql
var contactBillingSchema string

//go:embed invoice-mail.sql
var invoiceMailSchema string

//go:embed eu-sales.sql
var euSalesSchema string

//go:embed card-money.sql
var cardMoneySchema string

//go:embed offer-emails.sql
var offerEmailsSchema string

//go:embed ending-emails.sql
var endingEmailsSchema string

//go:embed operator-emails.sql
var operatorEmailsSchema string

//go:embed operator-report-emails.sql
var operatorReportEmailsSchema string

//go:embed sign-up-requests.sql
var signUpRequestsSchema string

//go:embed card-subscription-ended.sql
var cardSubscriptionEndedSchema string

//go:embed sign-up-workspaces.sql
var signUpWorkspacesSchema string

//go:embed operator-started-projects.sql
var operatorStartedProjectsSchema string

//go:embed new-customer-emails.sql
var newCustomerEmailsSchema string

//go:embed returned-emails.sql
var returnedEmailsSchema string

//go:embed hosting-notice-follow-ups.sql
var hostingNoticeFollowUpsSchema string

//go:embed progress-emails.sql
var progressEmailsSchema string

//go:embed feedback-follow-ups.sql
var feedbackFollowUpsSchema string

//go:embed project-code.sql
var projectCodeSchema string

//go:embed operator-leaving-emails.sql
var operatorLeavingEmailsSchema string

//go:embed operator-waiting-emails.sql
var operatorWaitingEmailsSchema string

//go:embed project-progress-notes.sql
var projectProgressNotesSchema string

//go:embed asked-kinds.sql
var askedKindsSchema string

//go:embed project-progress-answers.sql
var projectProgressAnswersSchema string

//go:embed operator-sign-in-emails.sql
var operatorSignInEmailsSchema string

//go:embed project-repository.sql
var projectRepositorySchema string

//go:embed project-news.sql
var projectNewsSchema string

//go:embed project-news-pictures.sql
var projectNewsPicturesSchema string

//go:embed card-refund-observations.sql
var cardRefundObservationsSchema string

//go:embed earlier-order-ends.sql
var earlierOrderEndTables string

// v138 keeps the v109 funding and v92 lease rules, using the effective dates
// for both the linked project and its sponsor. Both queries are migration bytes.
var earlierOrderEndsSchema = earlierOrderEndTables +
	paceLeaseRoutine(buildPaceEarlyStartFunding(), "portal_pace_funding",
		"public.portal_order_ends", effectiveOrderEnds,
		"public.portal_card_cancellations", effectiveCardCancellations) +
	paceLeaseRoutine(paceLeaseAuthoritySchema, "portal_pace_work_authority",
		"public.portal_card_cancellations", effectiveCardCancellations)

//go:embed project-collection.sql
var projectCollectionSchema string

//go:embed project-news-shown.sql
var projectNewsShownSchema string

//go:embed delivery-date-emails.sql
var deliveryDateEmailsSchema string

//go:embed v143-hosted-websites.sql
var hostedWebsitesSchema string

//go:embed project-opening-hours.sql
var projectOpeningHoursSchema string

//go:embed project-content-inventory.sql
var projectContentInventorySchema string

//go:embed project-code-snapshots.sql
var projectCodeSnapshotsSchema string

//go:embed project-code-emails.sql
var projectCodeEmailsSchema string

//go:embed website-materials.sql
var websiteMaterialsSchema string

//go:embed project-other-hours.sql
var projectOtherHoursSchema string

//go:embed website-materials-completion.sql
var websiteMaterialsCompletionSchema string

//go:embed website-materials-logo.sql
var websiteMaterialsLogoSchema string

//go:embed website-materials-photos.sql
var websiteMaterialsPhotosSchema string

//go:embed customer-introductions.sql
var customerIntroductionsSchema string

//go:embed project-decline-emails.sql
var projectDeclineEmailsSchema string

//go:embed customer-repositories.sql
var customerRepositoriesSchema string

//go:embed proposal-decline-reasons.sql
var proposalDeclineReasonsSchema string

//go:embed account-expiry.sql
var accountExpirySchema string

//go:embed approved-delivery-record.sql
var approvedDeliveryRecordSchema string

//go:embed repository-check-days.sql
var repositoryCheckDaysSchema string

//go:embed invoice-mail-failure.sql
var invoiceMailFailureSchema string

//go:embed invoice-mail-pdf-retries.sql
var invoiceMailPDFRetriesSchema string

const replaceOperatorMailConstraint = "ALTER TABLE public.portal_operator_mails"

func priorOperatorMailConstraint() string {
	_, tail, ok := strings.Cut(hostedWebsitesSchema, replaceOperatorMailConstraint)
	if !ok {
		panic("hosted websites migration no longer defines the operator mail constraint")
	}
	return replaceOperatorMailConstraint + tail
}

func buildWebsiteMaterialsCompletionSchema() string {
	const oldKind = "(kind IN ('website-down','website-up')"
	const newKind = "(kind='website-materials' AND version=0 AND last_month IS NULL) OR\n      "
	start, end, ok := strings.Cut(priorOperatorMailConstraint(), oldKind)
	if !ok {
		panic("website operator mail kinds changed")
	}
	return websiteMaterialsCompletionSchema + "\n" + start + newKind + oldKind + end
}

//go:embed hosted-domains.sql
var hostedDomainsSchema string

//go:embed hosted-domain-states.sql
var hostedDomainStatesSchema string

//go:embed hosted-domain-emails.sql
var hostedDomainEmailsSchema string

//go:embed application-details.sql
var applicationDetailsSchema string

//go:embed order-work-start.sql
var orderWorkStartSchema string

//go:embed operator-wait-timing.sql
var operatorWaitTimingSchema string

//go:embed customer-project-content.sql
var customerProjectContentSchema string

//go:embed operator-request-wait-timing.sql
var operatorRequestWaitTimingSchema string

//go:embed pace-queue-candidates.sql
var paceQueueCandidateFactsSchema string

var paceQueueCandidatesSchema = buildPaceQueueCandidatesSchema()

var paceLeaseSchema = buildPaceLeaseSchema()

//go:embed pace-review.sql
var paceReviewSchema string

//go:embed pace-releases.sql
var paceReleaseTables string

// Keep the project, funding and open-work checks from the original candidate.
// The claim, renewal and readiness paths all use this one selection rule.
var paceReleasesSchema = paceReleaseTables + paceLeaseRoutine(paceQueueCandidateFactsSchema, "portal_pace_work_candidate",
	"AND target.repository IS NOT NULL", "AND target.repository IS NOT NULL AND public.portal_pace_released_at(f.id,f.client_id) IS NOT NULL")

//go:embed project-handoff-timing.sql
var projectHandoffTimingSchema string

// Extend the original reader without changing its migration or reading two
// different queue snapshots for the three classes.
func buildPaceQueueCandidatesSchema() string {
	const signature = "FUNCTION public.portal_work_candidates(served text[])"
	const endOfItems = "\n)\nSELECT i.class"
	const repositoryFilter = "AND public.portal_work_repository(i.request_id,i.client_id) IS NOT NULL"
	_, tail, found := strings.Cut(workQueueCallsSchema, "CREATE "+signature)
	body, _, ended := strings.Cut(tail, "\n$$;")
	if !found || !ended || strings.Count(body, endOfItems) != 1 || strings.Count(body, repositoryFilter) != 1 {
		panic("Pace queue candidate migration source changed")
	}
	const paceItems = `
  UNION ALL
  SELECT 'pace',f.id,f.client_id,NULL,'valid',f.submitted_at,candidate.first_approval
  FROM judged
  JOIN public.portal_requests f ON 'pace'=ANY(served) AND f.project_order_id IS NOT NULL
  CROSS JOIN LATERAL public.portal_pace_work_candidate(f.id,f.client_id,judged.at) candidate`
	return paceQueueCandidateFactsSchema + "\nCREATE OR REPLACE " + signature + strings.NewReplacer(
		endOfItems, paceItems+endOfItems,
		repositoryFilter, "AND (i.class='pace' OR public.portal_work_repository(i.request_id,i.client_id) IS NOT NULL)",
	).Replace(body) + "\n$$;\n"
}

//go:embed company-stripe-checkouts.sql
var companyStripeTablesSchema string

//go:embed internal-funding-workspaces.sql
var internalFundingWorkspacesSchema string

// Test subscriptions fund Pace for a paid billing month, while existing
// company orders retain their recorded internal funding.
var companyStripeSchema = buildCompanyStripeSchema()

func buildCompanyStripeSchema() string {
	const fundingRoutine = "CREATE OR REPLACE FUNCTION public.portal_pace_funding("
	const columns = "o.id, o.internal_funding_workspace, o.monthly_minor"
	const cardMonth = "WHEN o.collection='card' THEN 'UTC'"
	const eligible = "WHERE o.monthly_from<=o.month AND NOT EXISTS ("
	_, body, found := strings.Cut(internalFundingWorkspacesSchema, fundingRoutine)
	if !found || strings.Contains(body, fundingRoutine) || strings.Count(body, columns) != 1 ||
		strings.Count(body, cardMonth) != 1 || strings.Count(body, eligible) != 1 {
		panic("company checkout funding migration source changed")
	}
	return companyStripeTablesSchema + fundingRoutine + strings.NewReplacer(
		columns, "o.id, o.internal_funding_workspace, o.company_test_checkout, o.monthly_minor",
		cardMonth, "WHEN o.collection='card' OR o.company_test_checkout THEN 'UTC'",
		eligible, `WHERE o.monthly_from<=o.month AND (
      NOT o.company_test_checkout OR EXISTS (
        SELECT 1 FROM public.portal_company_stripe_checkouts c
        JOIN public.portal_company_stripe_invoices i ON i.session_id=c.session_id AND i.billing_month=o.month
        WHERE c.order_id=o.id AND c.purpose='monthly' AND c.state='paid' AND i.paid_at<=at_time
      )
    ) AND NOT EXISTS (`,
	).Replace(body)
}

//go:embed pace-funded-time.sql
var paceFundedTimeSchema string

//go:embed work-ready-release.sql
var workReadyReleaseGuard string

var workReadyReleaseSchema = buildWorkReadyReleaseSchema()

// Reuse the release routine from the immutable v59 migration. Keep the compatibility
// entry point and the checked entry point on the same release path.
func buildWorkReadyReleaseSchema() string {
	const start = "CREATE FUNCTION public.portal_release_work("
	const parameters = "pull_request text\n) RETURNS text"
	const next = "  IF public.portal_work_latest_event"
	const revoke = "REVOKE ALL ON FUNCTION "
	const legacy = "public.portal_release_work(text,bigint,text,bigint,text,text,text)"
	_, rest, foundStart := strings.Cut(workQueueCallsSchema, start)
	previous, _, foundEnd := strings.Cut(rest, revoke+legacy+" FROM PUBLIC;")
	if !foundStart || !foundEnd || strings.Count(previous, parameters) != 1 || strings.Count(previous, next) != 1 {
		panic("work release migration source changed")
	}
	checked := strings.NewReplacer(
		parameters, "pull_request text, observed_revision bigint\n) RETURNS text",
		next, workReadyReleaseGuard+next,
	).Replace(previous)
	return `-- A new readiness report requires a fresh appraisal of the same leased work.
-- Recording a pause or hold still lets a worker relinquish an open window.
CREATE FUNCTION public.portal_release_work_checked(` + checked + revoke + workReadyReleaseFunction + ` FROM PUBLIC;

-- Older callers keep their release path and can replay an already recorded answer.
CREATE OR REPLACE FUNCTION public.portal_release_work(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text, release_note text, pull_request text
) RETURNS text
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT public.portal_release_work_checked(worker,held_fence,release_key,seen,outcome,release_note,pull_request,NULL::bigint)
$$;
` + revoke + legacy + " FROM PUBLIC;\n"
}

// v67 reinstalls the immutable v62 function with the payment method's month
// in the order-end test. CREATE OR REPLACE preserves the function's grants.
var paceFundingCutoffSchema = strings.NewReplacer(
	"CREATE FUNCTION public.portal_pace_funding(", "CREATE OR REPLACE FUNCTION public.portal_pace_funding(",
	"e.last_month<p.local_month)", "e.last_month<CASE WHEN o.collection='card' THEN p.card_month ELSE p.local_month END)",
).Replace(paceFundingSchema)

const paceFundingFunction = "public.portal_pace_funding(text,text,timestamptz)"
const pacePricingFunction = "public.portal_pace_pricing(text,text,timestamptz)"

//go:embed pace-changes.sql
var paceChangesTables string

//go:embed pace-agreement-funding.sql
var paceAgreementFundingSchema string

var paceChangesSchema = paceChangesTables + "\n" + paceAgreementFundingSchema + "\n" + buildPaceAgreementFunding()

// Keep the v93 eligibility and company checkout rules. v96 changes which
// price counts for each month and how a previous payment can fund a renewal.
func buildPaceAgreementFunding() string {
	const signature = "CREATE OR REPLACE FUNCTION public.portal_pace_funding("
	_, base, found := strings.Cut(companyStripeSchema, signature)
	const oldCharge = "\n      AND charge.gross_minor=sponsor.monthly_minor-coalesce(("
	const paidOrder = "\n    ORDER BY charge.period DESC"
	start, paid, qualified := strings.Cut(base, oldCharge)
	_, rest, ordered := strings.Cut(paid, paidOrder)
	const oldAddonEnd = "\n    AND NOT EXISTS (SELECT 1 FROM public.portal_addon_ends e\n"
	const tierOrder = "\n  ORDER BY array_position"
	links, ending, foundEnd := strings.Cut(rest, oldAddonEnd)
	_, tail, remaining := strings.Cut(ending, tierOrder)
	if !found || !qualified || !ordered || !foundEnd || !remaining {
		panic("Pace agreement funding migration source changed")
	}
	routine := signature + start + "\n      AND billed.addon_id=current_price.addon_id AND billed.gross_minor=charge.gross_minor" +
		paidOrder + links + tierOrder + tail
	replacements := []string{
		"o.company_test_checkout, o.monthly_minor,", "o.company_test_checkout,",
		"substr(a.addon_id,6)", "substr(current_price.addon_id,6)",
		"JOIN public.portal_order_addons a ON a.order_id=sponsor.id",
		"CROSS JOIN LATERAL public.portal_pace_pricing(sponsor.id,to_char(sponsor.month,'YYYY-MM'),at_time) current_price",
		"FROM public.portal_order_charges charge",
		"FROM public.portal_order_charges charge\n    CROSS JOIN LATERAL public.portal_pace_pricing(sponsor.id,charge.period,at_time) billed",
		"a.kind='monthly' AND a.quantity=1 AND a.addon_id IN", "current_price.addon_id IN",
		"'],a.addon_id),", "'],current_price.addon_id),",
	}
	for i := 0; i < len(replacements); i += 2 {
		if strings.Count(routine, replacements[i]) != 1 {
			panic("Pace agreement funding migration source changed")
		}
	}
	return strings.NewReplacer(replacements...).Replace(routine)
}

//go:embed card-pace.sql
var cardPaceSchema string

//go:embed pace-notice-receipts.sql
var paceNoticeReceiptsSchema string

//go:embed pace-early-start.sql
var paceEarlyStartTables string

var paceEarlyStartSchema = paceEarlyStartTables + "\n" + buildPaceEarlyStartPricing() + "\n" + buildPaceEarlyStartFunding()

// An early start needs no receipt: it counts from its agreed month, whatever
// month a receipt stored by an earlier release names. Other new purchases still
// count only once the acknowledged withdrawal period has ended.
func buildPaceEarlyStartPricing() string {
	const month = "coalesce(n.effective_month,p.effective_month)"
	const agreedMonth = "CASE WHEN p.early_start_at IS NULL THEN " + month + " ELSE p.effective_month END"
	const pricingSignature = "CREATE OR REPLACE FUNCTION public.portal_pace_pricing("
	_, view, foundView := strings.Cut(paceNoticeReceiptsSchema, "CREATE VIEW ")
	view, _, terminated := strings.Cut(view, ";")
	_, pricing, foundPricing := strings.Cut(paceNoticeReceiptsSchema, pricingSignature)
	if !foundView || !terminated || !foundPricing {
		panic("Pace notice receipt migration source changed")
	}
	schema := "CREATE OR REPLACE VIEW " + view + ";\n\n" + pricingSignature + pricing
	for _, change := range []struct {
		old, new string
		count    int
	}{
		{month, agreedMonth, 2},
		{"n.withdrawal_ends_at<=statement_timestamp()", "(p.early_start_at IS NOT NULL OR n.withdrawal_ends_at<=statement_timestamp())", 1},
		{"AND (NOT p.notice_required OR", "AND (NOT p.notice_required OR p.early_start_at IS NOT NULL OR", 1},
	} {
		if strings.Count(schema, change.old) != change.count {
			panic("Pace notice receipt migration source changed")
		}
		schema = strings.ReplaceAll(schema, change.old, change.new)
	}
	return schema
}

// A withdrawal can lower the agreed price of a month that is already paid. The
// higher payment then still funds the earlier Pace for that month.
func buildPaceEarlyStartFunding() string {
	const exact = "billed.gross_minor=charge.gross_minor"
	funding := buildPaceAgreementFunding()
	if strings.Count(funding, exact) != 1 {
		panic("Pace agreement funding migration source changed")
	}
	return strings.Replace(funding, exact, `(billed.gross_minor=charge.gross_minor OR (billed.gross_minor<charge.gross_minor AND EXISTS (
        SELECT 1 FROM public.portal_pace_agreements p JOIN public.portal_pace_withdrawals w ON w.change_id=p.id
        WHERE p.order_id=sponsor.id AND p.early_start_at IS NOT NULL AND w.withdrawn_at<=at_time
          AND to_char(p.effective_month,'YYYY-MM')<=charge.period)))`, 1)
}

//go:embed hosting-notice-receipts.sql
var hostingNoticeReceiptsSchema string

//go:embed hosting-notice-decisions.sql
var hostingNoticeDecisionsSchema string

//go:embed hosting-notice-outcomes.sql
var hostingNoticeOutcomesSchema string

//go:embed hosted-processing-schedules.sql
var hostedProcessingSchedulesSchema string

//go:embed hosting-notice-statements.sql
var hostingNoticeStatementsSchema string

//go:embed review-invitation-freshness.sql
var reviewInvitationFreshnessSchema string

//go:embed card-checkout-preparations.sql
var cardCheckoutPreparationsSchema string

//go:embed work-delivery.sql
var workDeliverySchema string

//go:embed delivery-answer.sql
var deliveryAnswerSchema string

//go:embed work-notices.sql
var workNoticesSchema string

const deliveryCalls = "public.portal_delivery_history(timestamptz)," +
	"public.portal_apply_delivery(text,bigint,text,text,text,text,text,text,text,text,text,text,text)," +
	"public.portal_answer_delivery(text,text,text,text,uuid,bigint,text,text,text,text,bigint,bigint)"

const deliveryTables = "portal_delivery_checks,portal_delivery_answers,portal_work_notices"

//go:embed work-questions.sql
var workQuestionsSchema string

const questionCalls = "public.portal_pending_question(text),public.portal_review_question(text,bigint,text,text,text,bigint)," +
	"public.portal_question_history()," +
	"public.portal_ask_work(text,bigint,text,bigint,text,text,bigint,text)," +
	"public.portal_answer_question(text,text,text,text,uuid,bigint,text,boolean,text)"

const questionRelease = "public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint,boolean)"

// A draft only validates a window. A pass or stop uses the same checked
// release. The web signature always selects the ordinary release path.
func questionMigration() string {
	const write = "  BEGIN\n    UPDATE public.portal_work_leases l SET released_at=at"
	release := paceLeaseRoutine(buildRequestReviewSchema(), "portal_release_work_checked",
		"SECURITY DEFINER", "SECURITY INVOKER",
		"observed_revision bigint", "observed_revision bigint, validate_only boolean",
		write, "  IF validate_only THEN RETURN 'recorded'; END IF;\n"+write,
		"IF event_kind='ready' THEN", "IF event_kind='ready' OR validate_only IS NOT NULL THEN")
	return release + "REVOKE ALL ON FUNCTION " + questionRelease + ` FROM PUBLIC;
CREATE OR REPLACE FUNCTION public.portal_release_work_checked(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text,
  release_note text, pull_request text, observed_revision bigint
) RETURNS text LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT public.portal_release_work_checked(worker,held_fence,release_key,seen,outcome,
    release_note,pull_request,observed_revision,NULL::boolean)
$$;
` + workQuestionsSchema + paceLeaseRoutine(workStops, "portal_work_stops",
		"WHERE s.kind='held'", "WHERE s.kind='held' AND NOT EXISTS (SELECT 1 FROM public.portal_question_reviews v WHERE v.event=s.seq)")
}

// runtimeGrants is the web role's complete object privilege set after the
// migrations above, as MIGRATIONS.md documents. A migration that adds
// or changes runtime access updates this list in the same change; web startup's
// CheckRuntimeRole independently refuses an incomplete or broader web role.
var runtimeGrants = []string{
	"SELECT,INSERT,UPDATE,DELETE ON portal_login_attempts,portal_invitations,portal_memberships,portal_sessions,portal_contacts",
	"SELECT,INSERT ON portal_requests,portal_proposals,portal_proposal_visibility,portal_proposal_acceptances,portal_proposal_declines,portal_invoices,portal_credit_transfers,portal_credit_revisions",
	"SELECT,INSERT ON portal_request_revisions,portal_agent_offer_drafts,portal_project_progress,portal_project_progress_notes,portal_project_progress_answers",
	"SELECT ON portal_project_handoffs",
	"SELECT ON portal_application_details",
	"EXECUTE ON FUNCTION " + refreshApplicationDetailsFunction,
	"SELECT ON portal_project_feedback",
	"SELECT,INSERT ON portal_feedback_follow_ups",
	"SELECT,INSERT ON portal_code_downloads,portal_code_snapshots,portal_work_targets",
	"INSERT ON portal_project_content_inventory",
	"EXECUTE ON FUNCTION public.portal_operator_project_content_inventory(text,text,text,text,uuid)",
	"SELECT,INSERT ON portal_review_invitation_opt_outs",
	"SELECT,INSERT ON portal_issue_reports",
	"SELECT,INSERT,DELETE ON portal_returned_emails,portal_asked_kinds",
	"SELECT,INSERT,DELETE ON portal_news_posts",
	"UPDATE(day,texts,version,saved_at,picture,picture_name) ON portal_news_posts",
	"SELECT,INSERT ON portal_hosted_websites",
	"UPDATE(address,revision,checked_at,result,failed_since,down,incident) ON portal_hosted_websites",
	"SELECT,INSERT ON portal_hosted_domains",
	"UPDATE(domain,revision,checked_at,state,www_state) ON portal_hosted_domains",
	"SELECT,INSERT ON portal_news_sites",
	"UPDATE(languages,website,shown_at,weekly_hours,hours_revision,other_days) ON portal_news_sites",
	"SELECT,INSERT ON portal_website_materials",
	"SELECT,INSERT(order_id) ON portal_website_materials_completions",
	"UPDATE(revision,business,services,contact,other,logo) ON portal_website_materials",
	"SELECT,DELETE,INSERT(id,order_id,photo,description),UPDATE(photo,description) ON portal_website_photos",
	"SELECT,INSERT,DELETE ON portal_sign_up_requests",
	"UPDATE(code_digest,confirmed_at,state,failed_attempts,retry_at) ON portal_sign_up_requests",
	"SELECT,INSERT ON portal_hosting_notice_receipts,portal_hosting_notice_decisions,portal_hosting_notice_outcomes,portal_hosting_notice_statements,portal_hosting_notice_follow_ups",
	"UPDATE(attempt_count,last_attempt_at,submission_unconfirmed,sent_at) ON portal_hosting_notice_receipts",
	"UPDATE(attempt_count,state,state_changed_at) ON portal_hosting_notice_outcomes,portal_hosting_notice_statements",
	"SELECT,INSERT ON portal_pace_changes,portal_pace_agreements,portal_pace_withdrawals,portal_pace_mail_deliveries,portal_pace_notice_receipts",
	"SELECT,INSERT ON portal_order_mail_retries",
	"UPDATE(failed_attempts,retry_at) ON portal_order_mail_retries",
	"SELECT,INSERT ON portal_order_pace_choices,portal_card_pace_intents,portal_card_pace_applications,portal_card_pace_reversions,portal_card_pace_reversion_applications",
	"SELECT,INSERT,UPDATE ON portal_proposal_reviews",
	"SELECT ON portal_membership_transitions",
	"SELECT,INSERT ON portal_work_approvals,portal_work_revocations,portal_work_current",
	"UPDATE(approval_id,generation) ON portal_work_current",
	"SELECT,INSERT ON portal_orders,portal_numina_contacts",
	"SELECT,INSERT,UPDATE ON portal_order_charges,portal_invoice_mails,portal_offer_mails,portal_progress_mails,portal_code_mails,portal_operator_mails,portal_agent_mails",
	"SELECT,INSERT,UPDATE ON portal_card_checkouts,portal_card_checkout_preparations",
	"SELECT,INSERT ON portal_stripe_events",
	"SELECT,INSERT ON portal_card_refund_observations",
	"SELECT ON portal_company_stripe_checkout_intents",
	"INSERT(order_id,purpose,attempt,stripe_key,selection,expected_minor) ON portal_company_stripe_checkout_intents",
	"SELECT ON portal_company_stripe_checkouts",
	"SELECT ON portal_company_stripe_invoices",
	"INSERT(invoice_id,session_id,billing_month,amount_minor,paid_at) ON portal_company_stripe_invoices",
	"INSERT(session_id,order_id,purpose,attempt,checkout_url,expires_at,state) ON portal_company_stripe_checkouts",
	"UPDATE(state,paid_at,subscription_id) ON portal_company_stripe_checkouts",
	"SELECT,INSERT ON portal_order_ends,portal_card_cancellations,portal_charge_reversals,portal_card_money,portal_order_withdrawals,portal_withdrawal_cancellations,portal_order_completions,portal_withdrawal_settlements,portal_mail_outbox,portal_mail_deliveries,portal_launch_places,portal_order_addons,portal_request_closures,portal_addon_ends,portal_addon_removals",
	"SELECT,INSERT ON portal_earlier_order_ends,portal_earlier_card_cancellations",
	"SELECT,INSERT ON portal_operator_audit,portal_customer_deletions",
	"UPDATE(confirmed_at) ON portal_customer_deletions",
	"SELECT,INSERT,UPDATE ON portal_account_expiry_warnings,portal_account_expiry_receipts",
	"SELECT,INSERT ON portal_workspace_invitation_notices,portal_workspace_invitation_deliveries",
	"UPDATE(last_attempt_at,attempt_count,submission_unconfirmed) ON portal_workspace_invitation_notices",
	"UPDATE(operator_retry) ON portal_workspace_invitation_notices",
	"SELECT,INSERT ON portal_workspaces",
	"SELECT,INSERT(client_id,kind,name,company,cvr,website,about) ON portal_customer_introductions",
	"SELECT,DELETE,INSERT(repository_id,owner_id,installation_id,app_id,client_id) ON portal_repository_connections",
	"SELECT,INSERT(app_id) ON portal_repository_check_days",
	"SELECT,DELETE,INSERT(id) ON portal_repository_messages",
	"SELECT ON portal_internal_funding_workspaces",
	"SELECT,INSERT ON portal_workspace_settings",
	"UPDATE(display_name,closed_at) ON portal_workspace_settings",
	"SELECT,INSERT ON portal_service_fulfillments,portal_service_consumers",
	"SELECT,INSERT ON portal_appointment_reservations,portal_appointment_revisions,portal_appointment_introductions,portal_appointment_introduction_cancellations,portal_appointment_calendar_intents,portal_appointment_calendar_observations,portal_customer_account_closures,portal_appointment_calendar_attempts,portal_appointment_calendar_removals",
	"SELECT ON portal_schema_version,portal_work_queue_revision",
	"EXECUTE ON FUNCTION public.portal_lock_work_queue_revision(bigint)",
	"EXECUTE ON FUNCTION public.portal_workspace_purge_state(text),public.portal_purge_closed_workspace(text,timestamptz,text,text,text)",
	"EXECUTE ON FUNCTION public.portal_operator_hosting_coverage(text,text,text,text,uuid)",
	"EXECUTE ON FUNCTION public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz)",
	"EXECUTE ON FUNCTION " + maintenanceCalls,
	"EXECUTE ON FUNCTION " + workQueueCalls,
	"EXECUTE ON FUNCTION " + approvedDeliveryRecordFunction,
	"EXECUTE ON FUNCTION " + deliveryCalls,
	"EXECUTE ON FUNCTION " + questionCalls,
	"SELECT,INSERT,UPDATE ON portal_work_notices",
	"EXECUTE ON FUNCTION " + paceFundedTimeFunction,
	"EXECUTE ON FUNCTION " + workReadyReleaseFunction,
	"EXECUTE ON FUNCTION " + projectHandoffFunctions,
	"EXECUTE ON FUNCTION " + projectHandoffReadyAtFunction,
	"EXECUTE ON FUNCTION " + reviewInvitationQueueFunction,
	"EXECUTE ON FUNCTION " + reviewInvitationDispatchFunctions,
	"EXECUTE ON FUNCTION " + projectCloseoutFunctions,
	"EXECUTE ON FUNCTION " + projectQueueStatusFunction,
	"EXECUTE ON FUNCTION " + paceReviewFunctions,
	"EXECUTE ON FUNCTION " + requestReviewCalls,
	"EXECUTE ON FUNCTION " + agentCalls,
	"EXECUTE ON FUNCTION " + archiveCalls,
	"EXECUTE ON FUNCTION " + deletionCalls,
	"EXECUTE ON FUNCTION " + editCalls,
	"SELECT ON portal_project_titles",
	"SELECT ON " + archiveTables,
	"EXECUTE ON FUNCTION " + suggestionCalls,
	"EXECUTE ON FUNCTION " + automaticCalls,
	"EXECUTE ON FUNCTION " + applicationAuthority,
	"SELECT,INSERT ON portal_suggestion_events",
	"EXECUTE ON FUNCTION " + paceReleaseFunctions,
	"EXECUTE ON FUNCTION " + orderWorkStartFunction,
	"EXECUTE ON FUNCTION " + operatorWaitTimingFunction + "," + operatorRequestWaitMinutesFunction + "," + technicalHoldTimingFunction,
	"EXECUTE ON FUNCTION " + technicalHoldRequestMinutesFunction,
	"EXECUTE ON FUNCTION " + projectFeedbackFunction,
	"EXECUTE ON FUNCTION " + projectCodeFunction,
	"EXECUTE ON FUNCTION " + projectCollectionFunction,
	"EXECUTE ON FUNCTION " + customerProjectContentFunction,
	"EXECUTE ON FUNCTION " + companyWorkspaceLockFunction,
	"EXECUTE ON FUNCTION " + paceFundingFunction,
	"EXECUTE ON FUNCTION " + pacePricingFunction,
	"EXECUTE ON FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer),public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz)",
}

// managedTables are every relation the migrations own. Granting first revokes
// the migration role's earlier grants on all of them, so re-runs converge.
const managedTables = "portal_schema_version,portal_repository_check_days,portal_account_expiry_warnings,portal_account_expiry_receipts,portal_repository_connections,portal_repository_messages,portal_customer_introductions,portal_application_details,portal_website_photos,portal_website_materials,portal_website_materials_completions,portal_hosted_websites,portal_hosted_domains,portal_news_posts,portal_news_sites,portal_asked_kinds,portal_project_progress_notes,portal_project_progress_answers,portal_code_downloads,portal_code_snapshots,portal_code_mails,portal_project_content_inventory,portal_progress_mails,portal_feedback_follow_ups,portal_hosting_notice_follow_ups,portal_returned_emails,portal_sign_up_requests,portal_offer_mails,portal_operator_mails,portal_pace_releases,portal_login_attempts,portal_invitations,portal_memberships,portal_membership_transitions,portal_sessions,portal_contacts,portal_requests,portal_request_revisions,portal_agent_offer_drafts,portal_project_progress,portal_proposals,portal_proposal_visibility,portal_proposal_reviews,portal_proposal_acceptances,portal_proposal_declines,portal_invoices,portal_credit_transfers,portal_credit_revisions,portal_work_approvals,portal_work_revocations,portal_work_current,portal_orders,portal_order_charges,portal_numina_contacts,portal_card_checkouts,portal_card_checkout_preparations,portal_stripe_events,portal_order_ends,portal_card_cancellations,portal_earlier_order_ends,portal_earlier_card_cancellations,portal_charge_reversals,portal_card_money,portal_card_refund_observations,portal_order_withdrawals,portal_withdrawal_cancellations,portal_order_completions,portal_withdrawal_settlements,portal_mail_outbox,portal_mail_deliveries,portal_order_mail_retries,portal_invoice_mails,portal_launch_places,portal_order_addons,portal_request_closures,portal_addon_ends,portal_addon_removals,portal_operator_audit,portal_workspaces,portal_internal_funding_workspaces,portal_preview_receipts,portal_workspace_settings,portal_service_fulfillments,portal_service_consumers,portal_appointment_reservations,portal_appointment_revisions,portal_appointment_introductions,portal_appointment_introduction_cancellations,portal_appointment_calendar_intents,portal_work_queue_revision,portal_appointment_calendar_observations,portal_customer_account_closures,portal_work_lease_slot,portal_work_leases,portal_work_targets,portal_work_events,portal_appointment_calendar_attempts,portal_appointment_calendar_removals,portal_hosting_entitlements,portal_hosting_period_revisions,portal_hosting_period_heads,portal_maintenance_authorizations,portal_maintenance_revocations,portal_workspace_invitation_notices,portal_workspace_invitation_deliveries,portal_customer_deletions,portal_project_handoffs,portal_project_feedback,portal_review_invitation_opt_outs,portal_review_invitation_queue,portal_issue_reports,portal_company_stripe_checkout_intents,portal_company_stripe_checkouts,portal_company_stripe_invoices,portal_pace_changes,portal_pace_agreements,portal_pace_withdrawals,portal_pace_mail_deliveries,portal_pace_notice_receipts,portal_card_pace_intents,portal_card_pace_applications,portal_order_pace_choices,portal_card_pace_reversions,portal_card_pace_reversion_applications,portal_hosting_notice_receipts,portal_hosting_notice_decisions,portal_hosting_notice_outcomes,portal_hosting_notice_statements"

// maintenanceCalls are the included-task and customer hosting functions the web
// role executes. Each one checks the caller's own membership itself.
const maintenanceCalls = "public.portal_operator_maintenance_authorizations(text,text,text,text,uuid,integer),public.portal_authorize_maintenance(text,text,text,uuid,text,text,integer,text,text),public.portal_revoke_maintenance(text,text,text,uuid,text),public.portal_client_hosting_periods(text,text,text,uuid,integer),public.portal_client_maintenance_authorizations(text,text,text,uuid,integer)"

// maintenanceFunctions stay owner-only: the callable functions use them.
var maintenanceFunctions = []string{
	"public.portal_maintenance_authority(text,text,text,integer,uuid,timestamptz)",
	"public.portal_lock_maintenance_decision(text,text,text,text,uuid,text,integer)",
}

// workQueueCalls are the client-work queue's functions that the web role executes. They
// are the only writers of a lease or a work event.
const workQueueCalls = "public.portal_work_candidates(text[]),public.portal_claim_work(text,text,text,text,text,text,bigint,bigint,bigint),public.portal_renew_work(text,bigint,text,bigint,text,bigint),public.portal_release_work(text,bigint,text,bigint,text,text,text),public.portal_current_work(text),public.portal_work_time(text),public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text)"

const approvedDeliveryRecordFunction = "public.portal_approved_delivery_record(text,bigint)"

const workReadyReleaseFunction = "public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint)"

const projectHandoffFunctions = "public.portal_project_handoff_candidate(text,text,text,text,uuid),public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text)"

const reviewInvitationQueueFunction = "public.portal_confirm_handoff_and_queue_review(text,text,text,text,uuid,bigint,bigint,text,text)"

const reviewInvitationDispatchFunctions = "public.portal_review_invitation_candidates(text),public.portal_prepare_review_invitation(uuid,text,text,boolean),public.portal_finish_review_invitation(uuid,integer,boolean)"

const projectCloseoutFunctions = "public.portal_project_closeout_candidate(text,text,text,text,uuid),public.portal_project_closeout_note(text,text,text,text,uuid),public.portal_record_project_closeout(text,text,text,text,uuid,bigint,text,text,text,boolean)"
const refreshApplicationDetailsFunction = "public.portal_refresh_application_details(text,text,text,uuid,text,text,text,text,text,text,text,text)"

const projectQueueStatusFunction = "public.portal_project_queue_status(text,text,text,text,uuid)"
const paceReviewFunctions = "public.portal_pace_review_state(text,text,text,uuid),public.portal_record_pace_review(text,text,text,uuid,bigint,text,text,text)"
const paceReleaseFunctions = "public.portal_pace_release_state(text,text,text,uuid),public.portal_release_pace_feature(text,text,text,uuid,bigint,integer,text,text),public.portal_pace_work_facts(text,timestamptz),public.portal_pace_read_revision(text)"
const orderWorkStartFunction = "public.portal_order_work_start(text,text,text,text,text,uuid)"
const operatorWaitTimingFunction = "public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid)"
const operatorRequestWaitMinutesFunction = "public.portal_operator_request_wait_minutes(text,text,text,text,text,uuid)"
const completedOperatorWaitsFunction = "public.portal_completed_operator_waits(text,text,timestamptz,timestamptz)"
const completedWorkHoldsFunction = "public.portal_completed_work_holds(text,text,timestamptz,timestamptz,text)"
const technicalHoldTimingFunction = "public.portal_technical_hold_timing(text,timestamptz,timestamptz,text,text,uuid)"
const technicalHoldRequestMinutesFunction = "public.portal_technical_hold_request_minutes(text,text,text,text,text,uuid)"
const projectHandoffReadyAtFunction = "public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid)"
const projectFeedbackFunction = "public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text)"
const projectCodeFunction = "public.portal_project_code(text,text,text,text,uuid)"
const projectCollectionFunction = "public.portal_project_collection(text,text,text,text,uuid,boolean)"
const customerProjectContentFunction = "public.portal_customer_project_content(text,text,text,text,uuid)"
const projectContentInventoryFunction = "public.portal_operator_project_content_inventory(text,text,text,text,uuid)"
const companyWorkspaceLockFunction = "public.portal_lock_company_workspace()"

const paceFundedTimeFunction = "public.portal_pace_funded_time(text,text)"

// workLeaseFunctions stay owner-only: the lease triggers and the queue's calls use them.
var workLeaseFunctions = []string{
	"public.portal_work_paused(text,text)",
	"public.portal_work_pause_scopes(text,text)",
	"public.portal_review_agreement(text,text)",
	"public.portal_reviewed_work(text,text,text)",
	"public.portal_reported_fix(text,text,timestamptz)",
	"public.portal_reported_fix_current(public.portal_work_leases,timestamptz)",
	deliveryEventWriter,
	questionRelease,
	cleanupOperator,
	suggestionFunding,
	applicationBudget,
	"public.portal_assign_work_lease_fence()",
	"public.portal_require_active_work_lease()",
	"public.portal_validate_work_lease_selection()",
	"public.portal_validate_work_lease_window()",
	"public.portal_guard_work_lease_release()",
	"public.portal_work_item_open(text,text,text,text)",
	"public.portal_work_item_unfinished(text,text,text,text)",
	"public.portal_work_repository(text,text)",
	"public.portal_pace_work_candidate(text,text,timestamptz)",
	"public.portal_request_text_revision(text,text)",
	"public.portal_pace_hosting_clear(text,text)",
	"public.portal_pace_released_at(text,text)",
	"public.portal_pace_work_authority(text,text,timestamptz)",
	"public.portal_work_pace_lease_end(public.portal_work_leases,timestamptz)",
	"public.portal_work_latest_event(text,text,text)",
	"public.portal_work_turn_end(text,text,timestamptz)",
	"public.portal_work_window_end(text,text,text,text,text,timestamptz,timestamptz)",
	"public.portal_lock_work_slot(text,text,text,text)",
}

// Other helpers have the same privilege rules but do not participate
// in lease eligibility. The queue checks only its actual read set.
var ownerOnlyFunctions = slices.Concat(workLeaseFunctions, deletionInternals, closingInternals, []string{
	"public.portal_project_inventory_v165()",
	"public.portal_require_revision_author()",
	"public.portal_suggestion_pending(text)",
	"public.portal_suggestions_closed()",
	completedOperatorWaitsFunction,
	completedWorkHoldsFunction,
})

// errRuntimeRole hides which eligibility condition a named web role failed.
var errRuntimeRole = errors.New("runtime role is not eligible")

var runtimeRoleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// ValidRuntimeRoleName accepts one lowercase unquoted SQL identifier that cannot
// name PUBLIC, the retired web login or a predefined role. Eligibility is checked again in SQL.
func ValidRuntimeRoleName(name string) bool {
	return runtimeRoleName.MatchString(name) && name != "public" && name != "portal_preview_web" && !strings.HasPrefix(name, "pg_")
}

// Migrate serializes ordered schema migrations across processes and records each
// checksum in the same transaction. Unknown/drifted versions fail, never reset
// data. Run with a separate migration role before constructing the runtime.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return migrate(ctx, pool, "")
}

// MigrateWithRuntimeRole migrates, then grants the existing web login exactly
// runtimeGrants and schema usage in the same transaction: a refused role or
// grant leaves neither schema changes nor privileges behind.
func MigrateWithRuntimeRole(ctx context.Context, pool *pgxpool.Pool, role string) error {
	if !ValidRuntimeRoleName(role) {
		return errRuntimeRole
	}
	return migrate(ctx, pool, role)
}

func migrate(ctx context.Context, pool *pgxpool.Pool, runtimeRole string) error {
	if pool == nil {
		return errors.New("migration database is required")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer func() {
		// Commit decides success. A committed transaction is already closed;
		// pgx discards a failed rollback's connection and returns it to the pool.
		_ = tx.Rollback(ctx)
	}()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1869820517)`); err != nil {
		return fmt.Errorf("lock migration: %w", err)
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS portal_schema_version (version integer PRIMARY KEY, checksum text NOT NULL)`); err != nil {
		return fmt.Errorf("migration ledger: %w", err)
	}
	migrations := orderedMigrations()
	rows, err := tx.Query(ctx, `SELECT version,checksum FROM portal_schema_version ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read migration: %w", err)
	}
	applied := 0
	for rows.Next() {
		var version int
		var checksum string
		if err = rows.Scan(&version, &checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read migration: %w", err)
		}
		if version != applied+1 || version > len(migrations) {
			rows.Close()
			return errors.New("unsupported identity schema version")
		}
		if checksum != migrationChecksum(migrations[applied]) {
			rows.Close()
			return errors.New("changed identity schema")
		}
		applied++
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return fmt.Errorf("read migration: %w", err)
	}
	for i := applied; i < len(migrations); i++ {
		if _, err = tx.Exec(ctx, migrations[i]); err != nil {
			return fmt.Errorf("apply identity schema: %w", err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO portal_schema_version VALUES($1,$2)`, i+1, migrationChecksum(migrations[i])); err != nil {
			return fmt.Errorf("record migration: %w", err)
		}
	}
	if runtimeRole != "" {
		if err = grantRuntime(ctx, tx, runtimeRole); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// DeliveryVersionsReady lets the release preflight detect a conflict with the
// four preceding versions when this series is reviewed on an older tree.
// Keep the full immutable prefix in beforeDelivery through v156.
func DeliveryVersionsReady() bool { return len(beforeDelivery())+1 == 157 }

// orderedMigrations lists the embedded migrations; version N is element N-1.
func orderedMigrations() []string {
	return append(beforeSuggestions(), suggestionMigration(), automaticMigration(), registrationMigration(), projectClosingMigration(),
		technicalHoldTimingMigration(), customerIntroductionsSchema, projectDeclineEmailsSchema, customerRepositoriesSchema, proposalDeclineReasonsSchema, accountExpirySchema, approvedDeliveryRecordSchema, repositoryCheckDaysSchema,
		invoiceMailFailureSchema, technicalHoldRequestTimingMigration(), invoiceMailPDFRetriesSchema)
}

// SuggestionVersionsReady checks that suggestions follow the version that shows customers their stored content.
func SuggestionVersionsReady() bool { return len(beforeSuggestions()) == 168 }

func beforeSuggestions() []string {
	return append(beforeArchives(), archiveMigration(), projectDeletionSchema, editMigration(), operatorRequestWaitTimingSchema, customerProjectContentSchema)
}

func beforeArchives() []string {
	return append(beforeDelivery(), deliveryMigration(), questionMigration(), cardCheckoutPreparationsSchema,
		activityMigration(), agentNoticesSchema, hostedDomainStatesSchema, hostedDomainEmailsSchema)
}

func beforeDelivery() []string {
	return append(migrationsThrough154(), projectApprovalSchema, buildRequestReviewSchema())
}

// The v158 question path and v157 delivery path both check the same
// window and active-work predicate as claims and renewals.
func activityMigration() string {
	// Pauses control eligibility only. The v158 candidates keep their original wait clocks.
	return workPausesSchema + paceLeaseRoutine(workStops, "portal_work_item_open",
		"SELECT NOT EXISTS", "SELECT NOT public.portal_work_paused(project,workspace) AND NOT EXISTS") + agentHistorySchema
}

func migrationsThrough154() []string {
	return []string{schema, sessionsSchema, contactsSchema, requestsSchema, triageIndexSchema, proposalsSchema, proposalVisibilitySchema, contactVerificationSchema, proposalAcceptanceSchema, invoicesSchema, creditsSchema, invoiceTaxSchema, membershipHistorySchema, workApprovalsSchema, otherRequestsSchema, ordersSchema, cardsSchema, orderEndsSchema, workFundingSchema, clientOrderEndsSchema, orderWithdrawalsSchema, earlyStartSchema, mailSchema, launchPlacesSchema, orderAddonsSchema, requestClosuresSchema, addonEndsSchema, operatorAuditSchema, workspacesSchema, originalConfirmationSchema, previewReceiptsSchema, workspaceManagementSchema, serviceContractsSchema, appointmentReservationsSchema, appointmentCalendarIntentsSchema, workQueueRevisionSchema, appointmentCalendarObservationsSchema, customerAccountClosuresSchema, workQueueRevisionLockSchema, workLeasesSchema, memberAccountClosuresSchema, workLeaseSelectionSchema, appointmentCalendarAttemptsSchema, appointmentCalendarRemovalsSchema, workLeaseReleaseSchema, workLeaseOpenSchema, workLeaseApprovalWindowSchema, hostingPeriodsSchema, workspaceEarlyDeletionSchema, workspaceInvitationMailSchema, hostingCoverageSchema, customerWorkspaceMembershipSchema, hostingPeriodRecordSchema, customerAccountDeletionSchema, hostingPeriodReviseSchema, maintenanceAuthorizationsSchema, clientMaintenanceSchema, workLeaseClassesSchema, workQueueCallsSchema, requestCancellationsSchema, paceProjectRequestsSchema, paceFundingSchema, orderConfirmationSizeSchema, proposalDeliverySchema, quoteMonthlyTermsSchema, proposalUpdateTermsSchema, paceFundingCutoffSchema, requestPreferencesSchema, proposalDeclinesSchema, requestRevisionsSchema, proposalPriceFeedbackSchema, agentOfferDraftsSchema, agentOfferReviewSchema, projectProgressSchema, internalFundingWorkspacesSchema, paceFundedTimeSchema, workReadyReleaseSchema, projectHandoffsSchema, projectQueueStatusSchema, projectFeedbackSchema, hostedOrderConfirmationSizeSchema, companyWorkspaceLockSchema, billingEndConfirmationSchema, reviewInvitationPreferencesSchema, reviewInvitationQueueSchema, reviewInvitationDispatchSchema, projectCloseoutSchema, issueReportsSchema, workspaceInvitationDeliverySchema, orderWorkStartSchema, paceQueueCandidatesSchema, paceLeaseSchema, companyStripeSchema, paceReviewSchema, projectHandoffTimingSchema, paceChangesSchema, cardPaceSchema, hostingNoticeReceiptsSchema, hostingNoticeDecisionsSchema, hostingNoticeOutcomesSchema, hostedProcessingSchedulesSchema, hostingNoticeStatementsSchema, reviewInvitationFreshnessSchema, workspaceInvitationEmailRetrySchema, orderMailRetriesSchema, paceNoticeReceiptsSchema, contactBillingSchema, invoiceMailSchema, paceEarlyStartSchema, euSalesSchema, cardMoneySchema, offerEmailsSchema, paceReleasesSchema, endingEmailsSchema, operatorEmailsSchema, operatorReportEmailsSchema, signUpRequestsSchema, cardSubscriptionEndedSchema, signUpWorkspacesSchema, operatorStartedProjectsSchema, newCustomerEmailsSchema, returnedEmailsSchema, hostingNoticeFollowUpsSchema, progressEmailsSchema, feedbackFollowUpsSchema, projectCodeSchema, projectProgressNotesSchema, askedKindsSchema, operatorLeavingEmailsSchema, operatorWaitingEmailsSchema, projectProgressAnswersSchema, operatorSignInEmailsSchema, projectRepositorySchema, projectNewsSchema, operatorWaitTimingSchema, projectNewsPicturesSchema, cardRefundObservationsSchema, earlierOrderEndsSchema, hostingEndFeaturesSchema, projectCollectionSchema, projectNewsShownSchema, deliveryDateEmailsSchema, hostedWebsitesSchema, projectOpeningHoursSchema, projectContentInventorySchema, projectCodeSnapshotsSchema, projectCodeEmailsSchema, websiteMaterialsSchema, projectOtherHoursSchema, buildWebsiteMaterialsCompletionSchema(), websiteMaterialsLogoSchema, websiteMaterialsPhotosSchema, hostedDomainsSchema, applicationDetailsSchema}
}

// migrationChecksum is the ledger's record of one migration's exact bytes.
func migrationChecksum(migration string) string {
	sum := sha256.Sum256([]byte(migration))
	return hex.EncodeToString(sum[:])
}

// CheckSchemaCurrent refuses a store whose ledger does not yet hold every
// migration this release embeds, with unchanged checksums. A ledger with later
// versions is accepted, so an older release keeps serving while a
// newer one rolls out. It reads the ledger only and changes nothing.
func CheckSchemaCurrent(ctx context.Context, pool queryRower) error {
	return checkSchemaCurrent(ctx, pool, false)
}

// WaitForSchemaCurrent gives the migration job a bounded head start during web startup.
// Only an intact prefix of the expected ledger can be waiting for migration.
func WaitForSchemaCurrent(ctx context.Context, pool queryRower) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return checkSchemaCurrent(ctx, pool, true)
}

func checkSchemaCurrent(ctx context.Context, pool queryRower, wait bool) error {
	migrations := orderedMigrations()
	checksums := make([]string, len(migrations))
	for i, migration := range migrations {
		checksums[i] = migrationChecksum(migration)
	}
	const readLedger = `SELECT count(DISTINCT v.version) FILTER (WHERE v.checksum = ($1::text[])[v.version]),
 count(*) FILTER (WHERE v.version BETWEEN 1 AND cardinality($1::text[])),
 count(*), coalesce(max(v.version),0)
 FROM portal_schema_version v`
	for {
		var matched, known, applied, latest int
		err := pool.QueryRow(ctx, readLedger, checksums).Scan(&matched, &known, &applied, &latest)
		if err != nil || ctx.Err() != nil {
			return ErrDenied
		}
		if known == len(checksums) && matched == known {
			return nil
		}
		if !wait || matched != applied || latest != applied {
			return ErrDenied
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ErrDenied
		case <-timer.C:
		}
	}
}

// grantRuntime refuses a missing, privileged or migration-assumable web login,
// then resets and grants its privileges. GRANT without grant authority can only
// warn, so schema usage is confirmed afterward; the migration role owns tables.
func grantRuntime(ctx context.Context, tx pgx.Tx, role string) error {
	var eligible bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname=$1 AND r.rolcanlogin
 AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication)
 AND r.rolname<>current_user AND r.rolname<>session_user
 AND NOT pg_has_role(r.oid,current_user,'MEMBER'))`, role).Scan(&eligible)
	if err != nil || !eligible {
		return errRuntimeRole
	}
	grantee := pgx.Identifier{role}.Sanitize()
	statements := []string{
		"REVOKE ALL ON " + managedTables + "," + deliveryTables + ",portal_work_pauses,portal_agent_mails FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + deliveryCalls + " FROM " + grantee,
		"REVOKE ALL ON portal_question_drafts,portal_question_reviews,portal_work_replies FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + questionCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_lock_work_queue_revision(bigint) FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_workspace_purge_state(text),public.portal_purge_closed_workspace(text,timestamptz,text,text,text) FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_operator_hosting_coverage(text,text,text,text,uuid) FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_record_hosting_period(text,text,text,uuid,text,text,timestamptz,timestamptz) FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer),public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz) FROM " + grantee,
		"REVOKE ALL ON FUNCTION public.portal_guard_hosting_period_operator() FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + maintenanceCalls + "," + strings.Join(maintenanceFunctions, ",") + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + workQueueCalls + "," + approvedDeliveryRecordFunction + "," + strings.Join(ownerOnlyFunctions, ",") + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + paceFundedTimeFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + workReadyReleaseFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectHandoffFunctions + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + refreshApplicationDetailsFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectHandoffReadyAtFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectQueueStatusFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + paceReviewFunctions + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + requestReviewCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + agentCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + archiveCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + deletionCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + editCalls + " FROM " + grantee,
		"REVOKE ALL ON portal_project_titles FROM " + grantee,
		"REVOKE ALL ON " + archiveTables + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + suggestionCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + automaticCalls + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + applicationAuthority + " FROM " + grantee,
		"REVOKE ALL ON portal_suggestion_events FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + paceReleaseFunctions + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + orderWorkStartFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + operatorWaitTimingFunction + "," + operatorRequestWaitMinutesFunction + "," + technicalHoldTimingFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + technicalHoldRequestMinutesFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectFeedbackFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectCodeFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectCollectionFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + projectContentInventoryFunction + "," + customerProjectContentFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + companyWorkspaceLockFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + paceFundingFunction + " FROM " + grantee,
		"REVOKE ALL ON FUNCTION " + pacePricingFunction + " FROM " + grantee,
		"GRANT USAGE ON SCHEMA public TO " + grantee,
	}
	for _, grant := range runtimeGrants {
		statements = append(statements, "GRANT "+grant+" TO "+grantee)
	}
	for _, statement := range statements {
		if _, err = tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("grant runtime privileges: %w", err)
		}
	}
	var usable bool
	if err = tx.QueryRow(ctx, `SELECT has_schema_privilege($1,'public','USAGE')`, role).Scan(&usable); err != nil || !usable {
		return errRuntimeRole
	}
	return nil
}
