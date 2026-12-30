package identity

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// wholeDKK is an amount owed in whole DKK; the order's own amounts bound it
// further (SettlementLimitDKK).
var wholeDKK = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})$`)

// parseOperatorOrderForm admits exactly an operator's order form: the order
// and, for a withdrawal settlement, the amount owed in whole DKK. A completion
// can carry the operator's final decision.
func parseOperatorOrderForm(r *http.Request, amount bool) (string, int64, bool) {
	if err := r.ParseForm(); err != nil {
		return "", 0, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return "", 0, false
		}
		switch name {
		case "csrf_token", "lang", "order":
		case "final_decision":
			if amount || values[0] != "yes" {
				return "", 0, false
			}
		case "owed_dkk":
			if !amount {
				return "", 0, false
			}
		default:
			return "", 0, false
		}
	}
	order := r.PostForm.Get("order")
	if !amount {
		return order, 0, opaqueRequestID.MatchString(order)
	}
	owed := r.PostForm.Get("owed_dkk")
	dkk, err := strconv.ParseInt(owed, 10, 64)
	if !wholeDKK.MatchString(owed) || err != nil {
		return "", 0, false
	}
	return order, dkk * 100, opaqueRequestID.MatchString(order)
}

// completeOrder records that early-started work is completely finished.
func (b *browser) completeOrder(w http.ResponseWriter, r *http.Request) {
	order, _, valid := parseOperatorOrderForm(r, false)
	if !valid {
		b.render(w, r, 400, "error", "", "")
		return
	}
	b.proposalMutationResult(w, r, b.foundation.completeOrderWork(r.Context(), b.principal(r.Context()), r.PathValue("id"), order, r.PostForm.Get("final_decision") == "yes"), "error")
}

// settleWithdrawal records the amount owed for work done before a withdrawal.
func (b *browser) settleWithdrawal(w http.ResponseWriter, r *http.Request) {
	order, owed, valid := parseOperatorOrderForm(r, true)
	if !valid {
		b.render(w, r, 400, "error", "", "")
		return
	}
	b.proposalMutationResult(w, r, b.foundation.recordWithdrawalSettlement(r.Context(), b.principal(r.Context()), r.PathValue("id"), order, owed), "error")
}

const recordOrderCompletion = `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) VALUES($1,$2,$3) ON CONFLICT(order_id) DO NOTHING`

func (o projectOrder) acceptsDelivery(finalDecision bool) bool {
	return o.completableAt(time.Now()) && (finalDecision || o.Completed != nil || !o.NeedsFinalDecision())
}

// completeOrderWork records once that the agreed work is completely finished,
// which ends the right of withdrawal of a client who asked for an early start
// and lets the client order Pace. A client who has not approved the delivery is
// not overruled by accident: the operator then confirms a final decision.
func (s *Foundation) completeOrderWork(ctx context.Context, p Principal, id, orderID string, finalDecision bool) error {
	return s.recordOperatorOrderFact(ctx, p, id, orderID, func(ctx context.Context, tx pgx.Tx, o projectOrder, commit func() error) error {
		return s.finishOrderWork(ctx, tx, o, p.issuer, p.subject, finalDecision, commit)
	})
}

// finishOrderWork is the single completion path. Each caller supplies its
// own final authorization and commit. Billing runs only after it succeeds.
func (s *Foundation) finishOrderWork(ctx context.Context, tx pgx.Tx, o projectOrder, issuer, subject string, finalDecision bool, commit func() error) error {
	if !o.acceptsDelivery(finalDecision) {
		return errProposalConflict
	}
	if _, err := tx.Exec(ctx, recordOrderCompletion, o.ID, issuer, subject); err != nil {
		return errTriageStorage
	}
	if err := commit(); err != nil {
		return err
	}
	s.startCompletedPace(ctx, o.ID)
	return nil
}

// recordWithdrawalSettlement records once what the client owes for the work
// done before withdrawing from an early-started order: an amount in proportion
// to the whole agreement, at most its first one-time and monthly amounts or
// what the client has been charged and not refunded (section 25). The same amount again is a retry and another a conflict.
// Without an early start the client owes nothing, so nothing is recorded.
func (s *Foundation) recordWithdrawalSettlement(ctx context.Context, p Principal, id, orderID string, owed int64) error {
	return s.recordOperatorOrderFact(ctx, p, id, orderID, func(ctx context.Context, tx pgx.Tx, o projectOrder, commit func() error) error {
		if o.Collection == "internal" || o.Withdrawn == nil || o.EarlyStart == nil || owed > o.settlementLimitMinor() || (o.Owed != nil && *o.Owed != owed) {
			return errProposalConflict
		}
		if _, err := tx.Exec(ctx, `INSERT INTO portal_withdrawal_settlements(order_id,operator_issuer,operator_subject,owed_minor)
 VALUES($1,$2,$3,$4) ON CONFLICT(order_id) DO NOTHING`, o.ID, p.issuer, p.subject, owed); err != nil {
			return errTriageStorage
		}
		return commit()
	})
}

// Hold the request lock for the decision and the final operator check.
func (s *Foundation) recordOperatorOrderFact(ctx context.Context, p Principal, id, orderID string, record func(context.Context, pgx.Tx, projectOrder, func() error) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, o, err := s.orderWrite(ctx, p, id, orderID, s.beginOperatorWrite, false)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	ready := s.orderReady
	if o.Collection == "internal" {
		ready = s.internalOrderingReady
	}
	return record(ctx, tx, o, func() error { return commitProposalWrite(ctx, p, tx, ready) })
}

// completableAt reports whether the work can be marked finished: at once after an
// early start, otherwise only when the work could begin at all.
func (o projectOrder) completableAt(at time.Time) bool {
	return o.Withdrawn == nil && (o.EarlyStart != nil || !o.withdrawableAt(at))
}

func (o projectOrder) Completable() bool { return o.completableAt(time.Now()) }

// NeedsFinalDecision reports that the client has not approved the delivery. The
// company's own orders have no client to ask.
func (o projectOrder) NeedsFinalDecision() bool { return o.Collection != "internal" && !o.Approved }

// SettlementLimitDKK is the most a withdrawal's amount owed may be, in DKK.
func (o projectOrder) SettlementLimitDKK() int64 { return o.settlementLimitMinor() / 100 }

func (o projectOrder) settlementLimitMinor() int64 {
	var charged int64
	for _, charge := range o.Charges {
		if charge.Reversal == "" {
			charged += charge.GrossMinor
		}
	}
	return max(o.OneTimeMinor+o.MonthlyMinor, charged)
}
