package identity

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
)

const workerAPIRoot = "/work/v1"

// LinkWorkers installs the public worker registrations before serving requests.
func (s *Foundation) LinkWorkers(raw string) error {
	return s.LinkWorkerPolicy(raw, "")
}

// LinkWorkerPolicy keeps the release system's optional public key separate
// from every worker key. It cannot grant access to the worker API.
func (s *Foundation) LinkWorkerPolicy(raw, proofKey string) error {
	if s == nil || s.broker == nil || s.workers != nil || raw == "" {
		return ErrDenied
	}
	workers, err := parseWorkerPolicy(s.broker.issuer, s.broker.clientID, raw, proofKey)
	if err != nil {
		return err
	}
	s.workers = workers
	return nil
}

func (b *browser) workerAuthorization(r *http.Request, action string) (*operatorAuthority, int) {
	raw, ok := agentBearer(r)
	workers := b.foundation.workers
	if !ok || workers == nil || b.agentView || hasSessionCookie(r) {
		return nil, http.StatusUnauthorized
	}
	p, err := workers.verify(r.Context(), raw)
	if err != nil {
		return nil, http.StatusUnauthorized
	}
	bound := &operatorAuthority{
		principal: p,
		kind:      "agent",
		action:    action,
		mutating:  r.Method != http.MethodGet && r.Method != http.MethodHead,
		current: func(ctx context.Context, _ privateResponseQuery) bool {
			return b.foundation.workers.allowed(ctx, p, action)
		},
	}
	if !bound.current(r.Context(), nil) {
		return bound, http.StatusForbidden
	}
	return bound, http.StatusOK
}

// workerCall keeps caller authority out of the input. The queue checks the same
// authority on its held transaction before committing an effect.
func (b *browser) workerCall(ctx context.Context, action string) (Principal, workCheck, error) {
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	if bound == nil || bound.kind != "agent" || bound.action != action {
		return Principal{}, nil, ErrDenied
	}
	return bound.principal, func(ctx context.Context, tx pgx.Tx) error {
		if !b.operatorMutationAllowed(ctx, tx) {
			return ErrDenied
		}
		return nil
	}, nil
}

type workerLeaseView = workerapi.Lease
type suggestionTask = workerapi.SuggestionTask

// workerLeaseResponse exposes an explicit allowlist. It omits the workspace and
// all other fields the lease reader may need for its own decisions.
func workerLeaseResponse(lease *workLease) *workerLeaseView {
	if lease == nil {
		return nil
	}
	item := lease.Request
	if lease.Task != "" {
		item = lease.Task
	}
	return &workerLeaseView{
		Item: item, Class: string(lease.Class), Fence: lease.Fence, Event: lease.Event,
		Expires: lease.Expires, TurnEnds: lease.TurnEnds, Repository: lease.Repository,
		Language: lease.Language, CustomerTitle: lease.Title, CustomerBrief: lease.Brief,
		CustomerAnswers: lease.Answers, Suggestion: lease.Suggestion,
		Scope: lease.Scope, Deliverables: lease.Deliverables, TaskKind: lease.Kind, Task: lease.Fix,
		Instruction: lease.Instruction, Notes: nonNil(lease.Notes),
		DeliveryProblem: lease.DeliveryProblem,
	}
}

func decodeWorkerInput(r *http.Request, input any) error {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		return errOperatorInput
	}
	return decodeOperatorInput(r, input, nil)
}

type workerPositionInput struct {
	Fence int64  `json:"fence"`
	Event *int64 `json:"event"`
	Key   string `json:"key"`
}

func (input workerPositionInput) valid() bool {
	return input.Fence > 0 && input.Event != nil && *input.Event >= 0 && opaqueRequestID.MatchString(input.Key)
}

type workerQuestionInput struct {
	workerPositionInput
	Question *string
}

func (input *workerQuestionInput) UnmarshalJSON(raw []byte) error {
	return decodeWorkerFields(raw, map[string]any{
		"fence": &input.Fence, "event": &input.Event, "key": &input.Key, "question": &input.Question,
	})
}

func (b *browser) askWorkForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerAskAction)
	if err != nil {
		return nil, err
	}
	var input workerQuestionInput
	if decodeWorkerInput(r, &input) != nil || !input.valid() || input.Question == nil {
		return nil, errOperatorInput
	}
	// Pass the original text to the queue for a bounded diagnostic.
	status, err := b.foundation.askWork(ctx, p, workQuestion{
		Fence: input.Fence, Event: *input.Event, Key: input.Key, Question: *input.Question,
	}, check)
	if err != nil {
		return nil, err
	}
	result := workerapi.QuestionResult{Status: status}
	if !result.Valid() {
		return nil, ErrDenied
	}
	return result, nil
}

type questionDecision = workerapi.QuestionDecision
type reviewerInput questionDecision

func (input *reviewerInput) UnmarshalJSON(raw []byte) error {
	var reason json.RawMessage
	if err := decodeWorkerFields(raw, map[string]any{
		"event": &input.Event, "key": &input.Key, "decision": &input.Decision, "reason": &reason,
	}, "reason"); err != nil {
		return err
	}
	if reason != nil && (input.Decision != "stop" || json.Unmarshal(reason, &input.Reason) != nil) {
		return errOperatorInput
	}
	return nil
}

func (b *browser) nextQuestionForReviewer(ctx context.Context, _ *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerQuestionReadAction)
	if err != nil {
		return nil, err
	}
	result, err := b.foundation.nextQuestion(ctx, p, check)
	if err != nil {
		return nil, err
	}
	if result != nil && !opaqueRequestID.MatchString(result.Key) {
		return nil, ErrDenied
	}
	return result, nil
}

func (b *browser) reviewQuestionForReviewer(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerQuestionReviewAction)
	if err != nil {
		return nil, err
	}
	var input reviewerInput
	if decodeWorkerInput(r, &input) != nil || !opaqueRequestID.MatchString(input.Key) || !questionDecision(input).Valid() {
		return nil, errOperatorInput
	}
	return nil, b.foundation.reviewQuestion(ctx, p, questionDecision(input), check)
}

func (b *browser) claimWorkForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerClaimAction)
	if err != nil {
		return nil, err
	}
	var input struct {
		Key string `json:"key"`
	}
	if decodeWorkerInput(r, &input) != nil || !opaqueRequestID.MatchString(input.Key) {
		return nil, errOperatorInput
	}
	lease, err := b.foundation.claimWork(ctx, p, input.Key, check)
	return workerLeaseResponse(lease), err
}

func (b *browser) currentWorkForWorker(ctx context.Context, _ *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerCurrentAction)
	if err != nil {
		return nil, err
	}
	lease, err := b.foundation.currentWork(ctx, p, check)
	return workerLeaseResponse(lease), err
}

func (b *browser) renewWorkForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerRenewAction)
	if err != nil {
		return nil, err
	}
	var input struct {
		workerPositionInput
		Note string `json:"note"`
	}
	if decodeWorkerInput(r, &input) != nil || !input.valid() {
		return nil, errOperatorInput
	}
	lease, err := b.foundation.renewWork(ctx, p, workRenewal{
		Fence: input.Fence, Event: *input.Event, Key: input.Key, Note: input.Note,
	}, check)
	return workerLeaseResponse(lease), err
}

func decodeWorkerRelease(r *http.Request) (workRelease, error) {
	var raw, proof, preview json.RawMessage
	var position workerPositionInput
	var input workRelease
	if decodeWorkerInput(r, &raw) != nil || decodeWorkerFields(raw, map[string]any{
		"fence": &position.Fence, "event": &position.Event, "key": &position.Key,
		"outcome": &input.Outcome, "note": &input.Note, "reference": &input.Reference,
		"proof": &proof, "preview": &preview,
	}, "reference", "proof", "preview") != nil || !position.valid() || input.Outcome == "" || input.Note == "" {
		return workRelease{}, errOperatorInput
	}
	if proof != nil && json.Unmarshal(proof, &input.Proof) != nil {
		return workRelease{}, errOperatorInput
	}
	if preview != nil && (proof != nil || json.Unmarshal(preview, &input.Preview) != nil || input.Preview == "") {
		return workRelease{}, errOperatorInput
	}
	if !workerapi.ReceiptsFit(input.Outcome, input.Proof, input.Preview) {
		return workRelease{}, errOperatorInput
	}
	input.Fence, input.Event, input.Key = position.Fence, *position.Event, position.Key
	return input, nil
}

func (b *browser) releaseWorkForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerReleaseAction)
	if err != nil {
		return nil, err
	}
	input, err := decodeWorkerRelease(r)
	if err != nil {
		return nil, err
	}
	return nil, b.foundation.releaseWork(ctx, p, input, check)
}
