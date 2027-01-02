package identity

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// workMember names a server-derived membership, never a browser role claim.
type workMember struct {
	Issuer, Subject, Client, Role, Incarnation string
}

// workEvidence is a closed typed encoding of the exact accepted agreement, the
// order's one collection path and its funding charge (ADR 0030, decision 6).
// Format 2 binds historical proposals to funding. Format 3 adds the software
// classification and new immutable quote hash.
type workEvidence struct {
	Format          int
	Request, Client string
	Acceptance      string
	Event           int
	Hash            string
	Proposal        projectProposal
	Order           workOrder
	Funding         workFunding
	Acceptor, Actor workMember
}

// workOrder is the order an approval's funding belongs to.
type workOrder struct {
	ID, Collection             string
	OneTimeMinor, MonthlyMinor int64
	MonthlyFrom                time.Time
}

// workFunding records the first settled charge without a reversal, or the
// protected workspace that funded the order internally.
type workFunding struct {
	Period, Reference              string
	GrossMinor, NetMinor, VATMinor int64
	Settled                        time.Time
	InternalWorkspace              string
}

// GrossDKK is the funded amount in whole kroner.
func (f workFunding) GrossDKK() int64 { return f.GrossMinor / 100 }

// lockWorkMembers uses one global identity ordering after the request lock. It
// also locks revoked rows: restoration cannot race this transaction's verdict.
func lockWorkMembers(ctx context.Context, tx pgx.Tx, wanted []workMember) ([]workMember, []bool, error) {
	order := make([]int, len(wanted))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		if result := cmp.Compare(wanted[a].Issuer, wanted[b].Issuer); result != 0 {
			return result
		}
		if result := cmp.Compare(wanted[a].Subject, wanted[b].Subject); result != 0 {
			return result
		}
		return cmp.Compare(wanted[a].Client, wanted[b].Client)
	})
	actual, matches := make([]workMember, len(wanted)), make([]bool, len(wanted))
	for _, i := range order {
		member := workMember{Issuer: wanted[i].Issuer, Subject: wanted[i].Subject}
		var revoked, recorded bool
		err := tx.QueryRow(ctx, `SELECT m.client_id,m.role,m.incarnation::text,m.revoked,
 EXISTS(SELECT 1 FROM public.portal_membership_transitions h WHERE h.incarnation=m.incarnation
 AND h.kind IN ('baseline','insert','update') AND h.issuer=m.issuer AND h.subject=m.subject
 AND h.client_id=m.client_id AND h.role=m.role AND h.revoked=m.revoked)
 FROM public.portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.client_id=$3 FOR SHARE OF m`, member.Issuer, member.Subject, wanted[i].Client).Scan(&member.Client, &member.Role, &member.Incarnation, &revoked, &recorded)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, errTriageStorage
		}
		actual[i] = member
		matches[i] = !revoked && recorded && member.Client == wanted[i].Client && member.Role == wanted[i].Role && member.Incarnation != "" && (wanted[i].Incarnation == "" || wanted[i].Incarnation == member.Incarnation)
	}
	return actual, matches, nil
}

// readWorkFunding applies software work's current-time withdrawal policy to
// the funding facts. Callers must hold the request lock in this transaction.
func readWorkFunding(ctx context.Context, tx pgx.Tx, id, client, acceptance string) (workOrder, workFunding, error) {
	order, err := readFundingOrder(ctx, tx, id, client, acceptance)
	if err != nil {
		return workOrder{}, workFunding{}, err
	}
	if order.earlyStart == nil {
		// Without an explicit early-start request, the database clock decides
		// whether the withdrawal period has ended.
		var at time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
			return workOrder{}, workFunding{}, errTriageStorage
		}
		if at.Before(orderWithdrawalDeadline(order.placed, order.Collection)) {
			return workOrder{}, workFunding{}, errProposalConflict
		}
	}
	funding, err := readInitialWorkFunding(ctx, tx, order, client)
	if err != nil {
		return workOrder{}, workFunding{}, err
	}
	order.MonthlyFrom = order.MonthlyFrom.UTC()
	return order.workOrder, funding, nil
}

func readInitialWorkFunding(ctx context.Context, tx pgx.Tx, order fundingOrder, client string) (workFunding, error) {
	if order.Collection != "internal" {
		return readSettledOrderFunding(ctx, tx, order)
	}
	// The order's foreign key binds this workspace to the migration-owned grant.
	// The request lock also serializes this read with withdrawal.
	var workspace string
	err := tx.QueryRow(ctx, `SELECT internal_funding_workspace FROM portal_orders o
 WHERE id=$1 AND internal_funding_workspace=$2
 AND (NOT o.company_test_checkout OR EXISTS (
   SELECT 1 FROM portal_company_stripe_checkouts c WHERE c.order_id=o.id AND c.state='paid'
     AND c.purpose=CASE WHEN o.one_time_minor>0 THEN 'one-time' ELSE 'monthly' END))
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)`, order.ID, client).Scan(&workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return workFunding{}, errProposalConflict
	}
	if err != nil {
		return workFunding{}, errTriageStorage
	}
	return workFunding{InternalWorkspace: workspace}, nil
}

type fundingOrder struct {
	workOrder
	placed      time.Time
	earlyStart  *time.Time
	appointment appointmentOrderSelection
}

// readFundingOrder binds the order to the exact acceptance under the caller's
// request lock. Its timestamps are facts for the caller's service policy.
func readFundingOrder(ctx context.Context, tx pgx.Tx, id, client, acceptance string) (fundingOrder, error) {
	var o fundingOrder
	err := tx.QueryRow(ctx, `SELECT id,collection,one_time_minor,monthly_minor,monthly_from,placed_at,early_start_at,
 coalesce(appointment_reservation_id::text,''),coalesce(appointment_revision,0)
 FROM portal_orders WHERE request_id=$1 AND client_id=$2 AND acceptance_id=$3`, id, client, acceptance).
		Scan(&o.ID, &o.Collection, &o.OneTimeMinor, &o.MonthlyMinor, &o.MonthlyFrom, &o.placed, &o.earlyStart,
			&o.appointment.Reservation, &o.appointment.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return fundingOrder{}, errProposalConflict
	}
	if err != nil {
		return fundingOrder{}, errTriageStorage
	}
	return o, nil
}

// readSettledOrderFunding reads the first charge of the order just bound by
// readFundingOrder in this transaction. It grants no permission to start work.
func readSettledOrderFunding(ctx context.Context, tx pgx.Tx, o fundingOrder) (workFunding, error) {
	if o.Collection != "invoice" && o.Collection != "card" {
		return workFunding{}, errProposalConflict
	}
	f := workFunding{Period: "acceptance"}
	want := o.OneTimeMinor
	if want == 0 {
		f.Period = monthPeriod(o.MonthlyFrom)
	}
	// Lock the charge first and read it in a new statement: a settlement change
	// or a reversal (applyReversal locks the charge for update) committed while
	// this waited is then seen, and none can commit until this decision does.
	// A monthly-only card order might start at a later anchor. Select the first
	// recorded charge before checking reversals so renewals cannot replace it.
	monthlyCard := o.Collection == "card" && want == 0
	err := tx.QueryRow(ctx, `SELECT period FROM portal_order_charges
 WHERE order_id=$1 AND (period=$2 OR ($3 AND period<>'acceptance' AND period COLLATE "C" > $2))
 ORDER BY period COLLATE "C" LIMIT 1 FOR SHARE`, o.ID, f.Period, monthlyCard).Scan(&f.Period)
	if errors.Is(err, pgx.ErrNoRows) {
		return workFunding{}, errProposalConflict
	}
	if err != nil {
		return workFunding{}, errTriageStorage
	}
	if want == 0 {
		// Ended add-ons are excluded at the month actually charged.
		addons, err := readOrderAddons(ctx, tx, o.ID)
		if err != nil {
			return workFunding{}, err
		}
		want = periodMonthly(o.MonthlyMinor, addons, f.Period)
	}
	var settled *time.Time
	err = tx.QueryRow(ctx, `SELECT c.gross_minor,c.net_minor,c.vat_minor,coalesce(c.provider_ref,''),c.settled_at FROM portal_order_charges c
 WHERE c.order_id=$1 AND c.period=$2 AND c.state='settled' AND NOT EXISTS (SELECT 1 FROM portal_charge_reversals r WHERE r.order_id=c.order_id AND r.period=c.period)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=c.order_id)`, o.ID, f.Period).Scan(&f.GrossMinor, &f.NetMinor, &f.VATMinor, &f.Reference, &settled)
	if errors.Is(err, pgx.ErrNoRows) {
		return workFunding{}, errProposalConflict
	}
	if err != nil {
		return workFunding{}, errTriageStorage
	}
	if settled == nil || f.GrossMinor != want || f.NetMinor+f.VATMinor != f.GrossMinor || f.Reference == "" {
		return workFunding{}, errProposalConflict
	}
	f.Settled = settled.UTC()
	return f, nil
}

// collectWorkEvidence reads only under the caller's request lock. The current
// viewer and original approving actor can be different authorized operators.
func collectWorkEvidence(ctx context.Context, tx pgx.Tx, id, client string, actor, viewer workMember) (workEvidence, []byte, string, error) {
	review, acceptance, err := currentProposalAcceptance(ctx, tx, id, client)
	if err != nil {
		return workEvidence{}, nil, "", err
	}
	return collectAcceptedWorkEvidence(ctx, tx, id, client, actor, viewer, review, acceptance)
}

func collectAcceptedWorkEvidence(ctx context.Context, tx pgx.Tx, id, client string, actor, viewer workMember, review proposalReview, acceptance string) (workEvidence, []byte, string, error) {
	acceptor := workMember{Client: client, Role: "client"}
	if err := tx.QueryRow(ctx, `SELECT client_issuer,client_subject,COALESCE(client_incarnation::text,'') FROM portal_proposal_acceptances WHERE id=$1 AND request_id=$2 AND client_id=$3`, acceptance, id, client).Scan(&acceptor.Issuer, &acceptor.Subject, &acceptor.Incarnation); err != nil {
		return workEvidence{}, nil, "", errTriageStorage
	}
	members, matches, err := lockWorkMembers(ctx, tx, []workMember{acceptor, actor, viewer})
	if err != nil {
		return workEvidence{}, nil, "", err
	}
	if !matches[2] {
		return workEvidence{}, nil, "", ErrDenied
	}
	if !matches[0] || !matches[1] {
		return workEvidence{}, nil, "", errProposalConflict
	}
	format := 2
	if review.Proposal.ContentFormat == 2 {
		if review.Proposal.Service.Kind != proposalServiceSoftware || acceptor.Incarnation == "" {
			return workEvidence{}, nil, "", errProposalConflict
		}
		format = 3
	}
	order, funding, err := readWorkFunding(ctx, tx, id, client, acceptance)
	if err != nil {
		return workEvidence{}, nil, "", err
	}
	review.Proposal.Prepared = review.Proposal.Prepared.UTC()
	evidence := workEvidence{Format: format, Request: id, Client: client, Acceptance: acceptance, Event: review.Event, Hash: review.Hash, Proposal: review.Proposal, Order: order, Funding: funding, Acceptor: members[0], Actor: members[1]}
	data, err := json.Marshal(evidence)
	if errors.Is(err, errProposalConflict) {
		return workEvidence{}, nil, "", errProposalConflict
	}
	if err != nil || len(data) == 0 || len(data) > 2097152 {
		return workEvidence{}, nil, "", errTriageStorage
	}
	digest := sha256.Sum256(data)
	return evidence, data, hex.EncodeToString(digest[:]), nil
}
