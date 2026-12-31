package identity

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type agentActivity struct {
	Needs    []agentNeed
	Projects []agentProject
	History  []agentEvent
	sources  agentSources
}

type agentNeed struct {
	Request, Title, Customer string
	Stop                     workStop
}

type agentProject struct {
	Request, Title, Customer, Now, Next, Last, Recent, Website string
	Delayed, Paused                                            bool
}

type agentEvent struct{ Date, Text string }

type agentSources struct{ project, task, report, progress, website, delivery, questions, suggestions, automatic, applications bool }

// The project, an included task and a linked report have the same gates as
// their individual decisions. The progress feed and live address are optional.
func (s *Foundation) agentActivityCurrent(ctx context.Context, p Principal, a *agentActivity) bool {
	gates := a.sources
	return (!gates.project || s.stopReady(ctx, false, false)) &&
		(!gates.task || s.stopReady(ctx, false, true)) &&
		(!gates.report || s.stopReady(ctx, true, false)) &&
		(!gates.delivery || s.deliveryReady(ctx)) &&
		(!gates.questions || s.questionsReady(ctx)) &&
		(!gates.suggestions || s.suggestionsReady(ctx) && gates.automatic == s.automaticReady(ctx)) &&
		(!gates.applications || s.applicationChoices(ctx)) &&
		(!gates.progress || s.operatorProjectProgressReady(ctx)) &&
		(!gates.website || s.websiteReady(ctx)) &&
		s.triageReady(ctx) && s.workPauseReady(ctx) && s.canAnswerWork(p) && ctx.Err() == nil
}

type agentFact struct {
	Project, Request, ProjectTitle, Title, Customer, Task, Source, Kind, Reason, Detail string
	Sequence                                                                            int64
	At                                                                                  time.Time
	Paused                                                                              bool
	Danish, ResultURL                                                                   string
	Human                                                                               bool
	Consent                                                                             *time.Time
	Website                                                                             string
	Hosting                                                                             bool
	Observed                                                                            time.Time
}

// All observations use one statement clock. A linked report is attributed to
// its original project, never the order that happens to pay for its Pace.
// Only the overview drops what happened before a project was closed, withdrawals and customer cancellations.
// Pending work stays visible until it is answered.
// Keep the agent event behind each new reply. A reply is a human event,
// so by itself it cannot show up as work or set the time of the agent's last action.
const agentFacts = `WITH facts AS MATERIALIZED (SELECT * FROM public.portal_agent_history($1,$2,$3,$4::uuid))
 SELECT ` + activityColumns + `,coalesce(w.address,''),
 (o.id IS NOT NULL AND (` + currentlyBilling + ` OR $7 AND EXISTS
   (WITH ` + continuingHosting + ` SELECT 1 FROM running WHERE order_id=o.id))),statement_timestamp()
 FROM facts f
 LEFT JOIN portal_orders o ON o.request_id=f.project
 LEFT JOIN portal_hosted_websites w ON w.request_id=o.request_id AND w.client_id=o.client_id AND $5 AND ` + liveHostedProject + `
 ` + activitySuggestions + `
 WHERE (b.feature IS NULL OR ($10 AND ($12 OR b.client_id<>'devantler-tech')
   AND (b.project,b.client_id)=(f.project,o.client_id) AND f.kind NOT IN ('request','brief')))
 AND f.source=ANY($6::text[])
 AND ($8 OR f.kind NOT LIKE 'delivery-%') AND ($9 OR f.kind NOT LIKE 'question-%')
 AND ($1<>'' OR (
  NOT EXISTS (SELECT 1 FROM portal_order_withdrawals v WHERE v.order_id=o.id)
  AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives a WHERE a.request_id=f.project AND a.closed_at>=f.happened
    AND NOT EXISTS (SELECT 1 FROM facts s WHERE (s.source='maintenance' AND s.kind='stop'
      OR $9 AND s.kind LIKE 'question-%' AND s.seq IN
        (SELECT latest FROM public.portal_question_history() WHERE state IN ('waiting','escalated','blocked','limit'))
      OR $8 AND s.kind LIKE 'delivery-%' AND s.seq IN
        (SELECT event FROM public.portal_delivery_history() WHERE state IN ('waiting','stopped','reopened'))
      OR s.happened>a.closed_at AND ($9 AND s.kind IN ('question-reply','question-referred')
        OR $8 AND s.kind IN ('delivery-confirmed','delivery-problem')))
      AND (s.request_key,s.task)=(f.request_key,f.task)))
  AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=f.request_key AND c.client_subject IS NOT NULL)))
 ORDER BY f.project COLLATE "C",happened DESC,f.seq DESC,f.request_key COLLATE "C",kind`

func (s *Foundation) readAgentActivity(ctx context.Context, p Principal, lang, request string) (*agentActivity, error) {
	if !s.canAnswerWork(p) || !s.workPauseReady(ctx) || request != "" && !opaqueRequestID.MatchString(request) {
		return nil, ErrDenied
	}
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	g := agentSources{project: s.stopReady(ctx, false, false), task: s.stopReady(ctx, false, true), report: s.stopReady(ctx, true, false),
		delivery: s.deliveryReady(ctx), questions: s.questionsReady(ctx), suggestions: s.suggestionsReady(ctx),
		progress: s.operatorProjectProgressReady(ctx), website: s.websiteReady(ctx)}
	g.automatic = g.suggestions && s.automaticReady(ctx)
	g.applications = g.suggestions && s.applicationChoices(ctx)
	var sources []string
	for source, visible := range map[string]bool{"project": g.project, "maintenance": g.task, "pace": g.report, "progress": g.progress} {
		if visible {
			sources = append(sources, source)
		}
	}
	rows, err := s.pool.Query(ctx, agentFacts, request, p.issuer, p.subject, p.membershipIncarnation, g.website, sources, g.progress, g.delivery, g.questions, g.suggestions, g.automatic, g.applications)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	a := &agentActivity{sources: g}
	var group []agentFact
	for rows.Next() {
		f, err := pgx.RowToStructByPos[agentFact](rows)
		if err != nil {
			return nil, errTriageStorage
		}
		if lang == "da" && f.Danish != "" {
			f.Detail = f.Danish
		}
		if request != "" {
			if f.Kind != "stop" {
				a.History = append(a.History, agentEvent{agentDate(f.At, lang), f.text(lang)})
			}
			continue
		}
		if len(group) > 0 && f.Project != group[0].Project {
			a.addProject(group, lang)
			group = group[:0]
		}
		group = append(group, f)
	}
	if rows.Err() != nil {
		return nil, errTriageStorage
	}
	if len(group) > 0 {
		a.addProject(group, lang)
	}
	slices.SortStableFunc(a.Needs, func(a, b agentNeed) int {
		return cmp.Compare(a.Stop.Sequence, b.Stop.Sequence)
	})
	slices.SortStableFunc(a.Projects, func(a, b agentProject) int {
		if a.Delayed == b.Delayed {
			return 0
		}
		if a.Delayed {
			return -1
		}
		return 1
	})
	if !s.agentActivityCurrent(ctx, p, a) {
		return nil, ErrDenied
	}
	return a, nil
}

func agentDate(at time.Time, lang string) string {
	return at.In(copenhagen).Format(auditLabel(lang, "2 Jan 2006 15:04", "02.01.2006 15.04"))
}

type agentItem struct{ request, task string }

// A person's decision may change what the agent is waiting for. It cannot
// add a project or refresh the date of the agent's work. Newest rows first.
func agentTimes(facts []agentFact) (map[agentItem]time.Time, time.Time) {
	last := map[agentItem]time.Time{}
	var latest time.Time
	for _, f := range facts {
		key := agentItem{f.Request, f.Task}
		if f.Human || !last[key].IsZero() {
			continue
		}
		last[key] = f.At
		if latest.IsZero() {
			latest = f.At
		}
	}
	return last, latest
}

// The newest evidence of each separate item wins. A delivery on one item
// must not clear a question or restart another item's waiting clock.
func (a *agentActivity) addProject(facts []agentFact, lang string) {
	last, latest := agentTimes(facts)
	if latest.IsZero() {
		return
	}
	first := facts[0]
	project := agentProject{Request: first.Project, Title: first.ProjectTitle, Customer: first.Customer,
		Paused: first.Paused, Last: agentDate(latest, lang)}
	seen := map[agentItem]bool{}
	var recent []string
	best := -1
	for _, f := range facts {
		key := agentItem{f.Request, f.Task}
		if last[key].IsZero() {
			continue
		}
		if f.Human {
			f.At = last[key]
		}
		if f.Kind == "stop" {
			a.Needs = append(a.Needs, agentNeed{Request: f.Request, Title: f.Title, Customer: f.Customer,
				Stop: workStop{Task: f.Task, Sequence: f.Sequence, Reason: f.Reason, Explanation: f.Detail}})
		}
		if f.ResultURL != "" && project.Website == "" {
			project.Website = f.ResultURL
		}
		done := f.Kind == "delivery-confirmed" || f.Kind == "delivery-live" || f.Kind == "delivered" || f.Kind == "partial" || f.Kind == "finished"
		age := f.Observed.Sub(f.At)
		if done && age >= 0 && age < workWait {
			result := f.Title
			if f.Kind == "delivery-live" {
				result = f.Detail
			}
			if !slices.Contains(recent, result) {
				recent = append(recent, result)
			}
		}
		if f.Kind == "update" || f.Kind == "hold" || f.Kind == "continue" || seen[key] && f.Kind != "stop" {
			continue
		}
		seen[key] = true
		rank := 1
		switch {
		case f.Kind == "stop" || f.Kind == "delivery-stop" || f.Kind == "question-blocked" || f.Kind == "question-referred":
			rank = 4
		case done || f.suggestionClosed() || f.Kind == "refused" || f.Kind == "revoked" || f.Kind == "answered" || f.Kind == "answer" && f.Reason == "works":
			rank = 0
		case f.Kind == "working":
			rank = 3
		case age >= workWait:
			rank = 2
		}
		if rank <= best {
			continue
		}
		best = rank
		project.Delayed = rank > 0 && age >= workWait
		project.Now, project.Next = f.status(lang, rank == 0)
		if f.Human && !done && !f.suggestionEvent() {
			project.Now = f.Title
		}
	}
	if project.Website == "" {
		project.Website = first.Website
	}
	if first.Paused {
		project.Now = projectQueueStatus("on-hold").Label(lang)
		project.Next = auditLabel(lang, "Waiting for you", "Afventer dig")
	}
	project.Recent = strings.Join(recent, ", ")
	if project.Recent == "" {
		project.Recent = auditLabel(lang, "Nothing delivered", "Intet leveret")
	}
	a.Projects = append(a.Projects, project)
}

func (f agentFact) status(lang string, done bool) (string, string) {
	now := f.Title
	if f.Kind == "note" && f.Detail != "" {
		now = f.Detail
	} else if f.suggestionEvent() || f.Request == f.Project && f.Task == "" && f.Kind != "stop" {
		now = f.text(lang)
	}
	switch {
	case (f.Kind == "delivered" || f.Kind == "delivery-confirmed") && f.Hosting:
		return requestStage("order-hosted").Label(lang), auditLabel(lang, "No work waiting", "Intet arbejde venter")
	case done:
		return f.text(lang), auditLabel(lang, "No work waiting", "Intet arbejde venter")
	case f.Reason == "payment" || f.Reason == "hosting-price":
		return now, projectQueueStatus("awaiting-payment").Label(lang)
	case f.Kind == "suggestion-ready" || f.Kind == "delivery-review" || f.Kind == "question-asked" || f.Reason == "customer" || f.Kind == "awaiting-input" || f.Kind == "ready-for-review":
		return now, auditLabel(lang, "Waiting for the customer", "Afventer kunden")
	case f.Kind == "delivery-stop" || f.Kind == "question-blocked" || f.Kind == "question-referred" || f.Kind == "stop" || f.Kind == "held" || f.Kind == "ready" || f.Kind == "partial" || f.Kind == "answer":
		return now, auditLabel(lang, "Waiting for you", "Afventer dig")
	case f.Observed.Sub(f.At) < workWait && (f.Kind == "working" || f.Kind == "in-progress" || f.Kind == "note"):
		return now, auditLabel(lang, "Check the work", "Tjek arbejdet")
	}
	return now, auditLabel(lang, "Waiting for capacity", "Afventer ledig tid")
}

// Keep recorded statements as text. A reviewer's reason does not imply
// acceptance or delivery, and a submitted change is not a verified result.
func (f agentFact) text(lang string) string {
	if f.suggestionEvent() {
		return f.suggestionText(lang)
	}
	words := func(en, da string) string { return auditLabel(lang, en, da) }
	var line string
	switch f.Kind {
	case "question-asked":
		line = words("The agent asked the customer", "Agenten spurgte kunden")
	case "question-blocked":
		line = words("The question was not sent", "Spørgsmålet blev ikke sendt")
	case "question-referred":
		line = words("The customer asked for your help", "Kunden bad om din hjælp")
	case "question-reply":
		line = words("The customer answered", "Kunden svarede")
	case "delivery-retry":
		line = words("The check failed. The agent can try again", "Tjekket mislykkedes. Agenten kan prøve igen")
	case "delivery-stop":
		line = words("Two checks failed. Work stopped", "To tjek mislykkedes. Arbejdet stoppede")
	case "delivery-review":
		line = words("The change is live", "Ændringen er udgivet")
	case "delivery-live":
		line = words("Checked and delivered", "Tjekket og leveret")
	case "delivery-confirmed":
		line = words("The customer confirmed the change", "Kunden bekræftede ændringen")
	case "delivery-problem":
		line = words("The customer reported a problem", "Kunden meldte en fejl")
	case "request":
		line = words("Customer request", "Kundens forespørgsel")
	case "brief":
		line = words("Project started", "Projekt oprettet")
	case "revision":
		line = words("Request updated", "Forespørgsel ændret")
	case "order":
		line = words("Order received", "Bestilling modtaget")
	case "task":
		line = words("Included work", "Inkluderet arbejde")
	case "revoked":
		line = words("Task withdrawn", "Opgaven er trukket tilbage")
	case "working", "started":
		line = words("An agent started work", "En agent begyndte arbejdet")
	case "fix":
		line = words("The agent chose a repair", "Agenten valgte en rettelse")
	case "feature":
		line = words("The agent chose a new feature", "Agenten valgte en ny funktion")
	case "failed":
		line = words("The agent could not finish", "Agenten kunne ikke gøre arbejdet færdigt")
	case "held":
		line = words("Work stopped", "Arbejdet stoppede")
	case "paused":
		line = words("The agent paused", "Agenten holdt pause")
	case "ready":
		line = progressReadyReview.Label(lang)
	case "resumed":
		line = words("You said yes", "Du sagde ja")
	case "refused":
		line = words("You said no and replied", "Du sagde nej og svarede")
	case "hold":
		line = words("You paused work", "Du satte arbejdet på pause")
	case "continue":
		line = words("You lifted a pause", "Du ophævede en pause")
	case "finished", "delivered":
		line = words("Delivered", "Leveret")
	case "partial":
		line = (projectHandoff{Outcome: "partial"}).Label(lang)
	case "in-progress", "ready-for-review":
		line = projectProgressStage(f.Kind).Label(lang)
	case "awaiting-input":
		line = words("Waiting for the customer", "Afventer kunden")
	case "answer":
		line = words("The customer answered", "Kunden svarede")
	case "answered":
		line = words("You followed up", "Du fulgte op")
	default:
		line = words("Work update", "Nyt om arbejdet")
	}
	if f.Request != f.Project || f.Task != "" {
		line = f.Title + ". " + line
	}
	if (f.Kind == "fix" || f.Kind == "feature") && f.Reason != "" && f.Reason != "payment" {
		line += ". " + words("Work stopped", "Arbejdet stoppede")
	}
	switch {
	case f.Kind == "question-blocked":
		if reason := (questionView{Reason: f.Reason}).StopReason(lang); reason != "" {
			line += ". " + reason
		}
	case f.Kind == "delivery-retry" || f.Kind == "delivery-stop":
		line += ". " + (deliveryView{Reason: f.Reason}).Explanation(lang)
	case f.Kind == "answer":
		if answer := projectFeedbackAnswer(f.Reason).Label(lang); answer != "" {
			line += ". " + answer
		}
	case f.Reason == "customer":
		line += ". " + words("Waiting for the customer", "Afventer kunden")
	case f.Reason == "operator":
		line += ". " + words("Waiting for you", "Afventer dig")
	case f.Reason == "payment" || f.Reason == "hosting-price":
		line += ". " + projectQueueStatus("awaiting-payment").Label(lang)
	case f.Reason != "":
		line += ". " + (workStop{Reason: f.Reason}).Label(lang)
	}
	if f.Detail != "" {
		line += ". " + f.Detail
	}
	return line
}
