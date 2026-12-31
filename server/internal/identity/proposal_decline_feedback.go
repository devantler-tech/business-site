package identity

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

type proposalDeclineCount struct {
	Reason string
	Count  int64
}

func (c proposalDeclineCount) Label(lang string) string {
	option, _ := findProposalDeclineOption(c.Reason)
	return option.Label(lang)
}

const declineFeedbackOperator = `EXISTS(SELECT 1 FROM portal_memberships m
 WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND m.incarnation::text=$3)`

func (b *browser) loadProposalDeclineFeedback(r *http.Request, page *triagePageData, request string) error {
	if b.agentView || b.principal(r.Context()).viewer != nil || !b.foundation.acceptanceReady(r.Context()) {
		return nil
	}
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		return ErrDenied
	}
	s, p := b.foundation, snapshot.original.principal
	workspace, err := s.triageMembership(ctx, p)
	if err != nil {
		return err
	}
	if request == "" {
		page.DeclineCounts, err = s.readProposalDeclineCounts(ctx, p)
	} else {
		page.DeclineReasons, err = s.readProposalDeclineReasons(ctx, p, request, page.Lang)
	}
	if err != nil {
		return err
	}
	if !s.triageReady(ctx) || !s.acceptanceReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, workspace, "operator", s.pool) {
		return ErrDenied
	}
	page.DeclineFeedback = true
	return nil
}

func (s *Foundation) readProposalDeclineCounts(ctx context.Context, p Principal) ([]proposalDeclineCount, error) {
	rows, err := s.pool.Query(ctx, `SELECT reason,count(*) FROM portal_proposal_declines
 WHERE reason IS NOT NULL AND client_id<>$4 AND recorded_at>=clock_timestamp()-interval '12 months'
 AND `+declineFeedbackOperator+`
 GROUP BY reason ORDER BY reason`, p.issuer, p.subject, p.membershipIncarnation, operatorWorkspace)
	if err != nil {
		return nil, errTriageStorage
	}
	counts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[proposalDeclineCount])
	if err != nil {
		return nil, errTriageStorage
	}
	return counts, nil
}

func (s *Foundation) readProposalDeclineReasons(ctx context.Context, p Principal, request, lang string) (map[int32]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT proposal_version,reason FROM portal_proposal_declines
 WHERE request_id=$4 AND reason IS NOT NULL AND `+declineFeedbackOperator+`
 ORDER BY proposal_version DESC LIMIT 50`, p.issuer, p.subject, p.membershipIncarnation, request)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	reasons := make(map[int32]string)
	for rows.Next() {
		var version int32
		var reason string
		if err := rows.Scan(&version, &reason); err != nil {
			return nil, errTriageStorage
		}
		if option, known := findProposalDeclineOption(reason); known {
			reasons[version] = option.Label(lang)
		}
	}
	if rows.Err() != nil {
		return nil, errTriageStorage
	}
	return reasons, nil
}
