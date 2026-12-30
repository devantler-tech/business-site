// cspell:words tilbyder ændring infrastruktur penge lovgivning sikkerhed tvivl

package identity

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// A stop belongs to one item. A project may have several independent fixes.
type workStop struct {
	Task                string
	Sequence            int64
	Reason, Explanation string
	Key                 string `db:"-"`
}

func (stop workStop) Label(lang string) string {
	var en, da string
	switch stop.Reason {
	case "unsupported":
		en, da = "Work we don't offer", "Noget vi ikke tilbyder"
	case "technology":
		en, da = "Change to infrastructure", "Ændring af infrastruktur"
	case "money":
		en, da = "Money or terms", "Penge eller vilkår"
	case "legal":
		en, da = "Law or personal data", "Lovgivning eller personoplysninger"
	case "security":
		en, da = "Security", "Sikkerhed"
	case "irreversible":
		en, da = "A change that can't be undone", "En ændring, der ikke kan fortrydes"
	default:
		en, da = "Doubt", "Tvivl"
	}
	if lang == "da" {
		return da
	}
	return en
}

// An existing-project report needs independent review. Other stops refer
// either to the project itself or to a separate included maintenance task.
func (s *Foundation) stopReady(ctx context.Context, linked, task bool) bool {
	if linked {
		return !task && s.workReviewReady(ctx)
	}
	class := workProject
	if task {
		class = workFix
	}
	return s.workQueueReady(ctx) && s.workClassReady(ctx, class)
}

func (s *Foundation) canAnswerWork(p Principal) bool {
	_, subject := s.workMaintainer()
	return subject != "" && p.viewer == nil && s.companyOperatorAllowed(p)
}

// A single project can have both project and included-task rows, guarded by
// different switches. Each audience has its own restricted database reader.
func visibleWorkMessages[T any](ctx context.Context, s *Foundation, p Principal, request projectRequest,
	query string, isTask func(T) bool) ([]T, error) {
	linked := request.ProjectOrder != ""
	main, tasks := s.stopReady(ctx, linked, false), s.stopReady(ctx, linked, true)
	if !main && !tasks {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, query, request.ID, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	messages, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
	if err != nil || len(messages) > 100 {
		return nil, errTriageStorage
	}
	return slices.DeleteFunc(messages, func(m T) bool {
		if isTask(m) {
			return !tasks
		}
		return !main
	}), nil
}

func (s *Foundation) loadWorkStops(ctx context.Context, p Principal, page *triagePageData) error {
	if !page.Detail || !s.canAnswerWork(p) {
		return nil
	}
	request := page.Requests[0]
	stops, err := visibleWorkMessages(ctx, s, p, request,
		`SELECT task,seq,reason,explanation FROM public.portal_work_stops($1,$2,$3,$4::uuid) LIMIT 101`,
		func(stop workStop) bool { return stop.Task != "" })
	if err != nil {
		return err
	}
	for i := range stops {
		stops[i].Key = secret()
	}
	page.WorkStops = stops
	if request.ProjectOrder != "" && len(stops) > 0 {
		page.PaceReview = nil
		page.CanFinishFeature = false
	}
	return nil
}

func (s *Foundation) workStopsCurrent(ctx context.Context, page *triagePageData) bool {
	if len(page.WorkStops) == 0 {
		return true
	}
	linked := page.Requests[0].ProjectOrder != ""
	main, tasks := s.stopReady(ctx, linked, false), s.stopReady(ctx, linked, true)
	for _, stop := range page.WorkStops {
		if stop.Task == "" && !main || stop.Task != "" && !tasks {
			return false
		}
	}
	return true
}

// The customer reader has no agent notes or reasons. A refusal is written
// explicitly by the maintainer. Only an unpaid feature offers a choice.
type customerWorkReply struct {
	Reply             string
	NeedsPace, IsTask bool
}

func (s *Foundation) loadWorkReplies(ctx context.Context, p Principal, page *requestPageData) error {
	request := page.Request
	if request.ID == "" || p.membershipIncarnation == "" {
		return nil
	}
	var err error
	page.WorkReplies, err = visibleWorkMessages(ctx, s, p, request,
		`SELECT reply,needs_pace,is_task FROM public.portal_customer_work_reply($1,$2,$3,$4::uuid) LIMIT 101`,
		func(reply customerWorkReply) bool { return reply.IsTask })
	return err
}

func (s *Foundation) workRepliesCurrent(ctx context.Context, page *requestPageData) bool {
	if page.ReportFaults && !s.workReviewReady(ctx) {
		return false
	}
	if len(page.WorkReplies) == 0 {
		return true
	}
	linked := page.Request.ProjectOrder != ""
	main, tasks := s.stopReady(ctx, linked, false), s.stopReady(ctx, linked, true)
	for _, reply := range page.WorkReplies {
		if reply.IsTask && !tasks || !reply.IsTask && !main {
			return false
		}
	}
	return true
}

func (b *browser) submitWorkAnswer(w http.ResponseWriter, r *http.Request) {
	if !onlyFields(r, "key", "task", "seen", "answer", "reply") || !r.PostForm.Has("task") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	key, task := r.PostForm.Get("key"), r.PostForm.Get("task")
	seen, err := strconv.ParseInt(r.PostForm.Get("seen"), 10, 64)
	answer, reply := r.PostForm.Get("answer"), r.PostForm.Get("reply")
	var refusal *string
	if answer == "no" && validRequestText(reply, 300, false) && !strings.ContainsAny(reply, "\u2028\u2029") {
		reply = strings.TrimSpace(reply)
		refusal = &reply
	}
	if err != nil || seen < 1 || !opaqueRequestID.MatchString(key) || task != "" && !opaqueRequestID.MatchString(task) ||
		(refusal == nil && (answer != "yes" || reply != "")) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	b.savePaceDecision(w, r, func(ctx context.Context, p Principal, request string, check workResponseCheck) error {
		s := b.foundation
		if b.practice || !s.canAnswerWork(p) {
			return ErrDenied
		}
		review, err := s.beginWorkReview(ctx, p, request, s.workQueueReady)
		if err != nil {
			return err
		}
		defer review.close()
		var linked bool
		if err := review.tx.QueryRow(review.ctx, `SELECT project_order_id IS NOT NULL FROM portal_requests WHERE id=$1 AND client_id=$2`, request, review.client).Scan(&linked); err != nil {
			return errTriageStorage
		}
		ready := func(ctx context.Context) bool { return s.stopReady(ctx, linked, task != "") }
		if !ready(review.ctx) {
			return ErrDenied
		}
		return s.saveWorkDecision(review, p, request, check, ready, `SELECT public.portal_answer_work_stop($1,$2,$3,$4::uuid,$5,$6,$7,$8)`,
			task, seen, key, refusal)
	})
}
