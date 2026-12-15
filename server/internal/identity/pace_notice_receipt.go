package identity

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// A recorded mail submission alone cannot start the withdrawal window. The
// member who accepted the change explicitly acknowledges the original notice.
func (s *Foundation) acknowledgePaceNotice(ctx context.Context, p Principal, request, order, change string) error {
	tx, client, err := s.beginClientProposalWrite(ctx, p, request)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	o, err := readOrderTx(ctx, tx, request, client)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(o.PaceChanges, func(entry orderPaceChange) bool { return entry.ID == change })
	if o.ID != order || index < 0 || o.CompanyTestCheckout {
		return pgx.ErrNoRows
	}
	entry := o.PaceChanges[index]
	if !entry.NoticeRequired || entry.Issuer != p.issuer || entry.Subject != p.subject {
		return pgx.ErrNoRows
	}
	if entry.NoticeReceived != nil {
		return s.commitClientProposal(ctx, p, tx, time.Time{})
	}
	current := o.latestPaceChange()
	if !entry.ConfirmationSent || current == nil || current.ID != change || o.End != nil || o.Withdrawn != nil {
		return errProposalConflict
	}
	now := s.orderBillingNow(o)
	if now.Before(entry.Accepted) || !now.Before(entry.withdrawalDeadline(o.Collection)) {
		return errProposalConflict
	}
	deadline := withdrawalDeadline(now)
	renewal := o.paceRenewalAfter(now, deadline)
	if entry.EffectiveMonth.After(renewal) {
		renewal = entry.EffectiveMonth
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_pace_notice_receipts
 (change_id,acknowledged_at,withdrawal_ends_at,effective_month) VALUES($1,$2,$3,$4)`,
		change, now, deadline, renewal); err != nil {
		return errTriageStorage
	}
	return s.commitClientProposal(ctx, p, tx, time.Time{})
}

func (b *browser) acknowledgePaceReceipt(w http.ResponseWriter, r *http.Request) {
	order, confirmed := confirmedPaceOrder(r)
	change := r.PathValue("change")
	if !confirmed || !opaqueRequestID.MatchString(change) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	ctx := r.Context()
	err := b.foundation.acknowledgePaceNotice(ctx, b.principal(ctx), r.PathValue("id"), order, change)
	b.paceMutationResult(w, r, "", err)
}
