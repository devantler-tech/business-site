package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type closedCustomerWorkspace struct {
	ID, Name, PurgeState string
	At, RetentionStart   time.Time
	Projects             []workspaceDeletionProject `db:"-"`
	ProjectToken         string                     `db:"-"`
	ManualRecovery       bool                       `db:"-"`
}

func (w closedCustomerWorkspace) ClosedDate() string {
	return w.At.In(copenhagen).Format(time.DateOnly)
}

func (w closedCustomerWorkspace) RetentionDate() string {
	return w.RetentionStart.In(copenhagen).AddDate(RetentionYears, 0, 0).Format(time.DateOnly)
}

func (w closedCustomerWorkspace) Closure() string {
	return w.At.UTC().Format(time.RFC3339Nano)
}

type staleWorkspaceInvitations struct {
	Workspace string
	Name      string
	Count     int
}

type cleanupPage struct {
	managementPage
	CleanupFingerprint string
	CleanupCount       int
}

const invitationCleanupLimit = 50
const closedWorkspacePageSize = 25
const staleInvitations = `issuer=$1 AND client_id=$2 AND role='client' AND (revoked OR expires_at<=now())`
const customerWorkspacePath = "/portal/operator/customers"
const signedUpOrigin, invitedOrigin = "signed-up", "invited"

func (w workspaceView) signedUp() bool { return w.SignedUpAt != nil }

// SignedUpDate is the day a customer opened the workspace without an invitation.
func (w workspaceView) SignedUpDate() string {
	return w.SignedUpAt.In(copenhagen).Format(time.DateOnly)
}

// CreatedDate is the day we created the workspace.
func (w workspaceView) CreatedDate() string {
	return w.CreatedAt.In(copenhagen).Format(time.DateOnly)
}

func (b *browser) loadCustomerWorkspacePage(ctx context.Context, page *managementPage, query url.Values) error {
	workspace, view := query.Get("workspace"), query.Get("view")
	page.Query = strings.TrimSpace(query.Get("q"))
	if utf8.RuneCountInString(page.Query) > 100 || !utf8.ValidString(page.Query) || strings.ContainsFunc(page.Query, unicode.IsControl) {
		return errOperatorInput
	}
	page.Origin = query.Get("origin")
	if page.Origin != "" && (page.Origin != signedUpOrigin && page.Origin != invitedOrigin || view != "" || workspace != "") {
		return errOperatorInput
	}
	switch view {
	case "new":
		page.View = view
		page.LanguageURL += "&view=new"
		page.Title, page.Intro = "New customer", ""
		if page.Lang == "da" {
			page.Title = "Ny kunde"
		}
		return nil
	case "closed":
		page.View = view
		page.Intro = ""
		return b.loadClosedWorkspaces(ctx, page, query)
	case "purge-confirm":
		search, number, err := readCustomerSearch(query)
		if err != nil {
			return err
		}
		page.ClosedBackURL = b.closedWorkspaceURL(page.Lang, search, number)
		return b.readWorkspacePurge(ctx, page, workspace)
	case "cleanup":
		page.View = view
		page.Intro = ""
		return b.readStaleWorkspaces(ctx, page)
	case "", "close", "remove", "pace-usage", startProjectView:
	default:
		return errOperatorInput
	}
	if workspace != "" && workspace != operatorWorkspace && !validCustomerWorkspace(workspace) {
		return errOperatorInput
	}
	var err error
	if page.Workspaces, err = b.workspacesIn(ctx, workspace); err != nil {
		return err
	}
	switch {
	case workspace != "":
		if len(page.Workspaces) != 1 || view == "close" && !page.Workspaces[0].Manageable {
			return errOperatorInput
		}
		page.View = "workspace"
		if view != "" {
			page.View = view
		} else {
			page.LanguageURL += "&workspace=" + url.QueryEscape(workspace)
		}
		if page.Workspaces[0].Manageable && (view == "" || view == "close") {
			if err := b.readWorkspaceArchive(ctx, page, workspace); err != nil {
				return err
			}
		}
		if view == "pace-usage" {
			page.Detail = &page.Workspaces[0]
			return b.readPaceUsage(ctx, page, query["month"])
		}
		if view == startProjectView {
			page.Detail = &page.Workspaces[0]
			return b.openProjectForm(ctx, page)
		}
	case view != "":
		return errOperatorInput
	case page.Query != "" && page.Origin == "":
		if err := b.loadClosedWorkspaces(ctx, page, query); err != nil {
			return err
		}
	}
	page.Invitations, err = b.pendingInvitationsFor(ctx, workspace)
	page.InvitationCounts = map[string]int{}
	for _, invitation := range page.Invitations {
		page.InvitationCounts[invitation.Workspace]++
	}
	slices.SortStableFunc(page.Workspaces, func(a, b workspaceView) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return err
}

func workspaceMatchesSearch(workspace workspaceView, invitations []pendingInvitation, query string) bool {
	query = strings.ToLower(query)
	matches := func(s string) bool { return strings.Contains(strings.ToLower(s), query) }
	if matches(workspace.Name) {
		return true
	}
	for _, member := range workspace.Members {
		if matches(member.Person.Name) || matches(member.Person.Email) {
			return true
		}
	}
	for _, invitation := range invitations {
		if invitation.Workspace == workspace.ID && (matches(invitation.Person.Name) || matches(invitation.Person.Email)) {
			return true
		}
	}
	return false
}

func (b *browser) loadClosedWorkspaces(ctx context.Context, page *managementPage, query url.Values) error {
	search, number, err := readCustomerSearch(query)
	if err != nil {
		return err
	}
	people, err := b.closedWorkspacesByPerson(ctx, page.Lang, search)
	if err != nil {
		return err
	}
	page.Closed, err = b.closedWorkspaces(ctx, "", search, people, closedWorkspacePageSize+1, (number-1)*closedWorkspacePageSize)
	if err != nil {
		return err
	}
	page.ClosedPage = number
	if number > 1 {
		page.ClosedPrevious = b.closedWorkspaceURL(page.Lang, search, number-1)
	}
	if len(page.Closed) > closedWorkspacePageSize {
		page.ClosedNext = b.closedWorkspaceURL(page.Lang, search, number+1)
		page.Closed = page.Closed[:closedWorkspacePageSize]
	}
	other := "da"
	if page.Lang == "da" {
		other = "en"
	}
	if page.View == "closed" {
		page.LanguageURL = b.closedWorkspaceURL(other, search, number)
	}
	return nil
}

func (b *browser) closedWorkspaceURL(lang, search string, page uint64) string {
	target := url.Values{"lang": {lang}, "view": {"closed"}}
	if search != "" {
		target.Set("q", search)
	}
	if page > 1 {
		target.Set("page", strconv.FormatUint(page, 10))
	}
	return b.visible(customerWorkspacePath) + "?" + target.Encode()
}

// closedWorkspacesByPerson finds the closed workspaces with a matching member or invitation.
// Names and addresses come from the sign-in service, so the database cannot search them.
func (b *browser) closedWorkspacesByPerson(ctx context.Context, lang, search string) ([]string, error) {
	authority := humanOperatorAuthority(ctx)
	if search == "" || authority == nil {
		return nil, nil
	}
	held := managementPage{pageData: pageData{Lang: lang}}
	var err error
	if held.Workspaces, err = b.workspaceInventory(ctx, "", true); err != nil || len(held.Workspaces) == 0 {
		return nil, err
	}
	if held.Invitations, err = b.pendingInvitationsFor(ctx, ""); err != nil {
		return nil, err
	}
	b.identifyDirectoryPeople(ctx, &held, authority.principal.subject)
	var found []string
	for _, workspace := range held.Workspaces {
		if workspaceMatchesSearch(workspace, held.Invitations, search) {
			found = append(found, workspace.ID)
		}
	}
	return found, nil
}

func (b *browser) closedWorkspaces(ctx context.Context, workspace, search string, people []string, limit int, offset uint64) ([]closedCustomerWorkspace, error) {
	// Match the scheduled purge: the last membership event (including a
	// successor event after a transfer) starts retention; use closure when
	// this workspace never had a membership.
	rows, err := b.foundation.pool.Query(ctx, `SELECT w.workspace_id,COALESCE(w.display_name,w.workspace_id),
 CASE WHEN NOT w.access_ended THEN 'archived'
      WHEN public.portal_workspace_purge_state(w.workspace_id)='records' AND `+expiredWorkspaceQuotes+` THEN 'eligible'
      ELSE public.portal_workspace_purge_state(w.workspace_id) END,
 w.closed_at,COALESCE(h.last_event,w.closed_at)
 FROM (SELECT i.id AS workspace_id,s.display_name,COALESCE(s.closed_at,a.archived_at) AS closed_at,
         s.closed_at IS NOT NULL AS access_ended
       FROM portal_workspaces i LEFT JOIN portal_workspace_settings s ON s.workspace_id=i.id
       LEFT JOIN portal_workspace_archives a ON a.workspace_id=i.id
       WHERE (s.closed_at IS NOT NULL OR a.archived_at IS NOT NULL) AND ($1::text='' OR i.id=$1)
       AND ($2::text='' OR strpos(lower(COALESCE(s.display_name,i.id)),lower($2)) > 0 OR i.id=ANY($5))
       ORDER BY closed_at DESC,i.id LIMIT $3 OFFSET $4) w
 LEFT JOIN LATERAL (SELECT max(greatest(a.recorded_at,n.recorded_at)) AS last_event
  FROM portal_membership_transitions a
  LEFT JOIN portal_membership_transitions n ON n.previous_incarnation=a.incarnation
  WHERE a.client_id=w.workspace_id) h ON true
 ORDER BY w.closed_at DESC,w.workspace_id`, workspace, search, limit, offset, people)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[closedCustomerWorkspace])
}

func (b *browser) readStaleWorkspaces(ctx context.Context, page *managementPage) error {
	rows, err := b.foundation.pool.Query(ctx, `SELECT i.client_id,COALESCE(w.display_name,i.client_id),count(*)
 FROM portal_invitations i LEFT JOIN portal_workspace_settings w ON w.workspace_id=i.client_id
 WHERE i.issuer=$1 AND i.role='client' AND (i.revoked OR i.expires_at<=now())
 AND i.client_id NOT IN ($2,$3)
 AND NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=i.client_id AND m.role='operator')
 GROUP BY i.client_id,w.display_name ORDER BY min(i.expires_at),i.client_id LIMIT 100`, b.foundation.broker.issuer, operatorWorkspace, previewWorkspace)
	if err != nil {
		return err
	}
	page.Stale, err = pgx.CollectRows(rows, pgx.RowToStructByPos[staleWorkspaceInvitations])
	return err
}

type cleanupQuery interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func (b *browser) cleanupSelection(ctx context.Context, db cleanupQuery, workspace string) ([][]byte, string, error) {
	rows, err := db.Query(ctx, `SELECT token_digest FROM portal_invitations WHERE `+staleInvitations+`
 AND NOT EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=$2 AND role='operator')
 ORDER BY token_digest LIMIT $3`, b.foundation.broker.issuer, workspace, invitationCleanupLimit)
	if err != nil {
		return nil, "", err
	}
	digests, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, "", err
	}
	hash := sha256.New()
	for _, digest := range digests {
		_, _ = hash.Write(digest)
	}
	return digests, hex.EncodeToString(hash.Sum(nil)), nil
}

func (b *browser) readCleanupSelection(ctx context.Context, r *http.Request, page *cleanupPage) error {
	workspace := r.URL.Query().Get("workspace")
	if !validCustomerWorkspace(workspace) {
		return errOperatorInput
	}
	name, err := workspaceDisplayName(ctx, b.foundation.pool, workspace)
	if err != nil {
		return err
	}
	digests, fingerprint, err := b.cleanupSelection(ctx, b.foundation.pool, workspace)
	page.View = "cleanup-confirm"
	page.Detail = &workspaceView{ID: workspace, Name: name}
	page.CleanupCount = len(digests)
	page.CleanupFingerprint = fingerprint
	setOperatorTarget(ctx, workspace)
	return err
}

func (b *browser) cleanupCustomerInvitations(ctx context.Context, r *http.Request) (any, error) {
	if humanOperatorAuthority(ctx) == nil {
		return nil, ErrDenied
	}
	var workspace, fingerprint string
	if r.ParseForm() != nil || decodeOperatorInput(r, nil, map[string]*string{"workspace": &workspace, "fingerprint": &fingerprint}) != nil ||
		!validCustomerWorkspace(workspace) || len(fingerprint) != sha256.Size*2 {
		return nil, errOperatorInput
	}
	tx, err := b.beginWorkspaceChange(ctx, workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	digests, current, err := b.cleanupSelection(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	if len(digests) == 0 || current != fingerprint {
		return nil, errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	result, err := tx.Exec(ctx, `DELETE FROM portal_invitations WHERE `+staleInvitations+` AND token_digest=ANY($3::bytea[])`,
		b.foundation.broker.issuer, workspace, digests)
	if err != nil || result.RowsAffected() != int64(len(digests)) {
		return nil, errTriageStorage
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	return map[string]string{"removed": strconv.Itoa(len(digests))}, tx.Commit(ctx)
}
