package identity

import (
	"errors"
	"html/template"
	"io"
	"reflect"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
)

// agentText says what a page model's text field holds. Every text field an agent
// view can render is classified below; anything that is not safe is replaced.
type agentText uint8

const (
	// agentSafe is presentation the server writes itself: labels, states, dates,
	// amounts, opaque record IDs, standard terms and links built from them.
	agentSafe agentText = iota + 1
	// agentName is a person's or customer's name, including workspace names.
	agentName
	agentEmail
	agentPhone
	agentAddress
	// agentFreeText is text someone wrote: briefs, messages, notes, report
	// details and customer-facing offer text.
	agentFreeText
	// agentIdentifier identifies a person, or is a link that carries one.
	agentIdentifier
)

// agentPlaceholders are fixed, so a page keeps its shape and reveals nothing.
var agentPlaceholders = map[agentText]string{
	agentName:       "Redacted Name",
	agentEmail:      "redacted@example.invalid",
	agentPhone:      "+00 00 00 00 00",
	agentAddress:    "Redacted address",
	agentFreeText:   "Redacted text.",
	agentIdentifier: "redacted",
}

// agentViewModels are the page models an agent view may render. Any other model
// is refused, so a new page cannot render unclassified fields.
var agentViewModels = []reflect.Type{
	reflect.TypeFor[pageData](),
	reflect.TypeFor[contactPageData](),
	reflect.TypeFor[requestPageData](),
	reflect.TypeFor[triagePageData](),
	reflect.TypeFor[workPageData](),
	reflect.TypeFor[includedTasksPageData](),
	reflect.TypeFor[auditSearchPage](),
	reflect.TypeFor[managementPage](),
	reflect.TypeFor[cleanupPage](),
	reflect.TypeFor[customerAccountsPage](),
	reflect.TypeFor[operatorCalendarConflictPage](),
	reflect.TypeFor[operatorIssueReportsPage](),
}

// agentOpaqueTypes hold no text a template can read.
var agentOpaqueTypes = map[reflect.Type]bool{
	reflect.TypeFor[time.Time]():     true,
	reflect.TypeFor[time.Location](): true,
}

// agentViewTexts classifies every text field reachable from agentViewModels.
// TestMachineViewClassifiesEveryPageText fails when a page model gains a text
// field that is missing here, and when an entry no longer names one.
var agentViewTexts = map[reflect.Type]map[string]agentText{
	reflect.TypeFor[contactFieldError]():        {"Input": agentSafe, "EN": agentSafe, "DA": agentSafe},
	reflect.TypeFor[customeridentity.Profile](): {"Name": agentName, "Email": agentEmail},
	reflect.TypeFor[mail.Attachment]():          {"ContentType": agentSafe, "Name": agentSafe},
	reflect.TypeFor[mail.Message](): {
		"ID": agentSafe, "To": agentEmail, "Subject": agentFreeText, "Body": agentFreeText,
	},
	// Text is keyed by language; its addonText is the published catalogue copy.
	reflect.TypeFor[addonOffer](): {
		"ID": agentSafe, "Kind": agentSafe, "Offerings": agentSafe, "Text": agentSafe, "Tier": agentSafe,
	},
	reflect.TypeFor[addonText]():               {"Title": agentSafe, "Description": agentSafe},
	reflect.TypeFor[appointmentCancellation](): {"Deadline": agentSafe, "DeadlineText": agentSafe, "Reservation": agentSafe},
	reflect.TypeFor[appointmentSlotDay]():      {"Date": agentSafe, "Label": agentSafe, "Weekday": agentSafe},
	reflect.TypeFor[appointmentSlotOption]():   {"Label": agentSafe, "Start": agentSafe},
	reflect.TypeFor[appointmentHistoryItem](): {
		"Date": agentSafe, "End": agentSafe, "EndTime": agentSafe, "Service": agentSafe,
		"Start": agentSafe, "StartTime": agentSafe, "Status": agentSafe,
	},
	// The target names a workspace, a request or a customer; the actor can name a person.
	reflect.TypeFor[auditDisplayEvent](): {"Action": agentSafe, "Actor": agentName, "Outcome": agentSafe, "Target": agentFreeText},
	reflect.TypeFor[askedKindCount]():    {"Kind": agentSafe},
	reflect.TypeFor[auditSearch](): {
		"Actor": agentIdentifier, "From": agentSafe, "Outcome": agentSafe, "Query": agentFreeText, "To": agentSafe,
	},
	// Agent views refuse the search parameters, so these links carry none.
	reflect.TypeFor[auditSearchPage](): {
		"ActivityURL": agentSafe, "NameSearchMessage": agentSafe, "Newer": agentSafe, "Older": agentSafe,
	},
	reflect.TypeFor[billingEndReview](): {
		"Acknowledgment": agentSafe, "AddonID": agentSafe, "Button": agentSafe, "Effect": agentSafe,
		"Price": agentSafe, "Summary": agentSafe, "Timing": agentSafe,
	},
	reflect.TypeFor[calendarReviewEntry]():      {"Workspace": agentName},
	reflect.TypeFor[clientHostingPeriod]():      {"Scope": agentFreeText, "State": agentSafe},
	reflect.TypeFor[clientTaskNavigation]():     {"Area": agentSafe, "Current": agentSafe, "ChatBinding": agentIdentifier},
	reflect.TypeFor[announcementBanner]():       {"ID": agentSafe, "Dismiss": agentIdentifier, "Text": agentFreeText},
	reflect.TypeFor[cleanupPage]():              {"CleanupFingerprint": agentSafe},
	reflect.TypeFor[closedCustomerWorkspace]():  {"ID": agentSafe, "Name": agentName, "PurgeState": agentSafe, "ProjectToken": agentIdentifier},
	reflect.TypeFor[workspaceDeletionProject](): {"ID": agentSafe, "Name": agentFreeText, "Token": agentIdentifier, "Reason": agentSafe},
	reflect.TypeFor[billingDetails](): {
		"CVR": agentIdentifier, "City": agentFreeText, "Country": agentSafe, "Street": agentFreeText, "VATNumber": agentIdentifier, "Zip": agentFreeText,
	},
	reflect.TypeFor[contactData](): {"Company": agentName, "Email": agentEmail, "InvoiceEmail": agentEmail, "Name": agentName},
	reflect.TypeFor[contactPageData](): {
		"CheckoutContactURL": agentSafe, "CheckoutReturnURL": agentSafe,
		"CompanyLabel": agentSafe, "EmailLabel": agentSafe, "FormError": agentSafe, "NameLabel": agentSafe,
		"Pending": agentSafe, "Save": agentSafe, "VerificationHelp": agentSafe, "Verify": agentSafe, "Workspace": agentSafe,
	},
	reflect.TypeFor[customerAccountRow](): {
		"Email": agentEmail, "EmptyWorkspace": agentSafe, "Name": agentName, "Status": agentSafe, "Subject": agentIdentifier, "URL": agentIdentifier,
	},
	reflect.TypeFor[customerAccountWorkspace](): {"ID": agentSafe, "Name": agentName, "RemoveURL": agentIdentifier},
	reflect.TypeFor[customerAccountsPage](): {
		"BackURL": agentIdentifier, "DeleteURL": agentIdentifier, "Next": agentIdentifier,
		"PendingURL": agentIdentifier, "Previous": agentIdentifier, "Query": agentFreeText,
	},
	reflect.TypeFor[customerWorkspaceChoice](): {"ID": agentSafe, "Name": agentName},
	reflect.TypeFor[featureState]():            {"Pace": agentSafe},
	reflect.TypeFor[homeOfferAction]():         {"ID": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[homeRequestSummary]():      {"ID": agentSafe, "Stage": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[monthlyAmount]():           {"Month": agentSafe},
	reflect.TypeFor[hostingCoverage]():         {"Scope": agentFreeText, "State": agentSafe},
	reflect.TypeFor[hostingNoticeDecision](): {
		"Basis": agentFreeText, "DeliveryStatus": agentSafe, "Facts": agentFreeText, "Measure": agentFreeText,
		"Outcome": agentSafe, "Redress": agentFreeText, "StatementStatus": agentSafe,
		"ReporterToldOn": agentSafe, "ReporterToldNote": agentFreeText, "CustomerToldOn": agentSafe, "CustomerToldNote": agentFreeText,
		"ComplaintOn": agentSafe, "ComplaintNote": agentFreeText,
	},
	reflect.TypeFor[hostingNoticeRecipient](): {"Email": agentEmail, "Workspace": agentName, "WorkspaceID": agentSafe},
	reflect.TypeFor[hostingPeriod]():          {"ID": agentSafe, "State": agentSafe},
	reflect.TypeFor[includedTaskRow](): {
		"ID": agentSafe, "Kind": agentSafe, "Period": agentSafe, "State": agentSafe, "Task": agentFreeText,
	},
	reflect.TypeFor[includedTasksPageData](): {
		"Base": agentSafe, "Kinds": agentSafe, "Path": agentSafe, "Scope": agentFreeText, "TaskID": agentSafe,
	},
	// A reported address names the customer's site; the reason is what they wrote.
	reflect.TypeFor[issueReportRow](): {
		"Category": agentSafe, "Email": agentEmail, "Host": agentIdentifier, "ID": agentSafe, "Locale": agentSafe,
		"Location": agentFreeText, "Name": agentName, "Reason": agentFreeText, "ReceiptStatus": agentSafe,
	},
	reflect.TypeFor[managementPage](): {
		"ContactName": agentName,
		"OpenProject": agentSafe, "CloseReason": agentSafe,
		"BillingContactEmail": agentEmail, "ContactEmail": agentEmail, "InvoiceEmail": agentEmail, "Today": agentSafe, "ClosedBackURL": agentSafe, "InvitationCounts": agentSafe, "ClosedNext": agentSafe,
		"ClosedPrevious": agentSafe, "InviteName": agentName, "Origin": agentSafe, "ProjectKey": agentSafe, "Query": agentFreeText, "View": agentSafe,
	},
	reflect.TypeFor[monthlyDeliveryStage](): {"Label": agentSafe, "Typical": agentSafe},
	reflect.TypeFor[offerCorrection]():      {"Field": agentSafe},
	reflect.TypeFor[operatorInboxStatus]():  {"AskedKind": agentSafe, "Stage": agentSafe, "Workspace": agentName, "Reported": agentName},
	reflect.TypeFor[agentNeed]():            {"Request": agentSafe, "Customer": agentName, "Title": agentFreeText},
	reflect.TypeFor[agentProject](): {
		"Request": agentSafe, "Customer": agentName, "Title": agentFreeText, "Now": agentFreeText, "Next": agentFreeText,
		"Last": agentSafe, "Recent": agentFreeText, "Website": agentIdentifier,
	},
	reflect.TypeFor[agentEvent]():    {"Date": agentSafe, "Text": agentFreeText},
	reflect.TypeFor[workPause]():     {"Scope": agentSafe, "Key": agentSafe},
	reflect.TypeFor[agentQuestion](): {"Lang": agentSafe, "Ask": agentFreeText, "Reason": agentFreeText, "Advice": agentFreeText, "Outcome": agentSafe},
	reflect.TypeFor[operatorTask]():  {"Request": agentSafe, "Customer": agentName, "Reported": agentName, "Title": agentFreeText, "Reason": agentSafe, "Action": agentSafe, "Path": agentSafe},
	reflect.TypeFor[customerIntroduction](): {
		"About": agentFreeText, "CVR": agentIdentifier, "Company": agentName, "Kind": agentSafe, "Name": agentName, "Website": agentFreeText,
	},
	reflect.TypeFor[requestCustomer](): {"About": agentFreeText, "Website": agentFreeText, "CVR": agentIdentifier, "Company": agentName, "Email": agentEmail, "Name": agentName, "Summary": agentFreeText},
	reflect.TypeFor[operatorIssueReportsPage](): {
		"CustomerWorkspace": agentName, "Next": agentSafe, "NoticeLanguage": agentSafe,
		"OutcomeEmailBody": agentFreeText, "OutcomeEmailSubject": agentFreeText, "StatementApproval": agentSafe,
		"Today": agentSafe,
	},
	reflect.TypeFor[orderAddon](): {"ID": agentSafe, "Kind": agentSafe},
	reflect.TypeFor[orderCharge](): {
		"Identity": agentSafe, "InvoiceCurrency": agentFreeText, "Period": agentSafe, "Reference": agentSafe, "Reversal": agentSafe, "State": agentSafe,
	},
	// A checkout link is a live payment page for the customer.
	reflect.TypeFor[orderCheckout]():  {"Purpose": agentSafe, "State": agentSafe, "URL": agentIdentifier, "MonthlyPeriod": agentSafe},
	reflect.TypeFor[orderEnd]():       {"Source": agentSafe},
	reflect.TypeFor[orderMailState](): {"Kind": agentSafe, "Period": agentSafe},
	reflect.TypeFor[orderPaceChange](): {
		"Addon": agentSafe, "ID": agentSafe, "Issuer": agentIdentifier, "ReviewHash": agentSafe, "Subject": agentIdentifier,
	},
	// The published terms and company phone, the same for every customer, except
	// that the processing agreement carries the project's own processing schedule.
	reflect.TypeFor[orderTermsCopy](): {
		"Danish": agentSafe, "Phone": agentSafe, "Primary": agentSafe, "ProcessingAgreement": agentFreeText,
		"ProcessingTitle": agentSafe,
	},
	reflect.TypeFor[paceChangeReview](): {"Previous": agentSafe, "TermsHash": agentSafe},
	// Both notes are the portal's own sentences about a published plan and its months.
	reflect.TypeFor[paceNotice]():        {"AfterWithdrawal": agentSafe, "ReceiptNote": agentSafe},
	reflect.TypeFor[paceProjectOption](): {"Order": agentSafe, "Request": agentSafe, "Product": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[paceReview]():        {"Key": agentSafe, "Kind": agentSafe, "Reason": agentFreeText},
	reflect.TypeFor[workStop]():          {"Task": agentSafe, "Key": agentSafe, "Reason": agentFreeText, "Explanation": agentFreeText},
	reflect.TypeFor[inboxStop]():         {"Request": agentSafe, "Title": agentFreeText, "Reason": agentFreeText},
	reflect.TypeFor[customerWorkReply](): {"Reply": agentFreeText},
	reflect.TypeFor[paceRelease]():       {"Key": agentSafe},
	reflect.TypeFor[paceUsageSummary](): {
		"FundedTime": agentSafe, "Month": agentSafe, "Paid": agentSafe, "PerHour": agentSafe, "Worked": agentSafe,
	},
	// Client is the workspace's display name, which can be a customer's name.
	// InviteWorkspace is a workspace ID; the rest is layout and copy.
	// Map fields elsewhere are keyed by record IDs or languages.
	reflect.TypeFor[pageData](): {
		"Action": agentSafe, "AppointmentDate": agentSafe, "AppointmentFirstDate": agentSafe,
		"AppointmentLastDate": agentSafe, "AppointmentNextDay": agentSafe, "AppointmentPreviousDay": agentSafe,
		"AppointmentRetryURL": agentSafe, "Back": agentSafe, "Boundary": agentSafe, "BrokerURL": agentSafe, "SignInRequest": agentSafe,
		"CSRF": agentSafe, "Client": agentName, "Dark": agentSafe, "Error": agentSafe, "IdentityHost": agentSafe,
		"InboxReturnURL": agentSafe, "Intro": agentSafe, "InviteWorkspace": agentSafe, "Kind": agentSafe,
		"Lang": agentSafe, "LanguageURL": agentSafe, "Light": agentSafe, "Logout": agentSafe, "Operator": agentSafe,
		"RequestID": agentSafe, "RetryURL": agentSafe, "System": agentSafe, "Theme": agentSafe, "Title": agentFreeText, "Unavailable": agentSafe, "UnsentTexts": agentFreeText,
	},
	reflect.TypeFor[mailAttention]():       {"Kind": agentSafe, "Request": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[deliveryView]():        {"Request": agentSafe, "Title": agentFreeText, "Class": agentSafe, "State": agentSafe, "Reason": agentSafe, "Summary": agentFreeText, "URL": agentIdentifier, "Details": agentFreeText},
	reflect.TypeFor[questionView]():        {"Request": agentSafe, "Title": agentFreeText, "Lang": agentSafe, "State": agentSafe, "Reason": agentSafe, "Question": agentFreeText, "Answer": agentFreeText},
	reflect.TypeFor[suggestionPanel]():     {"SourceRepository": agentIdentifier, "SourcePace": agentFreeText},
	reflect.TypeFor[suggestionView]():      {"State": agentSafe, "Reason": agentFreeText, "URL": agentIdentifier},
	reflect.TypeFor[suggestionPreview]():   {"Idea": agentIdentifier, "Head": agentIdentifier, "Reference": agentIdentifier, "URL": agentIdentifier, "Fingerprint": agentIdentifier, "Sources": agentFreeText, "ScopeSHA256": agentIdentifier},
	reflect.TypeFor[suggestionCopy]():      {"What": agentFreeText, "Why": agentFreeText, "Before": agentFreeText, "After": agentFreeText},
	reflect.TypeFor[codeAttention]():       {"Kind": agentSafe, "Request": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[applicationMistake]():  {"Problem": agentSafe, "Repository": agentIdentifier},
	reflect.TypeFor[unlistedApplication](): {"Request": agentSafe, "Title": agentFreeText},
	reflect.TypeFor[returnedEmail]():       {"Kind": agentSafe, "Name": agentName, "Workspace": agentSafe},
	reflect.TypeFor[paymentAttention](): {
		"Collection": agentSafe, "Currency": agentSafe, "Kind": agentSafe, "Period": agentSafe, "Reference": agentIdentifier, "RefundFailure": agentSafe, "Request": agentSafe, "Title": agentFreeText,
	},
	reflect.TypeFor[pendingCustomerDeletion](): {"Subject": agentIdentifier},
	reflect.TypeFor[pendingInvitation](): {
		"Notice": agentSafe, "Role": agentSafe, "Subject": agentIdentifier, "Workspace": agentSafe,
	},
	reflect.TypeFor[processingSchedule]():      {"Danish": agentFreeText, "English": agentFreeText},
	reflect.TypeFor[projectCodeHandoff]():      {"State": agentSafe},
	reflect.TypeFor[projectFeedback]():         {"Answer": agentSafe, "Details": agentFreeText},
	reflect.TypeFor[projectHandoff]():          {"Outcome": agentSafe},
	reflect.TypeFor[projectHandoffCandidate](): {"Key": agentSafe, "Reference": agentIdentifier},
	reflect.TypeFor[projectOrder]():            {"Acceptance": agentSafe, "Collection": agentSafe, "FirstPaidCardMonth": agentSafe, "ID": agentSafe},
	reflect.TypeFor[newsSite]():                {"Address": agentIdentifier, "Languages": agentSafe, "Website": agentIdentifier},
	reflect.TypeFor[hostedWebsite]():           {"Address": agentIdentifier, "Request": agentSafe, "Result": agentSafe},
	reflect.TypeFor[projectProgressPage]():     {"CloseoutNote": agentFreeText, "ContentStatus": agentSafe, "Key": agentSafe, "Mail": agentSafe, "Repository": agentIdentifier, "Status": agentSafe},
	reflect.TypeFor[projectProgressUpdate]():   {"Link": agentIdentifier, "Note": agentFreeText, "Stage": agentSafe},
	reflect.TypeFor[proposalVisibility]():      {"Mail": agentSafe},
	reflect.TypeFor[projectProposal](): {
		"AgentDraftID": agentSafe, "CataloguePriceKey": agentSafe, "ContentSHA256": agentSafe, "Currency": agentSafe,
		"Deliverables": agentFreeText, "Key": agentSafe, "MonthlyTerms": agentFreeText, "OneTimeTerms": agentFreeText,
		"Scope": agentFreeText,
	},
	reflect.TypeFor[projectRequest](): {
		"Brief": agentFreeText, "ID": agentSafe, "Key": agentSafe, "Product": agentSafe, "ProjectOrder": agentSafe,
		"ProjectTitle": agentFreeText, "Title": agentFreeText,
	},
	reflect.TypeFor[domainConnection]():     {"Domain": agentIdentifier, "Host": agentIdentifier, "WWW": agentIdentifier, "IPv4": agentIdentifier, "IPv6": agentIdentifier, "Name": agentIdentifier},
	reflect.TypeFor[domainStates]():         {"State": agentSafe, "WWWState": agentSafe},
	reflect.TypeFor[hostedDomain]():         {"Domain": agentIdentifier},
	reflect.TypeFor[proposalAcceptance]():   {"ID": agentSafe},
	reflect.TypeFor[proposalDeclineCount](): {"Reason": agentFreeText},
	reflect.TypeFor[proposalReview]():       {"Hash": agentSafe, "Key": agentSafe},
	reflect.TypeFor[proposalServiceTerms](): {
		"AppointmentTermsDA": agentFreeText, "AppointmentTermsEN": agentFreeText,
		"AppointmentTermsSHA256": agentSafe, "Kind": agentSafe,
	},
	reflect.TypeFor[proposalUpdateTerms](): {"Kind": agentSafe, "Scope": agentFreeText},
	reflect.TypeFor[requestCancellation](): {"Key": agentSafe, "Notice": agentSafe},
	reflect.TypeFor[requestInputErrors]():  {"Brief": agentSafe, "Title": agentSafe},
	reflect.TypeFor[requestPageData](): {
		"CardHold": agentSafe, "PaymentReturned": agentSafe, "ContactEditURL": agentSafe, "FormError": agentSafe, "HistoryNewer": agentSafe, "HistoryOlder": agentSafe, "RecordedStages": agentSafe, "OrderAcceptance": agentSafe,
		"OfferVAT": agentSafe, "OrderTermsHash": agentSafe, "PaceAgreementID": agentSafe, "View": agentSafe, "WithdrawalName": agentName,
	},
	reflect.TypeFor[requestPreferences]():        {"Addons": agentSafe, "Hosting": agentSafe, "Pace": agentSafe},
	reflect.TypeFor[staleWorkspaceInvitations](): {"Name": agentName, "Workspace": agentSafe},
	reflect.TypeFor[triageCursor]():              {"ID": agentSafe},
	reflect.TypeFor[takeoverChoice]():            {"ID": agentSafe, "Name": agentSafe, "Fits": agentSafe},
	reflect.TypeFor[triageListQuery]():           {"Cursor": agentSafe, "DeleteProjects": agentSafe, "OfferFilter": agentSafe, "Search": agentFreeText},
	reflect.TypeFor[euCountryName]():             {"Code": agentSafe, "Danish": agentSafe, "English": agentSafe},
	reflect.TypeFor[saleVAT](): {
		"Country": agentSafe, "Name": agentName, "Number": agentIdentifier, "Reference": agentIdentifier, "Treatment": agentSafe,
	},
	reflect.TypeFor[projectDone]():   {"Action": agentSafe},
	reflect.TypeFor[projectAction](): {"ID": agentSafe, "Name": agentFreeText, "Result": agentSafe, "Mail": agentSafe},
	reflect.TypeFor[triagePageData](): {
		"DeclineReasons": agentFreeText,
		"LastHostingDay": agentSafe, "Fingerprint": agentIdentifier,
		"CustomerCountry": agentSafe, "HostingPeriodID": agentSafe, "Next": agentSafe, "PaceFunding": agentSafe,
		"ProposalKey": agentSafe, "QuestionKey": agentSafe, "SharingKey": agentSafe, "TakeoverSize": agentSafe,
	},
	reflect.TypeFor[workApprovalInput](): {"Acceptance": agentSafe, "EvidenceHash": agentSafe, "Key": agentSafe, "Order": agentSafe},
	reflect.TypeFor[workApprovalReceipt](): {
		"Acceptance": agentSafe, "Client": agentSafe, "ClientIncarnation": agentSafe, "ClientIssuer": agentSafe,
		"ClientSubject": agentIdentifier, "EvidenceHash": agentSafe, "Hash": agentSafe, "ID": agentSafe, "Key": agentSafe,
		"OperatorClient": agentSafe, "OperatorIncarnation": agentSafe, "OperatorIssuer": agentSafe,
		"OperatorSubject": agentIdentifier, "Order": agentSafe, "Period": agentSafe, "Request": agentSafe,
	},
	reflect.TypeFor[workEvidence]():    {"Acceptance": agentSafe, "Client": agentSafe, "Hash": agentSafe, "Request": agentSafe},
	reflect.TypeFor[workFunding]():     {"InternalWorkspace": agentSafe, "Period": agentSafe, "Reference": agentSafe},
	reflect.TypeFor[workHistoryItem](): {"Acceptance": agentSafe, "ID": agentSafe, "Period": agentSafe, "Terminal": agentSafe},
	reflect.TypeFor[workMember](): {
		"Client": agentSafe, "Incarnation": agentSafe, "Issuer": agentSafe, "Role": agentSafe, "Subject": agentIdentifier,
	},
	reflect.TypeFor[workOrder]():      {"Collection": agentSafe, "ID": agentSafe},
	reflect.TypeFor[workPageData]():   {"Base": agentSafe, "Next": agentSafe, "Path": agentSafe, "RevocationKey": agentSafe},
	reflect.TypeFor[workPointer]():    {"ID": agentSafe},
	reflect.TypeFor[workReviewData](): {"OperatorClient": agentSafe, "Request": agentSafe, "State": agentSafe},
	reflect.TypeFor[workspaceMember](): {
		"AccountURL": agentIdentifier, "Role": agentSafe, "Subject": agentIdentifier,
	},
	reflect.TypeFor[workspaceView](): {"ID": agentSafe, "Name": agentName},
}

// agentHidden says why an unexported text field cannot reach an agent. The
// redactor cannot rewrite unexported fields, so every one that holds text is
// listed here and any other refuses the page.
type agentHidden uint8

const (
	// agentUnread holds record references or copies that no exported method or
	// template reads; the page renders their classified exported form instead.
	agentUnread agentHidden = iota + 1
	// agentAbsent is filled only by a submitted form. Agent views are read-only,
	// so the redactor refuses a page where it is set.
	agentAbsent
)

var agentViewUnexported = map[reflect.Type]map[string]agentHidden{
	reflect.TypeFor[projectOrder]():      {"appointment": agentUnread, "processing": agentUnread},
	reflect.TypeFor[projectRequest]():    {"introduction": agentAbsent, "lang": agentUnread},
	reflect.TypeFor[offerCorrection]():   {"form": agentAbsent, "draft": agentAbsent, "filters": agentAbsent},
	reflect.TypeFor[workApprovalInput](): {"delivery": agentAbsent},
}

var errAgentRedaction = errors.New("agent view cannot redact this page model")

// agentPageTemplates renders a redacted copy of every page model. The original
// model is never changed: slices, maps and pointers are copied before redaction.
type agentPageTemplates struct{ page *template.Template }

func (t agentPageTemplates) ExecuteTemplate(w io.Writer, name string, data any) error {
	redacted, err := redactAgentModel(data)
	if err != nil {
		return err
	}
	return t.page.ExecuteTemplate(w, name, redacted)
}

func redactAgentModel(data any) (any, error) {
	model := reflect.ValueOf(data)
	if !model.IsValid() {
		return nil, errAgentRedaction
	}
	root := model.Type()
	if root.Kind() == reflect.Pointer {
		root = root.Elem()
	}
	known := false
	for _, listed := range agentViewModels {
		known = known || listed == root
	}
	if !known {
		return nil, errAgentRedaction
	}
	copied := reflect.New(model.Type()).Elem()
	copied.Set(model)
	if err := redactAgentValue(copied, 0); err != nil {
		return nil, err
	}
	return copied.Interface(), nil
}

// redactAgentValue replaces text inside v, which is a private copy. class is the
// classification of the field v belongs to; zero means it has none, which a text
// value treats as free text.
func redactAgentValue(v reflect.Value, class agentText) error {
	switch v.Kind() {
	case reflect.String:
		if class == agentSafe || v.Len() == 0 {
			return nil
		}
		if !v.CanSet() {
			return errAgentRedaction
		}
		placeholder, ok := agentPlaceholders[class]
		if !ok {
			placeholder = agentPlaceholders[agentFreeText]
		}
		v.SetString(placeholder)
	case reflect.Pointer:
		if v.IsNil() || agentOpaqueTypes[v.Type().Elem()] {
			return nil
		}
		if !v.CanSet() {
			return errAgentRedaction
		}
		fresh := reflect.New(v.Type().Elem())
		fresh.Elem().Set(v.Elem())
		if err := redactAgentValue(fresh.Elem(), class); err != nil {
			return err
		}
		v.Set(fresh)
	case reflect.Interface:
		if v.IsNil() {
			return nil
		}
		if !v.CanSet() {
			return errAgentRedaction
		}
		fresh := reflect.New(v.Elem().Type()).Elem()
		fresh.Set(v.Elem())
		if err := redactAgentValue(fresh, class); err != nil {
			return err
		}
		v.Set(fresh)
	case reflect.Slice:
		if v.IsNil() {
			return nil
		}
		if !v.CanSet() {
			return errAgentRedaction
		}
		fresh := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(fresh, v)
		for i := range fresh.Len() {
			if err := redactAgentValue(fresh.Index(i), class); err != nil {
				return err
			}
		}
		v.Set(fresh)
	case reflect.Array:
		for i := range v.Len() {
			if err := redactAgentValue(v.Index(i), class); err != nil {
				return err
			}
		}
	case reflect.Map:
		if v.IsNil() {
			return nil
		}
		if !v.CanSet() {
			return errAgentRedaction
		}
		fresh := reflect.MakeMapWithSize(v.Type(), v.Len())
		for entry := v.MapRange(); entry.Next(); {
			key := reflect.New(v.Type().Key()).Elem()
			key.Set(entry.Key())
			value := reflect.New(v.Type().Elem()).Elem()
			value.Set(entry.Value())
			if err := redactAgentValue(key, class); err != nil {
				return err
			}
			if err := redactAgentValue(value, class); err != nil {
				return err
			}
			fresh.SetMapIndex(key, value)
		}
		v.Set(fresh)
	case reflect.Struct:
		if agentOpaqueTypes[v.Type()] {
			return nil
		}
		fields := agentViewTexts[v.Type()]
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if !field.IsExported() && !field.Anonymous {
				// A template reaches it only through a method; refuse rather than show it.
				if !agentHasText(field.Type, map[reflect.Type]bool{}) {
					continue
				}
				switch agentViewUnexported[v.Type()][field.Name] {
				case agentUnread:
					continue
				case agentAbsent:
					if v.Field(i).IsZero() {
						continue
					}
				}
				return errAgentRedaction
			}
			if err := redactAgentValue(v.Field(i), fields[field.Name]); err != nil {
				return err
			}
		}
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		// Numbers and switches hold no text.
	default:
		// Functions, channels, unsafe pointers and anything else this walk does
		// not know refuse the page rather than pass through unexamined.
		return errAgentRedaction
	}
	return nil
}

// agentHasText reports whether a value of type t can hold text.
func agentHasText(t reflect.Type, seen map[reflect.Type]bool) bool {
	if agentOpaqueTypes[t] || seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.String, reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return agentHasText(t.Elem(), seen)
	case reflect.Map:
		return agentHasText(t.Key(), seen) || agentHasText(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if agentHasText(t.Field(i).Type, seen) {
				return true
			}
		}
	}
	return false
}
