package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const (
	supportViewAction = "support.view"
	supportBasisAudit = "support.request-recorded"
)

var supportCase = regexp.MustCompile(`^CASE-[0-9]{4,10}$`)

type supportPage struct {
	pageData
	Case         string
	Workspace    string
	ContactSaved bool
	SharingOpen  bool
	Requests     []supportRequest
}

type supportRequest struct {
	Product        string
	Submitted      time.Time
	ProposalShared bool
	Cancelled      bool
	WorkPaused     bool
}

type supportMember struct {
	workspace, subject, incarnation string
}

func (s *Foundation) supportReady(ctx context.Context) bool {
	if !s.ready(ctx) || s.isCustomerView() {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-support", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.flags.State() == openfeature.ReadyState
}

func (b *browser) operatorSupportPage(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.supportReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	status, result := b.operatorCall(r, supportViewAction, func(ctx context.Context, _ string) ([]byte, error) {
		return b.renderSupport(ctx, r)
	})
	if status != http.StatusOK && status != http.StatusBadRequest && status != http.StatusServiceUnavailable {
		status = http.StatusForbidden
	}
	b.writeOperatorActionPage(w, r, status, result)
}

// renderSupport keeps the human operator's principal and participates in
// operatorCall's final session check and mandatory audit before disclosure.
func (b *browser) renderSupport(ctx context.Context, r *http.Request) ([]byte, error) {
	authority := humanOperatorAuthority(ctx)
	if authority == nil || !b.foundation.supportReady(ctx) {
		return nil, ErrDenied
	}
	var input struct {
		Subject   string `json:"subject"`
		Workspace string `json:"workspace"`
		Case      string `json:"case"`
		Confirmed string `json:"confirmed"`
	}
	fields := map[string]*string{"subject": &input.Subject, "workspace": &input.Workspace, "case": &input.Case, "confirmed": &input.Confirmed}
	if err := decodeOperatorInput(r, &input, fields); err != nil || input.Confirmed != "yes" ||
		!validCustomerWorkspace(input.Workspace) || len(input.Subject) > 512 ||
		customeridentity.DexUser(input.Subject, customeridentity.ZitadelConnectorID) == "" || !supportCase.MatchString(input.Case) {
		return nil, errOperatorInput
	}
	page := supportPage{pageData: b.data(r, "operator-support", "", ""), Case: input.Case, Workspace: input.Workspace}
	other := "da"
	if page.Lang == "da" {
		other = "en"
	}
	// A language change returns to the support form for this workspace. The
	// documented request and current access are checked again on submission.
	page.LanguageURL = b.visible("/portal/operator/customers") + "?lang=" + other + "&workspace=" + input.Workspace + "&view=support"
	page.RequestsEnabled = b.foundation.requestsReady(ctx)
	page.SharingOpen = page.RequestsEnabled && b.foundation.sharingReady(ctx)
	if !b.operatorMutationAllowed(ctx, b.foundation.pool) {
		return nil, ErrDenied
	}
	if err := b.bindSupportMember(ctx, authority, input.Workspace, input.Subject); err != nil {
		return nil, err
	}
	target := input.Case + "/" + authority.support.incarnation
	setOperatorTarget(ctx, target)
	if err := b.foundation.audit(ctx, authority.principal, authority.kind, supportBasisAudit, target, "allowed"); err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, b.foundation.pool) {
		return nil, ErrDenied
	}
	name, err := workspaceDisplayName(ctx, b.foundation.pool, input.Workspace)
	if err != nil {
		return nil, err
	}
	page.Client = name
	if err := b.foundation.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_contacts WHERE client_id=$1)`, input.Workspace).Scan(&page.ContactSaved); err != nil {
		return nil, err
	}
	if page.RequestsEnabled {
		var err error
		page.Requests, err = b.supportRequests(ctx, authority, page.SharingOpen)
		if err != nil {
			return nil, err
		}
	}
	var buffer bytes.Buffer
	if err := b.templates().ExecuteTemplate(&buffer, "portal.html", page); err != nil {
		return nil, err
	}
	if !b.foundation.supportReady(ctx) {
		return nil, ErrDenied
	}
	return buffer.Bytes(), nil
}

func (b *browser) bindSupportMember(ctx context.Context, authority *operatorAuthority, workspace, subject string) error {
	var incarnation string
	err := b.foundation.pool.QueryRow(ctx, `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='client' AND NOT revoked`,
		authority.principal.issuer, subject, workspace).Scan(&incarnation)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOperatorInput
	}
	if err != nil {
		return err
	}
	authority.support = &supportMember{workspace: workspace, subject: subject, incarnation: incarnation}
	return nil
}

// supportRequests exposes the client's visible request metadata, as the client sees it:
// a request they cancelled has no quote. Free text, draft proposals and billing records
// stay outside this query.
func (b *browser) supportRequests(ctx context.Context, authority *operatorAuthority, sharing bool) ([]supportRequest, error) {
	rows, err := b.foundation.pool.Query(ctx, `SELECT `+requestCurrentProduct+`,q.submitted_at,
 CASE WHEN $2 AND c.request_id IS NULL THEN COALESCE((
 SELECT v.action='share' AND p.request_revision=COALESCE(r.revision,0)
 FROM portal_proposal_visibility v JOIN portal_proposals p
  ON (p.request_id,p.client_id,p.version)=(v.request_id,v.client_id,v.proposal_version)
 WHERE v.client_id=q.client_id AND v.request_id=q.id ORDER BY v.event DESC LIMIT 1),false)
 ELSE false END,c.request_id IS NOT NULL,public.portal_customer_work_paused(q.id,$3,$4,$5::uuid) FROM portal_requests q`+requestLatestRevision+`
 LEFT JOIN portal_request_closures c ON c.request_id=q.id AND c.client_id=q.client_id AND c.client_subject IS NOT NULL
 WHERE q.client_id=$1 AND NOT `+suggestionFeature+` ORDER BY q.submitted_at DESC,q.id LIMIT 20`, authority.support.workspace, sharing, authority.principal.issuer, authority.support.subject, authority.support.incarnation)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[supportRequest])
}
