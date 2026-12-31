package identity

// cspell:words genåbn genåbnet projekter Rediger Projekttype ændring

// cspell:words bygger løst markér retur besked klage

import (
	"regexp"
	"slices"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

// Older support entries show only the case reference, never the membership ID.
const (
	supportViewAction = "support.view"
	supportBasisAudit = "support.request-recorded"
)

var supportCase = regexp.MustCompile(`^CASE-[0-9]{4,10}$`)

var auditWorkspaceActions = []string{
	"company.enter", "company.leave",
	"workspaces.create", "workspaces.rename", "workspaces.delete", "workspaces.purge",
	archiveWorkspaceAction, reopenWorkspaceAction, "workspaces.archived", "workspaces.reopened",
	editWorkspaceAction, "workspaces.contact", "workspaces.invoice-email",
	linkBillingContactAction, recordReturnedEmailAction, handleReturnedEmailAction,
	"workspaces.members.list", "invitations.create", "invitations.cleanup", "customers.view",
}

var auditOfferActions = []string{auditOfferDraft, auditOfferShare, auditOfferWithdraw}

var auditRequestActions = append([]string{
	"projects.close", "projects.reopen", "projects.archive",
	"projects.edit", "projects.title", "projects.description", "projects.kind", "projects.withdraw",
	markAskedKindAction, startProjectAction, agentOfferDraftRead, agentOfferDraftSave, agentOfferFeedback, agentProjectFeedbackRead,
}, auditOfferActions...)

var auditPersonTargetActions = []string{
	"members.remove", "members.deactivate", "members.reactivate", "invitations.revoke", "invitations.retry-email",
	"customers.accounts.delete", "customers.accounts.view", operatorReviewEmailOptOutAction,
}

func auditHasCustomerTarget(action string) bool {
	return slices.Contains(auditPersonTargetActions, action)
}

func (e auditSearchEvent) display(lang string, viewer Principal, broker string, profiles map[string]customeridentity.Profile) auditDisplayEvent {
	actor := auditLabel(lang, "Other actor", "Anden aktør")
	switch e.Kind {
	case "operator":
		actor = auditLabel(lang, "Operator", "Operatør")
		if e.Issuer == viewer.issuer && e.Subject == viewer.subject {
			actor = auditLabel(lang, "You", "Dig")
		} else if e.Issuer == broker && e.Outcome == "allowed" {
			actor = auditProfileName(profiles, e.Subject, actor)
		}
	case "agent":
		actor = "Agent"
	}
	return auditDisplayEvent{At: e.At.In(copenhagen), Actor: actor, Action: auditActionLabel(lang, e.Action),
		Target: e.displayTarget(lang, broker, profiles), Outcome: e.Outcome}
}

func (e auditSearchEvent) displayTarget(lang, broker string, profiles map[string]customeridentity.Profile) string {
	if e.Target == "" {
		return ""
	}
	switch {
	case slices.Contains(auditWorkspaceActions, e.Action):
		if e.WorkspaceName != "" {
			return e.WorkspaceName
		}
		return auditLabel(lang, "Workspace unavailable", "Arbejdsområde ikke tilgængeligt")
	case slices.Contains(auditRequestActions, e.Action) && e.Outcome == "allowed" && (e.Kind == "operator" || e.Kind == "agent"):
		title := e.RequestTitle
		if title == "" {
			title = auditLabel(lang, "Request unavailable", "Anmodning ikke tilgængelig")
		}
		if slices.Contains(auditOfferActions, e.Action) {
			_, version, _ := strings.Cut(e.Target, "/")
			if number, valid := proposalNumber(version, 50); valid && number > 0 {
				title += " · Version " + version
			}
		}
		return title
	case auditHasCustomerTarget(e.Action):
		unavailable := auditLabel(lang, "Customer unavailable", "Kunde ikke tilgængelig")
		if e.Issuer == broker && e.Outcome == "allowed" {
			return auditProfileName(profiles, e.Target, unavailable)
		}
		return unavailable
	case e.Action == supportViewAction || e.Action == supportBasisAudit:
		if reference, _, ok := strings.Cut(e.Target, "/"); ok && supportCase.MatchString(reference) {
			return reference
		}
	case e.Action == hostingNoticeViewAction || e.Action == hostingDecisionAction || e.Action == hostingOutcomeAction || e.Action == hostingStatementAction ||
		e.Action == hostingToldAction || e.Action == hostingComplaintAction || e.Action == issueReportViewAction:
		if opaqueRequestID.MatchString(e.Target) {
			return e.Target[:8]
		}
	}
	return ""
}

func auditProfileName(profiles map[string]customeridentity.Profile, subject, fallback string) string {
	return auditDisplayName(profiles[customeridentity.DexUser(subject, customeridentity.ZitadelConnectorID)], fallback)
}

func auditDisplayName(profile customeridentity.Profile, fallback string) string {
	if profile.Name == "" || strings.EqualFold(profile.Name, profile.Email) {
		return fallback
	}
	return profile.Name
}

var auditActions = map[string][2]string{
	"audit.list":                {"Read audit events", "Læs revisionshændelser"},
	"audit.view":                {"View audit log", "Se revisionslog"},
	"company.enter":             {"Open company workspace", "Åbn virksomhedens arbejdsområde"},
	"company.leave":             {"Return from company workspace", "Forlad virksomhedens arbejdsområde"},
	"calendar.conflicts.view":   {"Review calendar conflicts", "Se kalenderkonflikter"},
	"customers.view":            {"View workspaces", "Se arbejdsområder"},
	"customers.accounts.view":   {"View customer accounts", "Se kundekonti"},
	"customers.accounts.delete": {"Delete customer account", "Slet kundekonto"},
	hostingNoticeViewAction:     {"View hosting reports", "Se indberetninger om hosting"},
	hostingDecisionAction:       {"Record hosting report decision", "Registrer beslutning om hosting"},
	hostingOutcomeAction:        {"Queue hosting decision email", "Sæt e-mail med beslutning om hosting i kø"},
	hostingStatementAction:      {"Queue customer hosting statement", "Sæt e-mail til kunden om hosting i kø"},
	hostingToldAction:           {"Record that a person was told about a hosting decision", "Registrer besked om beslutning om hosting"},
	hostingComplaintAction:      {"Record complaint about hosting decision", "Registrer klage over beslutning om hosting"},
	issueReportViewAction:       {"View problem reports", "Se problemindberetninger"},
	"invitations.cleanup":       {"Clear expired invitations", "Ryd udløbne invitationer"},
	"invitations.create":        {"Invite customer", "Inviter kunde"},
	"invitations.list":          {"List invitations", "Vis invitationer"},
	"invitations.retry-email":   {"Retry invitation email", "Prøv at sende invitationsmail igen"},
	"invitations.revoke":        {"Revoke invitation", "Træk invitation tilbage"},
	"invitations.view":          {"View invitation form", "Se invitationsformular"},
	"members.deactivate":        {"Suspend workspace access", "Sæt adgang til arbejdsområde på pause"},
	"members.reactivate":        {"Restore workspace access", "Gendan adgang til arbejdsområde"},
	"members.remove":            {"Remove workspace access", "Fjern adgang til arbejdsområde"},
	"openapi.read":              {"Read API description", "Læs API-beskrivelse"},
	supportBasisAudit:           {"Record support request", "Registrer supportanmodning"},
	supportViewAction:           {"View customer portal for support", "Se kundeportal for support"},
	"work.eligibility.list":     {"View work eligibility", "Se godkendt arbejde"},
	agentOfferDraftRead:         {"Read offer draft brief", "Læs grundlag for tilbud"},
	agentOfferDraftSave:         {"Save private offer draft", "Gem privat udkast til tilbud"},
	agentOfferFeedback:          {"Read offer feedback", "Læs feedback på tilbud"},
	agentProjectFeedbackRead:    {"Read delivery feedback", "Læs feedback på leveringen"},
	auditOfferDraft:             {"Save private offer draft", "Gem privat udkast"},
	auditOfferShare:             {"Share offer", "Del tilbud"},
	auditOfferWithdraw:          {"Withdraw offer", "Træk tilbud tilbage"},
	agentPortalView:             {"View portal page as agent", "Se side i portalen som agent"},
	"workspaces.create":         {"Create workspace", "Opret arbejdsområde"},
	archiveWorkspaceAction:      {"Close workspace", "Luk arbejdsområde"},
	reopenWorkspaceAction:       {"Reopen workspace", "Genåbn arbejdsområde"},
	"workspaces.archived":       {"Workspace closed", "Arbejdsområde lukket"},
	"workspaces.reopened":       {"Workspace reopened", "Arbejdsområde genåbnet"},
	"projects.close":            {"Close project", "Luk projekt"},
	"projects.reopen":           {"Reopen project", "Genåbn projekt"},
	"projects.archive":          {"Manage projects", "Administrer projekter"},
	"projects.delete":           {"Delete project", "Slet projekt"},
	"projects.remove":           {"Review project deletion", "Tjek sletning af projekter"},
	"projects.new":              {"Choose customer for project", "Vælg kunde til projekt"},
	"projects.edit":             {"Edit project", "Rediger projekt"},
	"projects.title":            {"Project title changed", "Projektets titel ændret"},
	"projects.description":      {"Project description changed", "Projektets beskrivelse ændret"},
	"projects.kind":             {"Project type changed", "Projekttype ændret"},
	"projects.withdraw":         {"Proposal withdrawn after edit", "Tilbud trukket tilbage efter ændring"},
	"workspaces.delete":         {"End workspace access", "Fjern adgang til arbejdsområde"},
	"workspaces.list":           {"List workspaces", "Vis arbejdsområder"},
	"workspaces.members.list":   {"View workspace members", "Se medlemmer af arbejdsområde"},
	"workspaces.purge":          {"Delete closed workspace", "Slet lukket arbejdsområde"},
	"workspaces.rename":         {"Rename workspace", "Omdøb arbejdsområde"},
	editWorkspaceAction:         {"Edit customer", "Ret kunde"},
	"workspaces.contact":        {"Change contact details", "Ret kontaktoplysninger"},
	"workspaces.invoice-email":  {"Change invoice email", "Ret mail til fakturaer"},
	startProjectAction:          {"Start project for customer", "Start projekt for kunde"},
	markAskedKindAction:         {"Mark the kind a request asks for", "Markér, hvad en forespørgsel handler om"},
	countAskedKindAction:        {"Count a question about something we don’t build", "Tæl et spørgsmål om noget, vi ikke bygger"},
	linkBillingContactAction:    {"Link billing contact", "Tilknyt fakturakontakt"},

	recordReturnedEmailAction:       {"Record returned email", "Registrer e-mail, der kom retur"},
	handleReturnedEmailAction:       {"Mark returned email as handled", "Markér e-mail, der kom retur, som løst"},
	operatorReviewEmailOptOutAction: {"Record review email opt-out", "Registrer fravalg af e-mails om anmeldelser"},
}

func auditActionLabel(lang, action string) string {
	base, attempt := strings.CutSuffix(action, auditAttemptSuffix)
	if labels, ok := auditActions[base]; ok {
		label := auditLabel(lang, labels[0], labels[1])
		if attempt {
			return label + auditLabel(lang, " (attempt)", " (forsøg)")
		}
		return label
	}
	return auditLabel(lang, "Recorded activity", "Registreret aktivitet")
}

func matchedAuditActions(query string) []string {
	if query == "" {
		return nil
	}
	query = strings.ToLower(query)
	var matches []string
	for action := range auditActions {
		for _, candidate := range []string{action, action + auditAttemptSuffix} {
			if strings.Contains(strings.ToLower(auditActionLabel("en", candidate)), query) ||
				strings.Contains(strings.ToLower(auditActionLabel("da", candidate)), query) {
				matches = append(matches, candidate)
			}
		}
	}
	return matches
}

func auditLabel(lang, english, danish string) string {
	if lang == "da" {
		return danish
	}
	return english
}
