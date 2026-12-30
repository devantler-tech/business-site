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
	Release  paceRelease
}

// paceRelease is the operator's one click that lets the queue serve a feature (#889).
type paceRelease struct {
	At       *time.Time // when it was released, while that release still holds
	Possible bool       // the feature is open and its pace is paid
	Text     int        // the request revision that the page shows
	Key      string
}

func (r paceRelease) CanRelease() bool {
	return r.At == nil && r.Possible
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

func (s *Foundation) readPaceReview(ctx context.Context, p Principal, request string, text int) (*paceReview, error) {
	var review paceReview
	err := s.pool.QueryRow(ctx, `SELECT revision,kind,reason FROM public.portal_pace_review_state($1,$2,$3,$4::uuid)`,
		request, p.issuer, p.subject, p.membershipIncarnation).Scan(&review.Revision, &review.Kind, &review.Reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	review.Release = paceRelease{Text: text, Key: secret()}
	var hostingClear bool
	if err := s.pool.QueryRow(ctx, `SELECT released_at,releasable,hosting_clear FROM public.portal_pace_release_state($1,$2,$3,$4::uuid)`,
		request, p.issuer, p.subject, p.membershipIncarnation).Scan(&review.Release.At, &review.Release.Possible, &hostingClear); err != nil {
		return nil, errTriageStorage
	}
	if !hostingClear && review.CanPause() {
		// A generic resume cannot answer the customer's price decision.
		review.Kind, review.Reason = "held", "hosting-price"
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
	return s.recordPaceDecision(ctx, p, request, check, `SELECT public.portal_record_pace_review($1,$2,$3,$4::uuid,$5,$6,$7,$8)`,
		decision.Seen, decision.Key, decision.Kind, decision.Reason)
}

// releasePaceFeature records that the operator has read this text of the feature.
func (s *Foundation) releasePaceFeature(ctx context.Context, p Principal, request, key, hosting string, seen int64, text int, check workResponseCheck) error {
	return s.recordPaceDecision(ctx, p, request, check, `SELECT public.portal_release_pace_feature($1,$2,$3,$4::uuid,$5,$6,$7,$8)`, seen, text, key, hosting)
}

// recordPaceDecision runs one owner-controlled function for the operator and commits
// after the last release checks.
func (s *Foundation) recordPaceDecision(ctx context.Context, p Principal, request string, check workResponseCheck, query string, input ...any) error {
	if p.membershipIncarnation == "" {
		return ErrDenied
	}
	review, err := s.beginWorkReview(ctx, p, request, s.paceReviewReady)
	if err != nil {
		return err
	}
	defer review.close()
	return s.saveWorkDecision(review, p, request, check, s.paceReviewReady, query, input...)
}

func (s *Foundation) saveWorkDecision(review *workReview, p Principal, request string, check workResponseCheck, ready func(context.Context) bool, query string, input ...any) error {
	ctx, tx := review.ctx, review.tx
	var outcome string
	args := append([]any{request, p.issuer, p.subject, p.membershipIncarnation}, input...)
	if err := tx.QueryRow(ctx, query, args...).Scan(&outcome); err != nil {
		return errTriageStorage
	}
	switch outcome {
	case "recorded":
		return s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, review.viewer.Client, check)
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
	b.savePaceDecision(w, r, func(ctx context.Context, p Principal, request string, check workResponseCheck) error {
		return b.foundation.recordPaceReview(ctx, p, request, decision, check)
	})
}

func (b *browser) submitPaceRelease(w http.ResponseWriter, r *http.Request) {
	fields := onlyFields(r, "key", "seen", "text", "hosting")
	hosting := r.PostForm.Get("hosting")
	key := r.PostForm.Get("key")
	seen, err := strconv.ParseInt(r.PostForm.Get("seen"), 10, 64)
	text, valid := proposalNumber(r.PostForm.Get("text"), 99999999)
	if !fields || hosting != "unchanged" || err != nil || seen < 0 || !valid || !opaqueRequestID.MatchString(key) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	b.savePaceDecision(w, r, func(ctx context.Context, p Principal, request string, check workResponseCheck) error {
		return b.foundation.releasePaceFeature(ctx, p, request, key, hosting, seen, text, check)
	})
}

func (b *browser) savePaceDecision(w http.ResponseWriter, r *http.Request, save func(context.Context, Principal, string, workResponseCheck) error) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	request := r.PathValue("id")
	err := save(ctx, p, request, check)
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
