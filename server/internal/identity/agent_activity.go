package identity

import (
	"context"
	"strconv"
	"strings"

	"github.com/open-feature/go-sdk/openfeature"
)

// The presentation and mail switch never grants work or an operator role.
func (s *Foundation) agentActivityReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-agent-activity", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx) && ctx.Err() == nil
}

func (s *Foundation) workPauseReady(ctx context.Context) bool {
	return s.agentActivityReady(ctx) && s.workQueueReady(ctx)
}

func (s *Foundation) loadAgentActivity(ctx context.Context, p Principal, d *pageData, request string) error {
	if !s.canAnswerWork(p) || !s.workPauseReady(ctx) {
		return nil
	}
	var err error
	d.Agents, err = s.readAgentActivity(ctx, p, d.Lang, request)
	return err
}

func (s *Foundation) loadAgentProject(ctx context.Context, p Principal, d *triagePageData) error {
	if !d.Detail || d.Ending != nil {
		return nil
	}
	request := d.Requests[0].ID
	if err := s.loadAgentActivity(ctx, p, &d.pageData, request); err != nil {
		return err
	}
	var err error
	d.WorkPauses, err = s.readWorkPauses(ctx, p, request, d.Agents != nil)
	return err
}

// Keep the original stop and its event number. Older notes can be a single
// sentence. Never turn a missing recommendation into permission to proceed.
type agentQuestion struct {
	Lang, Ask, Reason, Advice, Outcome string
}

func (stop workStop) Question(lang string) agentQuestion {
	question := agentQuestion{Lang: lang, Ask: auditLabel(lang, "Can the agent continue?", "Må agenten fortsætte?"),
		Reason: stop.Label(lang)}
	note := strings.TrimSpace(stop.Explanation)
	if ask, rest, ok := strings.Cut(note, "?"); ok && strings.TrimSpace(ask) != "" {
		question.Ask, note = ask+"?", strings.TrimSpace(rest)
	}
	if why, advice, ok := strings.Cut(note, " | "); ok && strings.TrimSpace(advice) != "" {
		question.Advice, note = strings.TrimSpace(advice), strings.TrimSpace(why)
	}
	if note != "" {
		question.Reason += ". " + note
	}
	return question
}

func (p triagePageData) WorkPaused() bool {
	for _, pause := range p.WorkPauses {
		if pause.Paused {
			return true
		}
	}
	return false
}

// Use the same event number and form that the project uses. A question
// reviewed by the customer question service owns its hold until it closes.
func (d *pageData) agentDecisions(alerts triagePageData) {
	for _, need := range d.Agents.Needs {
		q := need.Stop.Question(d.Lang)
		d.OperatorTasks = append(d.OperatorTasks, operatorTask{Request: need.Request, Title: need.Title, Customer: need.Customer,
			Path:   d.projectLink(need.Request, "&question="+strconv.FormatInt(need.Stop.Sequence, 10)+"#work-answer"),
			Action: d.Words("Answer question", "Svar på spørgsmål"), Question: &q})
	}
	for _, item := range alerts.Questions.Open() {
		d.alert(item.Request, "#work-questions", item.Attention("en"), item.Attention("da"), "Review question", "Se spørgsmålet")
		q := agentQuestion{Lang: d.Lang, Ask: item.Question, Reason: item.Attention(d.Lang),
			Advice:  d.Words("Check with the customer before you continue.", "Tal med kunden, før du fortsætter."),
			Outcome: d.Words("Close the question to resume work. Leave it open to wait.", "Luk spørgsmålet for at genoptage arbejdet. Lad det stå åbent for at vente.")}
		if q.Ask == "" {
			q.Ask = d.Words("Can work continue without asking the customer?", "Kan arbejdet fortsætte uden at spørge kunden?")
			if item.Reason != "" {
				q.Reason += " " + item.StopReason(d.Lang)
			}
		}
		d.OperatorTasks[len(d.OperatorTasks)-1].Question = &q
	}
}

func (d *pageData) deliveryDecision(item deliveryView) {
	task := &d.OperatorTasks[len(d.OperatorTasks)-1]
	q := agentQuestion{Lang: d.Lang, Ask: d.Words("Does the change work?", "Virker ændringen?"), Reason: task.Reason,
		Advice:  d.Words("Check the change on the website.", "Tjek ændringen på hjemmesiden."),
		Outcome: d.Words("Reopen to request a fix. Otherwise the agent waits.", "Åbn igen for at bede om en rettelse. Ellers venter agenten.")}
	if item.Reason != "" {
		q.Reason += " " + item.Explanation(d.Lang)
	}
	if item.CanFinish() {
		q.Outcome = d.Words("Reopen to request a fix. Finish to close the task.", "Åbn igen for at bede om en rettelse. Afslut for at lukke opgaven.")
	}
	task.Question = &q
}

func projectApprovalWords(lang string) string {
	return auditLabel(lang, "Sharing the offer approves this project. The customer decides whether to accept it.",
		"Du godkender projektet, når du deler tilbuddet. Kunden vælger selv, om de vil acceptere det.")
}

func (p triagePageData) PendingProject() string {
	if p.Agents != nil && p.SharingEnabled && p.CanEditOffer() && p.Visibility.Active == 0 && p.Requests[0].ProjectOrder == "" {
		return projectApprovalWords(p.Lang)
	}
	return ""
}

// Routine checks already have a reason and a single button. Explain what
// to check and what happens next without inventing a worker decision.
func (t operatorTask) Guidance(lang string) string {
	_, target, _ := strings.Cut(t.Path, "#")
	switch target {
	case "hosted-website":
		return auditLabel(lang, "Open the site. If it is down, restore it. The next successful check clears the alert.",
			"Åbn hjemmesiden. Få den i gang igen, hvis den er nede. Næste gang tjekket lykkes, forsvinder beskeden.")
	case "order-heading":
		return auditLabel(lang, "Check the payment record before you act. Opening it does not move money.",
			"Tjek betalingen først. Du flytter ingen penge ved at åbne den.")
	case "returned-emails":
		return auditLabel(lang, "Check the address with the customer. A wrong address can stop the next email too.",
			"Tjek adressen med kunden. En forkert adresse kan også stoppe næste e-mail.")
	case "project-code-handoff":
		return auditLabel(lang, "Check the download. The customer needs a working copy.",
			"Tjek om koden kan hentes. Kunden skal kunne få en kopi.")
	case "customer-feedback":
		return auditLabel(lang, "Read the message before you reply. The customer is waiting for your answer.",
			"Læs beskeden, før du svarer. Kunden venter på dit svar.")
	case "review-delivery", "project-progress":
		return auditLabel(lang, "Compare the work with the order. Deliver only if it matches. Otherwise keep working.",
			"Tjek arbejdet mod bestillingen. Levér kun, hvis det passer. Ellers fortsætter arbejdet.")
	case "offer-editor-title":
		return auditLabel(lang, "Check the date before you share the offer. A draft stays private.",
			"Tjek datoen, før du deler tilbuddet. Et udkast er privat.")
	}
	return auditLabel(lang, "Check the details first. Opening the page changes nothing.",
		"Se detaljerne først. Der sker ingen ændringer, når du åbner siden.")
}
