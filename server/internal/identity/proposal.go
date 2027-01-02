package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

var errProposalConflict = errors.New("proposal version or retry conflict")

// errProcessingScheduleUnfilled refuses a new offer version whose schedule
// still has a template field or instruction. An identical retry of a save that
// already committed is acknowledged, and a conflict reported, before this check.
var errProcessingScheduleUnfilled = errors.New("processing schedule has an unfilled field")

type projectProposal struct {
	ContentSHA256                                                  string
	ContentFormat                                                  int
	Service                                                        proposalServiceTerms
	Updates                                                        proposalUpdateTerms
	Processing                                                     processingSchedule
	Version, Expected                                              int
	RequestRevision                                                int
	CataloguePriceKey, AgentDraftID                                string
	Key, Scope, Deliverables, Currency, OneTimeTerms, MonthlyTerms string
	OneTimeMinor, MonthlyMinor                                     int64
	CatalogueOneTimeMinor, CatalogueMonthlyMinor                   int64
	Prepared                                                       time.Time
}

func (d projectProposal) OneTimeDKK() int64 { return d.OneTimeMinor / 100 }
func (d projectProposal) MonthlyDKK() int64 { return d.MonthlyMinor / 100 }

func (d projectProposal) CatalogueOneTimeDKK() int64 { return d.CatalogueOneTimeMinor / 100 }
func (d projectProposal) CatalogueMonthlyDKK() int64 { return d.CatalogueMonthlyMinor / 100 }

func (d projectProposal) OneTimeCatalogueChange(lang string) string {
	if d.AlreadyRuns() {
		return ""
	}
	return d.cataloguePriceChange(lang, d.OneTimeDKK(), d.CatalogueOneTimeDKK())
}

func (d projectProposal) MonthlyCatalogueChange(lang string) string {
	return d.cataloguePriceChange(lang, d.MonthlyDKK(), d.CatalogueMonthlyDKK())
}

// cspell:words katalogpris lavere højere
func (d projectProposal) cataloguePriceChange(lang string, price, catalogue int64) string {
	if d.CataloguePriceKey == "" || price == catalogue {
		return ""
	}
	label, lower, higher := "Catalogue", "lower", "higher"
	if lang == "da" {
		label, lower, higher = "Katalogpris", "lavere", "højere"
	}
	difference, direction := price-catalogue, higher
	if difference < 0 {
		difference, direction = -difference, lower
	}
	return fmt.Sprintf("%s %s · %s %s", label, dkk(lang, catalogue), dkk(lang, difference), direction)
}

func (s *Foundation) proposalsReady(ctx context.Context) bool {
	if !s.triageReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-proposals", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) proposalOperator(ctx context.Context, p Principal) error {
	if !s.proposalsReady(ctx) {
		return ErrDenied
	}
	return s.triageOperator(ctx, p)
}

func proposalNumber(raw string, ceiling int) (int, bool) {
	if raw == "" || len(raw) > 8 || (len(raw) > 1 && raw[0] == '0') {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil && n <= ceiling
}

func parseProposal(r *http.Request) (projectProposal, string) {
	if err := r.ParseForm(); err != nil {
		return projectProposal{}, "invalid-form"
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return projectProposal{}, "invalid-form"
		}
		switch name {
		case "submission_key", "expected_version", "request_revision", "catalogue_price_key", "agent_draft_id", "scope", "deliverables", "currency", "one_time_dkk", "monthly_dkk", "one_time_terms", "monthly_terms", "csrf_token", "lang", "service_kind", "already_runs", "appointment_minutes", "appointment_terms_en", "appointment_terms_da", "delivery_days", "update_kind", "update_scope", "update_days", "processing_schedule_en", "processing_schedule_da":
		case "inbox_offer", "inbox_search", "inbox_cursor":
		default:
			return projectProposal{}, "invalid-form"
		}
	}
	version, vok := proposalNumber(r.PostForm.Get("expected_version"), 49)
	d := projectProposal{Key: r.PostForm.Get("submission_key"), Expected: version, Currency: r.PostForm.Get("currency")}
	if !vok || d.Currency != "DKK" || !opaqueRequestID.MatchString(d.Key) {
		return projectProposal{}, "invalid-form"
	}
	d.CataloguePriceKey = r.PostForm.Get("catalogue_price_key")
	d.AgentDraftID = r.PostForm.Get("agent_draft_id")
	if key := d.CataloguePriceKey; key != "" && (len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "") {
		return projectProposal{}, "invalid-form"
	}
	if d.AgentDraftID != "" && (d.CataloguePriceKey != "" || !validAgentDraftID(d.AgentDraftID)) {
		return projectProposal{}, "invalid-form"
	}
	if r.PostForm.Has("request_revision") {
		var ok bool
		d.RequestRevision, ok = proposalNumber(r.PostForm.Get("request_revision"), 99999999)
		if !ok {
			return projectProposal{}, "invalid-form"
		}
	}
	one, ok := proposalNumber(r.PostForm.Get("one_time_dkk"), 10000000)
	if !ok {
		return d, "one-time"
	}
	monthly, ok := proposalNumber(r.PostForm.Get("monthly_dkk"), 10000000)
	if !ok {
		return d, "monthly"
	}
	d.OneTimeMinor, d.MonthlyMinor = int64(one)*100, int64(monthly)*100
	format, service, serviceOK := parseProposalService(r.PostForm)
	if !serviceOK {
		if raw := r.PostForm.Get("delivery_days"); raw != "" {
			if days, ok := proposalNumber(raw, maxProposalDeliveryDays); !ok || days == 0 {
				return d, "proposal-delivery-days"
			}
		}
		return d, "proposal-service-kind"
	}
	d.ContentFormat, d.Service = format, service
	if raw := r.PostForm.Get("already_runs"); raw != "" && (raw != "yes" || !d.AlreadyRuns()) {
		return d, "already-runs"
	}
	updates, updatesOK := parseProposalUpdateTerms(r.PostForm)
	if !updatesOK || (updates.Kind != "" && (service.Kind != proposalServiceSoftware || !d.StandaloneSoftware())) {
		return d, "proposal-update-kind"
	}
	d.Updates = updates
	d.Processing = normalizeProcessingSchedule(r.PostForm.Get("processing_schedule_en"), r.PostForm.Get("processing_schedule_da"))
	if d.Processing != (processingSchedule{}) && (d.MonthlyMinor == 0 || d.Service.Kind == proposalServiceAppointment || !d.Processing.complete()) {
		return d, "processing-schedule"
	}
	for _, field := range []struct {
		name, control string
		limit         int
		target        *string
	}{
		{"scope", "scope", 1200, &d.Scope}, {"deliverables", "deliverables", 1200, &d.Deliverables},
		{"one_time_terms", "one-time-terms", 600, &d.OneTimeTerms}, {"monthly_terms", "monthly-terms", 600, &d.MonthlyTerms},
	} {
		text := strings.ReplaceAll(strings.ReplaceAll(r.PostForm.Get(field.name), "\r\n", "\n"), "\r", "\n")
		omitMonthlyTerms := field.name == "monthly_terms" && d.MonthlyMinor == 0 && text == ""
		if !omitMonthlyTerms && !validRequestText(text, field.limit, true) {
			return d, field.control
		}
		*field.target = strings.TrimSpace(text)
	}
	return d, ""
}

const proposalServiceColumns = `p.content_format,COALESCE(p.service_kind,''),COALESCE(p.duration_minutes,0),COALESCE(p.appointment_terms_en,''),COALESCE(p.appointment_terms_da,''),COALESCE(p.appointment_terms_sha256,''),COALESCE(p.content_sha256,''),COALESCE(p.delivery_days,0),COALESCE(p.update_kind,''),COALESCE(p.update_scope,''),COALESCE(p.update_days,0),COALESCE(p.processing_schedule_en,''),COALESCE(p.processing_schedule_da,'')`

// insertProposalVersion writes one immutable offer version.
const insertProposalVersion = `INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,content_format,service_kind,duration_minutes,appointment_terms_en,appointment_terms_da,appointment_terms_sha256,content_sha256,delivery_days,update_kind,update_scope,update_days,request_revision,catalogue_price_key,catalogue_one_time_minor,catalogue_monthly_minor,agent_draft_id,processing_schedule_en,processing_schedule_da)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,NULLIF($22,0),$23,$24,$25,$26,NULLIF($27,''),$28,$29,NULLIF($30,'')::uuid,NULLIF($31,''),NULLIF($32,''))`

const proposalColumns = `p.version,p.expected_version,p.submission_key,p.scope,p.deliverables,p.currency,p.one_time_minor,p.monthly_minor,p.one_time_terms,p.monthly_terms,p.prepared_at,p.request_revision,COALESCE(p.catalogue_one_time_minor,0),COALESCE(p.catalogue_monthly_minor,0),` + proposalServiceColumns

func scanProposal(row pgx.Row) (projectProposal, error) {
	var d projectProposal
	err := row.Scan(proposalScanTargets(&d)...)
	return d, err
}

func proposalScanTargets(d *projectProposal) []any {
	return append([]any{&d.Version, &d.Expected, &d.Key, &d.Scope, &d.Deliverables, &d.Currency, &d.OneTimeMinor, &d.MonthlyMinor, &d.OneTimeTerms, &d.MonthlyTerms, &d.Prepared, &d.RequestRevision, &d.CatalogueOneTimeMinor, &d.CatalogueMonthlyMinor},
		proposalServiceScanTargets(d)...)
}

func proposalServiceScanTargets(d *projectProposal) []any {
	return []any{&d.ContentFormat, &d.Service.Kind, &d.Service.DurationMinutes, &d.Service.AppointmentTermsEN, &d.Service.AppointmentTermsDA,
		&d.Service.AppointmentTermsSHA256, &d.ContentSHA256, &d.Service.DeliveryDays, &d.Updates.Kind, &d.Updates.Scope, &d.Updates.Days, &d.Processing.English, &d.Processing.Danish}
}

// readProposals independently scopes history to the existing request/client and
// current operator. The schema bound makes this complete, not a truncated history.
func (s *Foundation) readProposals(ctx context.Context, p Principal, id string) ([]projectProposal, error) {
	if err := s.proposalOperator(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+proposalColumns+`,COALESCE(p.agent_draft_id::text,''),
 COALESCE(p.catalogue_price_key,'')
 FROM portal_proposals p JOIN portal_requests q ON (q.id,q.client_id)=(p.request_id,p.client_id)
 WHERE q.id=$3 AND EXISTS(SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2
 AND m.role='operator' AND NOT m.revoked AND ($4='' OR m.incarnation::text=$4)) ORDER BY p.version DESC LIMIT 50`,
		p.issuer, p.subject, id, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	var result []projectProposal
	for rows.Next() {
		var draft projectProposal
		targets := append(proposalScanTargets(&draft), &draft.AgentDraftID, &draft.CataloguePriceKey)
		if err := rows.Scan(targets...); err != nil {
			return nil, errTriageStorage
		}
		result = append(result, draft)
	}
	if err := rows.Err(); err != nil {
		return nil, errTriageStorage
	}
	if err := s.proposalOperator(ctx, p); err != nil {
		return nil, err
	}
	return result, nil
}

// beginOperatorWrite admits a current proposal operator and opens the
// request-scoped write in which the operator's change is made.
func (s *Foundation) beginOperatorWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, error) {
	if err := s.proposalOperator(ctx, p); err != nil {
		return nil, "", err
	}
	return s.beginProposalWrite(ctx, p, id)
}

// beginOperatorRequestWrite identifies a Pace feature under the same lock used
// to change the request.
func (s *Foundation) beginOperatorRequestWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, bool, error) {
	tx, client, err := s.beginOperatorWrite(ctx, p, id)
	if err != nil {
		return nil, "", false, err
	}
	var feature bool
	if err = tx.QueryRow(ctx, `SELECT project_order_id IS NOT NULL FROM portal_requests WHERE id=$1 AND client_id=$2`,
		id, client).Scan(&feature); err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, "", false, errTriageStorage
	}
	return tx, client, feature, nil
}

// persistProposal serializes per-request revisions without requesting UPDATE on
// immutable intake. Membership stays locked through commit, ordering revocation.
func (s *Foundation) persistProposal(ctx context.Context, p Principal, id string, d projectProposal) error {
	return s.persistProposalChecked(ctx, p, id, d, nil)
}

func (s *Foundation) persistProposalChecked(ctx context.Context, p Principal, id string, d projectProposal, check workResponseCheck) error {
	d, err := prepareProposalContract(d)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, client, feature, err := s.beginOperatorRequestWrite(ctx, p, id)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if feature {
		return errProposalConflict
	}
	var keyOwner bool
	err = tx.QueryRow(ctx, `SELECT operator_issuer=$4 AND operator_subject=$5 AND COALESCE(catalogue_price_key,'')=$6
 AND COALESCE(agent_draft_id::text,'')=$7
 FROM portal_proposals WHERE request_id=$1 AND client_id=$2 AND submission_key=$3`,
		id, client, d.Key, p.issuer, p.subject, d.CataloguePriceKey, d.AgentDraftID).Scan(&keyOwner)
	if err == nil && !keyOwner {
		return errProposalConflict
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return errTriageStorage
	}
	saved, err := scanProposal(tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM portal_proposals p WHERE p.request_id=$1 AND p.client_id=$2 AND p.submission_key=$3`, id, client, d.Key))
	if err == nil {
		if saved.RequestRevision != d.RequestRevision || saved.Expected != d.Expected || saved.Scope != d.Scope || saved.Deliverables != d.Deliverables || saved.Currency != d.Currency || saved.OneTimeMinor != d.OneTimeMinor || saved.MonthlyMinor != d.MonthlyMinor || saved.OneTimeTerms != d.OneTimeTerms || saved.MonthlyTerms != d.MonthlyTerms || saved.ContentFormat != d.ContentFormat || saved.Service != d.Service || saved.Updates != d.Updates || saved.Processing != d.Processing || saved.ContentSHA256 != d.ContentSHA256 {
			return errProposalConflict
		}
	} else {
		if !errors.Is(err, pgx.ErrNoRows) {
			return errTriageStorage
		}
		if err := rejectOrderedProposalChange(ctx, tx, id, client); err != nil {
			return err
		}
		var version int
		if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM portal_proposals WHERE request_id=$1 AND client_id=$2`, id, client).Scan(&version); err != nil {
			return errTriageStorage
		}
		cancelled, err := requestCancelled(ctx, tx, id, client)
		if err != nil {
			return err
		}
		revision, err := currentRequestRevision(ctx, tx, id, client)
		if err != nil {
			return err
		}
		if cancelled || revision != d.RequestRevision || version != d.Expected || version >= 50 {
			return errProposalConflict
		}
		if err := verifyAgentDraftReference(ctx, tx, id, client, d); err != nil {
			return err
		}
		startingOne, startingMonthly, err := s.reviewedCataloguePrices(ctx, tx, id, client, d)
		if err != nil {
			return err
		}
		if !d.Processing.filled() {
			return errProcessingScheduleUnfilled
		}
		values := []any{id, client, version + 1, d.Expected, d.Key, p.issuer, p.subject, d.Scope, d.Deliverables, d.Currency, d.OneTimeMinor, d.MonthlyMinor, d.OneTimeTerms, d.MonthlyTerms}
		values = append(values, proposalServiceValues(d)...)
		values = append(values, d.Updates.values()...)
		values = append(values, revision, d.CataloguePriceKey, startingOne, startingMonthly, d.AgentDraftID, d.Processing.English, d.Processing.Danish)
		if _, err = tx.Exec(ctx, insertProposalVersion, values...); err != nil {
			return errTriageStorage
		}
		if err := recordOperatorOffer(ctx, tx, p, auditOfferDraft, id, version+1); err != nil {
			return err
		}
	}
	return s.finishWorkResponse(ctx, p, tx, s.proposalsReady, time.Time{}, client, check)
}

func (s *Foundation) reviewedCataloguePrices(ctx context.Context, tx pgx.Tx, id, client string, draft projectProposal) (*int64, *int64, error) {
	if draft.CataloguePriceKey == "" {
		return nil, nil, nil
	}
	// An existing reference belongs to this request revision even if the
	// published catalogue or offer profile has changed since the first save.
	var oneTime, monthly int64
	err := tx.QueryRow(ctx, `SELECT catalogue_one_time_minor,catalogue_monthly_minor
 FROM portal_proposals WHERE request_id=$1 AND client_id=$2 AND request_revision=$3 AND catalogue_price_key=$4
 ORDER BY version DESC LIMIT 1`, id, client, draft.RequestRevision, draft.CataloguePriceKey).Scan(&oneTime, &monthly)
	if err == nil {
		return &oneTime, &monthly, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, errTriageStorage
	}
	request := projectRequest{ID: id, Revision: draft.RequestRevision}
	if err := tx.QueryRow(ctx, `SELECT `+requestCurrentProduct+`,COALESCE(r.request_hosting,q.request_hosting)
 FROM portal_requests q `+requestLatestRevision+` WHERE q.id=$1 AND q.client_id=$2`, id, client).
		Scan(&request.Product, &request.Preferences.Hosting); err != nil {
		return nil, nil, errTriageStorage
	}
	starting, ok := catalogueProposal(request, "en", s.usesPaceOffer())
	if !ok || starting.CataloguePriceKey != draft.CataloguePriceKey {
		return nil, nil, errProposalConflict
	}
	return &starting.OneTimeMinor, &starting.MonthlyMinor, nil
}

func (b *browser) submitProposal(w http.ResponseWriter, r *http.Request) {
	p := b.principal(r.Context())
	if err := b.foundation.proposalOperator(r.Context(), p); err != nil {
		b.triageError(w, r, err)
		return
	}
	d, invalidField := parseProposal(r)
	if invalidField == "invalid-form" {
		b.render(w, r, 400, "proposal-invalid", "", "")
		return
	}
	filter, valid := b.submittedInboxQuery(w, r)
	if !valid {
		return
	}
	id := r.PathValue("id")
	// Without the tick, a forgotten delivery time would turn new work into a takeover.
	if invalidField == "" && d.AlreadyRuns() && r.PostForm.Get("already_runs") == "" && b.foundation.deliveryWindowRequired(r.Context()) {
		invalidField = "already-runs"
	}
	if invalidField != "" {
		correction := offerCorrection{Field: invalidField, form: r.PostForm, draft: d, filters: filter}
		b.showTriage(w, r, id, &correction)
		return
	}
	if d.Updates.Kind != "" {
		enabled, err := b.foundation.updateTermsSetting(r.Context())
		if err != nil || !enabled {
			b.triageError(w, r, ErrDenied)
			return
		}
	}
	if err := b.foundation.persistProposal(r.Context(), p, id, d); err != nil {
		if errors.Is(err, errProcessingScheduleUnfilled) {
			correction := offerCorrection{Field: "processing-schedule", form: r.PostForm, draft: d, filters: filter}
			b.showTriage(w, r, id, &correction)
			return
		}
		b.proposalInboxError(w, r, err, "proposal-conflict", filter)
		return
	}
	// A successful save, including an identical retry, identifies Expected+1.
	location := filter.url(operatorRequestInbox+"/"+id, language(r)) + "&review_version=" + strconv.Itoa(d.Expected+1) + "#review-offer-version"
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (b *browser) proposalPresentation(r *http.Request, page *triagePageData, rows []projectProposal) {
	page.ProposalsEnabled = true
	page.Proposals = rows
	page.ProposalKey = secret()
	page.CSRF = nosurf.Token(r)
	if len(rows) > 0 {
		page.ExpectedVersion = rows[0].Version
	}
}

func (p triagePageData) DraftProposal() *projectProposal {
	revision := 0
	if len(p.Requests) > 0 {
		revision = p.Requests[0].Revision
	}
	switch {
	case p.Running != nil:
		return p.Running
	case p.Takeover != nil:
		return p.Takeover
	case p.UseAgentDraft:
		return p.AgentDraft
	case p.Reissue != nil && p.Reissue.RequestRevision == revision:
		return p.Reissue
	case len(p.Proposals) > 0 && p.Proposals[0].RequestRevision == revision:
		return &p.Proposals[0]
	case p.GeneratedOK:
		return &p.Generated
	}
	return nil
}
