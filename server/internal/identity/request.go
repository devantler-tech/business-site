package identity

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

// A project request records interest only, never order or execution authority.
type projectRequest struct {
	ID, Key, Product, Title, Brief string
	ProjectOrder, ProjectTitle     string
	Inbox                          operatorInboxStatus
	Submitted                      time.Time
	Closed                         *time.Time
	ByCustomer                     bool // the customer closed it, so it is cancelled
	Ordered                        bool
	Preferences                    requestPreferences
	DeclinedVersions               []int32
	Revision                       int
	Editable                       bool
	suggestion                     bool // only the delivery receipt can be opened by the customer
	Renamed                        bool
	StartedByOperator              bool                  // the operator started it for the customer
	lang                           string                // the language it was written in
	hostExisting                   bool                  // it came from the form for a project that runs elsewhere
	introduction                   *customerIntroduction // sent with a new customer's first request
}

// Language is the language the customer wrote in: "da", "en", or empty for a request
// from before the portal recorded it.
func (d projectRequest) Language() string { return d.lang }

// offerLanguage is the customer's language, or fallback when it is unknown.
func (d projectRequest) offerLanguage(fallback string) string {
	if d.lang == "" {
		return fallback
	}
	return d.lang
}

// Cancelled is when the customer cancelled the request, if they did.
func (d projectRequest) Cancelled() *time.Time {
	if !d.ByCustomer {
		return nil
	}
	return d.Closed
}

func (d projectRequest) FinishedFeature() *time.Time {
	if d.ProjectOrder == "" || d.ByCustomer {
		return nil
	}
	return d.Closed
}

var opaqueRequestID = regexp.MustCompile(`^[A-Z2-7]{26}$`)
var errRequestConflict = errors.New("request retry content differs")

func (s *Foundation) requestsReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-requests", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) requestClient(ctx context.Context, p Principal) (string, error) {
	if !s.requestsReady(ctx) {
		return "", ErrDenied
	}
	client, role, err := s.membership(ctx, p)
	if err != nil || role != "client" {
		return "", ErrDenied
	}
	return client, nil
}

func validRequestText(text string, limit int, multiline bool) bool {
	return requestTextIssue(text, limit, multiline) == ""
}

func requestTextIssue(text string, limit int, multiline bool) string {
	if strings.TrimSpace(text) == "" {
		return "required"
	}
	if !utf8.ValidString(text) {
		return "characters"
	}
	for _, r := range text {
		if !unicode.IsControl(r) || (multiline && strings.ContainsRune("\n\r\t", r)) {
			continue
		}
		return "characters"
	}
	if utf8.RuneCountInString(text) > limit {
		return "length"
	}
	return ""
}

type requestInputErrors struct {
	Form, Project, Product, Options, Introduction bool
	Title, Brief                                  string
}

func (e requestInputErrors) HasFields() bool {
	return e.Project || e.Product || e.Options || e.Introduction || e.Title != "" || e.Brief != ""
}

func validRequestProduct(product string) bool {
	return product == "website" || product == "app" || product == "service" || product == "other"
}

// parseProjectRequestFields reads a request form. The caller reads the extra fields itself.
func parseProjectRequestFields(r *http.Request, edit bool, extra ...string) (projectRequest, requestInputErrors) {
	if err := r.ParseForm(); err != nil {
		return projectRequest{}, requestInputErrors{Form: true}
	}
	for name, values := range r.PostForm {
		if name == "request_addon" {
			continue
		}
		if len(values) != 1 {
			return projectRequest{}, requestInputErrors{Form: true}
		}
		switch name {
		case "submission_key", "product", "title", "brief", "csrf_token", "lang", "project_order", "request_hosting", "request_pace":
		case "request_revision":
			if !edit {
				return projectRequest{}, requestInputErrors{Form: true}
			}
		default:
			if !slices.Contains(extra, name) {
				return projectRequest{}, requestInputErrors{Form: true}
			}
		}
	}
	// Native textarea values expose LF, but native form submission encodes CRLF.
	// Canonicalize line breaks before counting and retry comparison, not after.
	brief := strings.ReplaceAll(strings.ReplaceAll(r.PostForm.Get("brief"), "\r\n", "\n"), "\r", "\n")
	title := r.PostForm.Get("title")
	d := projectRequest{Key: r.PostForm.Get("submission_key"), Product: r.PostForm.Get("product"), Title: strings.TrimSpace(title), Brief: strings.TrimSpace(brief), ProjectOrder: r.PostForm.Get("project_order")}
	inputErrors := requestInputErrors{
		Form:    !opaqueRequestID.MatchString(d.Key),
		Project: d.ProjectOrder != "" && !opaqueRequestID.MatchString(d.ProjectOrder),
		Product: !validRequestProduct(d.Product),
		Title:   requestTextIssue(title, 120, false),
		Brief:   requestTextIssue(brief, 1200, true),
	}
	preferences, validPreferences := parseRequestPreferences(r.PostForm, d.Product, d.ProjectOrder)
	d.Preferences = preferences
	inputErrors.Options = !validPreferences
	if edit {
		var validRevision bool
		d.Revision, validRevision = proposalNumber(r.PostForm.Get("request_revision"), 99999998)
		inputErrors.Form = inputErrors.Form || !validRevision || d.ProjectOrder != ""
	}
	// Retain overlong text so the customer can shorten it. Clear fields containing invalid characters.
	if inputErrors.Title == "characters" {
		d.Title = ""
	}
	if inputErrors.Brief == "characters" {
		d.Brief = ""
	}
	return d, inputErrors
}

var errRequestContact = errors.New("first request needs a contact")

func (s *Foundation) needsContact(ctx context.Context, db queryRower, client string) (bool, error) {
	if s.customerIntroductionReady(ctx) {
		// The first request asks the customer itself, so the contact step would ask twice.
		return false, nil
	}
	var needed bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM portal_requests WHERE client_id=$1)
 AND NOT EXISTS(SELECT 1 FROM portal_contacts WHERE client_id=$1 AND btrim(name)<>'')`, client).Scan(&needed)
	return needed, err
}

// persistRequest locks current membership through commit; the unique per-client
// retry key arbitrates concurrent processes without an in-memory authority.
func (s *Foundation) persistRequest(ctx context.Context, p Principal, d projectRequest, check workResponseCheck) (projectRequest, error) {
	bound, err := s.requestClient(ctx, p)
	if err != nil || (d.ProjectOrder != "" && (check == nil || !s.paceWorkEnabled(ctx))) {
		return projectRequest{}, ErrDenied
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return projectRequest{}, ErrDenied
	}
	defer func() {
		// Commit decides success. Rollback is cleanup; pgx discards a connection
		// when rollback fails, and a committed transaction is already closed.
		_ = tx.Rollback(ctx)
	}()
	if d.ProjectOrder != "" {
		if err = lockPaceProject(ctx, tx, bound, d.ProjectOrder); err != nil {
			return projectRequest{}, err
		}
	} else if err = lockWorkspace(ctx, tx, bound); err != nil {
		return projectRequest{}, errTriageStorage
	}
	var client string
	if err = tx.QueryRow(ctx, `SELECT client_id FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='client' AND NOT revoked AND ($3='' OR incarnation::text=$3) FOR SHARE`, p.issuer, p.subject, p.membershipIncarnation).Scan(&client); err != nil {
		return projectRequest{}, ErrDenied
	}
	if client != bound {
		return projectRequest{}, ErrDenied
	}
	review := d.ProjectOrder == "" && s.workPauseReady(ctx)
	if review {
		needed, err := s.needsContact(ctx, tx, client)
		if err != nil {
			return projectRequest{}, err
		}
		if needed {
			return projectRequest{}, errRequestContact
		}
	}
	delivery := d.ProjectOrder != "" && s.deliveryReady(ctx)
	if d.ProjectOrder != "" {
		if err = checkPaceRequestLimit(ctx, tx, client, d.Key, delivery); err != nil {
			return projectRequest{}, err
		}
	} else {
		if d.Key, err = resentRequestKey(ctx, tx, client, d); err != nil {
			return projectRequest{}, err
		}
		if err = checkSignUpRequestLimit(ctx, tx, client, d.Key); err != nil {
			return projectRequest{}, err
		}
		if err = s.checkRequestInProgress(ctx, tx, client, d.Key); err != nil {
			return projectRequest{}, err
		}
	}
	if d.ProjectOrder == "" {
		if err = s.saveIntroduction(ctx, tx, client, d.introduction); err != nil {
			return projectRequest{}, err
		}
	}
	saved, err := saveRequest(ctx, tx, client, d)
	if err != nil {
		return projectRequest{}, err
	}
	ready := func(ctx context.Context) bool {
		return (!review || s.workPauseReady(ctx)) && s.requestsReady(ctx) && (!d.hostExisting || s.hostingIntakeReady(ctx)) && (d.ProjectOrder == "" || s.paceWorkEnabled(ctx)) && (!delivery || s.deliveryReady(ctx))
	}
	if err = s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, client, check); err != nil {
		return projectRequest{}, err
	}
	return saved, nil
}

// resentRequestKey returns the key of a request that is still as the client sent
// it, with the same content, so that Back and a second send give one request and
// not two. Once a request is edited, ordered or closed, it is no longer the one
// that was sent, and the same words are a new request. The workspace's admission
// lock makes two sends at the same time wait for each other.
func resentRequestKey(ctx context.Context, tx pgx.Tx, client string, d projectRequest) (string, error) {
	if err := lockRequestIntake(ctx, tx, client); err != nil {
		return "", err
	}
	key := d.Key
	err := tx.QueryRow(ctx, `SELECT q.submission_key FROM portal_requests q
 WHERE q.client_id=$1 AND q.product=$3 AND q.title=$4 AND q.brief=$5
 AND q.request_hosting=$6 AND q.request_pace=$7 AND q.request_addons=coalesce($8,'{}'::text[])
 AND q.project_order_id IS NULL AND NOT q.started_by_operator
 AND NOT EXISTS (SELECT 1 FROM portal_requests r WHERE r.client_id=$1 AND r.submission_key=$2)
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_request_revisions e WHERE (e.request_id,e.client_id)=(q.id,q.client_id))
 AND NOT `+projectRenamed+`
 ORDER BY q.submitted_at DESC LIMIT 1`, client, d.Key, d.Product, d.Title, d.Brief,
		d.Preferences.Hosting, d.Preferences.Pace, d.Preferences.Addons).Scan(&key)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", errTriageStorage
	}
	return key, nil
}

// saveRequest stores a request once for its retry key. A repeated key returns the
// stored request when the content is the same, and a conflict when it differs.
func saveRequest(ctx context.Context, tx pgx.Tx, client string, d projectRequest) (projectRequest, error) {
	d.ID = secret()
	if _, err := tx.Exec(ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,project_order_id,request_hosting,request_pace,request_addons,language,started_by_operator)
 SELECT $2,$1,$3,$4,$5,$6,nullif($7,''),$8,$9,coalesce($10,'{}'::text[]),nullif($11,''),$12
 WHERE $7='' OR EXISTS (SELECT 1 FROM portal_orders o WHERE o.id=$7 AND `+billsMonthly+`)
 ON CONFLICT(client_id,submission_key) DO NOTHING`, client, d.ID, d.Key, d.Product, d.Title, d.Brief, d.ProjectOrder, d.Preferences.Hosting, d.Preferences.Pace, d.Preferences.Addons, d.lang, d.StartedByOperator); err != nil {
		return projectRequest{}, ErrDenied
	}
	var saved projectRequest
	err := tx.QueryRow(ctx, `SELECT id,product,title,brief,submitted_at,coalesce(project_order_id,''),request_hosting,request_pace,request_addons,started_by_operator,coalesce(language,'')
 FROM portal_requests WHERE client_id=$1 AND submission_key=$2`, client, d.Key).
		Scan(&saved.ID, &saved.Product, &saved.Title, &saved.Brief, &saved.Submitted, &saved.ProjectOrder, &saved.Preferences.Hosting, &saved.Preferences.Pace, &saved.Preferences.Addons, &saved.StartedByOperator, &saved.lang)
	if d.ProjectOrder != "" && errors.Is(err, pgx.ErrNoRows) {
		return projectRequest{}, errPaceProjectUnavailable
	}
	if err != nil {
		return projectRequest{}, ErrDenied
	}
	if saved.Product != d.Product || saved.Title != d.Title || saved.Brief != d.Brief || saved.ProjectOrder != d.ProjectOrder ||
		!saved.Preferences.Equal(d.Preferences) || saved.StartedByOperator != d.StartedByOperator ||
		// The operator chooses the language. A customer's follows the page they are on.
		d.StartedByOperator && saved.lang != d.lang {
		return projectRequest{}, errRequestConflict
	}
	return saved, nil
}

// readRequests scopes the query and rechecks current client access after reading
// and evaluating its release gates. No private rows accompany an access denial.
func (s *Foundation) readRequests(ctx context.Context, p Principal, id string) ([]projectRequest, error) {
	return s.readRequestRows(ctx, p, id, requestSelection{limit: 50})
}

type requestSelection struct {
	position     requestHistoryPosition
	limit        int
	openOnly     bool
	ordersOnly   bool
	home         bool
	projectOrder string
}

func (s *Foundation) readRequestRows(ctx context.Context, p Principal, id string, selection requestSelection) ([]projectRequest, error) {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return nil, ErrDenied
	}
	if id != "" && !opaqueRequestID.MatchString(id) {
		return nil, pgx.ErrNoRows
	}
	cursor := `AND ($6='' OR q.submitted_at<$7 OR (q.submitted_at=$7 AND q.id>$6))`
	order := ` ORDER BY q.submitted_at DESC,q.id`
	position := selection.position
	switch {
	case selection.home:
		// A closed project still belongs on Home while it is hosted
		// or a question or delivery needs the customer's answer.
		visible := "c.request_id IS NULL AND NOT " + projectArchived
		if s.orderReady(ctx) {
			progress := s.projectProgressReady(ctx)
			live := `EXISTS (SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id) AND (` + hostingForRequest(progress) + `))`
			order = " ORDER BY " + live + " DESC,q.submitted_at DESC,q.id"
			visible += " OR " + live
			if progress && s.questionsReady(ctx) {
				visible += " OR c.client_subject IS NULL AND " + questionWaiting
			}
			if progress && s.deliveryReady(ctx) {
				visible += " OR c.request_id IS NULL AND " + deliveryWaiting
			}
		}
		cursor += " AND q.project_order_id IS NULL AND (" + visible + ")"
	case selection.projectOrder != "":
		// A project's open features fit on one page. Show the oldest first.
		order = ` ORDER BY q.submitted_at,q.id`
	case position.Newer:
		cursor = `AND (q.submitted_at>$7 OR (q.submitted_at=$7 AND q.id<$6))`
		order = ` ORDER BY q.submitted_at,q.id DESC`
	}
	if selection.ordersOnly {
		cursor += " AND EXISTS (SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id))"
	}
	// A delivery email links to the live change so the customer can report
	// a problem. The original project holds the preview and its decisions.
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestCurrentProduct+`,`+requestDisplayTitle+`,`+requestDisplayBrief+`,
 q.submitted_at,c.closed_at,c.client_subject IS NOT NULL,
 EXISTS(SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id)),
 `+requestProjectColumns+`,`+projectArchived+`,$4<>'' AND `+projectRenamed+`
 FROM portal_requests q`+requestLatestRevision+requestApplicationDetails+`
 JOIN portal_memberships m ON m.client_id=q.client_id
 LEFT JOIN `+requestClosures(s.deliveryReady(ctx), false)+` c ON (c.request_id,c.client_id)=(q.id,q.client_id)
 WHERE q.client_id=$1 AND m.issuer=$2 AND m.subject=$3 AND m.role='client' AND NOT m.revoked
 AND ($4='' OR q.id=$4) AND ($5='' OR m.incarnation::text=$5)
 AND (NOT `+suggestionFeature+` OR ($4<>'' AND EXISTS (
   SELECT 1 FROM portal_suggestion_events s WHERE s.feature=q.id AND s.state='live')))
 AND (NOT $8::boolean OR c.request_id IS NULL) AND ($10='' OR q.project_order_id=$10) `+cursor+order+` LIMIT $9`,
		client, p.issuer, p.subject, id, p.membershipIncarnation, position.ID, position.Submitted, selection.openOnly, selection.limit, selection.projectOrder)
	if err != nil {
		return nil, ErrDenied
	}
	defer rows.Close()
	result, err := scanProjectRequests(rows, false)
	if err != nil || !s.requestsReady(ctx) || !time.Now().Before(p.expires) {
		return nil, ErrDenied
	}
	current, role, check := s.membership(ctx, p)
	if check != nil || role != "client" || current != client || !time.Now().Before(p.expires) {
		return nil, ErrDenied
	}
	return result, nil
}

func (b *browser) newRequest(w http.ResponseWriter, r *http.Request) {
	b.renderNewRequest(w, r, 200, projectRequest{Key: secret()}, "", requestInputErrors{})
}

func (b *browser) requests(w http.ResponseWriter, r *http.Request) { b.showRequests(w, r, "") }
func (b *browser) requestReceipt(w http.ResponseWriter, r *http.Request) {
	b.showRequests(w, r, r.PathValue("id"))
}

func (b *browser) showRequests(w http.ResponseWriter, r *http.Request, id string) {
	// Every release check and read below is bounded and answers the session it
	// started with, so the original session is captured before the first wait.
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.render(w, r, 403, "error", "", "")
		return
	}
	r = r.WithContext(ctx)
	var position requestHistoryPosition
	limit := 1
	listPath := b.visible("/portal/requests")
	payments := id == "" && r.URL.Query().Get("view") == "payments"
	listURL := func(path string) string {
		if payments && path != "" {
			return path + "&view=payments"
		}
		return path
	}
	lang := language(r)
	if id == "" {
		var valid bool
		position, valid = parseRequestHistoryPosition(r.URL.RawQuery)
		if !valid {
			http.Redirect(w, r, listURL(requestHistoryURL(listPath, lang, false, projectRequest{})), http.StatusSeeOther)
			return
		}
		limit = requestHistoryPageSize + 1
	}
	// Optional display evaluations may wait even when they return false/error.
	// Perform them before private reads, whose own gates and final membership
	// checkpoints still authorize every request independently.
	tasks := b.clientTasks(r.Context(), "requests")
	if id != "" {
		tasks.Current = "location"
	}
	// Existing receipts remain readable when payment collection alone is paused.
	paymentHistory := payments && b.foundation.acceptanceReady(ctx)
	sharing := id != "" && b.foundation.sharingReady(r.Context())
	acceptance := id != "" && b.foundation.acceptanceReady(r.Context())
	billing := acceptance && b.foundation.orderReady(r.Context())
	invoiceOption := billing && b.foundation.invoiceBillingReady(r.Context())
	cardOption := billing && b.foundation.cardBillingReady(r.Context())
	internalOpen := acceptance && b.foundation.internalOrderingReady(r.Context())
	billing = billing || internalOpen
	requireDeliveryWindow := acceptance && b.foundation.deliveryWindowRequired(r.Context())
	var updatesEnabled bool
	var updatesErr error
	if acceptance {
		updatesEnabled, updatesErr = b.foundation.updateTermsSetting(r.Context())
	}
	updateTermsBlocked := func(quote projectProposal) bool {
		return quote.StandaloneSoftware() && (updatesErr != nil || updatesEnabled == quote.MissingUpdateTerms())
	}
	hosting := id != "" && b.foundation.hostingCoverageReady(r.Context())
	included := hosting && b.foundation.includedTasksReady(r.Context())
	cancellable := id != "" && b.foundation.cancellationReady(r.Context())
	rows, err := b.foundation.readRequestRows(ctx, b.principal(ctx), id, requestSelection{position: position, limit: limit, ordersOnly: payments})
	if missingProjectRequest(id, rows, err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.render(w, r, 403, "error", "", "")
		return
	}
	var newer, older string
	if id == "" {
		if len(rows) == 0 && position.ID != "" {
			http.Redirect(w, r, listURL(requestHistoryURL(listPath, lang, false, projectRequest{})), http.StatusSeeOther)
			return
		}
		rows, newer, older = position.page(listPath, lang, rows)
	}
	kind := "list"
	var receipt projectRequest
	if id != "" {
		kind = "receipt"
		receipt = rows[0]
	}
	// A cancelled request keeps its own text and its receipts. Nothing else applies.
	if receipt.Cancelled() != nil || receipt.Inbox.Archived && !receipt.Ordered {
		sharing, billing = false, false
	}
	if receipt.ProjectOrder != "" {
		sharing, acceptance, billing, hosting, included = false, false, false, false, false
	}
	p := b.principal(ctx)
	var internalOption bool
	if billing {
		client, clientErr := b.foundation.requestClient(ctx, p)
		if clientErr != nil {
			b.triageError(w, r, clientErr)
			return
		}
		if client == operatorWorkspace {
			funded, fundingErr := internalFundingAllowed(ctx, b.foundation.pool, client)
			if fundingErr != nil {
				b.triageError(w, r, fundingErr)
				return
			}
			internalOption = internalOpen && funded
			invoiceOption, cardOption = false, false
		}
		billing = invoiceOption || cardOption || internalOption
	}
	intakeOpen := billing && b.foundation.orderIntakeReady(ctx) &&
		(!internalOption || b.foundation.companyOrderIntakeReady(ctx))
	page := b.requestPage(r, kind, receipt, rows, "")
	page.ClientTasks = tasks
	page.HistoryNewer, page.HistoryOlder = listURL(newer), listURL(older)
	page.SaysWhatIsNext = id != "" && b.foundation.customerIntroductionReady(ctx)
	if position.ID != "" || payments {
		other := "da"
		if lang == "da" {
			other = "en"
		}
		page.LanguageURL = requestHistoryURL(listPath, other, position.Newer, projectRequest{ID: position.ID, Submitted: position.Submitted})
	}
	if payments {
		page.ClientTasks.Area = "payments"
		page.Title = page.Words("Payments", "Betalinger")
		page.AcceptanceEnabled = paymentHistory
		page.Intro = ""
		page.LanguageURL = listURL(page.LanguageURL)
	}
	if sharing {
		page.SharedProposal, err = b.foundation.readSharedProposal(r.Context(), b.principal(r.Context()), id)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		if page.SharedProposal != nil && page.SharedProposal.RequestRevision != receipt.Revision {
			page.SharedProposal = nil
		}
		if offer := page.SharedProposal; offer != nil && (offer.OneTimeMinor > 0 || offer.MonthlyMinor > 0) {
			page.OfferVAT = saleVAT{Treatment: vatDanish}.offerNote(page.Lang, *offer, nil)
		}
	}
	if acceptance {
		page.AcceptanceEnabled = true
		page.Acceptances, page.CanAccept, err = b.foundation.readProposalAcceptances(r.Context(), b.principal(r.Context()), id)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		page.CanDecline = page.CanAccept
		page.DeliveryMissing = requireDeliveryWindow && page.SharedProposal != nil && page.SharedProposal.MissingDeliveryWindow() && !receipt.Ordered
		page.UpdateTermsHold = page.SharedProposal != nil && updateTermsBlocked(*page.SharedProposal) && !receipt.Ordered
		if page.CanAccept && page.SharedProposal != nil && page.SharedProposal.MissingProcessingSchedule() {
			client, err := b.foundation.requestClient(ctx, p)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
			page.ScheduleHold = proposalScheduleGate(client, *page.SharedProposal) != nil
		}
		if page.DeliveryMissing || page.UpdateTermsHold || page.ScheduleHold {
			page.CanAccept = false
		}
		if billing || receipt.Ordered {
			if page.Order, err = b.foundation.readClientOrder(ctx, p, id); err != nil {
				b.triageError(w, r, err)
				return
			}
			page.BillingEnabled = intakeOpen || page.Order != nil
		}
		page.InvoiceOption, page.CardOption, page.InternalOption = invoiceOption, cardOption, internalOption
		// A Pace change stays manageable while billing is paused. reviewBillingEnds
		// reads the result, so a customer is not offered two ways to end Pace.
		if page.Order != nil {
			var terms *orderTermsCopy
			var termsHash string
			if intakeOpen && b.foundation.usesPaceOffer() {
				terms, termsHash = b.foundation.termsForPace(page.Lang, *page.Order)
			}
			cardPace := cardOption && page.Order.Collection == "card" && b.foundation.cardPaceReady(ctx)
			purchasesReady := terms != nil && page.Order.MonthlyMinor > 0 && !internalOption && !page.Order.VAT.Abroad() &&
				b.foundation.pacePurchasesReady(ctx) && b.foundation.customerPaceCountryAllowed(ctx, p, page.Order.VAT)
			page.reviewPaceChange(b.foundation.orderBillingNow(*page.Order), r.URL.Query(), terms, termsHash, cardPace, purchasesReady, p)
		}
		if billing {
			page.InvoiceLinks = cardOption
			if page.Order != nil && page.Order.Collection == "card" && page.Order.Withdrawn == nil && cardOption {
				if page.Checkouts, err = b.foundation.readCheckouts(r.Context(), *page.Order); err != nil {
					b.triageError(w, r, err)
					return
				}
				for _, c := range page.Checkouts {
					if c.Open() && c.Purpose == r.URL.Query().Get("paid") {
						page.PaymentReturned = c.Purpose
						page.LanguageURL += "&paid=" + c.Purpose
					}
				}
				payable := func(c orderCheckout) bool { return c.Open() || c.Replaceable() }
				if slices.ContainsFunc(page.Checkouts, payable) && !b.foundation.customerCardCountryConfirmed(ctx, p, page.Order.VAT) {
					// A customer who comes back from paying is told that, not that the same link is gone.
					page.CardCountryHold = slices.ContainsFunc(page.Checkouts, func(c orderCheckout) bool {
						return payable(c) && c.Purpose != page.PaymentReturned
					})
					if b.foundation.customerBillingMatches(ctx, p, page.Order.VAT) {
						page.CardHold = "unconfirmed"
					} else {
						page.CardHold = "mismatch"
					}
					page.Checkouts = slices.DeleteFunc(page.Checkouts, payable)
				}
				// An open payment can still be completed when EU sales are off, but no new one starts.
				if slices.ContainsFunc(page.Checkouts, orderCheckout.Replaceable) && !b.foundation.saleOpen(ctx, page.Order.VAT) {
					page.CardCountryHold, page.CardHold = true, "contact-us"
					page.Checkouts = slices.DeleteFunc(page.Checkouts, orderCheckout.Replaceable)
				}
				for _, c := range page.Checkouts {
					page.CheckoutRestart = page.CheckoutRestart || c.Replaceable()
				}
			}
			if page.Order != nil && page.Order.CompanyTestCheckout && page.Order.Withdrawn == nil {
				if cfg := b.foundation.companyStripe.Load(); cfg != nil && b.foundation.companyStripeEnabled(ctx) {
					monthly := page.Order.MonthlyMinor
					if page.Order.End != nil {
						monthly = 0
					}
					for _, purpose := range cardPurposes(page.Order.OneTimeMinor, monthly) {
						checkout, _, err := readLatestCompanyCheckout(ctx, b.foundation.pool, page.Order.ID, purpose, cfg.Now())
						if err != nil {
							b.triageError(w, r, errTriageStorage)
							return
						}
						page.Checkouts = append(page.Checkouts, checkout)
						page.CheckoutRestart = page.CheckoutRestart || checkout.Replaceable()
					}
				}
			}
			for _, a := range page.Acceptances {
				if intakeOpen && page.Order == nil && a.Current && (a.Proposal.OneTimeMinor > 0 || a.Proposal.MonthlyMinor > 0) &&
					(!requireDeliveryWindow || !a.Proposal.MissingDeliveryWindow()) && !updateTermsBlocked(a.Proposal) {
					page.OrderAcceptance, page.OrderProposal = a.ID, &a.Proposal
				}
			}
			if intakeOpen && !internalOption {
				if page.Launch, err = b.foundation.readLaunchOffer(r.Context(), b.principal(r.Context()), page.Order, page.OrderProposal, page.SharedProposal); err != nil {
					b.triageError(w, r, err)
					return
				}
			}
			page.LaunchEnded = r.URL.Query().Get("launch") == "ended"
			if page.Order != nil {
				page.BillingEndChanged = r.URL.Query().Get("billing-end") == "changed"
				page.reviewBillingEnds(b.foundation.clientLastBilledMonth(*page.Order))
			}
			proposal := cmp.Or(page.OrderProposal, page.SharedProposal)
			sale, saleShown := saleVAT{Treatment: vatDanish}, false
			if !internalOption && intakeOpen && page.Order == nil && proposal != nil && (proposal.OneTimeMinor > 0 || proposal.MonthlyMinor > 0) {
				var hold string
				sale, hold = b.foundation.cardOffer(ctx, p)
				saleShown = true
				assessment := hold == holdAssessment
				if sale.Abroad() || assessment {
					page.InvoiceOption = false
				}
				if cardOption || sale.Abroad() || assessment {
					page.CardOption, page.CardHold = cardOption && hold == "", hold
					page.CardCountryHold = hold != ""
				}
			}
			if internalOption {
				page.OfferVAT = ""
			} else if saleShown && page.SharedProposal != nil && page.CardHold == "" {
				// The order page keeps the prices with VAT while the customer cannot order yet.
				page.OfferVAT = sale.offerNote(page.Lang, *page.SharedProposal, page.Launch)
			}
			hostedOrder := page.Order == nil && !internalOption && proposal != nil && proposal.MonthlyMinor > 0
			page.OrderTerms, page.OrderTermsHash = b.foundation.termsForOrder(language(r), hostedOrder, proposal)
			page.ProcessingAgreementMissing = hostedOrder && intakeOpen && page.OrderTerms == nil
			page.OrderIntakePaused = !intakeOpen && page.Order == nil && proposal != nil && (proposal.OneTimeMinor > 0 || proposal.MonthlyMinor > 0)
			if intakeOpen && page.Order == nil && proposal != nil {
				page.checkoutAddons(r.URL.Query(), *proposal)
				if cardOption && !b.foundation.cardPaceReady(ctx) {
					if !page.InvoiceOption {
						page.withoutPace()
					} else if page.CheckoutPace() != nil {
						page.CardOption = false
					}
				}
				if saleShown && page.OrderProposal != nil {
					page.VATChanged = r.URL.Query().Get("vat") == "changed"
				}
				if sale.Abroad() {
					page.withoutPace()
				}
				if saleShown && page.OrderProposal != nil && page.CardHold == "" {
					if err := page.applyVAT(ctx, b.foundation, sale); err != nil {
						page.CardOption, page.CardHold = false, saleHold(err)
					}
				}
				page.CardCountryHold = page.CardHold != ""
				page.localizeCheckout()
				if page.OrderAcceptance != "" && !page.EditingAddons {
					checkout := checkoutContact{request: id, addons: page.OrderAddons}
					page.ContactEditURL = b.visible("/portal/contact?" + checkout.contactQuery(page.Lang))
					if !internalOption && page.OrderTerms != nil {
						client, err := b.foundation.requestClient(ctx, p)
						if err == nil {
							page.MissingDetails, err = missingContactDetails(ctx, b.foundation.pool, client)
						}
						if err != nil {
							b.triageError(w, r, err)
							return
						}
					}
				}
			}
		}
	}
	if hosting {
		if page.Hosting, err = b.foundation.readClientHosting(r.Context(), b.principal(r.Context()), id, included); err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	page.Cancellable = cancellable && receipt.Closed == nil && !receipt.Ordered && !receipt.suggestion
	// The complete page is buffered, so a customer who signed out or left while
	// the last release check waited receives none of it.
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	page.Client, err = workspaceDisplayName(ctx, b.foundation.pool, client)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if page.Order != nil && (page.Order.Withdrawable() || page.PaceChange != nil && len(page.PaceChange.Notices) > 0) {
		// A missing contact name must not prevent a customer from withdrawing.
		if contact, scopedClient, err := b.foundation.readContactScoped(ctx, p); err == nil && scopedClient == client {
			page.WithdrawalName = contact.Name
		}
	}
	if len(rows) > 0 && (id == "" || sharing && (page.SharedProposal == nil || acceptance && !page.CanDecline)) {
		page.RecordedStages, err = b.foundation.readRequestStages(ctx, client, rows)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if acceptance && page.LeadWithDecline() && !b.agentView {
		decline, err := b.foundation.readProposalDeclineReceipt(ctx, p, client, id, page.SharedProposal.Version)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		page.DeclineReceiptAvailable = decline.ProposalVersion != 0
	}
	if receipt.Ordered {
		if receipt.Product == "website" && b.foundation.websiteMaterialsReady(ctx) {
			if page.MaterialsOffered, err = websiteMaterialsOffered(ctx, b.foundation.pool, id, client); err != nil {
				b.triageError(w, r, err)
				return
			}
		}
		agreement, agreementErr := b.foundation.readCustomerOrderAgreement(ctx, p, client, id)
		if agreementErr != nil {
			b.triageError(w, r, agreementErr)
			return
		}
		page.OriginalAgreement = agreement != ""
		if agreement == "" {
			if page.OtherBuyer, err = b.foundation.agreementHeldByAnother(ctx, p, client, id); err != nil {
				b.triageError(w, r, err)
				return
			}
		}
		page.PaceAgreementID, _, err = b.foundation.readCustomerPaceAgreement(ctx, p, client, id, "")
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		if page.View == "receipt" && b.foundation.projectProgressReady(ctx) {
			page.Progress, err = readProjectProgressPage(ctx, b.foundation.pool, id, client, p)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
			if page.Order != nil && page.Order.Completed != nil {
				// The work can stop in any state; the project is completed all the same.
				page.Progress.Status = ""
			}
			page.Progress.Answerable = page.Progress.awaitsAnswer()
			if b.foundation.websiteReady(ctx) {
				if page.Progress.Website, err = readHostedWebsite(ctx, b.foundation.pool, id, client, p, false); err != nil {
					b.triageError(w, r, err)
					return
				}
				page.ApplicationReachability = page.Progress.Website != nil && b.foundation.applicationReachabilityEnabled(ctx, receipt.Product)
			}
			if page.Domain, err = b.foundation.readDomainConnection(ctx, p, id, client); err != nil {
				b.triageError(w, r, err)
				return
			}
			if b.foundation.projectCodeReady(ctx) && b.foundation.collectionEnabled(ctx) {
				var selected codeSelection
				selected, page.Progress.CodeHandoff, err = readCollection(ctx, b.foundation.pool, p, client, id, false)
				if err != nil {
					b.triageError(w, r, err)
					return
				}
				page.CodeOffered = selected.repository != ""
			} else if page.Progress.Handoff != nil {
				if page.CodeOffered, err = b.foundation.projectCodeOffered(ctx, p, client, id); err != nil {
					b.triageError(w, r, err)
					return
				}
			}
			if page.CodeOffered {
				if page.Progress.ContentStatus, err = b.foundation.customerProjectContent(ctx, p, client, id); err != nil {
					b.triageError(w, r, err)
					return
				}
			}
			if b.foundation.newsReady(ctx) {
				languages, err := readNewsLanguages(ctx, b.foundation.pool, id, client)
				if err != nil {
					b.triageError(w, r, err)
					return
				}
				page.NewsOffered = languages != ""
				page.HoursOffered = page.NewsOffered && receipt.Closed == nil && b.foundation.hoursReady(ctx)
			}
			if page.Progress.Handoff != nil || page.Progress.Status != "" {
				page.Intro = ""
			}
		}
	}
	if receipt.ID != "" {
		page.ProjectReview = b.foundation.workPauseReady(ctx) && receipt.ProjectOrder == "" && !receipt.Ordered && receipt.Closed == nil
		page.WorkPaused, err = b.foundation.customerWorkPaused(ctx, p, receipt.ID)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if err = b.foundation.loadWorkReplies(ctx, p, &page); err != nil {
		b.triageError(w, r, err)
		return
	}
	if page.View == "receipt" && !b.agentView {
		page.Deliveries, err = b.foundation.deliveryViews(ctx, p, id, client, page.Lang, false)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		page.Questions, err = b.foundation.questionViews(ctx, p, id, client, false)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		if page.AwaitingDelivery() || page.AwaitingQuestion() {
			// An earlier update must not compete with the current question or delivery.
			if page.Order != nil {
				page.Progress.Status = "awaiting-input"
			}
			page.Progress.Answerable = false
		}
		if receipt.Ordered && receipt.ProjectOrder == "" && p.viewer == nil && b.foundation.suggestionsReady(ctx) {
			// Keep the published change from an email within the page limit.
			// Only the authenticated POST can ask for an undo.
			focus, parseErr := strconv.ParseInt(r.URL.Query().Get("change"), 10, 64)
			if parseErr != nil || focus < 1 {
				focus = 0
			}
			page.Suggestions, err = b.foundation.suggestionsAt(ctx, p, id, focus)
			if err != nil {
				b.triageError(w, r, err)
				return
			}
		}
	}
	if err = b.foundation.loadProjectQueue(ctx, p, client, &page); err != nil {
		b.triageError(w, r, err)
		return
	}
	if page.View == "receipt" {
		page.selectBillingEnd(r.URL.Query().Get("end"))
	}
	var html bytes.Buffer
	page.ReportFaults = (page.PaceProject != nil || receipt.ProjectOrder != "") && b.foundation.workReviewReady(ctx)
	if b.templates().ExecuteTemplate(&html, "requests.html", page) != nil ||
		page.ProjectReview && !b.foundation.workPauseReady(ctx) ||
		(page.DeclineReceiptAvailable && !b.foundation.acceptanceReady(ctx)) ||
		!b.foundation.workRepliesCurrent(ctx, &page) ||
		(len(page.Deliveries) > 0 && !b.foundation.deliveryReady(ctx)) ||
		(len(page.Questions.Rows) > 0 && !b.foundation.questionsReady(ctx)) ||
		(page.Suggestions.Visible() && !b.foundation.suggestionsReady(ctx)) ||
		(page.Suggestions.AutoAvailable && !b.foundation.automaticReady(ctx)) ||
		(page.Suggestions.SourceRepository != "" && !b.foundation.applicationChoices(ctx)) ||
		(page.Progress.Website != nil && !b.foundation.websiteReady(ctx)) ||
		(page.Domain != nil && !b.foundation.hostedDomainReady(ctx)) ||
		(page.PaceProject != nil && !b.foundation.paceWorkEnabled(ctx)) ||
		(page.Progress.HasActivity() && !b.foundation.projectProgressReady(ctx)) || (page.CodeOffered && !b.foundation.projectCodeReady(ctx)) ||
		(page.Progress.ContentStatus != "" && !b.foundation.contentInventoryEnabled(ctx)) || (page.NewsOffered && !b.foundation.newsReady(ctx)) ||
		(page.HoursOffered && !b.foundation.hoursReady(ctx)) ||
		(page.MaterialsOffered && !b.foundation.websiteMaterialsReady(ctx)) ||
		(page.Hosting != nil && !b.foundation.hostingCoverageReady(ctx)) || (included && !b.foundation.includedTasksReady(ctx)) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	b.writeRequestDocument(w, r, http.StatusOK, &html, snapshot, client)
}

func (b *browser) submitRequest(w http.ResponseWriter, r *http.Request) {
	b.sendRequest(w, r, func(w http.ResponseWriter, r *http.Request, client string) (projectRequest, bool) {
		d, inputErrors := parseProjectRequestFields(r, false, introductionFields...)
		if d.ProjectOrder == "" {
			introduction := parseIntroduction(r.PostForm)
			d.introduction = &introduction
			needed, err := b.foundation.introductionNeeded(r.Context(), b.foundation.pool, client)
			if err != nil {
				b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
				return projectRequest{}, false
			}
			inputErrors.Introduction = needed && len(introduction.Errors()) > 0
		}
		if inputErrors != (requestInputErrors{}) {
			if !opaqueRequestID.MatchString(d.Key) {
				d.Key = secret()
			}
			b.renderNewRequest(w, r, 400, d, "invalid", inputErrors)
			return projectRequest{}, false
		}
		d.lang = language(r)
		return d, true
	})
}

// sendRequest saves the request that read returns. read answers a form it refuses itself.
func (b *browser) sendRequest(w http.ResponseWriter, r *http.Request, read func(http.ResponseWriter, *http.Request, string) (projectRequest, bool)) {
	ctx, cancel, p, check, current := b.captureProposalResponse(r, "client")
	defer cancel()
	if !current {
		b.render(w, r, 403, "error", "", "")
		return
	}
	r = r.WithContext(ctx)
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.render(w, r, 403, "error", "", "")
		return
	}
	d, valid := read(w, r, client)
	if !valid {
		return
	}
	saved, err := b.foundation.persistRequest(ctx, p, d, check)
	if errors.Is(err, errRequestContact) {
		b.renderNewRequest(w, r, 409, d, "", requestInputErrors{})
		return
	}
	if errors.Is(err, errRequestConflict) {
		b.renderRequests(w, r, 409, "conflict", projectRequest{}, nil, "conflict")
		return
	}
	if errors.Is(err, errIntroductionMissing) {
		// The form for an existing project does not ask, and the question can be turned on
		// after a form was checked. Both continue here, with what the customer wrote kept.
		if d.introduction == nil {
			d.introduction = &customerIntroduction{Checked: true}
		}
		b.renderNewRequest(w, r, 400, d, "invalid", requestInputErrors{Introduction: true})
		return
	}
	if errors.Is(err, errRequestInProgress) {
		b.renderNewRequest(w, r, 409, d, "in-progress", requestInputErrors{})
		return
	}
	if errors.Is(err, errSignUpRequestLimit) {
		b.renderNewRequest(w, r, 409, d, "new-customer-limit", requestInputErrors{})
		return
	}
	if errors.Is(err, errPaceRequestLimit) {
		b.renderNewRequest(w, r, 409, d, "feature-limit", requestInputErrors{})
		return
	}
	if errors.Is(err, errPaceProjectUnavailable) {
		d.ProjectOrder = ""
		b.renderNewRequest(w, r, 409, d, "project-unavailable", requestInputErrors{})
		return
	}
	if errors.Is(err, ErrDenied) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	if err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	http.Redirect(w, r, "/portal/requests/"+saved.ID+"?lang="+language(r), http.StatusSeeOther)
}

type requestPageData struct {
	pageData
	ApplicationReachability bool
	DeclineReceiptAvailable bool
	DeclineFeedback         bool

	Deliveries        []deliveryView
	Questions         questionHistory
	Suggestions       suggestionPanel
	Progress          projectProgressPage
	CodeOffered       bool // the customer can download the project's code
	NewsOffered       bool // the customer can write news for the website
	HoursOffered      bool // the customer can change the website opening hours
	MaterialsOffered  bool // the customer can save materials for the website order
	IntakeOffered     bool
	Domain            *domainConnection
	View, FormError   string
	InputErrors       requestInputErrors
	Introduction      *customerIntroduction // a new customer is asked who they are
	SaysWhatIsNext    bool                  // the receipt says that we look at the project first
	Request           projectRequest
	Requests          []projectRequest
	HistoryNewer      string
	HistoryOlder      string
	RecordedStages    map[string]requestStage
	ProjectOptions    []paceProjectOption
	PaceProject       *paceProjectOption
	PaceRequests      []projectRequest
	ReportFaults      bool
	WorkPaused        bool
	Introduce         bool
	KeepDraft         bool
	ProjectReview     bool
	WorkReplies       []customerWorkReply
	SharedProposal    *projectProposal
	Review            *proposalReview
	Acceptances       []proposalAcceptance
	CanAccept         bool
	CanDecline        bool
	AcceptanceHeld    bool
	AcceptanceEnabled bool
	DeliveryMissing   bool
	UpdateTermsHold   bool
	ScheduleHold      bool        // the shared hosting offer lacks its processing schedule
	MissingDetails    contactGaps // what the customer must add before ordering
	BillingEnabled    bool
	InternalOption    bool
	OrderIntakePaused bool
	InvoiceOption     bool
	CardOption        bool
	InvoiceLinks      bool // card billing is on, so the invoices can be opened
	CardCountryHold   bool
	CardHold          string       // why the customer cannot pay by card: see cardOffer and saleHold
	VAT               saleVAT      // how the order would be taxed
	OfferVAT          string       // says whether the prices of the shared offer include VAT
	VATChanged        bool         // the prices or VAT changed after the customer saw them
	PricedAddons      []orderAddon // OrderAddons at the prices the order would have
	Order             *projectOrder
	WithdrawalName    string
	OriginalAgreement bool
	// OtherBuyer explains to the other members why there is no link.
	OtherBuyer        bool
	PaceAgreementID   string
	OrderAcceptance   string
	OrderProposal     *projectProposal
	OrderTerms        *orderTermsCopy
	OrderTermsHash    string
	Checkouts         []orderCheckout
	PaymentReturned   string // the payment the customer came back from; a hint for the text, never proof
	CheckoutRestart   bool
	Launch            *launchPlace  // the launch discount an order would get now
	LaunchEnded       bool          // the last launch place went, or the offer ended, before the client's order
	AddonChoices      []addonChoice // the add-ons the client can choose, with the current choice
	OrderAddons       []orderAddon  // the chosen add-ons the order form carries
	ReviewedAddons    []orderAddon  // the last total reviewed before opening the editor
	AddonsInvalid     bool          // the client's add-on choice is not possible; no order form
	EditingAddons     bool          // show the add-on editor without the order action
	ContactEditURL    string
	BillingEndReviews []billingEndReview
	EndReview         *billingEndReview
	BillingEndChanged bool
	PaceChange        *paceChangeReview
	Hosting           *clientHosting
	Cancellable       bool // nothing recorded here stands in the way of a cancellation
	Cancellation      requestCancellation

	ProcessingAgreementMissing bool
}

// checkoutAddons retains two selections: the draft shown in the editor and
// the last valid selection restored by Back. The order form uses only OrderAddons.
func (p *requestPageData) checkoutAddons(query url.Values, offer projectProposal) {
	var valid bool
	hosting := offer.MonthlyMinor > 0
	p.AddonChoices, p.OrderAddons, valid = selectedAddons(query, p.Request.Product, hosting)
	p.AddonChoices = slices.DeleteFunc(p.AddonChoices, func(c addonChoice) bool { return !offer.allowsAddon(c.Kind) })
	if slices.ContainsFunc(p.OrderAddons, func(a orderAddon) bool { return !offer.allowsAddon(a.Kind) }) {
		p.OrderAddons, valid = nil, false
	}
	p.PricedAddons = p.OrderAddons
	p.AddonsInvalid = !valid
	p.EditingAddons = !valid || (len(p.AddonChoices) > 0 && query.Get("edit-addons") == "1")
	p.ReviewedAddons = p.OrderAddons
	if p.EditingAddons && query.Has("reviewed-addons") {
		p.ReviewedAddons = nil
		if prior := query.Get("reviewed-addons"); prior != "" {
			p.ReviewedAddons, _ = parseAddons(strings.Split(prior, ","), p.Request.Product, hosting)
		}
	}
}

// Build the language link after the billing country has filtered the choices.
func (p *requestPageData) localizeCheckout() {
	localized := url.Values{}
	if p.VATChanged {
		localized.Set("vat", "changed")
	}
	if p.OrderAcceptance != "" && p.LaunchEnded && p.Launch == nil {
		localized.Set("launch", "ended")
	}
	for _, choice := range p.AddonChoices {
		if choice.Selected {
			localized.Add("addon", choice.ID)
			localized.Set("units-"+choice.ID, strconv.Itoa(choice.Quantity))
		}
	}
	if p.EditingAddons {
		localized.Set("edit-addons", "1")
		localized.Set("reviewed-addons", p.ReviewedAddonValues())
	}
	if len(localized) > 0 {
		p.LanguageURL += "&" + localized.Encode()
	}
	if localized.Has("vat") || localized.Has("launch") {
		p.LanguageURL += "#portal-order"
	}
}

type checkoutAddonGroups struct {
	Paces  []addonChoice
	Extras []addonChoice
}

func (p requestPageData) CheckoutAddonGroups() checkoutAddonGroups {
	var groups checkoutAddonGroups
	var selected int
	for _, choice := range p.AddonChoices {
		if choice.Tier == "" {
			groups.Extras = append(groups.Extras, choice)
			continue
		}
		groups.Paces = append(groups.Paces, choice)
		if choice.Selected {
			selected++
		}
	}
	// A link with conflicting tiers needs a new, explicit choice.
	if selected > 1 {
		for i := range groups.Paces {
			groups.Paces[i].Selected = false
		}
	}
	return groups
}

// ReviewedAddonValues carries the last reviewed selection between editor requests.
func (p requestPageData) ReviewedAddonValues() string {
	values := make([]string, 0, len(p.ReviewedAddons))
	for _, addon := range p.ReviewedAddons {
		values = append(values, addon.Value())
	}
	return strings.Join(values, ",")
}

// Current and CancelledRequests split the customer's list.
func (p requestPageData) Current() []projectRequest { return p.requests(false) }

func (p requestPageData) CancelledRequests() []projectRequest { return p.requests(true) }

func (p requestPageData) requests(cancelled bool) []projectRequest {
	var result []projectRequest
	for _, d := range p.Requests {
		isCancelled := d.Cancelled() != nil || p.RecordedStages[d.ID] == "request-cancelled"
		if isCancelled == cancelled {
			result = append(result, d)
		}
	}
	return result
}

// Only a verified project delivery asks for confirmation. A fix can be
// reported as a problem, but never needs the customer's approval.
func (p requestPageData) AwaitingDelivery() bool {
	return slices.ContainsFunc(p.Deliveries, func(d deliveryView) bool {
		return d.Class == "project" && d.State == "waiting"
	})
}

func (p requestPageData) AwaitingQuestion() bool {
	return slices.ContainsFunc(p.Questions.Rows, func(q questionView) bool {
		return q.State == "waiting" && q.Question != "" && q.Answer == "" && q.Answered == nil
	})
}

// A ready preview may be declined even after the paid period ends.
// Never prompt for an unverified preview or a choice already recorded.
func (p requestPageData) AwaitingSuggestion() bool {
	return p.Suggestions.Owner && slices.ContainsFunc(p.Suggestions.Items, func(item suggestionView) bool {
		return item.State == "ready" && item.Preview.URL != "" && item.Copy(p.Lang).What != ""
	})
}

// ReceiptStage describes the recorded commercial step using this page's
// authorized records. Payment and delivery have separate evidence.
func (p requestPageData) ReceiptStage() string {
	stage := p.receiptStage()
	if p.ReportFaults && stage == "feature-received" {
		return requestStage("request-received").Label(p.Lang)
	}
	if stage == "order-recorded" && p.Progress.Status.Visible(p.WorkPaused) {
		return p.Progress.Status.Label(p.Lang)
	}
	return stage.Label(p.Lang)
}

// AwaitsDecision tells the customer what happens after a request has been sent.
func (p requestPageData) AwaitsDecision() bool {
	return p.SaysWhatIsNext && p.View == "receipt" && p.Request.Closed == nil && (p.receiptStage() == "request-received" || p.receiptStage() == "request-updated")
}

func (p requestPageData) LeadWithAcceptance() bool {
	return p.View == "receipt" && p.receiptStage() == "proposal-accepted"
}

func (p requestPageData) LeadWithDecline() bool {
	return p.View == "receipt" && p.receiptStage() == "proposal-declined"
}

func (p requestPageData) receiptStage() requestStage {
	switch {
	case p.Request.Cancelled() != nil:
		return "request-cancelled"
	case p.Request.FinishedFeature() != nil:
		return "request-closed"
	case p.Request.ProjectOrder != "":
		return "feature-received"
	case p.Order != nil && p.Order.Withdrawn != nil:
		return "order-withdrawn"
	case p.Order.DeliveryStage(p.Progress) != "":
		return p.Order.DeliveryStage(p.Progress)
	case p.Order != nil:
		return "order-recorded"
	case slices.ContainsFunc(p.Acceptances, func(a proposalAcceptance) bool { return a.Current }):
		return "proposal-accepted"
	case p.SharedProposal != nil && slices.Contains(p.Request.DeclinedVersions, int32(p.SharedProposal.Version)):
		return "proposal-declined"
	case p.SharedProposal != nil:
		return "proposal-ready"
	case p.RecordedStages[p.Request.ID] == "proposal-withdrawn":
		return "proposal-withdrawn"
	default:
		return requestStage("request-received").forRequest(p.Request)
	}
}

func (p requestPageData) ListStage(d projectRequest) string {
	stage := p.RecordedStages[d.ID].forRequest(d)
	if p.ReportFaults && d.ProjectOrder != "" && d.Closed == nil {
		return requestStage("request-received").Label(p.Lang)
	}
	if stage == "" && d.ProjectOrder != "" && d.Closed == nil {
		stage = "feature-received"
	}
	if stage == "" {
		return ""
	}
	return stage.Label(p.Lang)
}

// OrderOneTimeDKK and OrderMonthlyDKK are what the order form's order costs:
// the proposal less any launch discount, plus the chosen add-ons.
func (p requestPageData) OrderOneTimeDKK() int64 {
	one, _ := addonTotals(p.PricedAddons)
	if p.OrderProposal != nil {
		one += p.OrderProposal.OneTimeMinor
	}
	if p.Launch != nil {
		one -= p.Launch.DiscountMinor
	}
	return one / 100
}

func (p requestPageData) OrderMonthlyDKK() int64 {
	return p.orderMonthlyMinor() / 100
}

// OrderMonthlyWithPaceDKK is the monthly total once the chosen Pace runs.
func (p requestPageData) OrderMonthlyWithPaceDKK() int64 {
	if pace := p.CheckoutPace(); pace != nil {
		return p.OrderMonthlyDKK() + pace.TotalDKK()
	}
	return p.OrderMonthlyDKK()
}

func (p requestPageData) orderMonthlyMinor() int64 {
	_, monthly := addonTotals(p.IncludedAddons())
	if p.OrderProposal != nil {
		monthly += p.OrderProposal.MonthlyMinor
	}
	return monthly
}

// MonthlyBillingCutoffs explains the billing months for the payment methods
// on offer. Each recurring price carries its own duration and cancellation terms.
func (p requestPageData) MonthlyBillingCutoffs() string {
	if p.orderMonthlyMinor() == 0 || (!p.InvoiceOption && !p.CardOption) {
		return ""
	}
	return monthlyBillingCutoffs(p.Lang, p.InvoiceOption, p.CardOption)
}

// MonthlyAmountTerm is shown beside each monthly amount in the checkout. The
// confirmation states the same start and end rule, but names where the
// request is, because an email is read away from it.
func (p requestPageData) MonthlyAmountTerm(addon bool) string {
	if p.orderMonthlyMinor() == 0 || (!p.InvoiceOption && !p.CardOption) {
		return ""
	}
	return monthlyAmountTerm(p.Lang, addon, false)
}

// OrderDeliveryWindow uses the confirmation's own wording. A new project order
// requires the request to start early, so its window runs from the order.
func (p requestPageData) OrderDeliveryWindow() string {
	if p.OrderProposal == nil {
		return ""
	}
	return deliveryWindow(p.Lang, p.OrderProposal.Service.DeliveryDays, true)
}

func (b *browser) renderNewRequest(w http.ResponseWriter, r *http.Request, status int, draft projectRequest, problem string, inputErrors requestInputErrors) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.render(w, r, 403, "error", "", "")
		return
	}
	b.renderRequestDraft(w, r.WithContext(ctx), status, draft, problem, inputErrors, snapshot, nil)
}

func (b *browser) renderRequestDraft(
	w http.ResponseWriter, r *http.Request, status int, draft projectRequest, problem string,
	inputErrors requestInputErrors, snapshot durableResponseSnapshot, source *repositoryPreviewSource,
) {
	ctx := r.Context()
	tasks := b.clientTasks(ctx, "requests")
	tasks.Current = "location"
	enabled := b.foundation.paceWorkEnabled(ctx)
	p := b.principal(ctx)
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.render(w, r, 403, "error", "", "")
		return
	}
	page := b.requestPage(r, "new", draft, nil, problem)
	if source != nil {
		// cspell:words usendte
		page.Intro = page.Words("Review the unsent request before you send it.", "Gennemgå den usendte forespørgsel, før du sender den.")
		page.LanguageURL = b.visible(repositoriesPath) + "?lang=" + page.Words("da", "en")
	}
	page.InputErrors = inputErrors
	page.ClientTasks = tasks
	page.Introduction, err = b.foundation.draftIntroduction(ctx, p, client, draft.introduction)
	if err == nil {
		page.Client, err = workspaceDisplayName(ctx, b.foundation.pool, client)
	}
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if enabled {
		page.ProjectOptions, err = b.foundation.readPaceProjectOptions(ctx, client, projectRequest{})
		if err != nil {
			b.render(w, r, 503, "unavailable", "", "")
			return
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		// Match the link against this workspace's current options. Never
		// silently turn an unavailable project into a request for an offer.
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil || !page.selectPaceProject(query) {
			http.NotFound(w, r)
			return
		}
	}
	var body bytes.Buffer
	if b.foundation.workPauseReady(ctx) {
		page.Introduce, err = b.foundation.needsContact(ctx, b.foundation.pool, client)
		if err != nil {
			b.render(w, r, 503, "unavailable", "", "")
			return
		}
	}
	page.KeepDraft = page.Introduce && r.Method == http.MethodPost
	page.ReportFaults = len(page.ProjectOptions) > 0 && b.foundation.workReviewReady(ctx)
	page.IntakeOffered = r.Method != http.MethodPost && !page.Introduce && page.Introduction == nil && !b.agentView && !inCompanyWorkspace(ctx) && b.foundation.hostingIntakeReady(ctx)
	if b.templates().ExecuteTemplate(&body, "requests.html", page) != nil ||
		!b.foundation.workRepliesCurrent(ctx, &page) ||
		(page.Introduce && !b.foundation.workPauseReady(ctx)) ||
		(page.IntakeOffered && !b.foundation.hostingIntakeReady(ctx)) ||
		(enabled && !b.foundation.paceWorkEnabled(ctx)) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	if source != nil && !b.repositoryPreviewCurrent(ctx, snapshot.original.principal, client, *source) {
		http.NotFound(w, r)
		return
	}
	b.writeRequestDocument(w, r, status, &body, snapshot, client)
}

func (b *browser) writeRequestDocument(w http.ResponseWriter, r *http.Request, status int, body *bytes.Buffer, snapshot durableResponseSnapshot, client string) {
	if !b.durableSnapshotAllowed(r.Context(), snapshot, client, "client", b.foundation.pool) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

func (b *browser) renderRequests(w http.ResponseWriter, r *http.Request, status int, view string, d projectRequest, rows []projectRequest, problem string) {
	page := b.requestPage(r, view, d, rows, problem)
	if status == http.StatusConflict {
		b.requestRefusal(r, &page)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = b.templates().ExecuteTemplate(w, "requests.html", page)
}

// requestRefusal links only to the selection, never back to a submitted
// payment or consent. An offer review can use the same notices before ordering.
func (b *browser) requestRefusal(r *http.Request, page *requestPageData) {
	var choices, anchor string
	if _, order := submittedOrder(r); order {
		b.refusalPage(&page.pageData, r, orderRefused)
		selection := submittedCheckout(r).selection(page.Lang)
		selection.Del("lang")
		choices = selection.Encode()
		switch page.View {
		case "update-terms-acknowledgement":
			anchor = "#update-acknowledged"
		case "update-terms-mismatch":
			anchor = "#checkout-project-title"
		case "terms-not-accepted":
			anchor = "#terms-accepted"
		case "project-start-required":
			anchor = "#early-start"
		case "checkout-pace-start":
			page.CardOption = r.PostForm.Get("collection") == "card"
			anchor = "#checkout-pace-early-start"
		}
	} else if page.View == "pace-change-terms" || page.View == "pace-change-start" {
		// The order already exists. Return to this plan's review on that order.
		b.refusalPage(&page.pageData, r, paceChangeRefused)
		choices = "pace=" + url.QueryEscape(r.PostForm.Get("pace"))
		anchor = "#pace-early-start"
		if page.View == "pace-change-terms" {
			anchor = "#pace-terms-accepted"
		}
	} else {
		return
	}
	if choices != "" {
		page.RetryURL += "&" + choices
		page.LanguageURL += "&" + choices
	}
	page.RetryURL += anchor
}

// cspell:words fakturaland
func (b *browser) requestPage(r *http.Request, view string, d projectRequest, rows []projectRequest, problem string) requestPageData {
	page := requestPageData{pageData: b.data(r, "requests", "", nosurf.Token(r)), View: view, FormError: problem, Request: d, Requests: rows}
	if view == "review" || view == "acceptance-conflict" || view == "decline-conflict" || view == "pace-country" {
		other := "da"
		if page.Lang == "da" {
			other = "en"
		}
		path := "/portal/requests"
		if opaqueRequestID.MatchString(d.ID) {
			path += "/" + d.ID
		}
		page.LanguageURL = b.visible(path) + "?lang=" + other
	}
	page.Title = "Your project requests"
	page.Intro = "Tell us what you would like to build. Sending a request is free and does not start paid work."
	if page.Lang == "da" {
		page.Title = "Dine projektforespørgsler"
		page.Intro = "Fortæl os, hvad du gerne vil bygge. Det er gratis at sende en forespørgsel og starter ikke betalt arbejde."
	}
	if view == "pace-country" {
		page.Title, page.Intro = "Your order has not changed", "You can only order Pace if your billing country is Denmark."
		if page.Lang == "da" {
			page.Title, page.Intro = "Din ordre er ikke ændret", "Du kan kun bestille Pace, når dit fakturaland er Danmark."
		}
	}
	if view == "cancel" || view == "cancel-refused" {
		page.Title, page.Intro = "Cancel this request?", "Read what it means before you confirm. Nothing is cancelled until then."
		if page.Lang == "da" {
			page.Title, page.Intro = "Annuller forespørgslen?", "Læs, hvad det betyder, før du bekræfter. Intet er annulleret før da."
		}
	}
	return page
}
