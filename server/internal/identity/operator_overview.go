package identity

import (
	"bytes"
	"context"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"
)

// Both the project list and Overview use the same operator-only reads. Email
// from previous orders still needs attention when new orders are paused.
func (s *Foundation) loadInboxAttention(ctx context.Context, p Principal, d *triagePageData) (err error) {
	if s.websiteReady(ctx) {
		if d.WebsiteAlerts, err = s.websiteAlerts(ctx, p); err != nil {
			return err
		}
	}
	if d.MailAttention, err = s.readMailAttention(ctx, p); err != nil {
		return err
	}
	if d.CodeAttention, err = s.readCodeAttention(ctx, p); err != nil {
		return err
	}
	if d.ContentAttention, err = s.readContentAttention(ctx, p); err != nil {
		return err
	}
	if d.ReturnedMail, err = s.readReturnedEmails(ctx, p); err != nil {
		return err
	}
	d.Applications, err = s.readApplicationAttention(ctx, p)
	return err
}

type operatorTask struct {
	Request, Title, Customer, Reported, Path, Reason, Action string
	Question                                                 *agentQuestion
}

func (d *pageData) task(title, path, reason, reasonDA, action, actionDA string) {
	if d.Lang == "da" {
		reason, action = reasonDA, actionDA
	}
	d.OperatorTasks = append(d.OperatorTasks, operatorTask{Title: title, Path: path, Reason: reason, Action: action})
}

func (d *pageData) projectLink(id, fragment string) string {
	return "/operator/requests/" + id + "?lang=" + d.Lang + fragment
}

func (d *pageData) addressLink(workspace string) string {
	return "/operator/customers?lang=" + d.Lang + "&workspace=" + url.QueryEscape(workspace) + "#returned-emails"
}

func (d *pageData) alert(id, fragment, reason, reasonDA, action, actionDA string) {
	d.task("", d.projectLink(id, fragment), reason, reasonDA, action, actionDA)
	d.OperatorTasks[len(d.OperatorTasks)-1].Request = id
}

// The outage and deadline readers return request IDs. Get the same names
// shown on the project list in one operator-scoped read, never one per row.
func (s *Foundation) labelAlerts(ctx context.Context, p Principal, d *pageData) error {
	projects := make(map[string][]*operatorTask)
	var ids []string
	for i, task := range d.OperatorTasks {
		if task.Request != "" {
			projects[task.Request] = append(projects[task.Request], &d.OperatorTasks[i])
			ids = append(ids, task.Request)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.triageOperator(ctx, p); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestDisplayTitle+`,coalesce(w.display_name,''),q.client_id
 FROM portal_requests q`+requestLatestRevision+requestApplicationDetails+`
 LEFT JOIN portal_workspace_settings w ON w.workspace_id=q.client_id
 WHERE q.id=ANY($4) AND EXISTS (SELECT 1 FROM portal_memberships m
  WHERE (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid) AND m.role='operator' AND NOT m.revoked)`,
		p.issuer, p.subject, p.membershipIncarnation, ids)
	if err != nil {
		return errTriageStorage
	}
	var id, title, customer, workspace string
	_, err = pgx.ForEachRow(rows, []any{&id, &title, &customer, &workspace}, func() error {
		for _, task := range projects[id] {
			task.Title, task.Customer = title, customer
			if task.Path == "" {
				task.Path = d.projectLink(id, "")
				if validCustomerWorkspace(workspace) {
					task.Path = d.addressLink(workspace)
					task.Action = auditLabel(d.Lang, "Check address", "Tjek adresse")
				}
			}
		}
		delete(projects, id)
		return nil
	})
	if err != nil {
		return errTriageStorage
	}
	if len(projects) > 0 {
		return ErrDenied
	}
	return nil
}

// Keep the original session across all sources. Check the gates for what was
// actually read and release the buffered page only after the final durable read.
func (b *browser) operatorOverview(r *http.Request, d *pageData, out *bytes.Buffer) error {
	if !d.TriageEnabled {
		return b.templates().ExecuteTemplate(out, "operator.html", *d)
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		return ErrDenied
	}
	p, s := snapshot.original.principal, b.foundation
	if err := s.triageOperator(ctx, p); err != nil {
		return err
	}
	var alerts triagePageData
	payments := s.portalOrdersReady(ctx)
	delivery := s.inboxDeliveryReviewReady(ctx)
	offers := s.sharingReady(ctx)
	windows := s.acceptanceReady(ctx) && s.deliveryWindowRequired(ctx)
	if err := s.loadInboxAttention(ctx, p, &alerts); err != nil {
		return err
	}
	if payments {
		var err error
		if alerts.Payments, err = s.readPaymentAttention(ctx, p, ""); err != nil {
			return err
		}
	}
	d.urgentTasks(alerts)
	var err error
	alerts.Deliveries, err = s.deliveryViews(ctx, p, "", "", d.Lang, true)
	if err != nil {
		return err
	}
	if alerts.Questions, err = s.questionViews(ctx, p, "", "", true); err != nil {
		return err
	}
	pauses, err := s.readWorkPauses(ctx, p, "", false)
	if err != nil {
		return err
	}
	if len(pauses) > 0 {
		d.GlobalPause = &pauses[0]
	}
	if err := s.loadAgentActivity(ctx, p, d, ""); err != nil {
		return err
	}
	d.deliveryTasks(alerts.Deliveries)
	if d.Agents != nil {
		d.agentDecisions(alerts)
	} else {
		if alerts.InboxStops, err = s.readInboxStops(ctx, p); err != nil {
			return err
		}
		for _, stop := range alerts.InboxStops {
			d.alert(stop.Request, "#work-attention", stop.Label("en"), stop.Label("da"), "Answer question", "Svar på spørgsmål")
		}
		for _, question := range alerts.Questions.Open() {
			d.alert(question.Request, "#work-questions", question.Attention("en"), question.Attention("da"), "Review question", "Se spørgsmålet")
		}
	}
	if delivery {
		if err := s.deliveryDates(ctx, p, d); err != nil {
			return err
		}
	}
	monthChecks, err := s.readMonthChecks(ctx, p)
	if err != nil {
		return err
	}
	d.followUpTasks(alerts)
	for _, check := range monthChecks {
		if check.works {
			d.alert(check.project, "#show-project", "Delivered a month ago, and the customer says it works.", "Leveret for en måned siden, og kunden siger, at det virker.", "Ask if we may show it", "Spørg, om vi må vise det")
			continue
		}
		d.alert(check.project, "#month-check", "Delivered a month ago. The customer hasn’t said whether it works.", "Leveret for en måned siden. Kunden har ikke fortalt, om det virker.", "Ask the customer", "Spørg kunden")
	}
	if err := s.labelAlerts(ctx, p, d); err != nil {
		return err
	}
	// Filter before the inbox page limit. Older projects that need nothing
	// must never push a customer's unanswered question out of sight.
	for _, group := range []struct {
		filter  string
		enabled bool
	}{
		{feedbackFilter, true}, {deliveryReviewFilter, delivery},
		{missingDeliveryFilter, windows}, {"needs-offer", offers},
	} {
		if !group.enabled {
			continue
		}
		filter := triageListQuery{OfferFilter: group.filter}
		var rows []projectRequest
		var err error
		if group.filter == deliveryReviewFilter {
			rows, err = b.readInboxDeliveryReviews(r.WithContext(ctx), triageCursor{}, filter)
		} else {
			rows, err = s.readTriage(ctx, p, "", triageCursor{}, filter)
		}
		if err != nil {
			return err
		}
		if group.filter == feedbackFilter && !delivery && len(rows) > 0 {
			d.task(auditLabel(d.Lang, "Customer feedback", "Kundens feedback"), filter.url("/operator/requests", d.Lang),
				"You can’t read messages right now.", "Du kan ikke læse beskeder lige nu.", "View projects", "Se projekter")
			continue
		}
		d.projectTasks(rows, filter)
	}
	if err := b.templates().ExecuteTemplate(out, "operator.html", *d); err != nil {
		return err
	}
	if payments && !s.portalOrdersReady(ctx) || delivery && !s.inboxDeliveryReviewReady(ctx) ||
		offers && !s.sharingReady(ctx) || windows && (!s.acceptanceReady(ctx) || !s.deliveryWindowRequired(ctx)) ||
		len(alerts.Deliveries) > 0 && !s.deliveryReady(ctx) ||
		len(alerts.Questions.Rows) > 0 && !s.questionsReady(ctx) || !s.inboxStopsCurrent(ctx, p, alerts.InboxStops) ||
		len(alerts.WebsiteAlerts) > 0 && !s.websiteReady(ctx) || len(alerts.CodeAttention) > 0 && !s.codeSnapshotsReady(ctx) ||
		len(alerts.ContentAttention) > 0 && !s.contentInventoryEnabled(ctx) ||
		len(monthChecks) > 0 && !s.inboxDeliveryReviewReady(ctx) ||
		(len(alerts.Applications.Mistakes) > 0 || len(alerts.Applications.Unlisted) > 0) && !s.internalRegistrationReady(ctx) ||
		d.Agents != nil && !s.agentActivityCurrent(ctx, p, d.Agents) ||
		!s.triageReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, d.Client, "operator", s.pool) {
		return ErrDenied
	}
	return nil
}

// cspell:words stoppet mislykkede spørgsmålet
func (d *pageData) deliveryTasks(deliveries []deliveryView) {
	for _, delivery := range deliveries {
		en, da := "We still need the customer’s answer.", "Vi mangler stadig kundens svar."
		switch delivery.State {
		case "reopened":
			en, da = "Work reopened.", "Opgaven er åbnet igen."
		case "stopped":
			en, da = "Work stopped after two failed attempts.", "Arbejdet er stoppet efter to mislykkede forsøg."
		}
		d.alert(delivery.Request, "#work-delivery", en, da, "Check delivery", "Tjek levering")
		if d.Agents != nil {
			d.deliveryDecision(delivery)
		}
	}
}

func (d *pageData) urgentTasks(alerts triagePageData) {
	for _, site := range alerts.WebsiteAlerts {
		en, da := "The website is down.", "Hjemmesiden er nede."
		if site.Result == "unchecked" {
			en, da = "The website has not been checked recently.", "Hjemmesiden er ikke tjekket for nylig."
		}
		d.alert(site.Request, "#hosted-website", en, da, "Check website", "Tjek hjemmeside")
	}
	for _, payment := range alerts.Payments {
		en, da := "A payment needs checking.", "En betaling skal tjekkes."
		if payment.Kind == "refund" && payment.Withdrawn != nil {
			en, da = "Check the refund by "+payment.Deadline()+".", "Tjek tilbagebetalingen senest "+payment.Deadline()+"."
			if payment.Overdue() {
				en, da = "The refund deadline has passed.", "Fristen for tilbagebetaling er overskredet."
			}
		}
		d.alert(payment.Request, "#order-heading", en, da, "Check payment", "Tjek betaling")
	}
	for _, mail := range alerts.ReturnedMail {
		path := d.addressLink(mail.Workspace)
		en, da := mailProblem(mail.Kind)
		d.task(mail.Name, path, en, da, "Check address", "Tjek adresse")
	}
	for _, mail := range alerts.MailAttention {
		en, da := mailProblem(mail.Kind)
		d.task("", "", en, da, "Check project", "Tjek projekt")
		d.OperatorTasks[len(d.OperatorTasks)-1].Request = mail.Request
	}
}

// Use the same three-day window and exclusions as the operator reminder.
func (s *Foundation) deliveryDates(ctx context.Context, p Principal, d *pageData) error {
	rows, err := s.pool.Query(ctx, `WITH due(kind,request_id,version) AS (`+lateDeliveries+`)
 SELECT due.kind,q.id FROM due JOIN portal_requests q ON q.id=due.request_id
 WHERE EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid)
  AND m.role='operator' AND NOT m.revoked)
 ORDER BY due.kind,q.submitted_at,q.id COLLATE "C"`, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return errTriageStorage
	}
	var kind, id string
	_, err = pgx.ForEachRow(rows, []any{&kind, &id}, func() error {
		en, da := "Delivery is due within three days.", "Projektet skal leveres inden for tre dage."
		if kind == "delivery-late" {
			en, da = "The delivery date has passed.", "Leveringsfristen er overskredet."
		}
		d.alert(id, "#project-progress", en, da, "Check progress", "Tjek status")
		return nil
	})
	return err
}

func (d *pageData) followUpTasks(alerts triagePageData) {
	for _, code := range alerts.CodeAttention {
		d.alert(code.Request, "#project-code-handoff", "The customer cannot download the code.", "Kunden kan ikke hente koden.", "Check code", "Tjek kode")
	}
	for _, project := range alerts.ContentAttention {
		d.alert(project.Request, "#project-content-inventory", "The customer cannot see whether the project stored records.", "Kunden kan ikke se, om projektet har gemt data.", "Check records", "Tjek data")
	}
	if len(alerts.Applications.Mistakes) != 0 || len(alerts.Applications.Unlisted) != 0 {
		d.task(auditLabel(d.Lang, "Applications", "Applikationer"), "/operator/requests?lang="+d.Lang, "Check the list of company applications.", "Tjek listen over virksomhedens applikationer.", "See problems", "Se problemer")
	}
}

func mailProblem(kind string) (string, string) {
	switch kind {
	case "invoice":
		return "The invoice email did not arrive.", "E-mailen med fakturaen kom ikke frem."
	case invoiceFileAttentionKind:
		return "The invoice email went out without the PDF.", "E-mailen med fakturaen blev sendt uden PDF."
	}
	return "An email did not arrive.", "En e-mail kom ikke frem."
}

func (d *pageData) projectTasks(rows []projectRequest, filter triageListQuery) {
	const limit = 5
	for _, project := range rows[:min(limit, len(rows))] {
		switch filter.OfferFilter {
		case feedbackFilter:
			d.task(project.Title, d.projectLink(project.ID, "#customer-feedback"), "The customer needs an answer.", "Kunden mangler svar.", "Read message", "Læs besked")
		case deliveryReviewFilter:
			d.task(project.Title, d.projectLink(project.ID, "#review-delivery"), "Check the work before delivery.", "Tjek arbejdet før levering.", "Review delivery", "Tjek levering")
		case missingDeliveryFilter:
			d.task(project.Title, d.projectLink(project.ID, "#offer-editor-title"), "The offer has no delivery date.", "Tilbuddet mangler en leveringsdato.", "Update offer", "Opdater tilbud")
		default:
			path := d.projectLink(project.ID, "#offer-editor-title")
			if project.Inbox.Draft {
				d.task(project.Title, d.projectLink(project.ID, "#offer"), "The offer is still a draft.", "Tilbuddet er stadig et udkast.", "Review offer", "Gennemgå tilbud")
			} else {
				d.task(project.Title, path, "Waiting for an offer", "Venter på tilbud", "Prepare offer", "Forbered tilbud")
			}
		}
		task := &d.OperatorTasks[len(d.OperatorTasks)-1]
		task.Customer, task.Reported = project.Inbox.Workspace, project.Inbox.Reported
		if d.Agents != nil && filter.OfferFilter == "needs-offer" {
			task.Question = &agentQuestion{Lang: d.Lang, Ask: d.Words("Can we take on this project?", "Kan vi tage dette projekt?"),
				Reason: task.Reason, Advice: d.Words("Check the request and the price.", "Tjek forespørgslen og prisen."),
				Outcome: projectApprovalWords(d.Lang)}
		}
	}
	if len(rows) > limit {
		last := d.OperatorTasks[len(d.OperatorTasks)-1]
		d.task(auditLabel(d.Lang, "More projects", "Flere projekter"), filter.url("/operator/requests", d.Lang), last.Reason, last.Reason, "View all", "Vis alle")
	}
}
