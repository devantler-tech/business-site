package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type proposalReview struct {
	Key, Hash string
	Event     int
	Expires   time.Time
	Proposal  projectProposal
	Declined  bool
}

type proposalAcceptance struct {
	ID       string
	Event    int
	Recorded time.Time
	Current  bool
	Proposal projectProposal
}

// acceptanceReady requires the independent consent gate and every sharing prerequisite.
func (s *Foundation) acceptanceReady(ctx context.Context) bool {
	if !s.sharingReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-proposal-acceptance", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx)
}

// proposalContentHash binds the typed, normalized stored content, not browser
// assertions or ambiguous delimiter concatenation. It is not a legal signature.
func proposalContentHash(d projectProposal) (string, error) {
	if d.Processing != (processingSchedule{}) && (d.MonthlyMinor <= 0 || d.Service.Kind == proposalServiceAppointment || !d.Processing.complete()) {
		return "", errProposalConflict
	}
	if d.ContentFormat == 2 {
		hash, err := serviceProposalContentHash(d)
		if err != nil {
			return "", err
		}
		return d.Processing.bind(hash)
	}
	if d.ContentFormat < 0 || d.ContentFormat > 1 || d.Service != (proposalServiceTerms{}) {
		return "", errProposalConflict
	}
	content := struct {
		Scope, Deliverables, Currency, OneTimeTerms, MonthlyTerms string
		OneTimeMinor, MonthlyMinor                                int64
	}{d.Scope, d.Deliverables, d.Currency, d.OneTimeTerms, d.MonthlyTerms, d.OneTimeMinor, d.MonthlyMinor}
	data, err := json.Marshal(content)
	if err != nil {
		return "", errTriageStorage
	}
	sum := sha256.Sum256(data)
	return d.Processing.bind(hex.EncodeToString(sum[:]))
}

// beginClientProposalWrite locks the request before current client membership,
// independently of the operator-only writer. Rebinding while waiting denies.
func (s *Foundation) beginClientProposalWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, error) {
	if !s.acceptanceReady(ctx) {
		return nil, "", ErrDenied
	}
	bound, err := s.requestClient(ctx, p)
	if err != nil {
		return nil, "", ErrDenied
	}
	if !opaqueRequestID.MatchString(id) {
		return nil, "", pgx.ErrNoRows
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, "", errTriageStorage
	}
	handedOff := false
	defer func() {
		if !handedOff {
			rollbackProposalWrite(ctx, tx)
		}
	}()
	if err = lockProposalRequest(ctx, tx, id); err != nil {
		return nil, "", err
	}
	var client string
	if err = tx.QueryRow(ctx, `SELECT client_id FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='client' AND NOT revoked AND ($3='' OR incarnation::text=$3) FOR SHARE`, p.issuer, p.subject, p.membershipIncarnation).Scan(&client); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", ErrDenied
		}
		return nil, "", errTriageStorage
	}
	if client != bound || ctx.Err() != nil || !time.Now().Before(p.expires) {
		return nil, "", ErrDenied
	}
	var owned string
	if err = tx.QueryRow(ctx, `SELECT id FROM portal_requests WHERE id=$1 AND client_id=$2`, id, client).Scan(&owned); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", pgx.ErrNoRows
		}
		return nil, "", errTriageStorage
	}
	handedOff = true
	return tx, client, nil
}

// currentProposalReview uses the latest explicit share or withdrawal. A private
// draft does not change it, and a cancelled request has no current offer.
func currentProposalReview(ctx context.Context, tx pgx.Tx, id, client string) (proposalReview, error) {
	var review proposalReview
	cancelled, err := requestCancelled(ctx, tx, id, client)
	if err != nil {
		return proposalReview{}, err
	}
	if cancelled {
		return proposalReview{}, errProposalConflict
	}
	var selected int
	var action string
	err = tx.QueryRow(ctx, `SELECT event,proposal_version,action FROM portal_proposal_visibility
 WHERE request_id=$1 AND client_id=$2 ORDER BY event DESC LIMIT 1`, id, client).Scan(&review.Event, &selected, &action)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposalReview{}, errProposalConflict
	}
	if err != nil {
		return proposalReview{}, errTriageStorage
	}
	if action != "share" {
		return proposalReview{}, errProposalConflict
	}
	d, err := scanProposal(tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM portal_proposals p WHERE p.request_id=$1 AND p.client_id=$2 AND p.version=$3`, id, client, selected))
	if err != nil {
		return proposalReview{}, errTriageStorage
	}
	d.Key, d.Expected = "", 0
	hash, err := proposalContentHash(d)
	if err != nil {
		return proposalReview{}, err
	}
	if d.ContentFormat == 2 && hash != d.ContentSHA256 {
		return proposalReview{}, errProposalConflict
	}
	review.Proposal, review.Hash = d, hash
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_proposal_declines
 WHERE request_id=$1 AND client_id=$2 AND proposal_version=$3)`, id, client, selected).Scan(&review.Declined); err != nil {
		return proposalReview{}, errTriageStorage
	}
	return review, nil
}

// currentProposalAcceptance checks consent for the current shared proposal
// while the caller holds the request lock.
func currentProposalAcceptance(ctx context.Context, tx pgx.Tx, id, client string) (proposalReview, string, error) {
	review, err := currentProposalReview(ctx, tx, id, client)
	if err != nil {
		return proposalReview{}, "", err
	}
	var acceptance string
	err = tx.QueryRow(ctx, `SELECT id FROM portal_proposal_acceptances WHERE request_id=$1 AND client_id=$2 AND proposal_version=$3 AND visibility_event=$4 AND content_hash=$5`, id, client, review.Proposal.Version, review.Event, review.Hash).Scan(&acceptance)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposalReview{}, "", errProposalConflict
	}
	if err != nil {
		return proposalReview{}, "", errTriageStorage
	}
	return review, acceptance, nil
}

func (s *Foundation) commitClientProposal(ctx context.Context, p Principal, tx pgx.Tx, deadline time.Time) error {
	return s.commitClientProposalGuarded(ctx, p, tx, deadline, nil)
}

func (s *Foundation) commitClientProposalGuarded(ctx context.Context, p Principal, tx pgx.Tx, deadline time.Time, guard func() error) error {
	if !s.acceptanceReady(ctx) || ctx.Err() != nil || !time.Now().Before(p.expires) || (!deadline.IsZero() && !time.Now().Before(deadline)) {
		return ErrDenied
	}
	if guard != nil {
		if err := guard(); err != nil {
			return err
		}
		now := time.Now()
		if ctx.Err() != nil || !now.Before(p.expires) || (!deadline.IsZero() && !now.Before(deadline)) {
			return ErrDenied
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

// prepareProposalReview mutates only ephemeral review state through an explicit
// POST. A live matching context retains its original, non-extendable deadline.
func (s *Foundation) prepareProposalReview(ctx context.Context, p Principal, id string) (proposalReview, error) {
	tx, client, err := s.beginClientProposalWrite(ctx, p, id)
	if err != nil {
		return proposalReview{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	review, err := currentProposalReview(ctx, tx, id, client)
	if err != nil {
		return proposalReview{}, err
	}
	var accepted bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_proposal_acceptances WHERE request_id=$1 AND client_id=$2 AND proposal_version=$3)`, id, client, review.Proposal.Version).Scan(&accepted); err != nil {
		return proposalReview{}, errTriageStorage
	}
	if accepted || review.Declined {
		return proposalReview{}, errProposalConflict
	}
	var saved proposalReview
	err = tx.QueryRow(ctx, `SELECT context_key,content_hash,visibility_event,proposal_version,expires_at FROM portal_proposal_reviews WHERE request_id=$1 AND client_id=$2 AND client_issuer=$3 AND client_subject=$4`, id, client, p.issuer, p.subject).Scan(&saved.Key, &saved.Hash, &saved.Event, &saved.Proposal.Version, &saved.Expires)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return proposalReview{}, errTriageStorage
	}
	if err == nil && saved.Hash == review.Hash && saved.Event == review.Event && saved.Proposal.Version == review.Proposal.Version && time.Now().Before(saved.Expires) {
		review.Key, review.Expires = saved.Key, saved.Expires
	} else {
		review.Key, review.Expires = secret(), time.Now().Add(10*time.Minute)
		if p.expires.Before(review.Expires) {
			review.Expires = p.expires
		}
		// PostgreSQL stores microseconds. Return its actual deadline so a reuse
		// reads precisely the same value, without rounding the deadline upward.
		if err = tx.QueryRow(ctx, `INSERT INTO portal_proposal_reviews(request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(request_id,client_id,client_issuer,client_subject) DO UPDATE SET context_key=EXCLUDED.context_key,proposal_version=EXCLUDED.proposal_version,visibility_event=EXCLUDED.visibility_event,content_hash=EXCLUDED.content_hash,expires_at=EXCLUDED.expires_at RETURNING expires_at`, id, client, p.issuer, p.subject, review.Key, review.Proposal.Version, review.Event, review.Hash, review.Expires).Scan(&review.Expires); err != nil {
			return proposalReview{}, errTriageStorage
		}
	}
	if err = s.finishProposalResponse(ctx, p, tx, s.acceptanceReady, review.Expires, client, nil); err != nil {
		return proposalReview{}, err
	}
	return review, nil
}

// acceptProposalChecked records one exact decision. After current access checks,
// retries by the original actor return the receipt for that decision.
func (s *Foundation) acceptProposalChecked(ctx context.Context, p Principal, id, key string, check workResponseCheck) (proposalAcceptance, error) {
	if !opaqueRequestID.MatchString(key) {
		return proposalAcceptance{}, errProposalConflict
	}
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.acceptanceReady)
	if err != nil {
		return proposalAcceptance{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	var receipt proposalAcceptance
	var issuer, subject string
	err = tx.QueryRow(ctx, `SELECT id,proposal_version,recorded_at,client_issuer,client_subject FROM portal_proposal_acceptances WHERE request_id=$1 AND client_id=$2 AND context_key=$3`, id, client, key).Scan(&receipt.ID, &receipt.Proposal.Version, &receipt.Recorded, &issuer, &subject)
	if err == nil {
		if err := requireWorkViewer(ctx, tx, viewer); err != nil {
			return proposalAcceptance{}, err
		}
		if issuer != p.issuer || subject != p.subject {
			return proposalAcceptance{}, errProposalConflict
		}
		if err = s.finishProposalResponse(ctx, p, tx, s.acceptanceReady, time.Time{}, viewer.Client, check); err != nil {
			return proposalAcceptance{}, err
		}
		return receipt, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return proposalAcceptance{}, errTriageStorage
	}
	review, err := readDecisionReview(ctx, tx, p, id, client, key)
	if err != nil {
		return proposalAcceptance{}, err
	}
	ready, err := s.proposalDeliveryGate(ctx, review.Proposal, s.acceptanceReady)
	if err != nil {
		return proposalAcceptance{}, err
	}
	ready, err = s.proposalUpdateTermsGate(ctx, review.Proposal, ready)
	if err != nil {
		return proposalAcceptance{}, err
	}
	if err := proposalScheduleGate(client, review.Proposal); err != nil {
		return proposalAcceptance{}, err
	}
	if err := lockProposalAcceptanceMembers(ctx, tx, id, client, review, viewer); err != nil {
		return proposalAcceptance{}, err
	}
	var originalIncarnation any
	if review.Proposal.ContentFormat == 2 {
		originalIncarnation = viewer.Incarnation
	}
	err = tx.QueryRow(ctx, `INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,client_incarnation) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(request_id,client_id,proposal_version) DO NOTHING RETURNING id,recorded_at`, secret(), id, client, p.issuer, p.subject, key, review.Proposal.Version, review.Event, review.Hash, originalIncarnation).Scan(&receipt.ID, &receipt.Recorded)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposalAcceptance{}, errProposalConflict
	}
	if err != nil {
		return proposalAcceptance{}, errTriageStorage
	}
	if err = s.finishProposalResponse(ctx, p, tx, ready, review.Expires, viewer.Client, check); err != nil {
		return proposalAcceptance{}, err
	}
	receipt.Proposal, receipt.Current = review.Proposal, true
	return receipt, nil
}

// readDecisionReview binds a submitted confirmation to the visible offer and
// retains the original deadline for the caller's final commit check.
func readDecisionReview(ctx context.Context, tx pgx.Tx, p Principal, id, client, key string) (proposalReview, error) {
	var saved proposalReview
	err := tx.QueryRow(ctx, `SELECT content_hash,visibility_event,proposal_version,expires_at FROM portal_proposal_reviews
 WHERE request_id=$1 AND client_id=$2 AND client_issuer=$3 AND client_subject=$4 AND context_key=$5`, id, client, p.issuer, p.subject, key).
		Scan(&saved.Hash, &saved.Event, &saved.Proposal.Version, &saved.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposalReview{}, errProposalConflict
	}
	if err != nil {
		return proposalReview{}, errTriageStorage
	}
	review, err := currentProposalReview(ctx, tx, id, client)
	if err != nil {
		return proposalReview{}, err
	}
	if !time.Now().Before(saved.Expires) || saved.Hash != review.Hash || saved.Event != review.Event || saved.Proposal.Version != review.Proposal.Version || review.Declined {
		return proposalReview{}, errProposalConflict
	}
	review.Expires = saved.Expires
	return review, nil
}

// readProposalAcceptances exposes the client's bounded immutable receipts, never
// actor/retry/context metadata or unpublished versions. GET writes no session.
func (s *Foundation) readProposalAcceptances(ctx context.Context, p Principal, id string) ([]proposalAcceptance, bool, error) {
	tx, client, err := s.beginClientProposalWrite(ctx, p, id)
	if err != nil {
		return nil, false, err
	}
	defer rollbackProposalWrite(ctx, tx)
	result, canAccept, err := proposalAcceptanceHistory(ctx, tx, id, client)
	if err != nil {
		return nil, false, err
	}
	if err = s.commitClientProposal(ctx, p, tx, time.Time{}); err != nil {
		return nil, false, err
	}
	return result, canAccept, nil
}

// proposalAcceptanceHistory reads canonical receipts inside an already scoped,
// request-locked transaction. It grants neither client nor operator authority.
func proposalAcceptanceHistory(ctx context.Context, tx pgx.Tx, id, client string) ([]proposalAcceptance, bool, error) {
	current, stateErr := currentProposalReview(ctx, tx, id, client)
	if stateErr != nil && !errors.Is(stateErr, errProposalConflict) {
		return nil, false, stateErr
	}
	rows, err := tx.Query(ctx, `SELECT a.id,a.proposal_version,a.visibility_event,a.recorded_at,p.scope,p.deliverables,p.currency,p.one_time_minor,p.monthly_minor,p.one_time_terms,p.monthly_terms,COALESCE(p.catalogue_one_time_minor,0),COALESCE(p.catalogue_monthly_minor,0),`+proposalServiceColumns+` FROM portal_proposal_acceptances a JOIN portal_proposals p ON p.request_id=a.request_id AND p.client_id=a.client_id AND p.version=a.proposal_version WHERE a.request_id=$1 AND a.client_id=$2 ORDER BY a.proposal_version DESC LIMIT 50`, id, client)
	if err != nil {
		return nil, false, errTriageStorage
	}
	var result []proposalAcceptance
	acceptedCurrent := false
	for rows.Next() {
		var d proposalAcceptance
		q := &d.Proposal
		targets := []any{&d.ID, &q.Version, &d.Event, &d.Recorded, &q.Scope, &q.Deliverables, &q.Currency, &q.OneTimeMinor, &q.MonthlyMinor, &q.OneTimeTerms, &q.MonthlyTerms, &q.CatalogueOneTimeMinor, &q.CatalogueMonthlyMinor}
		if err = rows.Scan(append(targets, proposalServiceScanTargets(q)...)...); err != nil {
			rows.Close()
			return nil, false, errTriageStorage
		}
		d.Current = stateErr == nil && d.Event == current.Event && q.Version == current.Proposal.Version
		acceptedCurrent = acceptedCurrent || d.Current
		result = append(result, d)
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, false, errTriageStorage
	}
	return result, stateErr == nil && !acceptedCurrent && !current.Declined, nil
}

// parseAcceptanceForm admits only native confirmation fields, never scope or prices.
func parseAcceptanceForm(r *http.Request, confirmation bool, optionalFields ...string) (string, bool) {
	if err := r.ParseForm(); err != nil {
		return "", false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 || (name != "csrf_token" && name != "lang" &&
			(!confirmation || (name != "context_key" && name != "confirm" && !slices.Contains(optionalFields, name)))) {
			return "", false
		}
	}
	key := r.PostForm.Get("context_key")
	return key, !confirmation || (opaqueRequestID.MatchString(key) && r.PostForm.Get("confirm") == "yes")
}

// reviewProposal prepares a POST-only context and reauthorizes its private display.
func (b *browser) reviewProposal(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.acceptanceReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	if _, valid := parseAcceptanceForm(r, false); !valid {
		b.acceptanceError(w, r, 400)
		return
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.triageError(w, r, ErrDenied)
		return
	}
	r = r.WithContext(ctx)
	p := b.principal(ctx)
	tasks := b.clientTasks(ctx, "requests")
	tasks.Current = "location"
	review, err := b.foundation.prepareProposalReview(ctx, p, r.PathValue("id"))
	if err != nil {
		b.acceptanceResult(w, r, err)
		return
	}
	// Display SDK waits must precede the final current-membership SQL checkpoint.
	// A new gate evaluation after that read could release a revoked client's data.
	invoiceOption := b.foundation.invoiceBillingReady(r.Context())
	cardOption := b.foundation.cardBillingReady(r.Context())
	var cardHold string
	company, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	// The review names the same price as the offer and the order.
	var launch *launchPlace
	orderOpen := (invoiceOption || cardOption) && company != operatorWorkspace && b.foundation.orderIntakeReady(ctx)
	if orderOpen {
		if launch, err = b.foundation.readLaunchOffer(ctx, p, nil, &review.Proposal); err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	// The company orders internally, so billing countries do not apply to it.
	var offerVAT string
	if company != operatorWorkspace && (review.Proposal.OneTimeMinor > 0 || review.Proposal.MonthlyMinor > 0) {
		sale, hold := b.foundation.cardOffer(r.Context(), p)
		assessment := hold == holdAssessment
		if cardOption || sale.Abroad() || assessment {
			cardHold = hold
		}
		invoiceOption = invoiceOption && !sale.Abroad() && !assessment
		// The order page keeps the prices with VAT while the customer cannot order yet.
		if !orderOpen || cardHold != "" {
			sale = saleVAT{Treatment: vatDanish}
		}
		offerVAT = sale.offerNote(language(r), review.Proposal, launch)
	}
	cardCountryHold := cardHold != ""
	cardOption = cardOption && !cardCountryHold
	_, deliveryErr := b.foundation.proposalDeliveryGate(r.Context(), review.Proposal, b.foundation.acceptanceReady)
	_, updatesErr := b.foundation.proposalUpdateTermsGate(r.Context(), review.Proposal, b.foundation.acceptanceReady)
	declineFeedback := b.foundation.proposalDeclineFeedbackReady(ctx)
	if !b.foundation.acceptanceReady(r.Context()) {
		b.triageError(w, r, ErrDenied)
		return
	}
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	workspace, err := workspaceDisplayName(ctx, b.foundation.pool, client)
	if err != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	rows, err := b.foundation.readRequests(ctx, p, r.PathValue("id"))
	if err != nil || len(rows) != 1 {
		b.triageError(w, r, ErrDenied)
		return
	}
	if rows[0].Cancelled() != nil {
		b.acceptanceError(w, r, 409)
		return
	}
	page := b.requestPage(r, "review", rows[0], nil, "")
	page.Client, page.ClientTasks = workspace, tasks
	page.AcceptanceEnabled = true
	page.CanDecline = true
	page.DeclineFeedback = declineFeedback
	page.DeliveryMissing = errors.Is(deliveryErr, errDeliveryWindowRequired)
	page.UpdateTermsHold = errors.Is(updatesErr, errUpdateTermsRequired)
	page.ScheduleHold = proposalScheduleGate(client, review.Proposal) != nil
	page.AcceptanceHeld = deliveryErr != nil || updatesErr != nil || page.ScheduleHold
	page.Review, page.SharedProposal = &review, &review.Proposal
	page.Launch, page.OfferVAT = launch, offerVAT
	if !page.AcceptanceHeld && (invoiceOption || cardOption || cardCountryHold) {
		page.BillingEnabled, page.InvoiceOption, page.CardOption = true, invoiceOption, cardOption
		page.CardCountryHold, page.CardHold = cardCountryHold, cardHold
		page.OrderTerms, page.OrderTermsHash = b.foundation.termsFor(language(r), false)
	}
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, "requests.html", page) != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	b.writeRequestDocument(w, r, http.StatusOK, &body, snapshot, client)
}

// confirmProposal records an explicit server-bound decision, not a payment or order.
func (b *browser) confirmProposal(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, decision, ok := b.beginProposalDecision(w, r, b.acceptanceError)
	defer cancel()
	if !ok {
		return
	}
	_, err := b.foundation.acceptProposalChecked(ctx, decision.principal, r.PathValue("id"), decision.key, decision.check)
	b.acceptanceResult(w, r, err)
}

type proposalDecision struct {
	principal Principal
	key       string
	check     workResponseCheck
}

// beginDecision admits a customer's own decision with the session it was sent with.
func (b *browser) beginDecision(w http.ResponseWriter, r *http.Request, ready func(context.Context) bool) (context.Context, context.CancelFunc, Principal, workResponseCheck, bool) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "client")
	if !ok {
		b.triageError(w, r, ErrDenied)
	} else if ok = ready(ctx); !ok {
		http.NotFound(w, r)
	}
	return ctx, cancel, p, check, ok
}

func (b *browser) beginProposalDecision(w http.ResponseWriter, r *http.Request, invalidForm func(http.ResponseWriter, *http.Request, int), optionalFields ...string) (context.Context, context.CancelFunc, proposalDecision, bool) {
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.acceptanceReady)
	if !ok {
		return ctx, cancel, proposalDecision{}, false
	}
	key, valid := parseAcceptanceForm(r, true, optionalFields...)
	if !valid {
		invalidForm(w, r, http.StatusBadRequest)
	}
	return ctx, cancel, proposalDecision{principal: p, key: key, check: check}, valid
}

// acceptanceResult leads back to the request, which shows what is recorded.
func (b *browser) acceptanceResult(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errDeliveryWindowRequired) {
		b.renderDeliveryOrderError(w, r)
		return
	}
	if errors.Is(err, errProcessingScheduleRequired) {
		b.renderProcessingScheduleError(w, r)
		return
	}
	if errors.Is(err, errUpdateTermsRequired) {
		b.renderUpdateTermsError(w, r, "update-terms-missing")
		return
	}
	b.decisionResult(w, r, err, func() { b.acceptanceError(w, r, 409) })
}

// decisionResult keeps conflict, missing-record and storage failures distinct.
func (b *browser) decisionResult(w http.ResponseWriter, r *http.Request, err error, conflict func()) {
	switch {
	case errors.Is(err, errProposalConflict):
		conflict()
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		b.triageError(w, r, err)
	default:
		http.Redirect(w, r, "/portal/requests/"+r.PathValue("id")+"?lang="+language(r), http.StatusSeeOther)
	}
}

// acceptanceError exposes no unpublished proposal version or original retry key.
func (b *browser) acceptanceError(w http.ResponseWriter, r *http.Request, status int) {
	b.renderRequests(w, r, status, "acceptance-conflict", projectRequest{ID: r.PathValue("id")}, nil, "")
}
