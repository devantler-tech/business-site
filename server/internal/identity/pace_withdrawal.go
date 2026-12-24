package identity

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// withdrawOrderPace records a withdrawal from one Pace agreement and queues its
// receipt, which states what was withdrawn, by whom and when (section 20 a).
func (s *Foundation) withdrawOrderPace(ctx context.Context, p Principal, request, order, change, name, lang string) error {
	tx, client, o, err := s.beginPaceOrderWrite(ctx, p, request, order)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if o.Collection != "invoice" && o.Collection != "card" {
		return pgx.ErrNoRows
	}
	index := slices.IndexFunc(o.PaceChanges, func(entry orderPaceChange) bool { return entry.ID == change })
	if index < 0 {
		return pgx.ErrNoRows
	}
	entry := o.PaceChanges[index]
	if entry.Ending() {
		return errProposalConflict
	}
	if entry.Withdrawn != nil {
		return s.commitOrder(ctx, p, tx, s.acceptanceReady)
	}
	now := s.orderBillingNow(o)
	deadline := entry.withdrawalDeadline(o.Collection)
	if !now.Before(deadline) || entry.EarlyStart == nil && !entry.pendingAt(o, now) {
		return errProposalConflict
	}
	at := now.UTC().Format("2006-01-02 15:04")
	subject, signed := "Pace withdrawal receipt", "Name: "
	body := fmt.Sprintf("We received your withdrawal from %s on order %s on %s (UTC).", entry.Title(lang), order, at)
	after := "\n\nYour previous Pace agreement applies."
	if lang == "da" {
		subject, signed = "Kvittering for fortrydelse af Pace", "Navn: "
		body = fmt.Sprintf("Vi har modtaget din fortrydelse af %s på ordre %s den %s (UTC).", entry.Title(lang), order, at)
		after = "\n\nDin tidligere Pace-aftale gælder."
	}
	if name != "" {
		body += "\n" + signed + name
	}
	body += after
	if entry.startedBy(o, now) {
		if lang == "da" {
			body += " Du betaler for det arbejde i Pace, der er udført, inden du fortrød. Resten af det, du har betalt for Pace, får du tilbage uden unødig forsinkelse og senest 14 dage efter med samme betalingsmiddel."
		} else {
			body += " You pay for the Pace work done before you withdrew. You get back the rest of what you paid for Pace without undue delay and within 14 days, by the same payment method."
		}
	}
	result, err := tx.Exec(ctx, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 SELECT $1,id,$3,$4,$5,coalesce((SELECT nullif(email,'') FROM portal_contacts WHERE client_id=$6 FOR SHARE),recipient),$7,$8
 FROM portal_pace_agreements WHERE id=$2 AND order_id=$9`,
		secret(), change, now, p.issuer, p.subject, client, subject, body, order)
	if err != nil || result.RowsAffected() != 1 {
		return errTriageStorage
	}
	// Stripe can have the change even when its confirmation was lost, so the
	// card worker always checks and undoes it there.
	renew := o.nextPaceRenewal(now)
	if o.Collection == "card" && (entry.EarlyStart != nil || !entry.AwaitingCardUpdate) && o.billsIn(renew) {
		if _, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_reversions(change_id,renew_month) VALUES($1,$2)`, change, renew); err != nil {
			return errTriageStorage
		}
	}
	return s.commitClientProposalGuarded(ctx, p, tx, deadline, nil)
}

// beginPaceOrderWrite locks the client's request and loads the matching order.
// The caller owns the transaction only after this function succeeds.
func (s *Foundation) beginPaceOrderWrite(ctx context.Context, p Principal, request, order string) (pgx.Tx, string, projectOrder, error) {
	tx, client, err := s.beginClientProposalWrite(ctx, p, request)
	if err != nil {
		return nil, "", projectOrder{}, err
	}
	o, err := readOrderTx(ctx, tx, request, client)
	if err == nil && (o.ID != order || o.CompanyTestCheckout) {
		err = pgx.ErrNoRows
	}
	if err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, "", projectOrder{}, err
	}
	return tx, client, o, nil
}

func (b *browser) withdrawPaceChange(w http.ResponseWriter, r *http.Request) {
	order, confirmed := confirmedPaceOrder(r, "change", "name")
	change, name := r.PostForm.Get("change"), r.PostForm.Get("name")
	if !confirmed || r.PostForm.Has("name") && !contactText(name, 120, true) || !opaqueRequestID.MatchString(change) {
		b.render(w, r, 400, "error", "", "")
		return
	}
	ctx := r.Context()
	err := b.foundation.withdrawOrderPace(ctx, b.principal(ctx), r.PathValue("id"), order, change, strings.TrimSpace(name), language(r))
	b.paceMutationResult(w, r, "", err)
}
