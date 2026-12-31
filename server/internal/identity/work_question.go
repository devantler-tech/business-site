package identity

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type workQuestion struct {
	Fence, Event  int64
	Key, Question string
}

func (s *Foundation) questionsReady(ctx context.Context) bool {
	if s == nil || s.flags == nil {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-work-questions", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && s.workQueueReady(ctx) && s.projectProgressReady(ctx)
}

func (s *Foundation) beginQuestion(ctx context.Context, p Principal, check workCheck) (context.Context, context.CancelFunc, workCall, error) {
	if !s.questionsReady(ctx) {
		return nil, nil, workCall{}, ErrDenied
	}
	return s.beginWork(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		if !s.questionsReady(ctx) {
			return ErrDenied
		}
		return check(ctx, tx)
	})
}

func questionLanguageFor(lease *workLease) string {
	if lease.Language == "" {
		return "da"
	}
	return lease.Language
}

func questionContext(lease *workLease) string {
	return workProofDigest(questionLanguageFor(lease) + workRequestDigest(lease))
}

// A refusal is actionable without repeating any of the untrusted input.
// The author keeps the window during review and can retry the same key
// to learn the outcome even after the decision released that window.
func (s *Foundation) askWork(ctx context.Context, p Principal, ask workQuestion, check workCheck) (string, error) {
	ctx, cancel, call, err := s.beginQuestion(ctx, p, check)
	if err != nil {
		return "", err
	}
	defer cancel()
	var result string
	_, err = call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		lease, revision, err := call.inspectHeld(ctx, tx, ask.Fence)
		if err != nil {
			return nil, err
		}
		hash := ""
		if lease != nil {
			if lease.Suggestion != nil {
				return nil, workStopped
			}
			if ask.Event != lease.Event {
				return nil, workChanged
			}
			if result = questionRefusal(ask.Question); result != "" {
				return lease, nil
			}
			hash = questionContext(lease)
		}
		if err := tx.QueryRow(ctx, `SELECT public.portal_ask_work($1,$2,$3,$4,$5,$6,$7,$8)`,
			call.worker, ask.Fence, ask.Key, ask.Event, ask.Question, hash, revision, secret()).Scan(&result); err != nil {
			return nil, errTriageStorage
		}
		switch result {
		case "review", "waiting", "rewrite", "blocked", "limit":
			return lease, nil
		default:
			return nil, workOutcome(result)
		}
	})
	if err != nil {
		return "", err
	}
	return result, nil
}

type pendingQuestion struct {
	id        int64
	text, key string
	lease     *workLease
	revision  *int64
}

// Only the separate reviewer sees an undecided draft, with the current
// brief for that exact fence. No worker credentials or lease go out.
func (c workCall) pending(ctx context.Context, tx pgx.Tx) (pendingQuestion, error) {
	var q pendingQuestion
	var hash string
	var fence int64
	author := c
	err := tx.QueryRow(ctx, `SELECT id,worker,fence,question,request_hash,decision_key FROM public.portal_pending_question($1)`, c.worker).Scan(&q.id, &author.worker, &fence, &q.text, &hash, &q.key)
	if errors.Is(err, pgx.ErrNoRows) {
		return pendingQuestion{}, nil
	}
	if err != nil {
		return q, errTriageStorage
	}
	if c.workers != nil && !c.workers.canAsk(author.worker) {
		return q, workStopped
	}
	q.lease, q.revision, err = author.inspectHeld(ctx, tx, fence)
	if err != nil {
		return q, err
	}
	if q.lease == nil || hash != questionContext(q.lease) || questionRefusal(q.text) != "" {
		return q, workChanged
	}
	return q, nil
}

func (access *workerAccess) canAsk(worker string) bool {
	for id, registration := range access.registrations {
		actor, err := workActor(Principal{issuer: id.issuer, subject: id.subject})
		if err == nil && actor == worker {
			return registration.grants[workerAskAction]
		}
	}
	return false
}

func (s *Foundation) nextQuestion(ctx context.Context, p Principal, check workCheck) (*workerapi.QuestionReview, error) {
	ctx, cancel, call, err := s.beginQuestion(ctx, p, check)
	if err != nil {
		return nil, err
	}
	defer cancel()
	var result *workerapi.QuestionReview
	_, err = call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		q, err := call.pending(ctx, tx)
		result = nil
		if err != nil || q.lease == nil {
			return nil, err
		}
		// A different approval can be valid for this project. Check the
		// exact leased authority before showing the draft or its brief.
		var status string
		if err := tx.QueryRow(ctx, `SELECT result FROM public.portal_review_question($1,$2,$3,'inspect','',$4)`,
			call.worker, q.id, q.key, q.revision).Scan(&status); err != nil {
			return nil, errTriageStorage
		}
		if err := workOutcome(status); err != nil {
			return nil, err
		}
		l := q.lease
		result = &workerapi.QuestionReview{Event: q.id, Key: q.key, Language: questionLanguageFor(l), Title: l.Title, Brief: l.Brief, Scope: l.Scope + "\n" + l.Deliverables, Task: l.Fix, Question: q.text}
		return l, nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Foundation) reviewQuestion(ctx context.Context, p Principal, d questionDecision, check workCheck) error {
	if !d.Valid() {
		return errOperatorInput
	}
	ctx, cancel, call, err := s.beginQuestion(ctx, p, check)
	if err != nil {
		return err
	}
	defer cancel()
	_, err = call.attempts(ctx, func(tx pgx.Tx) (*workLease, error) {
		q, err := call.pending(ctx, tx)
		if err != nil {
			return nil, err
		}
		if q.id != d.Event {
			q = pendingQuestion{}
		} // Only an exact replay can succeed without a revision.
		var result string
		var event int64
		if err := tx.QueryRow(ctx, `SELECT result,event FROM public.portal_review_question($1,$2,$3,$4,$5,$6)`,
			call.worker, d.Event, d.Key, d.Decision, d.Reason, q.revision).Scan(&result, &event); err != nil {
			return nil, errTriageStorage
		}
		if err := workOutcome(result); err != nil {
			return nil, err
		}
		if event > 0 && d.Decision == "pass" {
			if q.lease == nil {
				return nil, workLost
			}
			if s.sender() != nil {
				if err := enqueueWorkNotice(ctx, tx, q.lease.Request, event, "question"); err != nil {
					return nil, err
				}
			}
		}
		return q.lease, nil
	})
	return err
}

// Rejoin the open fence, including the maintenance authorization. A project
// and its fixes share a request, never each other's customer answers.
func (c workCall) attachAnswers(ctx context.Context, tx pgx.Tx, lease *workLease) error {
	if lease == nil || lease.Answers != nil || !c.questionsReady(ctx) {
		return nil
	}
	return c.readLeaseAnswers(ctx, tx, lease)
}

// For proof verification an existing reply cannot disappear when its switch
// closes. Recheck the same fence before HTTPS and under the release revision.
func (c workCall) readLeaseAnswers(ctx context.Context, db queryRower, lease *workLease) error {
	err := db.QueryRow(ctx, `SELECT ARRAY(
 SELECT q.question || ': ' || q.answer FROM public.portal_question_history() q
 JOIN public.portal_current_work($1) w ON (w.request_id,w.client_id,w.class)=(q.request_id,q.client_id,q.class)
 AND w.authorization_id IS NOT DISTINCT FROM q.task
 WHERE w.fence=$2 AND q.state='answered' ORDER BY q.event)`, c.worker, lease.Fence).Scan(&lease.Answers)
	if err != nil {
		return errTriageStorage
	}
	if len(lease.Answers) > 0 && !c.questionsReady(ctx) {
		return workStopped
	}
	return nil
}

// A form only selects the latest event. Read the work class from its
// reviewed lease, for both the customer's reply and the operator's resume.
func questionScope(ctx context.Context, tx pgx.Tx, id, client string, latest int64, stale error) (workResponseScope, error) {
	var scope workResponseScope
	err := tx.QueryRow(ctx, `SELECT d.class,d.task,`+reviewedResponse+`
 FROM public.portal_question_history() d
 WHERE d.request_id=$1 AND d.client_id=$2 AND d.latest=$3 AND d.state IN ('waiting','escalated','blocked','limit')`, id, client, latest).
		Scan(&scope.class, &scope.task, &scope.reviewed)
	if errors.Is(err, pgx.ErrNoRows) {
		return scope, stale
	}
	if err != nil {
		return scope, errTriageStorage
	}
	return scope, nil
}

func (s *Foundation) answerQuestion(ctx context.Context, p Principal, id string, event int64, feedback projectFeedback, check workResponseCheck) error {
	human := feedback.Answer == "maintainer"
	if human && feedback.Details != "" || !human && (feedback.Answer != "answer" || !validRequestText(feedback.Details, 1000, true)) {
		return errAnswerInvalid
	}
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.questionsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	scope, err := questionScope(ctx, tx, id, client, event, errAnswerOutdated)
	if err != nil {
		return err
	}
	ready := func(ctx context.Context) bool { return s.questionsReady(ctx) && scope.enabled(ctx, s) }
	if !ready(ctx) {
		return ErrDenied
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT public.portal_answer_question($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9)`, id, client,
		viewer.Issuer, viewer.Subject, viewer.Incarnation, event, secret(), human, feedback.Details).Scan(&status); err != nil {
		return errTriageStorage
	}
	if status != "recorded" {
		return s.finishCustomerAnswer(ctx, p, tx, client, status, check)
	}
	return s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, client, check)
}

func (s *Foundation) resumeQuestion(ctx context.Context, p Principal, id string, latest int64, check workResponseCheck) error {
	ready := func(ctx context.Context) bool { return s.questionsReady(ctx) && s.triageReady(ctx) }
	review, err := s.beginWorkReview(ctx, p, id, ready)
	if err != nil {
		return err
	}
	defer review.close()
	scope, err := questionScope(review.ctx, review.tx, id, review.client, latest, errProposalConflict)
	if err != nil {
		return err
	}
	canResume := func(ctx context.Context) bool { return ready(ctx) && scope.enabled(ctx, s) }
	if !canResume(review.ctx) {
		return ErrDenied
	}
	return s.decideHeldWork(review, p, id, scope.task, latest, "resumed", canResume, check)
}
