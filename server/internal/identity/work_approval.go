package identity

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type workApprovalInput struct {
	Key, Acceptance, Order, EvidenceHash string
	Expected                             int64
	delivery                             *delivery.Approval
}

type workRevocationInput struct {
	Key, Approval string
	Expected      int64
}

type workApprovalReceipt struct {
	ID, Request, Client, Key, Acceptance, Hash                           string
	Order, Period                                                        string // the funding charge; empty for a legacy invoice binding
	Invoice                                                              *int   // a legacy approval's retired invoice record
	Expected                                                             int64
	Version, Event                                                       int
	Net, VAT, Amount                                                     int64
	ClientIssuer, ClientSubject, ClientIncarnation                       string
	OperatorIssuer, OperatorSubject, OperatorClient, OperatorIncarnation string
	Evidence                                                             []byte
	EvidenceHash                                                         string
	Decided, Expires                                                     time.Time
	ByShare                                                              bool
	approvedDelivery                                                     []byte
}

type workPointer struct {
	ID         string
	Generation int64
}

// workApprovalGate permits revocation even when old funding or sharing is no
// longer valid. Every operation still needs identity, triage and this decision.
func (s *Foundation) workApprovalGate(ctx context.Context) bool {
	if !s.triageReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-work-approvals", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx) && ctx.Err() == nil
}

func (s *Foundation) approvalsReady(ctx context.Context) bool {
	return s.acceptanceReady(ctx) && s.workApprovalGate(ctx)
}

// beginWorkRequest derives both workspaces before deterministic membership
// locking. The actual private query independently requires current operator access.
func (s *Foundation) beginWorkRequest(ctx context.Context, p Principal, id string, ready func(context.Context) bool) (pgx.Tx, string, workMember, error) {
	if !ready(ctx) || s.triageOperator(ctx, p) != nil {
		return nil, "", workMember{}, ErrDenied
	}
	return s.beginLockedProposalRequest(ctx, id, func(tx pgx.Tx) (string, workMember, error) {
		viewer := workMember{Issuer: p.issuer, Subject: p.subject, Role: "operator", Incarnation: p.membershipIncarnation}
		var client string
		err := tx.QueryRow(ctx, `SELECT r.client_id,m.client_id FROM portal_requests r JOIN portal_memberships m ON m.issuer=$2 AND m.subject=$3 AND m.role='operator' AND NOT m.revoked AND ($4='' OR m.incarnation::text=$4) WHERE r.id=$1`, id, p.issuer, p.subject, p.membershipIncarnation).Scan(&client, &viewer.Client)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", workMember{}, ErrDenied
		}
		if err != nil {
			return "", workMember{}, errTriageStorage
		}
		return client, viewer, nil
	})
}

func readWorkPointer(ctx context.Context, tx pgx.Tx, id, client string) (workPointer, error) {
	var pointer workPointer
	err := tx.QueryRow(ctx, `SELECT COALESCE(approval_id,''),generation FROM portal_work_current WHERE request_id=$1 AND client_id=$2`, id, client).Scan(&pointer.ID, &pointer.Generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return pointer, nil
	}
	if err != nil {
		return workPointer{}, errTriageStorage
	}
	return pointer, nil
}

// workReview owns the common bounded read transaction and its cleanup order.
// Authorization and every final release checkpoint remain operation-specific.
type workReview struct {
	ctx    context.Context
	cancel context.CancelFunc
	tx     pgx.Tx
	client string
	viewer workMember
}

func (s *Foundation) beginWorkReview(ctx context.Context, p Principal, id string, ready func(context.Context) bool) (*workReview, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	tx, client, viewer, err := s.beginWorkRequest(ctx, p, id, ready)
	if err != nil {
		cancel()
		return nil, err
	}
	return &workReview{ctx: ctx, cancel: cancel, tx: tx, client: client, viewer: viewer}, nil
}

func (r *workReview) close() {
	defer r.cancel()
	rollbackProposalWrite(r.ctx, r.tx)
}

// prepareWorkApproval supplies a content-bound comparison, not approval or a
// mutable review context. It does not write a session, receipt or current pointer.
func (s *Foundation) prepareWorkApproval(ctx context.Context, p Principal, id string) (workApprovalInput, error) {
	r, err := s.beginWorkReview(ctx, p, id, s.approvalsReady)
	if err != nil {
		return workApprovalInput{}, err
	}
	defer r.close()
	evidence, _, hash, err := collectWorkEvidence(r.ctx, r.tx, id, r.client, r.viewer, r.viewer)
	if err != nil {
		return workApprovalInput{}, err
	}
	pointer, err := readWorkPointer(r.ctx, r.tx, id, r.client)
	if err != nil {
		return workApprovalInput{}, err
	}
	if err := s.commitWork(r.ctx, p, r.tx, s.approvalsReady, time.Time{}); err != nil {
		return workApprovalInput{}, err
	}
	return workApprovalInput{Key: secret(), Acceptance: evidence.Acceptance, Order: evidence.Order.ID, EvidenceHash: hash, Expected: pointer.Generation}, nil
}

const workApprovalColumns = `id,request_id,client_id,submission_key,expected_generation,acceptance_id,COALESCE(order_id,''),COALESCE(charge_period,''),invoice_sequence,proposal_version,visibility_event,content_hash,net_minor,vat_minor,amount_minor,client_issuer,client_subject,client_incarnation::text,operator_issuer,operator_subject,operator_client,operator_incarnation::text,evidence,evidence_hash,decided_at,expires_at,shared_by IS NOT NULL,approved_delivery`

func scanWorkApproval(row pgx.Row) (workApprovalReceipt, error) {
	var d workApprovalReceipt
	err := row.Scan(&d.ID, &d.Request, &d.Client, &d.Key, &d.Expected, &d.Acceptance, &d.Order, &d.Period, &d.Invoice, &d.Version, &d.Event, &d.Hash, &d.Net, &d.VAT, &d.Amount, &d.ClientIssuer, &d.ClientSubject, &d.ClientIncarnation, &d.OperatorIssuer, &d.OperatorSubject, &d.OperatorClient, &d.OperatorIncarnation, &d.Evidence, &d.EvidenceHash, &d.Decided, &d.Expires, &d.ByShare, &d.approvedDelivery)
	if d.ByShare {
		d.Expires = time.Time{}
	}
	return d, err
}

func requireWorkViewer(ctx context.Context, tx pgx.Tx, viewer workMember) error {
	_, matches, err := lockWorkMembers(ctx, tx, []workMember{viewer})
	if err != nil {
		return err
	}
	if !matches[0] {
		return ErrDenied
	}
	return nil
}

// persistWorkApproval atomically appends one decision, permanently supersedes its
// predecessor and advances the compare token. Retries never move that pointer.
func (s *Foundation) persistWorkApproval(ctx context.Context, p Principal, id string, input workApprovalInput) (workApprovalReceipt, error) {
	return s.persistWorkApprovalChecked(ctx, p, id, input, nil)
}

type workResponseCheck func(context.Context, pgx.Tx, string) error

// persistWorkApprovalChecked applies the same evidence and retry policy as an
// internal decision while binding optional browser authority before commit.
func (s *Foundation) persistWorkApprovalChecked(ctx context.Context, p Principal, id string, input workApprovalInput, check workResponseCheck) (workApprovalReceipt, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !opaqueRequestID.MatchString(input.Key) || !opaqueRequestID.MatchString(input.Acceptance) || !opaqueRequestID.MatchString(input.Order) || input.Expected < 0 || input.Expected == 1<<63-1 {
		return workApprovalReceipt{}, errProposalConflict
	}
	ready := func(ctx context.Context) bool {
		return s.approvalsReady(ctx) && (input.delivery == nil || input.delivery.Empty() || s.deliveryRecordReady(ctx))
	}
	tx, client, viewer, err := s.beginWorkRequest(ctx, p, id, ready)
	if err != nil {
		return workApprovalReceipt{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	saved, err := scanWorkApproval(tx.QueryRow(ctx, `SELECT `+workApprovalColumns+` FROM portal_work_approvals WHERE request_id=$1 AND client_id=$2 AND submission_key=$3`, id, client, input.Key))
	if err == nil {
		if err := requireWorkViewer(ctx, tx, viewer); err != nil {
			return workApprovalReceipt{}, err
		}
		if saved.OperatorIssuer != p.issuer || saved.OperatorSubject != p.subject || saved.Expected != input.Expected || saved.Order != input.Order || saved.Acceptance != input.Acceptance || saved.EvidenceHash != input.EvidenceHash || !sameDeliveryApproval(saved.approvedDelivery, input.delivery) {
			return workApprovalReceipt{}, errProposalConflict
		}
		return saved, s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, viewer.Client, check)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return workApprovalReceipt{}, errTriageStorage
	}
	evidence, data, hash, err := collectWorkEvidence(ctx, tx, id, client, viewer, viewer)
	if err != nil {
		return workApprovalReceipt{}, err
	}
	pointer, err := readWorkPointer(ctx, tx, id, client)
	if err != nil {
		return workApprovalReceipt{}, err
	}
	if evidence.Acceptance != input.Acceptance || evidence.Order.ID != input.Order || hash != input.EvidenceHash || pointer.Generation != input.Expected {
		return workApprovalReceipt{}, errProposalConflict
	}
	if !ready(ctx) || !time.Now().Before(p.expires) || ctx.Err() != nil {
		return workApprovalReceipt{}, ErrDenied
	}
	approved, err := s.approveDelivery(ctx, tx, id, client, input.delivery)
	if err != nil {
		return workApprovalReceipt{}, err
	}
	saved, err = insertWorkApproval(ctx, tx, evidence, data, hash, input.Key, input.Expected, false, approved)
	if err != nil {
		return workApprovalReceipt{}, err
	}
	if pointer.ID != "" {
		if err := appendWorkRevocation(ctx, tx, id, client, p, workRevocationInput{Key: secret(), Approval: pointer.ID, Expected: pointer.Generation}, "superseded"); err != nil {
			return workApprovalReceipt{}, err
		}
	}
	if err := moveWorkPointer(ctx, tx, id, client, saved.ID, pointer.Generation); err != nil {
		return workApprovalReceipt{}, err
	}
	return saved, s.finishWorkResponse(ctx, p, tx, ready, saved.Expires, viewer.Client, check)
}

func insertWorkApproval(ctx context.Context, tx pgx.Tx, evidence workEvidence, data []byte, hash, key string, expected int64, byShare bool, approved []byte) (workApprovalReceipt, error) {
	f := evidence.Funding
	row := tx.QueryRow(ctx, `WITH decision AS (SELECT clock_timestamp() AS at)
 INSERT INTO portal_work_approvals(id,request_id,client_id,submission_key,expected_generation,acceptance_id,order_id,charge_period,proposal_version,visibility_event,content_hash,net_minor,vat_minor,amount_minor,client_issuer,client_subject,client_incarnation,operator_issuer,operator_subject,operator_client,operator_incarnation,evidence,evidence_hash,decided_at,expires_at,shared_by,approved_delivery)
 SELECT $1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,at,at+interval '168 hours',CASE WHEN $24 THEN $21::uuid END,$25 FROM decision RETURNING `+workApprovalColumns,
		secret(), evidence.Request, evidence.Client, key, expected, evidence.Acceptance, evidence.Order.ID, f.Period, evidence.Proposal.Version, evidence.Event, evidence.Hash, f.NetMinor, f.VATMinor, f.GrossMinor, evidence.Acceptor.Issuer, evidence.Acceptor.Subject, evidence.Acceptor.Incarnation, evidence.Actor.Issuer, evidence.Actor.Subject, evidence.Actor.Client, evidence.Actor.Incarnation, data, hash, byShare, approved)
	saved, err := scanWorkApproval(row)
	if err != nil {
		return workApprovalReceipt{}, classifyWriteError(err)
	}
	if evidence.Proposal.ContentFormat == 2 {
		if err := bindServiceFulfillment(ctx, tx, serviceFulfillment{
			request: evidence.Request, client: evidence.Client, order: evidence.Order.ID, acceptance: evidence.Acceptance,
			quoteHash: evidence.Hash, quoteVersion: evidence.Proposal.Version, kind: proposalServiceSoftware, consumer: evidence.Order.ID,
		}); err != nil {
			return workApprovalReceipt{}, err
		}
	}
	return saved, nil
}

func moveWorkPointer(ctx context.Context, tx pgx.Tx, id, client, approval string, expected int64) error {
	tag, err := tx.Exec(ctx, `INSERT INTO portal_work_current(request_id,client_id,approval_id,generation) VALUES($1,$2,NULLIF($3,''),$4+1)
 ON CONFLICT(request_id) DO UPDATE SET approval_id=EXCLUDED.approval_id,generation=EXCLUDED.generation
 WHERE portal_work_current.client_id=EXCLUDED.client_id AND portal_work_current.generation=$4`, id, client, approval, expected)
	if err != nil {
		return classifyWriteError(err)
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	return nil
}

func appendWorkRevocation(ctx context.Context, tx pgx.Tx, id, client string, p Principal, input workRevocationInput, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO portal_work_revocations(approval_id,request_id,client_id,submission_key,expected_generation,reason,operator_issuer,operator_subject) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, input.Approval, id, client, input.Key, input.Expected, reason, p.issuer, p.subject)
	return classifyWriteError(err)
}

// revokeWorkApproval needs current operator access, never valid old funding or
// the former acceptor's membership. It appends history and clears no newer pointer.
func (s *Foundation) revokeWorkApproval(ctx context.Context, p Principal, id string, input workRevocationInput) error {
	return s.revokeWorkApprovalChecked(ctx, p, id, input, nil)
}

// revokeWorkApprovalChecked preserves terminal withdrawal and actor-bound retries
// while requiring the caller's final authority checkpoint under the same locks.
func (s *Foundation) revokeWorkApprovalChecked(ctx context.Context, p Principal, id string, input workRevocationInput, check workResponseCheck) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !opaqueRequestID.MatchString(input.Key) || !opaqueRequestID.MatchString(input.Approval) || input.Expected < 1 || input.Expected == 1<<63-1 {
		return errProposalConflict
	}
	tx, client, viewer, err := s.beginWorkRequest(ctx, p, id, s.workApprovalGate)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		return err
	}
	var approval, issuer, subject, reason string
	var expected int64
	err = tx.QueryRow(ctx, `SELECT approval_id,operator_issuer,operator_subject,expected_generation,reason FROM portal_work_revocations WHERE request_id=$1 AND client_id=$2 AND submission_key=$3`, id, client, input.Key).Scan(&approval, &issuer, &subject, &expected, &reason)
	if err == nil {
		if approval != input.Approval || issuer != p.issuer || subject != p.subject || expected != input.Expected || reason != "revoked" {
			return errProposalConflict
		}
		return s.finishWorkResponse(ctx, p, tx, s.workApprovalGate, time.Time{}, viewer.Client, check)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return errTriageStorage
	}
	pointer, err := readWorkPointer(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if pointer.ID != input.Approval || pointer.Generation != input.Expected {
		return errProposalConflict
	}
	if err := appendWorkRevocation(ctx, tx, id, client, p, input, "revoked"); err != nil {
		return err
	}
	if err := moveWorkPointer(ctx, tx, id, client, "", pointer.Generation); err != nil {
		return err
	}
	return s.finishWorkResponse(ctx, p, tx, s.workApprovalGate, time.Time{}, viewer.Client, check)
}

// currentWorkApproval never falls back to an older receipt. A historical retry
// cannot revive a revoked, expired or superseded current selection.
func (s *Foundation) currentWorkApproval(ctx context.Context, p Principal, id string) (workApprovalReceipt, bool, error) {
	r, err := s.beginWorkReview(ctx, p, id, s.approvalsReady)
	if err != nil {
		return workApprovalReceipt{}, false, err
	}
	defer r.close()
	ctx, tx := r.ctx, r.tx
	pointer, err := readWorkPointer(ctx, tx, id, r.client)
	if err != nil {
		return workApprovalReceipt{}, false, err
	}
	d, valid, err := inspectWorkCurrent(ctx, tx, id, r.client, pointer, &r.viewer, s.projectApprover())
	if err != nil {
		return workApprovalReceipt{}, false, err
	}
	deadline := time.Time{}
	if valid {
		deadline = d.Expires
	}
	if err := s.commitWork(ctx, p, tx, s.approvalsReady, deadline); err != nil {
		return workApprovalReceipt{}, false, err
	}
	return d, valid, nil
}

// inspectWorkCurrent is the single selected-decision validity policy. Callers
// own the request transaction, its final release gates and exclusive deadline.
// The work queue has no viewer. The approving operator then stands in for one, and a
// refusal of theirs is a decision that is no longer valid.
func inspectWorkCurrent(ctx context.Context, tx pgx.Tx, id, client string, pointer workPointer, viewer *workMember, maintainer workMember) (workApprovalReceipt, bool, error) {
	if pointer.ID == "" {
		if viewer == nil {
			return workApprovalReceipt{}, false, nil
		}
		if err := requireWorkViewer(ctx, tx, *viewer); err != nil {
			return workApprovalReceipt{}, false, err
		}
		return workApprovalReceipt{}, false, nil
	}
	d, err := scanWorkApproval(tx.QueryRow(ctx, `SELECT `+workApprovalColumns+` FROM portal_work_approvals WHERE id=$1 AND request_id=$2 AND client_id=$3`, pointer.ID, id, client))
	if err != nil {
		return workApprovalReceipt{}, false, errTriageStorage
	}
	actor := workMember{Issuer: d.OperatorIssuer, Subject: d.OperatorSubject, Client: d.OperatorClient, Role: "operator", Incarnation: d.OperatorIncarnation}
	seenBy := actor
	if viewer != nil {
		seenBy = *viewer
	}
	// A legacy approval bound to a retired invoice record has no current
	// funding evidence: its format-1 hash never matches the current encoder.
	evidence, _, hash, evidenceErr := collectWorkEvidence(ctx, tx, id, client, actor, seenBy)
	if evidenceErr == nil && d.ByShare {
		evidenceErr = evidence.checkProjectPrice(ctx, tx)
	}
	if viewer == nil && errors.Is(evidenceErr, ErrDenied) {
		evidenceErr = errProposalConflict
	}
	if evidenceErr != nil && !errors.Is(evidenceErr, errProposalConflict) {
		return workApprovalReceipt{}, false, evidenceErr
	}
	// A scope/funding conflict can precede collectWorkEvidence's membership step.
	if viewer != nil {
		if err := requireWorkViewer(ctx, tx, *viewer); err != nil {
			return workApprovalReceipt{}, false, err
		}
	}
	var terminal bool
	var at time.Time
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_work_revocations WHERE approval_id=$1),clock_timestamp()`, d.ID).Scan(&terminal, &at); err != nil {
		return workApprovalReceipt{}, false, errTriageStorage
	}
	live := workDeadlineValid(at, d.Expires)
	if d.ByShare {
		live = maintainer.sharedProject(actor)
	}
	valid := evidenceErr == nil && hash == d.EvidenceHash && !terminal && live
	return d, valid, nil
}

// workDeadlineValid compares the database's observed instant, never the host's
// clock or a local calendar date. Equality is already expired.
func workDeadlineValid(at, expires time.Time) bool {
	return at.Before(expires)
}

// commitWork performs SDK waits before the final database deadline check and
// principal-expiry checkpoint. The held membership locks survive through commit.
func (s *Foundation) commitWork(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool, deadline time.Time) error {
	return s.commitWorkChecked(ctx, p, tx, ready, deadline, nil)
}

// finishWorkResponse adapts the held transaction and original operator workspace
// to the last private-response check without acquiring another pool connection.
func (s *Foundation) finishWorkResponse(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool, deadline time.Time, client string, check workResponseCheck) error {
	var checkpoint func(context.Context) error
	if check != nil {
		checkpoint = func(ctx context.Context) error { return check(ctx, tx, client) }
	}
	return s.commitWorkChecked(ctx, p, tx, ready, deadline, checkpoint)
}

// commitWorkChecked lets a private response bind fresh durable session bytes
// after the last SDK wait, while request/membership locks still protect evidence.
func (s *Foundation) commitWorkChecked(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool, deadline time.Time, checkpoint func(context.Context) error) error {
	if !ready(ctx) || !time.Now().Before(p.expires) || ctx.Err() != nil {
		return ErrDenied
	}
	if checkpoint != nil {
		if err := checkpoint(ctx); err != nil {
			return err
		}
	}
	if !deadline.IsZero() {
		var at time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
			return errTriageStorage
		}
		if !workDeadlineValid(at, deadline) {
			return ErrDenied
		}
	}
	if !time.Now().Before(p.expires) || ctx.Err() != nil {
		return ErrDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}
