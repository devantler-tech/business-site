package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

const customerAccountsPath = "/portal/operator/customer-accounts"
const pendingDeletionsView = "pending-deletions"

type customerAccountRow struct {
	Subject, Name, Email, URL string
	Workspaces                []customerAccountWorkspace
	Status                    string
	Deadline                  *time.Time
	Delete                    bool       // nobody uses the account, and the portal knows it only as a customer's
	DeleteBy                  *time.Time // its last day, or nil when the portal has no record of it
	ScheduledOn               *time.Time // the deletion date in the accepted warning
	WarningUnconfirmed        bool
	Unfinished                bool   // the person signed up without an invitation and never signed in
	EmptyWorkspace            string // the ID of the workspace that sign-up opened, until it is closed
}

type customerAccountWorkspace struct {
	ID, Name, RemoveURL string
	Invited, Revoked    bool
	CreatedAt           *time.Time
}

func (workspace customerAccountWorkspace) creationTime() string {
	if workspace.CreatedAt == nil {
		return ""
	}
	return workspace.CreatedAt.In(copenhagen).Format(time.DateTime)
}

func (row *customerAccountRow) distinguishWorkspaceNames(lang string) {
	type workspaceLabel struct{ name, created string }
	names := make(map[string]int, len(row.Workspaces))
	labels := make(map[workspaceLabel]int, len(row.Workspaces))
	for _, workspace := range row.Workspaces {
		name := strings.ToLower(workspace.Name)
		names[name]++
		labels[workspaceLabel{name, workspace.creationTime()}]++
	}

	createdText, referenceText := "created", "workspace reference"
	if lang == "da" {
		createdText, referenceText = "oprettet", "arbejdsområdets reference"
	}
	for i := range row.Workspaces {
		workspace := &row.Workspaces[i]
		name := strings.ToLower(workspace.Name)
		if names[name] < 2 {
			continue
		}
		created := workspace.creationTime()
		if created != "" && labels[workspaceLabel{name, created}] == 1 {
			workspace.Name += " (" + createdText + " " + created + ")"
		} else {
			workspace.Name += " (" + referenceText + " " + workspace.ID + ")"
		}
	}
}

func (row customerAccountRow) RetentionDate() string {
	return retentionLastDay(*row.Deadline)
}

func (row customerAccountRow) DeletionDate() string {
	return retentionLastDay(*row.DeleteBy)
}

// Overdue is true from the day after the last day.
func (row customerAccountRow) Overdue() bool {
	return row.DeleteBy != nil && row.DeletionDate() < time.Now().In(copenhagen).Format(time.DateOnly)
}

func (row customerAccountRow) StatusLabel(lang string) string {
	var en, da string
	switch row.Status {
	case "active":
		en, da = "Active", "Aktiv"
	case "former":
		en, da = "Former customer", "Tidligere kunde"
	case "invited":
		en, da = "Invited", "Inviteret"
	default:
		en, da = "No workspace", "Intet arbejdsområde"
	}
	if lang == "da" {
		return da
	}
	return en
}

type customerAccountsPage struct {
	pageData
	Accounts              []customerAccountRow
	ToDelete              []customerAccountRow // on the first page only
	ShowToDelete          bool
	ToDeleteUnavailable   bool // the whole directory could not be read, so no list is shown
	AutomaticExpiry       bool
	Account               *customerAccountRow
	Query, Previous, Next string
	BackURL, DeleteURL    string
	ConfirmDeletion       bool
	Page                  uint64
	Remove                *customerAccountWorkspace
	PendingURL            string
	PendingDeletions      []pendingCustomerDeletion
	ShowPendingDeletions  bool
	DirectoryUnavailable  bool
}

type pendingCustomerDeletion struct {
	Subject     string
	RequestedAt time.Time
	Automatic   bool
}

func customerAccountID(subject string) string {
	if len(subject) > 512 {
		return ""
	}
	return customeridentity.DexUser(subject, customeridentity.ZitadelConnectorID)
}

func (b *browser) operatorCustomerAccountsPage(w http.ResponseWriter, r *http.Request) {
	status, result := b.operatorCall(r, "customers.accounts.view", func(ctx context.Context, client string) ([]byte, error) {
		if humanOperatorAuthority(ctx) == nil {
			return nil, ErrDenied
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return nil, errOperatorInput
		}
		page := b.operatorData(r, "operator-customer-accounts", client)
		data := customerAccountsPage{pageData: page}
		if b.foundation.customers != nil {
			err = b.loadCustomerAccounts(ctx, &data, query)
		} else {
			err = errOperatorPageUnavailable
		}
		if errors.Is(err, errOperatorInput) || errors.Is(err, ErrDenied) {
			return nil, err
		}
		if err != nil {
			data = customerAccountsPage{pageData: page, DirectoryUnavailable: true}
		}
		var buffer bytes.Buffer
		if err := b.templates().ExecuteTemplate(&buffer, "operator.html", data); err != nil {
			return nil, err
		}
		if data.DirectoryUnavailable {
			return buffer.Bytes(), errOperatorPageUnavailable
		}
		return buffer.Bytes(), nil
	})
	switch status {
	case http.StatusOK, http.StatusBadRequest, http.StatusServiceUnavailable:
		b.writeOperatorActionPage(w, r, status, result)
	default:
		b.render(w, r, http.StatusForbidden, "error", "", "")
	}
}

func readCustomerSearch(query url.Values) (string, uint64, error) {
	search := strings.TrimSpace(query.Get("q"))
	if utf8.RuneCountInString(search) > 100 || !utf8.ValidString(search) || strings.ContainsFunc(search, unicode.IsControl) {
		return "", 0, errOperatorInput
	}
	page := uint64(1)
	if query.Has("page") {
		var err error
		page, err = strconv.ParseUint(query.Get("page"), 10, 32)
		if err != nil || page == 0 {
			return "", 0, errOperatorInput
		}
	}
	return search, page, nil
}

func (b *browser) loadCustomerAccounts(ctx context.Context, data *customerAccountsPage, query url.Values) error {
	var err error
	data.Query, data.Page, err = readCustomerSearch(query)
	if err != nil {
		return err
	}
	subject, view := query.Get("account"), query.Get("view")
	workspace := query.Get("workspace")
	if view == pendingDeletionsView {
		if subject != "" || workspace != "" || data.Query != "" || b.foundation.customerDeletion == nil {
			return errOperatorInput
		}
		return b.loadPendingCustomerDeletions(ctx, data)
	}
	if view != "" && ((view != "remove" && view != "delete-account") || subject == "") {
		return errOperatorInput
	}
	if workspace != "" && (view != "remove" || !validCustomerWorkspace(workspace)) {
		return errOperatorInput
	}
	target := url.Values{"lang": {data.Lang}}
	if data.Query != "" {
		target.Set("q", data.Query)
	}
	if data.Page > 1 {
		target.Set("page", strconv.FormatUint(data.Page, 10))
	}
	base := b.visible(customerAccountsPath) + "?"
	data.BackURL = base + target.Encode()

	var accounts []customeridentity.Account
	var more bool
	if subject != "" {
		id := customerAccountID(subject)
		if id == "" || !b.foundation.canInvite(subject, "client") {
			return errOperatorInput
		}
		setOperatorTarget(ctx, subject)
		account, err := b.foundation.customers.Account(ctx, id)
		if err != nil {
			return err
		}
		accounts = []customeridentity.Account{account}
	} else {
		if b.foundation.customerDeletion != nil {
			data.PendingURL = base + url.Values{"lang": {data.Lang}, "view": {pendingDeletionsView}}.Encode()
		}
		accounts, more, err = b.foundation.customers.SearchAccounts(ctx, data.Query, (data.Page-1)*customeridentity.AccountPageSize)
		if err != nil {
			return err
		}
		if data.Page > 1 {
			target.Set("page", strconv.FormatUint(data.Page-1, 10))
			data.Previous = base + target.Encode()
		}
		if more {
			target.Set("page", strconv.FormatUint(data.Page+1, 10))
			data.Next = base + target.Encode()
		}
		target.Set("page", strconv.FormatUint(data.Page, 10))
	}

	rows, err := b.foundation.customerAccountAccess(ctx, b.foundation.pool, accounts, data.Lang)
	if err != nil {
		return err
	}
	data.Accounts = rows
	if subject != "" {
		if len(data.Accounts) != 1 {
			return errOperatorInput
		}
		data.Account = &data.Accounts[0]
		data.Account.distinguishWorkspaceNames(data.Lang)
		data.Title = data.Account.Name
		target.Set("account", subject)
		waiting := data.Account.ScheduledOn != nil && data.Account.ScheduledOn.Format(time.DateOnly) > retentionLastDay(time.Now())
		canDelete := b.foundation.customerDeletion != nil && subject != previewSubject && !waiting
		switch view {
		case "delete-account":
			if !canDelete {
				return errOperatorInput
			}
			data.ConfirmDeletion = true
			data.BackURL = base + target.Encode()
			target.Set("view", view)
		case "remove":
			for _, candidate := range data.Account.Workspaces {
				if !candidate.Invited && (candidate.ID == workspace || workspace == "" && len(data.Account.Workspaces) == 1) {
					data.Remove = &candidate
				}
			}
			if data.Remove == nil {
				return errOperatorInput
			}
			data.BackURL = base + target.Encode()
			target.Set("view", "remove")
			target.Set("workspace", data.Remove.ID)
		case "":
			if b.foundation.reviewInvitationPreferencesReady(ctx) {
				data.ReviewPreferencesAvailable = true
				account := Principal{issuer: b.foundation.broker.issuer, subject: subject}
				data.ReviewInvitationsOptedOut, err = reviewInvitationOptedOut(ctx, b.foundation.pool, account)
				if err != nil {
					return err
				}
			}
			if canDelete {
				target.Set("view", "delete-account")
				data.DeleteURL = base + target.Encode()
			}
			target.Set("view", "remove")
			for i := range data.Account.Workspaces {
				candidate := &data.Account.Workspaces[i]
				if !candidate.Invited && validCustomerWorkspace(candidate.ID) {
					target.Set("workspace", candidate.ID)
					candidate.RemoveURL = base + target.Encode()
				}
			}
			target.Del("view")
			target.Del("workspace")
		}
	} else {
		if data.Query == "" && data.Page == 1 {
			data.ShowToDelete = true
			data.AutomaticExpiry = b.foundation.accountExpiryReady(ctx)
			data.ToDelete, err = b.foundation.accountsToDelete(ctx, b.foundation.pool, data.Lang)
			data.ToDeleteUnavailable = err != nil
		}
		for _, list := range [][]customerAccountRow{data.Accounts, data.ToDelete} {
			for i := range list {
				target.Set("account", list[i].Subject)
				list[i].URL = base + target.Encode()
			}
		}
		target.Del("account")
	}
	other := "da"
	if data.Lang == "da" {
		other = "en"
	}
	target.Set("lang", other)
	data.LanguageURL = base + target.Encode()
	return nil
}

// accountsToDelete lists every account that nobody uses: first those without a
// recorded last day, then the soonest last day. The portal's own login cannot read
// roles in the sign-in service, so the page asks the operator to look for one before
// deleting. The daily check has a separate login that can.
// It reads the whole directory in the order the accounts were created, so only a
// deletion moves the others. Each later page starts with the last account already read:
// when it does not, one was deleted in between and another could be missing, so the read
// fails instead.
func (s *Foundation) accountsToDelete(ctx context.Context, db accountQuery, lang string) ([]customerAccountRow, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out []customerAccountRow
	last, offset := "", uint64(0)
	for more := true; more; {
		var accounts []customeridentity.Account
		var err error
		if accounts, more, err = s.customers.ListAccounts(ctx, offset); err != nil {
			return nil, err
		}
		unread := accounts
		if last != "" {
			if len(accounts) == 0 || accounts[0].ID != last {
				return nil, errOperatorPageUnavailable
			}
			unread = accounts[1:]
		}
		if more && len(accounts) < 2 {
			return nil, errOperatorPageUnavailable
		}
		rows, err := s.customerAccountAccess(ctx, db, unread, lang)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.Delete {
				out = append(out, row)
			}
		}
		if more {
			offset += uint64(len(accounts) - 1)
			last = accounts[len(accounts)-1].ID
		}
	}
	slices.SortStableFunc(out, func(a, b customerAccountRow) int {
		switch {
		case a.DeleteBy == nil && b.DeleteBy == nil:
			return 0
		case a.DeleteBy == nil:
			return -1
		case b.DeleteBy == nil:
			return 1
		}
		return a.DeleteBy.Compare(*b.DeleteBy)
	})
	return out, nil
}

func (b *browser) loadPendingCustomerDeletions(ctx context.Context, data *customerAccountsPage) error {
	const list = `SELECT subject,requested_at,EXISTS (SELECT 1 FROM portal_account_expiry_receipts r
 WHERE r.issuer=d.issuer AND r.subject=d.subject) FROM portal_customer_deletions d
 WHERE issuer=$1 AND confirmed_at IS NULL ORDER BY requested_at,subject LIMIT $2 OFFSET $3`
	const pageSize = customeridentity.AccountPageSize
	rows, err := b.foundation.pool.Query(ctx, list, b.foundation.broker.issuer, pageSize+1, (data.Page-1)*pageSize)
	if err != nil {
		return err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pendingCustomerDeletion])
	if err != nil {
		return err
	}
	for i := range pending {
		pending[i].RequestedAt = pending[i].RequestedAt.In(copenhagen)
	}
	data.ShowPendingDeletions = true
	base := b.visible(customerAccountsPath) + "?"
	target := url.Values{"lang": {data.Lang}}
	data.BackURL = base + target.Encode()
	target.Set("view", pendingDeletionsView)
	if data.Page > 1 {
		target.Set("page", strconv.FormatUint(data.Page-1, 10))
		data.Previous = base + target.Encode()
	}
	if len(pending) > pageSize {
		target.Set("page", strconv.FormatUint(data.Page+1, 10))
		data.Next = base + target.Encode()
		pending = pending[:pageSize]
	}
	data.PendingDeletions = pending
	other := "da"
	if data.Lang == "da" {
		other = "en"
	}
	target.Set("lang", other)
	target.Set("page", strconv.FormatUint(data.Page, 10))
	data.LanguageURL = base + target.Encode()
	return nil
}

type customerWorkspaceAccess struct {
	Subject, Workspace, WorkspaceName string
	Invited, Revoked, Former          bool
	Deadline, WorkspaceCreated        *time.Time
	Delete                            bool
	DeleteBy                          *time.Time
	ScheduledOn                       *time.Time
	WarningUnconfirmed                bool
	Unfinished                        bool
	EmptyWorkspace                    string
}

// The accounts to delete and their last days come from the same facts as the daily
// check, so the page and the check always agree. A former customer's deadline is
// shown once a closure is recorded, also when two workspaces closed at the same time
// and the check asks for attention instead.
const customerAccountAccessSQL = `WITH facts AS (` + customerRetentionFactsSQL + `), access AS (
 SELECT subject,client_id,false AS invited,revoked FROM portal_memberships
 WHERE issuer=$1 AND subject=ANY($2::text[]) AND role='client' AND client_id NOT IN ($3,$4)
 UNION
 SELECT i.subject,i.client_id,true,false
 FROM portal_invitations i
 WHERE i.issuer=$1 AND i.subject=ANY($2::text[]) AND i.role='client'
  AND NOT i.revoked AND i.expires_at>now() AND i.client_id NOT IN ($3,$4)
  AND NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=i.issuer AND m.subject=i.subject AND m.client_id=i.client_id)
), open_access AS (
 SELECT a.*,COALESCE(w.display_name,a.client_id) AS name FROM access a
 LEFT JOIN portal_workspace_settings w ON w.workspace_id=a.client_id WHERE w.closed_at IS NULL
)
 SELECT person.subject, COALESCE(a.client_id,''),COALESCE(a.name,''),
 COALESCE(a.invited,false),COALESCE(a.revoked,false),
 person.former, CASE WHEN EXISTS (
  SELECT 1 FROM portal_customer_account_closures c
  JOIN portal_membership_transitions h ON h.incarnation=c.membership_event
  WHERE h.issuer=$1 AND h.subject=person.subject
 ) THEN person.last_day END, w.created_at,
 person.unused AND NOT EXISTS (SELECT 1 FROM portal_customer_deletions d WHERE d.issuer=$1 AND d.subject=person.subject) AND` + retentionCustomerOnlySQL + `,
 person.last_day,CASE WHEN warning.state='sent' THEN warning.delete_on END,coalesce(warning.state='unconfirmed',false),
 person.unused AND NOT person.former AND signed_up.workspace_id IS NOT NULL,
 CASE WHEN person.unused AND NOT person.former AND signed_up.closed_at IS NULL THEN COALESCE(signed_up.workspace_id,'') ELSE '' END
 FROM facts AS person
 LEFT JOIN portal_account_expiry_warnings warning ON warning.membership_event=person.membership_event
 LEFT JOIN open_access a ON a.subject=person.subject
 LEFT JOIN LATERAL (
  SELECT s.workspace_id,s.closed_at FROM portal_invitations i
  JOIN portal_workspace_settings s ON s.workspace_id=i.client_id
  WHERE i.issuer=$1 AND i.subject=person.subject AND s.signed_up_at IS NOT NULL
   -- Only the person who opened the workspace was ever invited to it, and nobody used it.
   AND NOT EXISTS (SELECT 1 FROM portal_invitations o WHERE o.client_id=i.client_id AND (o.issuer,o.subject)<>(i.issuer,i.subject))
   AND NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=i.client_id)
   AND NOT EXISTS (SELECT 1 FROM portal_membership_transitions t WHERE t.client_id=i.client_id)
   AND NOT EXISTS (SELECT 1 FROM portal_requests r WHERE r.client_id=i.client_id)
  ORDER BY s.signed_up_at DESC LIMIT 1
 ) signed_up ON true
 LEFT JOIN portal_workspaces w ON w.id=a.client_id
 WHERE NOT EXISTS (SELECT 1 FROM portal_memberships op WHERE op.issuer=$1 AND op.subject=person.subject AND op.role='operator')
 ORDER BY a.name,a.client_id`

// accountQuery is the pool, or the one connection that the mail worker holds.
type accountQuery interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func (s *Foundation) customerAccountAccess(ctx context.Context, db accountQuery, accounts []customeridentity.Account, lang string) ([]customerAccountRow, error) {
	subjects := make([]string, 0, len(accounts))
	for _, account := range accounts {
		subject := customeridentity.DexSubject(account.ID, customeridentity.ZitadelConnectorID)
		if s.canInvite(subject, "client") {
			subjects = append(subjects, subject)
		}
	}
	if len(subjects) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, customerAccountAccessSQL, s.broker.issuer, subjects, operatorWorkspace, previewWorkspace)
	if err != nil {
		return nil, err
	}
	records, err := pgx.CollectRows(rows, pgx.RowToStructByPos[customerWorkspaceAccess])
	if err != nil {
		return nil, err
	}
	access := make(map[string][]customerWorkspaceAccess, len(accounts))
	for _, record := range records {
		access[record.Subject] = append(access[record.Subject], record)
	}
	out := make([]customerAccountRow, 0, len(accounts))
	for _, account := range accounts {
		subject := customeridentity.DexSubject(account.ID, customeridentity.ZitadelConnectorID)
		records, ok := access[subject]
		if !ok {
			continue
		}
		out = append(out, accountRow(account, records, lang))
	}
	return out, nil
}

func accountRow(account customeridentity.Account, access []customerWorkspaceAccess, lang string) customerAccountRow {
	name, email := account.Name, account.Email
	if name == "" || name == email {
		name, email = email, ""
	}
	if name == "" {
		name = "Unnamed customer"
		if lang == "da" {
			name = "Kunde uden navn"
		}
	}
	row := customerAccountRow{Subject: access[0].Subject, Name: name, Email: email, Delete: access[0].Delete, DeleteBy: access[0].DeleteBy,
		ScheduledOn: access[0].ScheduledOn, WarningUnconfirmed: access[0].WarningUnconfirmed,
		Unfinished: access[0].Unfinished, EmptyWorkspace: access[0].EmptyWorkspace}
	var member, invited, revoked bool
	for _, record := range access {
		if record.Workspace == "" {
			continue
		}
		row.Workspaces = append(row.Workspaces, customerAccountWorkspace{
			ID: record.Workspace, Name: record.WorkspaceName, Invited: record.Invited, Revoked: record.Revoked,
			CreatedAt: record.WorkspaceCreated,
		})
		invited = invited || record.Invited
		revoked = revoked || record.Revoked
		member = member || !record.Invited && !record.Revoked
	}
	switch {
	case member:
		row.Status = "active"
	case invited:
		row.Status = "invited"
	case revoked || access[0].Former:
		row.Status, row.Deadline = "former", access[0].Deadline
	default:
		row.Status = "unassigned"
	}
	return row
}
