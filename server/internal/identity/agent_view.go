package identity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
)

// agentPortalView lets a dedicated machine identity load the company workspace and
// operator pages read-only, with customer data replaced by placeholders. It is the
// one exception to "machine calls cannot open human pages".
const agentPortalView = "portal.view"

// agentViewAuditTimeout bounds the audit insert of one agent view on its own.
const agentViewAuditTimeout = 5 * time.Second

type agentViewArea uint8

const (
	// agentViewOperator reads with the scope of a current operator membership.
	agentViewOperator agentViewArea = iota + 1
	// agentViewCompany reads with the scope of the company workspace's client
	// membership, as an operator sees it after opening the company workspace.
	agentViewCompany
)

func (a agentViewArea) role() string {
	if a == agentViewCompany {
		return "client"
	}
	return "operator"
}

// agentViewPages is the closed list of pages an agent view loads, by route pattern.
// TestMachineViewCoversEveryOperatorAndCompanyPage requires every GET route of
// those two audiences to be listed here or in agentViewExclusions.
var agentViewPages = map[string]agentViewArea{
	"GET /portal/operator":                              agentViewOperator,
	"GET /portal/operator/audit":                        agentViewOperator,
	"GET /portal/operator/calendar-conflicts":           agentViewOperator,
	"GET " + hostingNoticeInbox:                         agentViewOperator,
	"GET " + issueReportInbox:                           agentViewOperator,
	"GET /portal/operator/customers":                    agentViewOperator,
	"GET " + customerAccountsPath:                       agentViewOperator,
	"GET /portal/operator/invitations/new":              agentViewOperator,
	"GET /portal/operator/requests":                     agentViewOperator,
	"GET /portal/operator/requests/{id}":                agentViewOperator,
	"GET /portal/operator/requests/{id}/included-tasks": agentViewOperator,
	"GET /portal/operator/requests/{id}/work-review":    agentViewOperator,
	"GET /portal/{$}":                                   agentViewCompany,
	"GET /portal/contact":                               agentViewCompany,
	"GET /portal/requests":                              agentViewCompany,
	"GET /portal/requests/new":                          agentViewCompany,
	"GET /portal/requests/{id}":                         agentViewCompany,
	"GET /portal/requests/{id}/edit":                    agentViewCompany,
	"GET /portal/requests/{id}/cancellation":            agentViewCompany,
}

// agentViewExclusions are the operator and company GET routes an agent view never
// loads, each with the reason. The JSON API keeps its own exact machine grants.
var agentViewExclusions = map[string]string{
	"GET " + practiceRequestInbox:                        "the practice inbox reads a separate fictional store bound to an operator session",
	"GET " + practiceRequestInbox + "/{id}":              "the practice inbox reads a separate fictional store bound to an operator session",
	"GET /portal/requests/{id}/agreement":                "a downloaded agreement carries the customer's legal details and is not a page",
	"GET /portal/requests/{id}/news":                     "the posts are the customer's own words, and the website shows the public ones",
	"GET /portal/requests/{id}/hours":                    "the hours editor contains the customer's unpublished schedule",
	"GET /portal/requests/{id}/materials":                "the customer is still preparing private website text",
	"GET /portal/requests/{id}/materials/logo":           "the saved logo is a private customer attachment",
	"GET /portal/requests/{id}/materials/photos/{photo}": "the saved photo is a private customer attachment",
}

// agentViewSearches are query parameters that search customer records. Even
// with redacted results, a match would reveal what a customer wrote or is called.
var agentViewSearches = []string{"q", "search", "actor"}

// errAgentViewUnavailable means no current membership exists for the area yet,
// for example before an operator has opened the company workspace.
var errAgentViewUnavailable = errors.New("agent view has no current membership to read with")

// agentViewer is one verified agent page view. It never comes from a session or
// from request input: the server selects the membership it reads with.
type agentViewer struct {
	// machine is the verified machine identity, recorded in the audit log.
	machine Principal
	area    agentViewArea
	// member is the principal the page reads with; member.viewer is this viewer.
	member Principal
	// owner is the operator whose company client membership the company area reads with.
	owner Principal
}

type agentViewerKey struct{}

func agentViewerFrom(ctx context.Context) *agentViewer {
	viewer, _ := ctx.Value(agentViewerKey{}).(*agentViewer)
	return viewer
}

// agentViewAllowed is the current authority of an agent view: the exact selected
// principal, the verified machine's view grant and the company workspace switch.
func (s *Foundation) agentViewAllowed(ctx context.Context, p Principal) bool {
	v := p.viewer
	if v == nil || v.member != p || ctx.Err() != nil || p.issuer != s.broker.issuer || p.audience != s.broker.clientID ||
		!time.Now().Before(p.expires) || !s.agentAllowed(ctx, v.machine, agentPortalView, "") {
		return false
	}
	if v.area == agentViewCompany {
		return s.operators[v.owner.subject] && s.companyWorkspaceReady(ctx)
	}
	return s.operators[p.subject]
}

// agentViewResponseAllowed is an agent view's final checkpoint, in place of the
// durable session a browser response binds: the selected membership, and in the
// company area its owning operator, must still be current.
func (s *Foundation) agentViewResponseAllowed(ctx context.Context, p Principal, client, role string, query privateResponseQuery) bool {
	v := p.viewer
	if v == nil || client != operatorWorkspace || role != v.area.role() || !s.agentViewAllowed(ctx, p) {
		return false
	}
	sql := `SELECT EXISTS(SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.client_id=$3
 AND m.role=$4 AND NOT m.revoked AND m.incarnation::text=$5`
	args := []any{p.issuer, p.subject, operatorWorkspace, role, p.membershipIncarnation}
	if v.area == agentViewCompany {
		sql += ` AND EXISTS(SELECT 1 FROM portal_memberships o WHERE o.issuer=m.issuer AND o.subject=$6
 AND o.client_id=m.client_id AND o.role='operator' AND NOT o.revoked AND o.incarnation::text=$7)`
		args = append(args, v.owner.subject, v.owner.membershipIncarnation)
	}
	var allowed bool
	err := query.QueryRow(ctx, sql+")", args...).Scan(&allowed)
	return err == nil && allowed && ctx.Err() == nil && s.flags.State() == openfeature.ReadyState && time.Now().Before(p.expires)
}

// bindAgentView selects the membership an agent view reads with. The operator area
// uses the first configured operator with a current membership; the company area
// uses the company client membership of the first such operator that has one.
// Nothing is created: without a current membership the area is unavailable.
func (s *Foundation) bindAgentView(ctx context.Context, machine Principal, area agentViewArea) (*agentViewer, error) {
	if !s.agentAllowed(ctx, machine, agentPortalView, "") || (area == agentViewCompany && !s.companyWorkspaceReady(ctx)) {
		return nil, ErrDenied
	}
	operators := make([]string, 0, len(s.operators))
	for subject := range s.operators {
		operators = append(operators, subject)
	}
	slices.Sort(operators)
	owners, err := s.currentMemberships(ctx, "operator", operators)
	if err != nil {
		return nil, err
	}
	viewer := &agentViewer{machine: machine, area: area}
	principal := func(subject, incarnation string) Principal {
		return Principal{issuer: s.broker.issuer, subject: subject, audience: s.broker.clientID, expires: machine.expires,
			membershipIncarnation: incarnation, viewer: viewer}
	}
	if area == agentViewOperator {
		for _, subject := range operators {
			if incarnation, ok := owners[subject]; ok {
				viewer.member = principal(subject, incarnation)
				return viewer, nil
			}
		}
		return nil, errAgentViewUnavailable
	}
	clients := make([]string, 0, len(owners))
	for _, subject := range operators {
		if _, ok := owners[subject]; ok {
			clients = append(clients, companyClientSubject(subject))
		}
	}
	companies, err := s.currentMemberships(ctx, "client", clients)
	if err != nil {
		return nil, err
	}
	for _, subject := range operators {
		incarnation, ok := companies[companyClientSubject(subject)]
		if _, current := owners[subject]; current && ok {
			viewer.owner = principal(subject, owners[subject])
			viewer.owner.viewer = nil
			viewer.member = principal(companyClientSubject(subject), incarnation)
			return viewer, nil
		}
	}
	return nil, errAgentViewUnavailable
}

func (s *Foundation) currentMemberships(ctx context.Context, role string, subjects []string) (map[string]string, error) {
	current := map[string]string{}
	if len(subjects) == 0 {
		return current, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT subject,incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND client_id=$2 AND role=$3 AND NOT revoked AND subject=ANY($4::text[])`,
		s.broker.issuer, operatorWorkspace, role, subjects)
	if err != nil {
		return nil, fmt.Errorf("select agent view membership: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var subject, incarnation string
		if err := rows.Scan(&subject, &incarnation); err != nil {
			return nil, fmt.Errorf("select agent view membership: %w", err)
		}
		current[subject] = incarnation
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("select agent view membership: %w", err)
	}
	return current, nil
}

// agentBearer returns the single bearer credential of a request, if it has one.
func agentBearer(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, raw, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " \t\r\n,") {
		return "", false
	}
	return raw, true
}

// serveAgentPage answers a page request that carries a bearer credential. It never
// uses the browser session: a bearer with the session cookie, a failed bearer or any
// method other than GET and HEAD is refused. Every view by a verified machine is
// recorded, refused ones included; an unverifiable bearer has no one to record.
func (b *browser) serveAgentPage(w http.ResponseWriter, r *http.Request) {
	agents := b.foundation.agents
	raw, ok := agentBearer(r)
	if agents == nil || !ok || b.agent == nil || b.foundation.isCustomerView() {
		http.Error(w, "agent identity required", http.StatusUnauthorized)
		return
	}
	machine, err := agents.verifyMachine(r.Context(), raw)
	if err != nil {
		http.Error(w, "agent identity required", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), machine.expires)
	defer cancel()
	probe := r.Clone(ctx)
	probe.Method = http.MethodGet
	_, pattern := b.agentRoutes.Handler(probe)
	area, listed := agentViewPages[pattern]
	status := http.StatusOK
	switch {
	case hasSessionCookie(r):
		status = http.StatusUnauthorized
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		// A machine never acts through a page, as for every other machine call.
		status = http.StatusForbidden
	case pattern == "":
		status = http.StatusNotFound
	case !listed:
		status = http.StatusForbidden
	case slices.ContainsFunc(agentViewSearches, r.URL.Query().Has):
		status = http.StatusForbidden
	case !b.foundation.browserRouteAvailable(r):
		// A listed page that is switched off answers as it does for operators.
		status = http.StatusNotFound
	case !b.foundation.agentAllowed(ctx, machine, agentPortalView, ""):
		status = http.StatusForbidden
	}
	if status != http.StatusOK {
		b.finishAgentPage(ctx, w, machine, pattern, status, "refused", nil)
		return
	}
	viewer, err := b.foundation.bindAgentView(ctx, machine, area)
	if errors.Is(err, ErrDenied) {
		b.finishAgentPage(ctx, w, machine, pattern, http.StatusForbidden, "refused", nil)
		return
	}
	if err != nil {
		b.finishAgentPage(ctx, w, machine, pattern, http.StatusServiceUnavailable, "failed", nil)
		return
	}
	ctx = context.WithValue(ctx, agentViewerKey{}, viewer)
	if area == agentViewCompany {
		funded, err := internalFundingAllowed(ctx, b.foundation.pool, operatorWorkspace)
		if err != nil {
			b.finishAgentPage(ctx, w, machine, pattern, http.StatusServiceUnavailable, "failed", nil)
			return
		}
		ctx = context.WithValue(context.WithValue(ctx, companySessionContextKey{}, true), companyFundingContextKey{}, funded)
	}
	// Handlers read the session manager's context. This empty session is never
	// saved, so the view leaves no session row and sets no cookie.
	ctx, err = b.sessions.Load(ctx, "")
	if err != nil {
		b.finishAgentPage(ctx, w, machine, pattern, http.StatusServiceUnavailable, "failed", nil)
		return
	}
	page := &agentPageRecorder{header: http.Header{}}
	b.agentRoutes.ServeHTTP(page, r.WithContext(ctx))
	if page.status == 0 {
		page.status = http.StatusOK
	}
	outcome := "allowed"
	switch {
	case page.status >= http.StatusInternalServerError:
		outcome = "failed"
	case page.status == http.StatusUnauthorized || page.status == http.StatusForbidden:
		outcome = "refused"
	}
	// The final checkpoint follows the audit row, which can wait too.
	if b.finishAgentPage(ctx, w, machine, pattern, page.status, outcome, func() bool {
		return b.foundation.agentViewResponseAllowed(ctx, viewer.member, operatorWorkspace, area.role(), b.foundation.pool)
	}) {
		for key, values := range page.header {
			if key != "Set-Cookie" {
				w.Header()[key] = values
			}
		}
		w.WriteHeader(page.status)
		_, _ = w.Write(page.body.Bytes())
	}
}

// finishAgentPage records the view and reports whether the caller may release its
// page. A refusal, an unrecorded view or a failed final check answers here.
func (b *browser) finishAgentPage(ctx context.Context, w http.ResponseWriter, machine Principal, pattern string, status int, outcome string, current func() bool) bool {
	// The row outlives the token: a view whose token expires mid-page is still
	// recorded, while the release check below keeps the token's own bound.
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentViewAuditTimeout)
	err := b.foundation.audit(record, machine, "agent", agentPortalView, pattern, outcome)
	cancel()
	if err != nil {
		status, current = http.StatusServiceUnavailable, nil
	}
	if current != nil {
		if current() {
			return true
		}
		status = http.StatusServiceUnavailable
	}
	text := map[int]string{
		http.StatusUnauthorized: "agent identity required", http.StatusForbidden: "agent view refused",
		http.StatusNotFound: "not found",
	}[status]
	if text == "" {
		status, text = http.StatusServiceUnavailable, "unavailable"
	}
	http.Error(w, text, status)
	return false
}

func hasSessionCookie(r *http.Request) bool {
	_, err := r.Cookie("__Host-portal_session")
	return err == nil
}

// agentPageRecorder buffers a complete page before its final checks.
type agentPageRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (p *agentPageRecorder) Header() http.Header { return p.header }

func (p *agentPageRecorder) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

func (p *agentPageRecorder) Write(data []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}
	return p.body.Write(data)
}
