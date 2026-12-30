package identity

// cspell:words Startdatoen fristen modtagelsen mailen regner

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Only agreements made before early starts wait for the withdrawal period.
func paceReceiptNote(lang string, earlyStart bool) string {
	if lang == "da" {
		when := "Startdatoen er den samme med eller uden bekræftelse."
		if !earlyStart {
			when = "Pace begynder først, når fristen er udløbet."
		}
		return "Kun den, der bestilte Pace, kan bekræfte modtagelsen af e-mailen i portalen. Portalen regner fortrydelsesfristen på 14 dage fra bekræftelsen. " + when
	}
	when := "The start date stays the same with or without confirmation."
	if !earlyStart {
		when = "Pace starts only after the withdrawal period ends."
	}
	return "Only the person who ordered Pace can confirm receipt of the email in the portal. The portal counts the 14-day withdrawal period from that confirmation. " + when
}

// A recorded mail submission alone cannot start the withdrawal window. The
// member who accepted the change explicitly acknowledges the original notice.
func (s *Foundation) acknowledgePaceNotice(ctx context.Context, p Principal, request, order, change string) error {
	tx, _, o, err := s.beginPaceOrderWrite(ctx, p, request, order)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	index := slices.IndexFunc(o.PaceChanges, func(entry orderPaceChange) bool { return entry.ID == change })
	if index < 0 {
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
	superseded := current == nil || current.ID != change && entry.EarlyStart == nil
	if !entry.ConfirmationSent || entry.Withdrawn != nil || superseded || o.End != nil || o.Withdrawn != nil {
		return errProposalConflict
	}
	now := s.orderBillingNow(o)
	if now.Before(entry.Accepted) || !now.Before(entry.withdrawalDeadline(o.Collection)) {
		return errProposalConflict
	}
	deadline := withdrawalDeadline(now)
	renewal := o.paceRenewalAfter(now, deadline)
	if entry.EarlyStart != nil || entry.EffectiveMonth.After(renewal) {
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
