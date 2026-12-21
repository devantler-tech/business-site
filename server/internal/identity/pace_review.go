package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type paceReview struct {
	Revision int64
	Kind     string
	Reason   string
	Key      string
}

func (r paceReview) CanPause() bool {
	return r.Kind == "" || r.Kind == "resumed"
}

func (r paceReview) CanResume() bool {
	return r.Kind == "held" && (r.Reason == "legal" || r.Reason == "technology")
}

func (s *Foundation) paceReviewReady(ctx context.Context) bool {
	return s.proposalsReady(ctx) && s.paceWorkEnabled(ctx) && ctx.Err() == nil
}

func (s *Foundation) readPaceReview(ctx context.Context, p Principal, request string) (*paceReview, error) {
	var review paceReview
	err := s.pool.QueryRow(ctx, `SELECT revision,kind,reason FROM public.portal_pace_review_state($1,$2,$3,$4::uuid)`,
		request, p.issuer, p.subject, p.membershipIncarnation).Scan(&review.Revision, &review.Kind, &review.Reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	review.Key = secret()
	return &review, nil
}

type paceReviewDecision struct {
	Key, Kind string
	Seen      int64
	Reason    *string
}

func (s *Foundation) recordPaceReview(ctx context.Context, p Principal, request string, decision paceReviewDecision, check workResponseCheck) error {
	if p.membershipIncarnation == "" {
		return ErrDenied
	}
	review, err := s.beginWorkReview(ctx, p, request, s.paceReviewReady)
	if err != nil {
		return err
	}
	defer review.close()
	ctx, tx := review.ctx, review.tx
	var outcome string
	if err := tx.QueryRow(ctx, `SELECT public.portal_record_pace_review($1,$2,$3,$4::uuid,$5,$6,$7,$8)`,
		request, p.issuer, p.subject, p.membershipIncarnation, decision.Seen, decision.Key, decision.Kind, decision.Reason).Scan(&outcome); err != nil {
		return errTriageStorage
	}
	switch outcome {
	case "recorded":
		return s.finishWorkResponse(ctx, p, tx, s.paceReviewReady, time.Time{}, review.viewer.Client, check)
	case "missing":
		return pgx.ErrNoRows
	case "denied":
		return ErrDenied
	case "conflict":
		return errProposalConflict
	default:
		return errTriageStorage
	}
}

func (b *browser) submitPaceReview(w http.ResponseWriter, r *http.Request) {
	if !onlyFields(r, "key", "seen", "decision", "reason") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	key := r.FormValue("key")
	seen, err := strconv.ParseInt(r.FormValue("seen"), 10, 64)
	if err != nil || seen < 0 || !opaqueRequestID.MatchString(key) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	decision := paceReviewDecision{Key: key, Kind: r.FormValue("decision"), Seen: seen}
	if reason := r.FormValue("reason"); reason != "" {
		decision.Reason = &reason
	}
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	request := r.PathValue("id")
	err = b.foundation.recordPaceReview(ctx, p, request, decision, check)
	if errors.Is(err, errProposalConflict) {
		page := b.data(r, "pace-review-conflict", "", "")
		page.Title, page.Intro = "The review decision could not be saved", ""
		if page.Lang == "da" {
			page.Title = "Vurderingen kunne ikke gemmes"
		}
		page.RequestID = request
		b.renderPortalPage(w, http.StatusConflict, page)
		return
	}
	b.proposalMutationResult(w, r, err, "error")
}
