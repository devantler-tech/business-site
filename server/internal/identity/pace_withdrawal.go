package identity

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

func (s *Foundation) withdrawOrderPace(ctx context.Context, p Principal, request, order, change, lang string) error {
	tx, client, err := s.beginClientProposalWrite(ctx, p, request)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	o, err := readOrderTx(ctx, tx, request, client)
	if err != nil {
		return err
	}
	if o.ID != order || (o.Collection != "invoice" && o.Collection != "card") || o.CompanyTestCheckout {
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
	deadline := withdrawalDeadline(entry.Accepted)
	if !now.Before(deadline) || !entry.EffectiveMonth.After(o.renewalMonth(now)) {
		return errProposalConflict
	}
	subject, body := "Pace withdrawal receipt", "We received your withdrawal from the Pace change. Your previous Pace agreement applies."
	if lang == "da" {
		subject, body = "Kvittering for fortrydelse af Pace", "Vi har modtaget din fortrydelse af Pace-ændringen. Din tidligere Pace-aftale gælder."
	}
	result, err := tx.Exec(ctx, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 SELECT $1,id,$3,$4,$5,coalesce((SELECT nullif(email,'') FROM portal_contacts WHERE client_id=$6 FOR SHARE),recipient),$7,$8
 FROM portal_pace_changes WHERE id=$2 AND order_id=$9`,
		secret(), change, now, p.issuer, p.subject, client, subject, body, order)
	if err != nil || result.RowsAffected() != 1 {
		return errTriageStorage
	}
	return s.commitClientProposalGuarded(ctx, p, tx, deadline, nil)
}

func (b *browser) withdrawPaceChange(w http.ResponseWriter, r *http.Request) {
	if !onlyFields(r, "order", "change", "confirmation") || r.PostForm.Get("confirmation") != "yes" {
		b.render(w, r, 400, "error", "", "")
		return
	}
	order, change := r.PostForm.Get("order"), r.PostForm.Get("change")
	if !opaqueRequestID.MatchString(order) || !opaqueRequestID.MatchString(change) {
		b.render(w, r, 400, "error", "", "")
		return
	}
	ctx, request, lang := r.Context(), r.PathValue("id"), language(r)
	err := b.foundation.withdrawOrderPace(ctx, b.principal(ctx), request, order, change, lang)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		b.clientOrderResult(w, r, err)
	default:
		http.Redirect(w, r, "/portal/requests/"+request+"?lang="+lang+"#pace-review", http.StatusSeeOther)
	}
}
