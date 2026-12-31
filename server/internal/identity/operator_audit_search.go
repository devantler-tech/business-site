package identity

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const auditPageSize = 25
const auditSearchDate = "2006-01-02"

// Only these successful browser reads are hidden in the focused view. Failed
// and refused reads, earlier support access, and unidentified actions stay visible.
var auditRoutineViews = []string{"audit.view", "customers.view", "customers.accounts.view", "invitations.view"}

type auditSearch struct {
	Query, Actor, Outcome string
	From, To              string
	Start, End            *time.Time
	Cursor                time.Time
	ID                    pgtype.UUID
	Newer, ByPerson       bool
	HideRoutine           bool
}

type auditSearchPage struct {
	pageData
	Search            auditSearch
	Older             string
	Newer             string
	Events            []auditDisplayEvent
	NameSearchMessage string
	ActivityURL       string
}

type auditSearchEvent struct {
	auditEntry
	ID, Issuer, WorkspaceName, RequestTitle string
}

type auditDisplayEvent struct {
	At                    time.Time
	Actor, Action, Target string
	Outcome               string
}

type auditChoice struct {
	Value, Label string
	Selected     bool
}

func (p auditSearchPage) SearchModes() []auditChoice {
	return []auditChoice{
		{"", auditLabel(p.Lang, "Action, workspace, or title", "Handling, arbejdsområde, titel"), !p.Search.ByPerson},
		{"person", auditLabel(p.Lang, "Person’s name", "Navn"), p.Search.ByPerson},
	}
}

func (p auditSearchPage) ActorChoices() []auditChoice {
	return []auditChoice{
		{"me", auditLabel(p.Lang, "My activity", "Mine handlinger"), p.Search.Actor == "me"},
		{"operator", auditLabel(p.Lang, "Operator", "Operatør"), p.Search.Actor == "operator"},
		{"agent", "Agent", p.Search.Actor == "agent"},
		{"other", auditLabel(p.Lang, "Other actor", "Anden aktør"), p.Search.Actor == "other"},
	}
}

func (p auditSearchPage) OutcomeChoices() []auditChoice {
	if p.Lang == "da" {
		return p.outcomeChoices("Tilladt", "Afvist", "Fejl")
	}
	return p.outcomeChoices("Allowed", "Refused", "Failed")
}

func (p auditSearchPage) outcomeChoices(allowed, refused, failed string) []auditChoice {
	return []auditChoice{
		{"allowed", allowed, p.Search.Outcome == "allowed"},
		{"refused", refused, p.Search.Outcome == "refused"},
		{"failed", failed, p.Search.Outcome == "failed"},
	}
}

func readAuditSearch(rawQuery string) (auditSearch, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return auditSearch{}, errOperatorInput
	}
	for key, values := range query {
		switch key {
		case "lang", "q", "by", "actor", "outcome", "from", "to", "before", "after", "activity":
			if len(values) == 1 && len(values[0]) <= 120 && utf8.ValidString(values[0]) && !strings.ContainsFunc(values[0], unicode.IsControl) {
				continue
			}
		}
		return auditSearch{}, errOperatorInput
	}
	f := auditSearch{Query: strings.TrimSpace(query.Get("q")), Actor: query.Get("actor"), Outcome: query.Get("outcome"), From: query.Get("from"), To: query.Get("to")}
	switch query.Get("activity") {
	case "":
		f.HideRoutine = true
	case "all":
	default:
		return auditSearch{}, errOperatorInput
	}
	switch query.Get("by") {
	case "person":
		f.ByPerson = true
	case "":
	default:
		return auditSearch{}, errOperatorInput
	}
	switch f.Actor {
	case "", "me", "operator", "agent", "other":
	default:
		return auditSearch{}, errOperatorInput
	}
	switch f.Outcome {
	case "", "allowed", "refused", "failed":
	default:
		return auditSearch{}, errOperatorInput
	}
	if f.Start, err = auditDate(f.From, false); err != nil {
		return auditSearch{}, err
	}
	if f.End, err = auditDate(f.To, true); err != nil || (f.Start != nil && f.End != nil && !f.Start.Before(*f.End)) {
		return auditSearch{}, errOperatorInput
	}
	before, after := query.Get("before"), query.Get("after")
	if query.Has("before") && query.Has("after") {
		return auditSearch{}, errOperatorInput
	}
	if query.Has("before") || query.Has("after") {
		cursor := before + after
		at, id, ok := strings.Cut(cursor, ",")
		f.Cursor, err = time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || f.ID.Scan(id) != nil || !f.ID.Valid {
			return auditSearch{}, errOperatorInput
		}
		f.Newer = query.Has("after")
	}
	return f, nil
}

func auditDate(value string, through bool) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	date, err := time.ParseInLocation(auditSearchDate, value, copenhagen)
	if err != nil || date.Format(auditSearchDate) != value {
		return nil, errOperatorInput
	}
	if through {
		date = date.AddDate(0, 0, 1)
	}
	return &date, nil
}

func (f auditSearch) values(lang string) url.Values {
	params := url.Values{"lang": {lang}}
	if !f.HideRoutine {
		params.Set("activity", "all")
	}
	if f.ByPerson {
		params.Set("by", "person")
	}
	for key, value := range map[string]string{"q": f.Query, "actor": f.Actor, "outcome": f.Outcome, "from": f.From, "to": f.To} {
		if value != "" {
			params.Set(key, value)
		}
	}
	return params
}

func (f auditSearch) pageLink(path, lang, direction string, entry auditSearchEvent) string {
	params := f.values(lang)
	params.Set(direction, auditCursor(entry.At, entry.ID))
	return path + "?" + params.Encode()
}

func auditCursor(at time.Time, id string) string {
	return at.UTC().Format(time.RFC3339Nano) + "," + id
}

// languageLink opens the same results, on the same page, in another language.
func (f auditSearch) languageLink(path, lang string) string {
	params := f.values(lang)
	if f.ID.Valid {
		direction := "before"
		if f.Newer {
			direction = "after"
		}
		params.Set(direction, auditCursor(f.Cursor, f.ID.String()))
	}
	return path + "?" + params.Encode()
}

// Offer audit targets include the immutable proposal version. Resolve the same
// title for display and search, even if the request has since been revised.
const auditRequestTitle = `CASE
 WHEN a.action=ANY($21::text[]) THEN
   CASE WHEN offer.request_revision=0 THEN q.title ELSE offer_request.title END
 ELSE ` + requestCurrentTitle + ` END`

func (b *browser) searchOperatorAudit(ctx context.Context, f auditSearch, people []string, viewer Principal) ([]auditSearchEvent, bool, error) {
	order := `AND ($7::uuid IS NULL OR (a.at,a.id)<($6::timestamptz,$7)) ORDER BY a.at DESC,a.id DESC`
	if f.Newer {
		order = `AND ($7::uuid IS NULL OR (a.at,a.id)>($6::timestamptz,$7)) ORDER BY a.at,a.id`
	}
	rows, err := b.foundation.pool.Query(ctx, `
 SELECT a.id::text,at,actor_kind,actor_subject,action,target,outcome,actor_issuer,
 COALESCE(w.display_name,company.id,''),COALESCE(`+auditRequestTitle+`,'')
 FROM portal_operator_audit a
 LEFT JOIN portal_workspace_settings w ON w.workspace_id=a.target AND a.action=ANY($9::text[])
 LEFT JOIN portal_workspaces company ON company.id=$18 AND company.id=a.target
   AND a.action IN ('company.enter','company.leave') AND a.outcome='allowed' AND a.actor_kind='operator'
 LEFT JOIN portal_requests q ON q.id=split_part(a.target,'/',1) AND a.action=ANY($11::text[])
   AND a.outcome='allowed' AND a.actor_kind IN ('operator','agent')
 `+requestLatestRevision+`
 LEFT JOIN portal_proposals offer ON (offer.request_id,offer.client_id)=(q.id,q.client_id)
   AND a.action=ANY($21::text[]) AND a.actor_kind='operator' AND a.target=q.id||'/'||offer.version::text
 LEFT JOIN portal_request_revisions offer_request ON
   (offer_request.request_id,offer_request.client_id,offer_request.revision)=(q.id,q.client_id,offer.request_revision)
 WHERE (CASE WHEN $12::boolean THEN
   a.actor_issuer=$14 AND a.outcome='allowed' AND
     ((a.actor_kind='operator' AND a.actor_subject=ANY($13::text[])) OR
      (a.action=ANY($15::text[]) AND a.target=ANY($13::text[])))
 ELSE $1='' OR strpos(lower(action),lower($1))>0 OR strpos(lower(target),lower($1))>0
   OR strpos(lower(actor_subject),lower($1))>0 OR strpos(lower(w.display_name),lower($1))>0
   OR strpos(lower(`+auditRequestTitle+`),lower($1))>0 OR action=ANY($10::text[]) END)
 AND (CASE $2 WHEN '' THEN true
       WHEN 'me' THEN a.actor_kind='operator' AND (a.actor_issuer,a.actor_subject)=($19,$20)
       ELSE a.actor_kind=$2 END)
 AND ($3='' OR outcome=$3)
 AND NOT ($16::boolean AND a.actor_kind='operator' AND a.outcome='allowed' AND a.action=ANY($17::text[]))
 AND ($4::timestamptz IS NULL OR at>=$4) AND ($5::timestamptz IS NULL OR at<$5)
 `+order+` LIMIT $8`, f.Query, f.Actor, f.Outcome, f.Start, f.End, f.Cursor, f.ID, auditPageSize+1,
		auditWorkspaceActions, matchedAuditActions(f.Query), auditRequestActions,
		f.ByPerson && f.Query != "", people, b.foundation.broker.issuer, auditPersonTargetActions, f.HideRoutine, auditRoutineViews,
		operatorWorkspace, viewer.issuer, viewer.subject, auditOfferActions)
	if err != nil {
		return nil, false, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (auditSearchEvent, error) {
		var e auditSearchEvent
		err := row.Scan(&e.ID, &e.At, &e.Kind, &e.Subject, &e.Action, &e.Target, &e.Outcome, &e.Issuer, &e.WorkspaceName, &e.RequestTitle)
		return e, err
	})
	more := len(list) > auditPageSize
	if more {
		list = list[:auditPageSize]
	}
	if f.Newer {
		slices.Reverse(list)
	}
	return list, more, err
}

func (b *browser) populateAuditPage(ctx context.Context, page *auditSearchPage) error {
	authority := humanOperatorAuthority(ctx)
	if authority == nil {
		return ErrDenied
	}
	path := b.visible("/portal/operator/audit")
	page.LanguageURL = page.Search.languageLink(path, auditLabel(page.Lang, "da", "en"))
	other := page.Search
	other.HideRoutine = !other.HideRoutine
	page.ActivityURL = path + "?" + other.values(page.Lang).Encode()
	var people []string
	if page.Search.ByPerson && page.Search.Query != "" {
		people, page.NameSearchMessage = b.auditPersonSubjects(ctx, page.Search.Query, page.Lang)
		if len(people) == 0 {
			return nil
		}
	}
	list, more, err := b.searchOperatorAudit(ctx, page.Search, people, authority.principal)
	if err != nil || len(list) == 0 {
		return err
	}
	profiles := b.auditProfiles(ctx, list)
	for _, entry := range list {
		page.Events = append(page.Events, entry.display(page.Lang, authority.principal, b.foundation.broker.issuer, profiles))
	}
	if more && page.Search.Newer || page.Search.ID.Valid && !page.Search.Newer {
		page.Newer = page.Search.pageLink(path, page.Lang, "after", list[0])
	}
	if more && !page.Search.Newer || page.Search.ID.Valid && page.Search.Newer {
		page.Older = page.Search.pageLink(path, page.Lang, "before", list[len(list)-1])
	}
	return nil
}

func (b *browser) auditPersonSubjects(ctx context.Context, term, lang string) ([]string, string) {
	unavailable := auditLabel(lang, "Name search is temporarily unavailable. Try again or search event details.", "Søg efter navn igen senere, eller søg efter handling eller arbejdsområde.")
	if b.foundation.customers == nil || !b.operatorMutationAllowed(ctx, b.foundation.pool) {
		return nil, unavailable
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	accounts, more, err := b.foundation.customers.SearchAccounts(lookup, term, 0)
	if err != nil {
		return nil, unavailable
	}
	if more {
		return nil, auditLabel(lang, "Enter more of the name to narrow the search.", "Prøv med et længere navn.")
	}
	term = strings.ToLower(term)
	var subjects []string
	for _, account := range accounts {
		if name := auditDisplayName(account.Profile, ""); strings.Contains(strings.ToLower(name), term) {
			subjects = append(subjects, customeridentity.DexSubject(account.ID, customeridentity.ZitadelConnectorID))
		}
	}
	return subjects, ""
}

func (b *browser) auditProfiles(ctx context.Context, list []auditSearchEvent) map[string]customeridentity.Profile {
	if b.foundation.customers == nil {
		return nil
	}
	ids := map[string]struct{}{}
	for _, entry := range list {
		if entry.Issuer != b.foundation.broker.issuer || entry.Outcome != "allowed" {
			continue
		}
		if auditHasCustomerTarget(entry.Action) {
			addAuditProfile(ids, entry.Target)
		}
		if entry.Kind == "operator" {
			addAuditProfile(ids, entry.Subject)
		}
	}
	if len(ids) == 0 || !b.operatorMutationAllowed(ctx, b.foundation.pool) {
		return nil
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	profiles, _ := b.foundation.customers.Profiles(lookup, slices.Sorted(maps.Keys(ids)))
	return profiles
}

func addAuditProfile(ids map[string]struct{}, subject string) {
	if id := customeridentity.DexUser(subject, customeridentity.ZitadelConnectorID); id != "" {
		ids[id] = struct{}{}
	}
}
