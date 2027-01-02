package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const triagePageSize = 20
const deliveryReviewFilter = "delivery-review"
const missingDeliveryFilter = "missing-delivery-window"
const newCustomerFilter = "new-customer"

var errTriageStorage = errors.New("request inbox unavailable")
var errInboxFilterUnavailable = errors.New("request inbox filter unavailable")

type triageCursor struct {
	Submitted time.Time
	ID        string
}

type triageListQuery struct {
	Search      string
	OfferFilter string
	Cursor      string
	ClosedOnly  bool
	EditProject bool
	// DeleteProjects are the projects whose deletion the page asks about.
	DeleteProjects []string
}

func (b *browser) submittedInboxQuery(w http.ResponseWriter, r *http.Request) (triageListQuery, bool) {
	filter := triageListQuery{
		Search:      r.PostForm.Get("inbox_search"),
		OfferFilter: r.PostForm.Get("inbox_offer"),
		Cursor:      r.PostForm.Get("inbox_cursor"),
	}
	if _, valid := filter.validate(); !valid {
		b.render(w, r, http.StatusBadRequest, "triage-invalid", "", "")
		return triageListQuery{}, false
	}
	return filter, true
}

func (q triageListQuery) validate() (triageCursor, bool) {
	if !validTriageSearch(q.Search) {
		return triageCursor{}, false
	}
	switch q.OfferFilter {
	case "", "needs-offer", "waiting", missingDeliveryFilter, deliveryReviewFilter, newCustomerFilter, feedbackFilter:
	default:
		return triageCursor{}, false
	}
	if q.Cursor == "" {
		return triageCursor{}, true
	}
	return parseTriageCursor(q.Cursor)
}

func (s *Foundation) triageReady(ctx context.Context) bool {
	if !s.requestsReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-triage", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) triageOperator(ctx context.Context, p Principal) error {
	if !s.triageReady(ctx) {
		return ErrDenied
	}
	_, err := s.triageMembership(ctx, p)
	return err
}

func (s *Foundation) triageMembership(ctx context.Context, p Principal) (string, error) {
	workspace, role, err := s.membership(ctx, p)
	if err != nil {
		if errors.Is(err, ErrDenied) {
			return "", ErrDenied
		}
		return "", errTriageStorage
	}
	if role != "operator" {
		return "", ErrDenied
	}
	return workspace, nil
}

// Cursors choose a bounded position only; they carry no identity or authority.
func parseTriageCursor(raw string) (triageCursor, bool) {
	if raw == "" || len(raw) > 160 {
		return triageCursor{}, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return triageCursor{}, false
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 3 || parts[0] != "1" || !opaqueRequestID.MatchString(parts[2]) {
		return triageCursor{}, false
	}
	stamp, err := time.Parse(time.RFC3339Nano, parts[1])
	if err != nil || stamp.Year() < 1970 || stamp.Nanosecond()%1000 != 0 || stamp.UTC().Format(time.RFC3339Nano) != parts[1] {
		return triageCursor{}, false
	}
	return triageCursor{stamp, parts[2]}, true
}

func encodeTriageCursor(d projectRequest) string {
	return base64.RawURLEncoding.EncodeToString([]byte("1|" + d.Submitted.UTC().Format(time.RFC3339Nano) + "|" + d.ID))
}

type operatorInboxStatus struct {
	OperatorRevision bool
	TitleVersion     int
	OfferEvent       int
	Accepted         bool
	Archived         bool
	Workspace        string
	Reported         string // Contact name and company provided by the customer.
	Stage            requestStage
	Draft            bool
	SharingOpen      bool
	DecisionsOpen    bool
	ReviewDelivery   bool
	Internal         bool // the company's own workspace
	NeedsSchedule    bool // the shared hosting offer cannot be ordered yet
	NewCustomer      bool // opened the workspace without an invitation and has no order yet
	NeedsAnswer      bool // had a problem or a question after the delivery
	// Something we don't build yet, as the operator marked it.
	AskedKind askedKind
}

// Closing a request for work on an order does not close its hosting.
// Only archiving the project removes the whole order from daily use.
func (d projectRequest) InboxClosed() bool {
	return d.Inbox.Archived || d.Closed != nil && !d.Ordered
}

func (d projectRequest) CanSelectClosed() bool {
	return d.ProjectOrder == "" && d.InboxClosed()
}

func (d projectRequest) CanSelectProject() bool {
	return d.ProjectOrder == "" && !d.InboxClosed()
}

// Linked requests follow their own project, not the order funding its Pace. Closing tidies the
// lists and stops reminders about sales and dates. What a customer sends afterwards is new, and
// outages, money and emails that fail are shown however the project is listed.
const projectArchived = `EXISTS (SELECT 1 FROM public.portal_project_archives archived
 WHERE archived.client_id=q.client_id AND (q.project_order_id IS NULL OR q.submitted_at<=archived.closed_at)
 AND archived.request_id=coalesce((
  SELECT parent.request_id FROM portal_orders parent
  WHERE (parent.id,parent.client_id)=(q.project_order_id,q.client_id)),q.id))`

func (s operatorInboxStatus) Label(lang string) string {
	var en, da string
	switch {
	case s.NeedsSchedule:
		en, da = "Update the offer", "Opdater tilbuddet"
	case s.Draft && (s.Stage == "request-received" || s.Stage == "proposal-withdrawn" || s.Stage == "proposal-declined"):
		en, da = "Draft offer", "Udkast til tilbud"
	case s.Stage == "request-received" && s.SharingOpen:
		en, da = "Needs an offer", "Mangler tilbud"
	case s.Stage == "proposal-ready" && s.DecisionsOpen:
		en, da = "Waiting for customer", "Afventer kunden"
	case s.Stage == "proposal-ready":
		en, da = "Offer shared", "Tilbud sendt"
	case s.Stage == "proposal-accepted":
		en, da = "Offer accepted", "Tilbud accepteret"
	case s.Stage == "request-cancelled":
		en, da = "Cancelled by the customer", "Annulleret af kunden"
	default:
		return s.Stage.Label(lang)
	}
	if lang == "da" {
		return da
	}
	return en
}

const operatorInboxDraft = `EXISTS(SELECT 1 FROM portal_proposals p
 WHERE (p.request_id,p.client_id)=(q.id,q.client_id)
 AND p.request_revision=COALESCE(r.revision,0)
 AND p.version>COALESCE(v.proposal_version,0))`

// operatorInboxNeedsSchedule is MissingProcessingSchedule for the shared version.
const operatorInboxNeedsSchedule = `(inbox.stage IN ('proposal-ready','proposal-accepted') AND q.client_id<>$13
 AND EXISTS(SELECT 1 FROM portal_proposals p
  WHERE (p.request_id,p.client_id,p.version)=(q.id,q.client_id,v.proposal_version)
  AND p.monthly_minor>0 AND p.service_kind IS DISTINCT FROM 'appointment' AND p.processing_schedule_en IS NULL))`

// Every data query independently requires the current operator role. The final
// membership/flag read rejects revocation, expiry or gate changes during a read.
func (s *Foundation) readTriage(ctx context.Context, p Principal, id string, cursor triageCursor, filter triageListQuery) ([]projectRequest, error) {
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	if id != "" && !opaqueRequestID.MatchString(id) {
		return nil, pgx.ErrNoRows
	}
	limit := triagePageSize + 1
	if id != "" {
		limit = 1
	}
	// A paused sharing gate also hides draft classification. Distinguishing
	// private work from a shared version requires both offer records.
	sharing := id == "" && s.sharingReady(ctx)
	acceptance := sharing && s.acceptanceReady(ctx)
	progress := acceptance && s.inboxDeliveryReviewReady(ctx)
	reported := s.canAnswerWork(p) && s.workPauseReady(ctx)
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestCurrentProduct+`,`+requestDisplayTitle+`,
 CASE WHEN $3='' THEN '' ELSE `+requestDisplayBrief+` END,
 q.submitted_at,c.closed_at,c.client_subject IS NOT NULL,o.id IS NOT NULL,`+requestProjectColumns+`,
 r.operator_incarnation IS NOT NULL,
 CASE WHEN $15 THEN coalesce((SELECT max(t.version) FROM public.portal_project_titles t WHERE t.request_id=q.id),0) ELSE 0 END,
 CASE WHEN $15 THEN coalesce((SELECT max(x.event) FROM portal_proposal_visibility x WHERE x.request_id=q.id),0) ELSE 0 END,
 $15 AND (o.id IS NOT NULL OR EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE a.request_id=q.id)),
 inbox.workspace,inbox.stage,inbox.draft,q.client_id=$13,`+operatorInboxNeedsSchedule+`,`+newCustomer("q.client_id")+`,inbox.needs_answer,
 COALESCE((SELECT k.kind FROM portal_asked_kinds k WHERE (k.id,k.client_id)=(q.id,q.client_id)),''),COALESCE(q.language,''),
 concat_ws(' · ',nullif(contact.name,''),nullif(contact.company,'')),inbox.archived
 FROM portal_requests q`+requestLatestRevision+requestApplicationDetails+requestStageJoins("true", "$9", s.deliveryReady(ctx))+`
 LEFT JOIN portal_contacts contact ON $8 AND contact.client_id=q.client_id
 LEFT JOIN portal_workspace_settings wsp ON wsp.workspace_id=q.client_id
 LEFT JOIN portal_workspaces company ON $3='' AND company.id=q.client_id AND company.id=$13
 CROSS JOIN LATERAL (
  SELECT COALESCE(wsp.display_name,company.id,''),
   CASE WHEN $3='' THEN `+requestStageCase("$10", progress)+` ELSE '' END,
   CASE WHEN $9 THEN `+operatorInboxDraft+` ELSE false END,`+projectArchived+`,`+openProjectFeedback+`
 ) inbox(workspace,stage,draft,archived,needs_answer)
 CROSS JOIN LATERAL (
  SELECT CASE WHEN $16 AND ($12='delivery-review' OR inbox.archived) AND o.id IS NOT NULL
   AND c.request_id IS NULL AND q.project_order_id IS NULL THEN
   EXISTS (SELECT 1 FROM public.portal_project_handoff_candidate(q.id,q.client_id,$1,$2,NULLIF($7,'')::uuid))
  ELSE false END
 ) handoff(pending)
 WHERE EXISTS(SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator'
  AND NOT m.revoked AND ($7='' OR m.incarnation::text=$7))
 AND ($3='' OR q.id=$3) AND ($3<>'' OR NOT `+suggestionFeature+`)
 AND ($4='' OR (q.submitted_at,q.id COLLATE "C") > ($5::timestamptz,$4 COLLATE "C"))
 AND ($3<>'' OR $11<>'' OR (inbox.archived OR c.request_id IS NOT NULL AND o.id IS NULL)=$14
   OR NOT $14 AND (inbox.needs_answer OR handoff.pending))
 AND ($3<>'' OR $11='' OR strpos(lower(`+requestDisplayTitle+`),lower($11))>0 OR strpos(lower(inbox.workspace),lower($11))>0)
 AND ($3<>'' OR $12='' OR
  ($12='needs-offer' AND $9 AND inbox.stage IN ('request-received','proposal-declined','proposal-withdrawn')) OR
  ($12='waiting' AND $10 AND inbox.stage='proposal-ready') OR
  ($12='new-customer' AND `+newCustomer("q.client_id")+`) OR
  ($12='feedback' AND inbox.needs_answer) OR
  ($12='missing-delivery-window' AND $10 AND inbox.stage IN ('proposal-ready','proposal-accepted')
   AND EXISTS(SELECT 1 FROM portal_proposals p
    WHERE (p.request_id,p.client_id,p.version)=(q.id,q.client_id,v.proposal_version)
    AND p.request_revision=COALESCE(r.revision,0)
    AND p.service_kind IS DISTINCT FROM 'appointment' AND p.delivery_days IS NULL
    AND (p.one_time_minor>0 OR p.monthly_minor>0) AND NOT `+alreadyRunsOffer+`)) OR
  ($12='delivery-review' AND handoff.pending))
 ORDER BY q.submitted_at,q.id COLLATE "C" LIMIT $6`, p.issuer, p.subject, id, cursor.ID, cursor.Submitted, limit,
		p.membershipIncarnation, reported, sharing, acceptance, filter.Search, filter.OfferFilter, operatorWorkspace, filter.ClosedOnly, filter.EditProject, progress)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	result, err := scanProjectRequests(rows, true)
	if err != nil {
		return nil, errTriageStorage
	}
	accessChanged := sharing && !s.sharingReady(ctx) || acceptance && !s.acceptanceReady(ctx) || progress && !s.inboxDeliveryReviewReady(ctx)
	if err = s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	// The query hides offers when decisions are paused. That cannot prove
	// every offer has a delivery window. Discard rows if access changed too.
	if id == "" && filter.OfferFilter == missingDeliveryFilter && (!acceptance || accessChanged) {
		return nil, errInboxFilterUnavailable
	}
	if accessChanged || reported && (!s.canAnswerWork(p) || !s.workPauseReady(ctx)) {
		return nil, ErrDenied
	}
	for i := range result {
		result[i].Inbox.SharingOpen = sharing
		result[i].Inbox.DecisionsOpen = acceptance
	}
	return result, nil
}

func (b *browser) triageList(w http.ResponseWriter, r *http.Request) {
	b.showTriage(w, r, "", nil)
}

func (b *browser) triageDetail(w http.ResponseWriter, r *http.Request) {
	b.showTriage(w, r, r.PathValue("id"), nil)
}

func (b *browser) showTriage(w http.ResponseWriter, r *http.Request, id string, correction *offerCorrection) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current || !b.foundation.triageReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	r = r.WithContext(ctx)
	p := snapshot.original.principal
	workspace, err := b.foundation.triageMembership(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	filter := triageListQuery{Search: q.Get("q"), OfferFilter: q.Get("offer"), Cursor: q.Get("cursor"), ClosedOnly: q.Get("state") == "closed"}
	cursor, valid := filter.validate()
	if err != nil || !valid || len(q["q"]) > 1 || len(q["offer"]) > 1 ||
		q.Has("state") && (len(q["state"]) != 1 || !filter.ClosedOnly) ||
		(q.Has("cursor") && (len(q["cursor"]) != 1 || filter.Cursor == "")) {
		b.render(w, r, 400, "triage-invalid", "", "")
		return
	}
	if !b.agentView && p.viewer == nil && (id != "" || filter.ClosedOnly || filter.Search != "") && len(q["delete"]) <= triagePageSize {
		filter.DeleteProjects = slices.DeleteFunc(slices.Clone(q["delete"]), func(item string) bool { return !opaqueRequestID.MatchString(item) })
	}
	if id != "" {
		// On a detail route the cursor is only the position to return to.
		cursor = triageCursor{}
		// Read the edit versions with the displayed fields in one snapshot.
		// A later proposal must not change the ordinary request record.
		filter.EditProject = !b.agentView && p.viewer == nil && q.Get("edit") == "project"
	}
	if correction != nil {
		filter = correction.filters
	}
	// Optional display evaluations may wait even when they return false/error.
	// Complete them before private reads retain their own current-access checks.
	proposalsEnabled := id != "" && b.foundation.proposalsReady(r.Context())
	sharingEnabled := proposalsEnabled && b.foundation.sharingReady(r.Context())
	deliveryWindowRequired, deliveryShareReady := false, false
	if sharingEnabled {
		enabled, settingErr := b.foundation.deliveryWindowSetting(r.Context())
		deliveryWindowRequired = enabled || settingErr != nil
		deliveryShareReady = settingErr == nil && enabled
	}
	updatesEnabled := false
	if proposalsEnabled {
		updatesEnabled, _ = b.foundation.updateTermsSetting(r.Context())
	}
	acceptanceEnabled := sharingEnabled && b.foundation.acceptanceReady(r.Context())
	billingEnabled := acceptanceEnabled && b.foundation.portalOrdersReady(r.Context())
	// The request list has no offer gates of its own.
	paymentsEnabled := billingEnabled || id == "" && !filter.ClosedOnly && b.foundation.portalOrdersReady(r.Context())
	signUpOpen := id == "" && b.foundation.signUpReady(r.Context())
	workEnabled := id != "" && b.foundation.workApprovalGate(r.Context())
	includedEnabled := id != "" && b.foundation.includedTasksReady(r.Context())
	hostingEnabled := id != "" && b.foundation.hostingCoverageReady(r.Context())
	takeoverEnabled := proposalsEnabled && b.foundation.hostingIntakeReady(r.Context())
	filter.Search = strings.TrimSpace(filter.Search)
	unfiltered := !filter.ClosedOnly && filter.Search == "" && filter.OfferFilter == ""
	inboxDeclineFeedback := id == "" && unfiltered && filter.Cursor == ""
	declineFeedbackEnabled := !b.agentView && p.viewer == nil &&
		(acceptanceEnabled || inboxDeclineFeedback && b.foundation.acceptanceReady(ctx)) &&
		b.foundation.proposalDeclineFeedbackReady(ctx)
	filterDeliveryReview := id == "" && filter.OfferFilter == deliveryReviewFilter
	var rows []projectRequest
	if filterDeliveryReview {
		rows, err = b.readInboxDeliveryReviews(r, cursor, filter)
	} else {
		rows, err = b.foundation.readTriage(r.Context(), p, id, cursor, filter)
	}
	filterUnavailable := errors.Is(err, errInboxFilterUnavailable)
	if missingProjectRequest(id, rows, err) {
		http.NotFound(w, r)
		return
	}
	if err != nil && !filterUnavailable {
		b.triageError(w, r, err)
		return
	}
	// A paused handoff review does not by itself suspend payment follow-up.
	var payments []paymentAttention
	if paymentsEnabled && (!filterUnavailable || filterDeliveryReview) {
		payments, err = b.foundation.readPaymentAttention(r.Context(), p, id)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		checkWindows := id == "" && filter.OfferFilter == missingDeliveryFilter
		if checkWindows || filterUnavailable {
			if !b.foundation.portalOrdersReady(r.Context()) {
				payments = nil
			}
			// Sharing or acceptance can close during the payment read. Discard
			// the entire result before building request links and pagination.
			if checkWindows && !b.foundation.acceptanceReady(r.Context()) {
				rows, payments, filterUnavailable = nil, nil, true
			}
			if err := b.foundation.triageOperator(r.Context(), p); err != nil {
				b.triageError(w, r, err)
				return
			}
		}
	}
	page := b.triagePage(r, rows, id, filter)
	if !b.agentView {
		page.ProjectDone, page.NameDiffers = readProjectDone(q), q.Get("name") == "different"
	}
	page.SignUpOpen = signUpOpen
	page.FilterUnavailable = filterUnavailable
	page.Payments = payments
	// Emails about earlier orders are still retried when ordering is off, so the operator
	// sees them then too. One order page shows its own emails.
	if id == "" {
		page.ProjectList = !b.agentView && p.viewer == nil
		page.SelectClosed = page.ProjectList && filter.ClosedOnly && filter.Search == "" && slices.ContainsFunc(page.Requests, projectRequest.CanSelectClosed)
		page.SelectProjects = page.ProjectList && slices.ContainsFunc(page.Requests, projectRequest.CanSelectProject)
		if len(filter.DeleteProjects) > 0 {
			items, fingerprint, err := b.inspectProjects(r.Context(), b.foundation.pool, p, filter.DeleteProjects, "")
			if err != nil {
				b.triageError(w, r, errTriageStorage)
				return
			}
			page.reviewDeletion(items, fingerprint, b.foundation.customerDeletionJournal == nil)
		}
		if !filter.ClosedOnly {
			if err := b.foundation.loadInboxAttention(r.Context(), p, &page); err != nil {
				b.triageError(w, r, err)
				return
			}
		}
	}
	// Search results and filtered lists stay a list only.
	if id != "" || unfiltered {
		if page.AskedKinds, err = b.foundation.readAskedKinds(r.Context(), p); err != nil {
			b.triageError(w, r, err)
			return
		}
		page.QuestionKey = secret()
	}
	if id == "" && !filterDeliveryReview {
		if err := b.loadInboxDeliveryReviews(r, page.Requests); err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if id != "" && rows[0].ProjectOrder != "" {
		// Stop and delivery reviews still link to this detail. A queued
		// suggestion never uses the ordinary feature completion form.
		page.CanFinishFeature = proposalsEnabled && rows[0].Closed == nil && !rows[0].suggestion
		page.Boundary = ""
		proposalsEnabled, sharingEnabled, acceptanceEnabled, billingEnabled = false, false, false, false
		workEnabled, includedEnabled, hostingEnabled = false, false, false
		if rows[0].Closed == nil {
			if err := b.loadPaceTriage(r, rows[0], &page); err != nil {
				b.triageError(w, r, err)
				return
			}
		}
	}
	page.WorkReviewEnabled = workEnabled
	page.IncludedTasksEnabled = includedEnabled
	if proposalsEnabled {
		proposals, err := b.foundation.readProposals(r.Context(), p, id)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		b.proposalPresentation(r, &page, proposals)
		page.ReviewVersion, _ = proposalNumber(q.Get("review_version"), 50)
		page.DeliveryRequired = deliveryWindowRequired
		page.DeliveryShareReady = deliveryShareReady
		page.UpdateTermsEnabled = updatesEnabled
		page.HostingEndMissing = page.offersWithoutHostingEnd()
		if version, ok := proposalNumber(q.Get("reissue"), 50); ok {
			for i := range proposals {
				draft := &proposals[i]
				if draft.Version == version && ((deliveryWindowRequired && draft.MissingDeliveryWindow()) ||
					(updatesEnabled && draft.MissingUpdateTerms()) || (sharingEnabled && (draft.InvalidAppointmentPrice() || page.NeedsSchedule(*draft) || page.HostingEndMissing[version]))) {
					page.Reissue = draft
					break
				}
			}
		}
		if len(rows) == 1 {
			// Set here, not in proposalPresentation: the frozen maintenance
			// inventory renders proposal states without a generated draft.
			page.Generated, page.GeneratedOK = catalogueProposal(rows[0], rows[0].offerLanguage(page.Lang), b.foundation.usesPaceOffer())
			if q.Get("draft") == "running" {
				if running, ok := runningApplicationProposal(rows[0], rows[0].offerLanguage(page.Lang), b.foundation.usesPaceOffer()); ok {
					page.Running = &running
					page.LanguageURL += "&draft=running#offer-editor-title"
				}
			}
			if page.GeneratedOK && takeoverEnabled {
				page.TakeoverSizes = takeoverChoices(page.Lang)
				if id, ok := strings.CutPrefix(q.Get("draft"), "takeover-"); ok {
					if draft, ok := takeoverProposal(rows[0], id, rows[0].offerLanguage(page.Lang), b.foundation.usesPaceOffer()); ok {
						page.TakeoverSize, page.Takeover = id, &draft
						page.LanguageURL += "&draft=takeover-" + id + "#offer-editor-title"
					}
				}
			}
			if rows[0].Closed == nil && page.CanEditOffer() {
				page.AgentDraft, err = b.foundation.latestAgentOfferDraft(r.Context(), p, id, rows[0].Revision)
				if err != nil {
					b.triageError(w, r, err)
					return
				}
				page.UseAgentDraft = page.AgentDraft != nil && q.Get("draft") == "agent"
				if page.UseAgentDraft {
					page.LanguageURL += "&draft=agent#offer-editor-title"
				}
			}
		}
		if sharingEnabled {
			page.Visibility, err = b.foundation.readVisibility(r.Context(), p, id)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
			page.SharingEnabled = true
			page.SharingKey = secret()
			if !rows[0].Inbox.Internal && rows[0].awaitsOffer(page.Visibility) && b.foundation.customerIntroductionReady(r.Context()) {
				if page.Customer, err = b.foundation.readRequestCustomer(r.Context(), p, rows[0], page.Lang); err != nil {
					b.triageError(w, r, err)
					return
				}
			}
			if len(page.Requests) == 1 && !page.Requests[0].Inbox.Internal {
				if page.CustomerCountry, err = b.foundation.readRequestCountry(r.Context(), p, id, page.Lang); err != nil {
					b.triageError(w, r, err)
					return
				}
			}
		}
	}
	if acceptanceEnabled {
		page.Acceptances, err = b.foundation.readOperatorProposalAcceptances(r.Context(), p, id)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		page.AcceptanceEnabled = true
		if billingEnabled {
			if page.Order, page.Feature, err = b.foundation.readOperatorOrder(r.Context(), p, id); err != nil {
				b.triageError(w, r, err)
				return
			}
			page.BillingEnabled = true
		}
	}
	page.TriageEnabled = true
	page.OperatorMenu = true
	page.CSRF = nosurf.Token(r)
	if page.Order != nil && b.foundation.projectProgressReady(r.Context()) {
		if err := b.loadOperatorProjectProgress(r, p, id, &page); err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if id != "" {
		if err = b.loadProjectActions(r.Context(), p, &page); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			b.triageError(w, r, err)
			return
		}
		if page.ProjectAction != nil && page.EditProject {
			page.LanguageURL += "&edit=project#edit-project"
		}
	}
	if correction != nil {
		if err := b.foundation.proposalOperator(r.Context(), p); err != nil {
			b.triageError(w, r, err)
			return
		}
		if !page.CanEditOffer() || page.ExpectedVersion != correction.draft.Expected || rows[0].Revision != correction.draft.RequestRevision {
			b.proposalInboxError(w, r, errProposalConflict, "proposal-conflict", correction.filters)
			return
		}
		page.OfferCorrection = correction
		page.ProposalKey = correction.draft.Key
	}
	if correction == nil && page.CanEnd() {
		page.selectEnding(q)
	}
	if !b.agentView && page.Ending == nil && (id != "" || unfiltered) {
		page.Deliveries, err = b.foundation.deliveryViews(r.Context(), p, id, "", page.Lang, true)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		if id != "" && len(page.Deliveries) > 0 {
			page.CanFinishFeature = false
		}
		page.Questions, err = b.foundation.questionViews(r.Context(), p, id, "", true)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		if id == "" {
			page.InboxStops, err = b.foundation.readInboxStops(r.Context(), p)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
		} else if len(page.Questions.Open()) > 0 {
			page.CanFinishFeature = false
		}
		if page.OfferOrdered() && rows[0].ProjectOrder == "" && b.foundation.suggestionsReady(r.Context()) {
			page.Suggestions, err = b.foundation.readSuggestions(r.Context(), p, id)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
		}
	}
	domainEnabled := page.Order != nil && p.viewer == nil && b.foundation.hostedDomainReady(r.Context())
	if declineFeedbackEnabled && (page.AcceptanceEnabled || inboxDeclineFeedback) {
		if err := b.foundation.loadProposalDeclineFeedback(ctx, p, &page, id); err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if hostingEnabled || domainEnabled || page.Progress.Website != nil || len(page.WebsiteAlerts) > 0 ||
		len(page.Deliveries) > 0 || len(page.Questions.Rows) > 0 || len(page.InboxStops) > 0 || page.Suggestions.Visible() || page.Applications.Choices ||
		page.Detail && b.foundation.canAnswerWork(p) && b.foundation.workQueueReady(r.Context()) {
		b.showHostingReview(w, r, id, page, hostingEnabled, domainEnabled, snapshot, workspace)
		return
	}
	b.writeTriagePage(w, r, page, snapshot, workspace)
}

func (b *browser) writeTriagePage(w http.ResponseWriter, r *http.Request, page triagePageData, snapshot durableResponseSnapshot, workspace string) {
	ctx := r.Context()
	checkAcceptance := page.AcceptanceEnabled || page.DeclineFeedback
	if page.DeclineFeedback && !b.foundation.proposalDeclineFeedbackReady(ctx) {
		page.DeclineFeedback = false
		page.DeclineReasons = nil
		page.DeclineCounts = nil
	}
	var body bytes.Buffer
	if err := b.templates().ExecuteTemplate(&body, "triage.html", page); err != nil {
		b.triageError(w, r, err)
		return
	}
	if (checkAcceptance && !b.foundation.acceptanceReady(ctx)) || !b.foundation.triageReady(ctx) ||
		(page.DeclineFeedback && !b.foundation.proposalDeclineFeedbackReady(ctx)) ||
		!b.durableSnapshotAllowed(ctx, snapshot, workspace, "operator", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(page.responseStatus())
	_, _ = w.Write(body.Bytes())
}

func (s *Foundation) inboxDeliveryReviewReady(ctx context.Context) bool {
	return s.operatorProjectProgressReady(ctx) && s.acceptanceReady(ctx) && s.portalOrdersReady(ctx)
}

// Filtering uses the same handoff candidate used for the row shortcut, before
// the list's page limit. Bind the original session even when nothing matched.
func (b *browser) readInboxDeliveryReviews(r *http.Request, cursor triageCursor, filter triageListQuery) ([]projectRequest, error) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		return nil, ErrDenied
	}
	s := b.foundation
	p := snapshot.original.principal
	workspace, err := s.triageMembership(ctx, p)
	if err != nil {
		return nil, err
	}
	if !s.inboxDeliveryReviewReady(ctx) {
		if !s.triageReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, workspace, "operator", s.pool) {
			return nil, ErrDenied
		}
		return nil, errInboxFilterUnavailable
	}
	requests, err := s.readTriage(ctx, p, "", cursor, filter)
	if err != nil {
		return nil, err
	}
	if !s.inboxDeliveryReviewReady(ctx) || !s.triageReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, workspace, "operator", s.pool) {
		return nil, ErrDenied
	}
	for i := range requests {
		requests[i].Inbox.ReviewDelivery = true
	}
	return requests, nil
}

// On unfiltered pages only inspect the orders already selected for display.
// The detail page obtains and verifies the current evidence on its own.
func (b *browser) loadInboxDeliveryReviews(r *http.Request, requests []projectRequest) error {
	var ids []string
	for _, request := range requests {
		if request.Ordered && request.Closed == nil && request.ProjectOrder == "" && request.Inbox.DecisionsOpen {
			ids = append(ids, request.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		return ErrDenied
	}
	s := b.foundation
	p := snapshot.original.principal
	workspace, err := s.triageMembership(ctx, p)
	if err != nil {
		return err
	}
	var reviews []string
	if s.inboxDeliveryReviewReady(ctx) {
		rows, err := s.pool.Query(ctx, `SELECT q.id FROM portal_requests q WHERE q.id=ANY($1)
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
 AND EXISTS (SELECT 1 FROM public.portal_project_handoff_candidate(q.id,q.client_id,$2,$3,$4::uuid))`,
			ids, p.issuer, p.subject, p.membershipIncarnation)
		if err != nil {
			return errTriageStorage
		}
		reviews, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return errTriageStorage
		}
		if !s.inboxDeliveryReviewReady(ctx) {
			return ErrDenied
		}
	}
	// The inbox already contains offer decisions. Recheck their gates and the
	// inbox's own gates even when the optional review lookup was skipped.
	if !s.acceptanceReady(ctx) || !s.triageReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, workspace, "operator", s.pool) {
		return ErrDenied
	}
	for i := range requests {
		requests[i].Inbox.ReviewDelivery = slices.Contains(reviews, requests[i].ID)
	}
	return nil
}

// triagePage builds presentation only, after showTriage's current authority and
// bounded data reads. The link contract uses the same cursor/language builder.
func (b *browser) triagePage(r *http.Request, rows []projectRequest, id string, filter triageListQuery) triagePageData {
	page := triagePageData{pageData: b.data(r, "triage", "", ""), Requests: rows, Detail: id != "", triageListQuery: filter}
	page.Title = "Project request inbox"
	page.Intro = "Oldest requests first."
	page.Boundary = "Not approved for work"
	if page.Lang == "da" {
		page.Title = "Projektforespørgsler"
		page.Intro = "Ældste forespørgsler først."
		page.Boundary = "Ikke godkendt til arbejde"
	}
	if len(rows) > triagePageSize {
		page.Requests = rows[:triagePageSize]
		next := filter
		next.Cursor = encodeTriageCursor(rows[triagePageSize-1])
		page.Next = b.visible(next.url(operatorRequestInbox, page.Lang))
	}
	other := "da"
	if page.Lang == "da" {
		other = "en"
	}
	page.LanguageURL = b.visible(filter.url(operatorRequestInbox, other))
	if id != "" {
		page.LanguageURL = b.visible(filter.url(operatorRequestInbox+"/"+id, other))
		page.selectQuestion(r.URL.Query().Get("question"))
		page.Title = rows[0].Title
		page.Intro = ""
	}
	return page
}

func (b *browser) triageError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrDenied) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	b.render(w, r, 503, "unavailable", "", "")
}

func validTriageSearch(value string) bool {
	return len(value) <= 120*utf8.UTFMax && utf8.ValidString(value) &&
		utf8.RuneCountInString(value) <= 120 && !strings.ContainsFunc(value, unicode.IsControl)
}

func (q triageListQuery) url(path, lang string) string {
	values := url.Values{"lang": {lang}}
	if q.Cursor != "" {
		values.Set("cursor", q.Cursor)
	}
	if q.OfferFilter != "" {
		values.Set("offer", q.OfferFilter)
	}
	if q.Search != "" {
		values.Set("q", q.Search)
	}
	if q.ClosedOnly {
		values.Set("state", "closed")
	}
	return path + "?" + values.Encode()
}

type triagePageData struct {
	SelectClosed   bool
	Deletion       *workspaceDeletionProject
	Review         []workspaceDeletionProject
	Fingerprint    string
	ManualRecovery bool
	ProjectDone    projectDone
	NameDiffers    bool
	Results        []projectAction
	ProjectAction  *projectAction
	LastHostingDay string
	pageData
	Deliveries  []deliveryView
	Questions   questionHistory
	Suggestions suggestionPanel
	InboxStops  []inboxStop
	triageListQuery
	ProjectList       bool
	NewProject        bool
	ProjectCustomers  []workspaceView
	SelectProjects    bool
	FilterUnavailable bool
	SignUpOpen        bool
	Payments          []paymentAttention
	MailAttention     mailAttentionList    // on the request list
	CodeAttention     []codeAttention      // on the request list
	ContentAttention  []codeAttention      // stopped projects without an answer about their records
	WebsiteAlerts     []hostedWebsite      // on the request list
	ReturnedMail      []returnedEmail      // on the request list
	Applications      applicationAttention // on the request list
	AskedKinds        []askedKindCount
	QuestionKey       string // counts one question once
	DeclineFeedback   bool
	DeclineReasons    map[int32]string
	DeclineCounts     []proposalDeclineCount

	Progress             projectProgressPage
	HostedDomain         *hostedDomain // nil when the operator cannot set a domain
	PaceFunding          string
	WorkReviewEnabled    bool
	IncludedTasksEnabled bool
	Requests             []projectRequest
	Detail               bool
	Next                 string
	ProposalsEnabled     bool
	Proposals            []projectProposal
	Reissue              *projectProposal
	HostingEndMissing    map[int]bool // by offer version, read before the agent view redacts the offer's text
	DeliveryRequired     bool
	DeliveryShareReady   bool
	UpdateTermsEnabled   bool
	Generated            projectProposal
	GeneratedOK          bool
	AgentDraft           *projectProposal
	UseAgentDraft        bool
	Running              *projectProposal // the draft for an application that already runs
	TakeoverSizes        []takeoverChoice // offered while customers can hand in a project they have
	TakeoverSize         string
	Takeover             *projectProposal // the draft for taking over a project of that size
	OfferCorrection      *offerCorrection
	ExpectedVersion      int
	ReviewVersion        int
	ProposalKey          string
	SharingEnabled       bool
	SharingKey           string
	Visibility           proposalVisibility
	Customer             *requestCustomer // who asks, while the project waits for an offer
	CustomerCountry      string           // where the customer is billed, shown before an offer is shared
	AcceptanceEnabled    bool
	Acceptances          []proposalAcceptance
	BillingEnabled       bool
	Order                *projectOrder
	Feature              *featureState // the client's pace and this request's closure
	PaceReview           *paceReview
	WorkPauses           []workPause
	WorkStops            []workStop
	Question             int64
	CanFinishFeature     bool
	Ending               *operatorEnding
	Hosting              *hostingCoverage
	HostingAgreements    []proposalAcceptance
	HostingPeriodID      string
	HostingPeriods       []hostingPeriod
	MoreHosting          bool
}

func (p triagePageData) MailProblem(kind string) string {
	return p.Words(mailProblem(kind))
}

func (p triagePageData) CanEditOffer() bool {
	return p.Detail && p.ProposalsEnabled && !p.OfferClosed() && !p.OfferOrdered() && p.ExpectedVersion < 50
}

func (p triagePageData) LatestOfferDraftForReview() int {
	if !p.Detail || !p.SharingEnabled || len(p.Requests) != 1 || len(p.Proposals) == 0 ||
		p.OfferClosed() || p.OfferOrdered() || p.Visibility.Event >= 100 {
		return 0
	}
	draft := p.Proposals[0]
	if draft.RequestRevision != p.Requests[0].Revision || p.Visibility.Shared[draft.Version] != nil || p.offerTermsNeedUpdate(draft) {
		return 0
	}
	return draft.Version
}

func (p triagePageData) OfferOrdered() bool {
	return p.Detail && len(p.Requests) == 1 && p.Requests[0].Ordered
}

type cataloguePriceComparison struct {
	Options                                []catalogueOptionPrice
	OneTimeWithOptions, MonthlyWithOptions int64
}

func (p triagePageData) CataloguePriceComparison() *cataloguePriceComparison {
	if !p.GeneratedOK || len(p.Requests) != 1 {
		return nil
	}
	options := requestedCatalogueOptions(p.Requests[0], p.Lang)
	if len(options) == 0 {
		return nil
	}
	comparison := cataloguePriceComparison{
		Options: options, OneTimeWithOptions: p.Generated.OneTimeDKK(), MonthlyWithOptions: p.Generated.MonthlyDKK(),
	}
	for _, option := range options {
		if option.Kind == "monthly" {
			comparison.MonthlyWithOptions += option.PriceDKK()
		} else {
			comparison.OneTimeWithOptions += option.PriceDKK()
		}
	}
	return &comparison
}

// Sales actions stop for cancellations and for projects the operator closed.
func (p triagePageData) OfferClosed() bool {
	return p.Detail && len(p.Requests) == 1 && p.Requests[0].InboxClosed()
}
