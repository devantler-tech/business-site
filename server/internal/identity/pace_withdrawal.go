package identity

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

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
	subject, body := paceWithdrawalMail(entry.Title(lang), order, name, now, entry.startedBy(o, now), o.paceNoteWithout(index, now, lang), lang)
	result, err := tx.Exec(ctx, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 SELECT $1,id,$3,$4,$5,coalesce((SELECT nullif(email,'') FROM portal_contacts WHERE client_id=$6 FOR SHARE),recipient),$7,$8
 FROM portal_pace_agreements WHERE id=$2 AND order_id=$9`,
		secret(), change, now, p.issuer, p.subject, client, subject, body, order)
	if err != nil || result.RowsAffected() != 1 {
		return errTriageStorage
	}
	// Stripe can have the change even when its confirmation was lost, so the
	// card worker always checks and undoes it there.
	renew := o.nextEditableRenewal(now)
	if o.Collection == "card" && (entry.EarlyStart != nil || !entry.AwaitingCardUpdate) && o.billsIn(renew) {
		if _, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_reversions(change_id,renew_month) VALUES($1,$2)`, change, renew); err != nil {
			return errTriageStorage
		}
	}
	// The last check reads the same clock as the first one.
	return s.commitClientProposalGuarded(ctx, p, tx, time.Time{}, func() error {
		if !s.orderBillingNow(o).Before(deadline) {
			return ErrDenied
		}
		return nil
	})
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

// paceWithout is the Pace that billing uses once the change at index is withdrawn,
// and whether the order still bills. A newer change or an end counts as well.
// starts is set when that Pace is still to come, or could be mistaken for the
// withdrawn one. planned is what already is to happen to that Pace later.
func (o projectOrder) paceWithout(index int, now time.Time) (pace string, starts *orderPaceChange, planned []orderPaceChange, bills bool) {
	withdrawn := o.PaceChanges[index]
	month := o.renewalMonth(now)
	if own := withdrawn.billingMonth(); own.After(month) && o.billsIn(own) {
		month = own
	}
	if !o.billsIn(month) {
		return "", nil, nil, false
	}
	o.PaceChanges = slices.Clone(o.PaceChanges)
	o.PaceChanges[index].Withdrawn = &now
	if _, pace = o.withoutPace(month); pace != "" {
		if pace == withdrawn.Addon {
			starts = o.paceChangeAt(month)
		}
		return pace, starts, o.plannedPace(pace, month), true
	}
	for i := range o.PaceChanges {
		coming := &o.PaceChanges[i]
		if later := coming.billingMonth(); later.After(month) && o.billsIn(later) && o.paceChangeAt(later) == coming && !coming.Ending() {
			return coming.Addon, coming, o.plannedPace(coming.Addon, later), true
		}
	}
	return "", nil, nil, true
}

// plannedPace lists, by month, what changes the Pace that applies in month:
// another Pace, its end, or the end of all monthly billing.
func (o projectOrder) plannedPace(pace string, month time.Time) []orderPaceChange {
	var changes, planned []orderPaceChange
	for i := range o.PaceChanges {
		coming := &o.PaceChanges[i]
		if later := coming.billingMonth(); later.After(month) && o.billsIn(later) && o.paceChangeAt(later) == coming {
			changes = append(changes, *coming)
		}
	}
	slices.SortFunc(changes, func(a, b orderPaceChange) int { return a.billingMonth().Compare(b.billingMonth()) })
	if o.End != nil {
		changes = append(changes, orderPaceChange{Addon: endPaceID, EffectiveMonth: o.End.LastMonth.AddDate(0, 1, 0)})
	}
	for _, change := range changes {
		if change.Addon != pace {
			planned = append(planned, change)
		}
		pace = change.Addon
	}
	return planned
}

// plannedPaceNote says when a planned change starts or ends Pace.
func plannedPaceNote(planned []orderPaceChange, lang string) string {
	var note strings.Builder
	for _, change := range planned {
		month := change.StartsLabel(lang)
		switch {
		case change.Ending() && lang == "da":
			note.WriteString(" Pace ophører fra " + month + ".")
		case change.Ending():
			note.WriteString(" Pace ends from " + month + ".")
		case lang == "da":
			note.WriteString(" " + change.Title(lang) + " starter i " + month + ".")
		default:
			note.WriteString(" " + change.Title(lang) + " starts in " + month + ".")
		}
	}
	return note.String()
}

// paceNoteWithout tells the customer what they have after the withdrawal, and
// what is already planned for it.
func (o projectOrder) paceNoteWithout(index int, now time.Time, lang string) string {
	pace, starts, planned, bills := o.paceWithout(index, now)
	title, from := (orderAddon{ID: pace}).Title(lang), ""
	if lang == "da" {
		if starts != nil {
			from = " fra " + starts.StartsLabel(lang)
		}
		switch {
		case pace != "":
			return "Din aftale om " + title + " gælder" + from + "." + plannedPaceNote(planned, lang)
		case bills:
			return "Du har ikke længere en Pace-aftale. Din aftale om hosting og eventuelle øvrige tilvalg ændres ikke."
		}
		return "Du har ikke længere en Pace-aftale."
	}
	if starts != nil {
		from = " from " + starts.StartsLabel(lang)
	}
	switch {
	case pace != "":
		return "Your " + title + " agreement applies" + from + "." + plannedPaceNote(planned, lang)
	case bills:
		return "You no longer have a Pace agreement. Your agreement for hosting and any other add-ons does not change."
	}
	return "You no longer have a Pace agreement."
}

// paceWithdrawalMail is the receipt for a withdrawal from a Pace change. note
// says which Pace agreement the customer has now.
func paceWithdrawalMail(title, order, name string, now time.Time, started bool, note, lang string) (subject, body string) {
	subject, signed := "Pace withdrawal receipt", "Name: "
	at := danishTime(now, lang)
	body = fmt.Sprintf("We received your withdrawal from %s on order %s on %s.", title, order, at)
	if lang == "da" {
		subject, signed = "Kvittering for fortrydelse af Pace", "Navn: "
		body = fmt.Sprintf("Vi har modtaget din fortrydelse af %s på ordre %s den %s.", title, order, at)
	}
	if name != "" {
		body += "\n" + signed + name
	}
	body += "\n\n" + note
	if started {
		if lang == "da" {
			body += " Du betaler for det arbejde i Pace, der er udført, inden du fortrød. Resten af det, du har betalt for " + title + ", får du tilbage uden unødig forsinkelse og senest 14 dage efter med samme betalingsmiddel."
		} else {
			body += " You pay for the Pace work done before you withdrew. You get back the rest of what you paid for " + title + " without undue delay and within 14 days, by the same payment method."
		}
	}
	return subject, body + "\n\n" + mailContact(lang)
}
