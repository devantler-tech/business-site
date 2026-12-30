package identity

import (
	"context"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const workerAPIRoot = "/work/v1"

// LinkWorkers installs the public worker registrations before serving requests.
func (s *Foundation) LinkWorkers(raw string) error {
	if s == nil || s.broker == nil || s.workers != nil || raw == "" {
		return ErrDenied
	}
	workers, err := parseWorkers(s.broker.issuer, s.broker.clientID, raw)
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

type workerLeaseView struct {
	Item          string    `json:"item"`
	Class         workClass `json:"class"`
	Fence         int64     `json:"fence"`
	Event         int64     `json:"event"`
	Expires       time.Time `json:"expires"`
	TurnEnds      time.Time `json:"turnEnds"`
	Repository    string    `json:"repository"`
	Language      string    `json:"language"`
	CustomerTitle string    `json:"customerTitle"`
	CustomerBrief string    `json:"customerBrief"`
	Scope         string    `json:"scope"`
	Deliverables  string    `json:"deliverables"`
	TaskKind      string    `json:"taskKind"`
	Task          string    `json:"task"`
	Instruction   string    `json:"instruction"`
	Notes         []string  `json:"notes"`
}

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
		Item: item, Class: lease.Class, Fence: lease.Fence, Event: lease.Event,
		Expires: lease.Expires, TurnEnds: lease.TurnEnds, Repository: lease.Repository,
		Language: lease.Language, CustomerTitle: lease.Title, CustomerBrief: lease.Brief,
		Scope: lease.Scope, Deliverables: lease.Deliverables, TaskKind: lease.Kind, Task: lease.Fix,
		Instruction: lease.Instruction, Notes: nonNil(lease.Notes),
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

func (b *browser) releaseWorkForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerReleaseAction)
	if err != nil {
		return nil, err
	}
	var input struct {
		workerPositionInput
		Outcome   string `json:"outcome"`
		Note      string `json:"note"`
		Reference string `json:"reference"`
	}
	if decodeWorkerInput(r, &input) != nil || !input.valid() || input.Outcome == "" || input.Note == "" {
		return nil, errOperatorInput
	}
	return nil, b.foundation.releaseWork(ctx, p, workRelease{
		Fence: input.Fence, Event: *input.Event, Key: input.Key,
		Outcome: input.Outcome, Note: input.Note, Reference: input.Reference,
	}, check)
}
