package identity

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Each control compares its own last decision. Continuing one scope never
// answers an agent's question or lifts a pause in another scope.
type workPause struct {
	Scope    string
	Sequence int64
	Paused   bool
	Key      string `db:"-"`
}

func (s *Foundation) readWorkPauses(ctx context.Context, p Principal, request string, allowNew bool) ([]workPause, error) {
	if !s.canAnswerWork(p) || !s.triageReady(ctx) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT scope,seq,paused FROM public.portal_work_pause_state($1,$2,$3,$4::uuid)`,
		request, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	pauses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[workPause])
	if err != nil || request == "" && len(pauses) > 1 || request != "" && len(pauses) != 0 && len(pauses) != 3 {
		return nil, errTriageStorage
	}
	if !allowNew {
		pauses = slices.DeleteFunc(pauses, func(p workPause) bool { return !p.Paused })
	}
	for i := range pauses {
		pauses[i].Key = secret()
	}
	return pauses, nil
}

func (s *Foundation) customerWorkPaused(ctx context.Context, p Principal, request string) (bool, error) {
	if request == "" || p.membershipIncarnation == "" || !s.requestsReady(ctx) {
		return false, nil
	}
	var paused bool
	if err := s.pool.QueryRow(ctx, `SELECT public.portal_customer_work_paused($1,$2,$3,$4::uuid)`,
		request, p.issuer, p.subject, p.membershipIncarnation).Scan(&paused); err != nil {
		return false, errTriageStorage
	}
	return paused, nil
}

func (b *browser) submitWorkPause(w http.ResponseWriter, r *http.Request) {
	fields := onlyFields(r, "key", "scope", "seen", "decision")
	key, scope, decision := r.PostForm.Get("key"), r.PostForm.Get("scope"), r.PostForm.Get("decision")
	seen, err := strconv.ParseInt(r.PostForm.Get("seen"), 10, 64)
	if !fields || err != nil || seen < 0 || !opaqueRequestID.MatchString(key) ||
		(scope != "project" && scope != "customer" && scope != "all") || (decision != "pause" && decision != "continue") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	s := b.foundation
	if r.PathValue("id") == "" {
		if scope != "all" || decision != "continue" {
			b.render(w, r, http.StatusBadRequest, "error", "", "")
			return
		}
		b.liftGlobalPause(w, r, seen, key)
		return
	}
	b.savePaceDecision(w, r, func(ctx context.Context, p Principal, request string, check workResponseCheck) error {
		ready := func(ctx context.Context) bool {
			return !b.practice && s.canAnswerWork(p) && s.triageReady(ctx) && (decision == "continue" || s.workPauseReady(ctx))
		}
		review, err := s.beginWorkReview(ctx, p, request, ready)
		if err != nil {
			return err
		}
		defer review.close()
		return s.saveWorkDecision(review, p, request, check, ready,
			setPauseSQL, scope, seen, key, decision == "pause")
	})
}

const setPauseSQL = `SELECT public.portal_set_work_pause($1,$2,$3,$4::uuid,$5,$6,$7,$8)`

// A global pause needs no customer request to lift. Keep the same membership,
// session and compare-and-set checks as a decision made on a project.
func (b *browser) liftGlobalPause(w http.ResponseWriter, r *http.Request, seen int64, key string) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	s := b.foundation
	ready := func(ctx context.Context) bool { return !b.practice && s.canAnswerWork(p) && s.triageReady(ctx) }
	if !ok || !ready(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	client, err := s.triageMembership(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	defer rollbackProposalWrite(ctx, tx)
	review := workReview{ctx: ctx, tx: tx, viewer: workMember{Client: client}}
	err = s.saveWorkDecision(&review, p, "", check, ready, setPauseSQL, "all", seen, key, false)
	if errors.Is(err, errProposalConflict) {
		b.render(w, r, http.StatusConflict, "error", "", "")
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	http.Redirect(w, r, b.visible("/portal/operator")+"?lang="+language(r), http.StatusSeeOther)
}
