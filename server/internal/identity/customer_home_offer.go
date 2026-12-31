package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

type homeOfferAction struct {
	ID, Title string
}

type homeRequestSummary struct {
	ID, Title, Stage                    string
	WorkPaused                          bool
	ProjectProgress, Ordered, CanChange bool
	AwaitingDelivery, AwaitingQuestion  bool
	Website                             *hostedWebsite
	Payment                             *monthlyAmount
}

// SingleProject keeps the pending offer prominent when it belongs to another request.
func (d pageData) SingleProject() *homeRequestSummary {
	if len(d.RecentRequests) == 1 && (d.NextOffer == nil || d.NextOffer.ID == d.RecentRequests[0].ID) {
		return &d.RecentRequests[0]
	}
	return nil
}

// OtherRequests leaves the featured offer out of the list without changing
// the records used for the final access checks.
func (d pageData) OtherRequests() []homeRequestSummary {
	if d.NextOffer == nil {
		return d.RecentRequests
	}
	return slices.DeleteFunc(slices.Clone(d.RecentRequests), func(r homeRequestSummary) bool {
		return r.ID == d.NextOffer.ID
	})
}

func (s *Foundation) recentCustomerRequests(ctx context.Context, p Principal, client, lang string) ([]homeRequestSummary, error) {
	const overviewLimit = 3
	recent, err := s.readRequestRows(ctx, p, "", requestSelection{limit: overviewLimit, home: true})
	if err != nil {
		return nil, err
	}
	if len(recent) == 0 {
		return nil, nil
	}
	stages, err := s.readRequestStages(ctx, client, recent)
	if err != nil {
		return nil, err
	}
	var ordered []string
	for _, request := range recent {
		switch stages[request.ID] {
		case "order-recorded", "order-hosted", "order-completed", "delivery-waiting", "question-waiting":
			ordered = append(ordered, request.ID)
		}
	}
	paused := map[string]bool{}
	if len(ordered) > 0 {
		for _, id := range ordered {
			paused[id], err = s.customerWorkPaused(ctx, p, id)
			if err != nil {
				return nil, err
			}
		}
	}
	var progress map[string]string
	if len(ordered) > 0 && s.projectProgressReady(ctx) {
		progress, _ = s.customerHomeProgress(ctx, p, client, lang, ordered, paused)
	}
	summaries := make([]homeRequestSummary, 0, len(recent))
	for _, request := range recent {
		summary := homeRequestSummary{
			ID: request.ID, Title: request.Title, Ordered: slices.Contains(ordered, request.ID),
			WorkPaused:       paused[request.ID],
			Stage:            stages[request.ID].forRequest(request).Label(lang),
			AwaitingDelivery: stages[request.ID] == "delivery-waiting",
			AwaitingQuestion: stages[request.ID] == "question-waiting",
		}
		if stage := progress[request.ID]; stage != "" {
			summary.ProjectProgress = true
			if stages[request.ID] == "order-recorded" {
				summary.Stage = stage
			}
		}
		if summary.Ordered {
			order, err := s.readClientOrder(ctx, p, request.ID)
			if err != nil {
				return nil, err
			}
			if order != nil {
				summary.Payment = order.NextMonthlyPayment()
				summary.CanChange = order.HostingRuns() && s.paceWorkEnabled(ctx)
				if s.projectProgressReady(ctx) && s.websiteReady(ctx) {
					summary.Website, err = readHostedWebsite(ctx, s.pool, request.ID, client, p, false)
					if err != nil {
						return nil, err
					}
				}
			}
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// nextCustomerOffer reads only the reference and title for the newest offer
// awaiting a response in the workspace already selected by the browser session.
// The latest visibility decision determines which version the customer can review.
func (s *Foundation) nextCustomerOffer(ctx context.Context, p Principal, client string) (*homeOfferAction, error) {
	var offer homeOfferAction
	err := s.pool.QueryRow(ctx, `SELECT q.id,`+requestCurrentTitle+`
 FROM portal_requests q
 JOIN LATERAL (
  SELECT event,proposal_version,action,recorded_at FROM portal_proposal_visibility
  WHERE (request_id,client_id)=(q.id,q.client_id) ORDER BY event DESC LIMIT 1
 ) visible ON visible.action='share'
 JOIN portal_proposals p ON (p.request_id,p.client_id,p.version)=(q.id,q.client_id,visible.proposal_version)
 `+requestLatestRevision+`
 WHERE q.client_id=$1 AND p.request_revision=coalesce(r.revision,0)
 AND EXISTS(
  SELECT 1 FROM portal_memberships m
  WHERE (m.issuer,m.subject,m.client_id,m.incarnation::text)=($2,$3,q.client_id,$4)
    AND m.role='client' AND NOT m.revoked
 )
 AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=q.client_id AND s.closed_at IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
 AND NOT EXISTS(SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id))
 AND NOT EXISTS(SELECT 1 FROM portal_proposal_declines d
  WHERE (d.request_id,d.client_id,d.proposal_version)=(q.id,q.client_id,p.version))
 AND NOT EXISTS(SELECT 1 FROM portal_proposal_acceptances a
  WHERE (a.request_id,a.client_id,a.proposal_version,a.visibility_event)=(q.id,q.client_id,p.version,visible.event))
 ORDER BY visible.recorded_at DESC,q.id COLLATE "C" LIMIT 1`,
		client, p.issuer, p.subject, p.membershipIncarnation).Scan(&offer.ID, &offer.Title)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &offer, nil
}

func (b *browser) renderClientHome(w http.ResponseWriter, r *http.Request, page pageData, client string) {
	chatEnabled := !b.agentView && !page.CompanyClient && validCustomerWorkspace(client) && b.foundation.chatReady(r.Context())
	if !chatEnabled && !page.RequestsEnabled && !page.AppointmentsEnabled {
		b.renderPortalPage(w, http.StatusOK, page)
		return
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	if chatEnabled {
		b.chatNavigation(ctx, &page.ClientTasks)
	}
	if page.RequestsEnabled {
		if b.foundation.acceptanceReady(ctx) {
			offer, err := b.foundation.nextCustomerOffer(ctx, b.principal(ctx), client)
			if err == nil {
				page.NextOffer = offer
			}
		}
		if requests, err := b.foundation.recentCustomerRequests(ctx, b.principal(ctx), client, page.Lang); err == nil {
			page.RecentRequests = requests
		}
	}
	if page.AppointmentsEnabled {
		appointments, err := b.foundation.readAppointmentHistory(ctx, client, page.Lang, 1, false)
		if err == nil && len(appointments) > 0 && appointments[0].Upcoming {
			page.NextAppointment = &appointments[0]
		}
	}
	unavailable := func(project homeRequestSummary) bool {
		return project.Ordered && !b.foundation.orderReady(ctx) ||
			project.AwaitingDelivery && !b.foundation.deliveryReady(ctx) ||
			project.AwaitingQuestion && !b.foundation.questionsReady(ctx) ||
			project.ProjectProgress && !b.foundation.projectProgressReady(ctx) ||
			project.Website != nil && !b.foundation.websiteReady(ctx) ||
			project.CanChange && !b.foundation.paceWorkEnabled(ctx)
	}
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, "portal.html", page) != nil ||
		(len(page.RecentRequests) > 0 && !b.foundation.requestsReady(ctx)) ||
		slices.ContainsFunc(page.RecentRequests, unavailable) ||
		(chatEnabled && !b.foundation.chatReady(ctx)) ||
		(page.NextAppointment != nil && !b.foundation.appointmentHistoryReady(ctx)) ||
		(page.NextOffer != nil && !b.foundation.acceptanceReady(ctx)) {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	b.writeRequestDocument(w, r.WithContext(ctx), http.StatusOK, &body, snapshot, client)
}
