package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type hostingCoverage struct {
	State            string
	Scope            *string
	ProposalVersion  *int
	StartsAt, EndsAt *time.Time
}

func (s *Foundation) hostingRecordingReady(ctx context.Context) bool {
	return s.acceptanceReady(ctx) && s.hostingCoverageReady(ctx)
}

func (s *Foundation) hostingCoverageReady(ctx context.Context) bool {
	if !s.triageReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-hosting-periods", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) readHostingCoverage(ctx context.Context, p Principal, project string) (*hostingCoverage, error) {
	if p.membershipIncarnation == "" {
		return nil, ErrDenied
	}
	var coverage hostingCoverage
	err := s.pool.QueryRow(ctx, `SELECT c.state,c.scope,c.proposal_version,c.starts_at,c.ends_at
 FROM portal_requests q CROSS JOIN LATERAL public.portal_operator_hosting_coverage(q.id,q.client_id,$2,$3,$4::uuid) c
 WHERE q.id=$1 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$2 AND m.subject=$3
 AND m.incarnation=$4 AND m.role='operator' AND NOT m.revoked)`,
		project, p.issuer, p.subject, p.membershipIncarnation).Scan(
		&coverage.State, &coverage.Scope, &coverage.ProposalVersion, &coverage.StartsAt, &coverage.EndsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrDenied
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &coverage, nil
}

func (b *browser) showHostingReview(w http.ResponseWriter, r *http.Request, project string, page triagePageData, periods, domain bool) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.triageError(w, r, ErrDenied)
		return
	}
	operator := snapshot.original.principal
	client, role, err := b.foundation.membership(ctx, operator)
	if err != nil || role != "operator" {
		b.triageError(w, r, ErrDenied)
		return
	}
	if domain {
		page.HostedDomain, err = b.foundation.readHostedDomain(ctx, operator, project, page.Order.ID)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
	}
	if periods {
		page.Hosting, err = b.foundation.readHostingCoverage(ctx, operator, project)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		page.HostingPeriods, page.MoreHosting, err = b.foundation.readHostingPeriods(ctx, operator, project)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		// showTriage evaluates display readiness before reading the private detail.
		if page.AcceptanceEnabled {
			for _, acceptance := range page.Acceptances {
				if acceptance.Proposal.ContentFormat == 2 && acceptance.Proposal.Service.Kind == proposalServiceSoftware {
					page.HostingAgreements = append(page.HostingAgreements, acceptance)
				}
			}
			if len(page.HostingAgreements) > 0 {
				page.HostingPeriodID = secret()
			}
		}
	}
	if err := b.foundation.loadWorkStops(ctx, operator, &page); err != nil {
		b.triageError(w, r, err)
		return
	}
	if err := b.foundation.loadAgentProject(ctx, operator, &page); err != nil {
		b.triageError(w, r, err)
		return
	}
	var html bytes.Buffer
	if err := b.templates().ExecuteTemplate(&html, "triage.html", page); err != nil {
		b.triageError(w, r, err)
		return
	}
	if (page.AcceptanceEnabled && !b.foundation.acceptanceReady(ctx)) ||
		(page.DeclineFeedback && (!b.foundation.acceptanceReady(ctx) || !b.foundation.triageReady(ctx))) ||
		(len(page.Deliveries) > 0 && (!b.foundation.deliveryReady(ctx) || !b.foundation.triageReady(ctx))) ||
		(len(page.Questions.Rows) > 0 && (!b.foundation.questionsReady(ctx) || !b.foundation.triageReady(ctx))) ||
		(page.Suggestions.Visible() && (!b.foundation.suggestionsReady(ctx) || !b.foundation.triageReady(ctx))) ||
		(page.Suggestions.AutoAvailable && !b.foundation.automaticReady(ctx)) ||
		((page.Suggestions.SourceRepository != "" || page.Applications.Choices) && !b.foundation.applicationChoices(ctx)) ||
		(periods && !b.foundation.hostingCoverageReady(ctx)) ||
		(page.HostedDomain != nil && !b.foundation.hostedDomainReady(ctx)) ||
		((page.Progress.Website != nil || len(page.WebsiteAlerts) > 0) && !b.foundation.websiteReady(ctx)) ||
		((page.Progress.Key != "" || len(page.Progress.Updates) > 0) && !b.foundation.projectProgressReady(ctx)) ||
		page.Agents != nil && !b.foundation.agentActivityCurrent(ctx, operator, page.Agents) ||
		!b.foundation.workStopsCurrent(ctx, &page) ||
		!b.foundation.inboxStopsCurrent(ctx, operator, page.InboxStops) ||
		!b.durableSnapshotAllowed(ctx, snapshot, client, "operator", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(page.responseStatus())
	_, _ = w.Write(html.Bytes())
}
