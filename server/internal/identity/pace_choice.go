package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// splitPaceChoice takes the Pace a customer chose at checkout out of the
// order's add-ons. It starts and costs nothing until the project is complete,
// so the order's own monthly price never includes it.
func splitPaceChoice(addons []orderAddon) ([]orderAddon, *orderAddon) {
	index := slices.IndexFunc(addons, isPaceAddon)
	if index < 0 {
		return addons, nil
	}
	choice := addons[index]
	return slices.Delete(slices.Clone(addons), index, index+1), &choice
}

func recordPaceChoice(ctx context.Context, tx pgx.Tx, order string, choice orderAddon, mc mailContext, placed time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO portal_order_pace_choices(order_id,addon_id,addon_minor,early_start_at,lang,portal,terms_sha256)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, order, choice.ID, choice.UnitMinor, placed, mc.Lang, mc.Portal, mc.TermsHash); err != nil {
		return errTriageStorage
	}
	return nil
}

// readPaceChoice returns the Pace the customer chose at checkout, if any.
func readPaceChoice(ctx context.Context, tx pgx.Tx, order string) (*orderAddon, error) {
	choice := orderAddon{Kind: "monthly", Quantity: 1}
	err := tx.QueryRow(ctx, `SELECT addon_id,addon_minor FROM portal_order_pace_choices WHERE order_id=$1`, order).Scan(&choice.ID, &choice.UnitMinor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &choice, nil
}

// PendingPace is the Pace chosen at checkout that has not started its agreement.
func (o projectOrder) PendingPace() *orderAddon {
	if len(o.PaceChanges) > 0 || o.End != nil || o.Withdrawn != nil {
		return nil
	}
	return o.PaceChoice
}

// OrderedAddons are the add-ons the order form carried, for a retry.
func (o projectOrder) OrderedAddons() []orderAddon {
	if o.PaceChoice == nil {
		return o.Addons
	}
	return append(slices.Clone(o.Addons), *o.PaceChoice)
}

// duePaceChoices are the choices whose project is complete. Any later Pace
// agreement, also one the customer ended or withdrew from, replaces the choice.
const duePaceChoices = `SELECT o.id,o.request_id,o.client_id FROM portal_order_pace_choices c JOIN portal_orders o ON o.id=c.order_id
 WHERE o.collection=$1 AND NOT o.company_test_checkout AND ($2::text='' OR o.id=$2)
 AND EXISTS (SELECT 1 FROM portal_order_completions x WHERE x.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_pace_agreements p WHERE p.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 ORDER BY o.id`

type paceChoiceRef struct{ Order, Request, Workspace string }

// syncPaceChoices starts the agreement of every completed project's chosen
// Pace. One that cannot start yet is tried again on the next run.
func (s *Foundation) syncPaceChoices(ctx context.Context, collection, order string) error {
	ready := s.invoiceBillingReady
	if collection == "card" {
		ready = s.cardPaceReady
	}
	if !ready(ctx) {
		return nil
	}
	rows, err := s.pool.Query(ctx, duePaceChoices, collection, order)
	if err != nil {
		return errTriageStorage
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[paceChoiceRef])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, entry := range due {
		call, cancel := context.WithTimeout(ctx, 40*time.Second)
		result = errors.Join(result, s.startPaceChoice(call, entry, collection, ready))
		cancel()
	}
	return result
}

// startCompletedPace starts the chosen Pace at once when the operator completes
// the project. The billing workers retry, so a failure never undoes completion.
func (s *Foundation) startCompletedPace(ctx context.Context, order string) {
	if err := errors.Join(s.syncPaceChoices(ctx, "invoice", order), s.syncPaceChoices(ctx, "card", order)); err != nil {
		log.Print("portal: the Pace ordered with a completed project is awaiting its start")
	}
}

func (s *Foundation) startPaceChoice(ctx context.Context, ref paceChoiceRef, collection string, ready func(context.Context) bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := lockProposalRequest(ctx, tx, ref.Request); err != nil {
		return err
	}
	var due paceChoiceRef
	err = tx.QueryRow(ctx, duePaceChoices, collection, ref.Order).Scan(&due.Order, &due.Request, &due.Workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	o, err := readOrderTx(ctx, tx, due.Request, due.Workspace)
	if err != nil {
		return err
	}
	now := s.orderBillingNow(o)
	// Stripe can add Pace only to a subscription that has begun to renew.
	if o.PendingPace() == nil || o.Collection == "card" && !o.Subscribed || !o.paceChangeableAt(now) {
		return nil
	}
	var issuer, subject, lang, portal, terms, recipient string
	if err := tx.QueryRow(ctx, `SELECT o.client_issuer,o.client_subject,c.lang,c.portal,c.terms_sha256,
 coalesce((SELECT nullif(k.email,'') FROM portal_contacts k WHERE k.client_id=o.client_id FOR SHARE),'')
 FROM portal_order_pace_choices c JOIN portal_orders o ON o.id=c.order_id WHERE c.order_id=$1`, o.ID).
		Scan(&issuer, &subject, &lang, &portal, &terms, &recipient); err != nil {
		return errTriageStorage
	}
	offer, found := findAddon(o.PaceChoice.ID)
	if !found || recipient == "" {
		return errOrderConfirmation
	}
	// The customer keeps the price shown at checkout.
	offer.Price = o.PaceChoice.UnitMinor / 100
	month := o.paceStart(now)
	base, _ := o.withoutPace(month)
	quote := paceChangeReview{Selected: &addonChoice{addonOffer: offer, Selected: true, Quantity: 1},
		EffectiveMonth: month, NewMinor: base + o.PaceChoice.UnitMinor, TermsHash: terms}
	mailSubject, body := paceStartMail(quote, lang, portal, due.Request)
	if utf8.RuneCountInString(body) > orderConfirmationMaxRunes {
		return errOrderConfirmation
	}
	change := secret()
	review := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("pace-choice-v1\x00%s\x00%s\x00%d\x00%s", o.ID, offer.ID, o.PaceChoice.UnitMinor, terms))))
	if _, err := tx.Exec(ctx, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required,early_start_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,true,$7)`,
		change, o.ID, offer.ID, o.PaceChoice.UnitMinor, quote.NewMinor, month, now, issuer, subject, lang, review, terms, recipient, mailSubject, body); err != nil {
		return errTriageStorage
	}
	if collection == "card" {
		if err := s.recordCardPaceIntent(ctx, tx, o.ID, change, quote, now); err != nil {
			return err
		}
	}
	if !ready(ctx) {
		return nil
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

// cspell:words begyndt bestilte færdigt betaler derfor
func paceStartMail(quote paceChangeReview, lang, portal, request string) (string, string) {
	project := strings.TrimRight(portal, "/") + "/requests/" + request + "?lang=" + lang + "#pace-review"
	if lang == "da" {
		return "Dit projekt er færdigt, og Pace begynder", fmt.Sprintf(
			"Dit projekt er markeret som færdigt. Derfor begynder %s, som du bestilte sammen med projektet, den 1. %s. Du betaler ikke for Pace før da.\n\n"+
				"Pace koster %s om måneden inkl. moms. Med hosting og eventuelle øvrige tilvalg er den samlede månedspris %s inkl. moms.\n\n"+
				"Da du bestilte, bad du om, at Pace begynder den dato, selv om fortrydelsesfristen ikke er udløbet. Du kan fortryde i portalen. Fortryder du, efter at Pace er begyndt, betaler du for det arbejde, der er udført inden da, og får resten af betalingen for Pace tilbage. Bekræft i portalen, at du har modtaget denne e-mail.\n\n%s\n%s\n\nBetingelserne i din ordrebekræftelse gælder.\n\n%s",
			quote.Selected.Title(lang), quote.StartsLabel(lang), dkk(lang, quote.Selected.Price), dkk(lang, quote.NewDKK()), paceChangeTerm(lang, true), project, mailContact(lang))
	}
	return "Your project is complete and Pace is starting", fmt.Sprintf(
		"Your project is marked complete. The %s you ordered with it therefore starts on 1 %s. You pay nothing for Pace before then.\n\n"+
			"Pace costs %s a month including VAT. With hosting and any other add-ons, the monthly total is %s including VAT.\n\n"+
			"When you ordered, you asked for Pace to start on that date even if the withdrawal period has not ended. You can withdraw in the portal. If you withdraw after Pace has started, you pay for the work done before then and get back the rest of what you paid for Pace. Confirm in the portal that you received this email.\n\n%s\n%s\n\nThe terms in your order confirmation apply.\n\n%s",
		quote.Selected.Title(lang), quote.StartsLabel(lang), dkk(lang, quote.Selected.Price), dkk(lang, quote.NewDKK()), paceChangeTerm(lang, true), project, mailContact(lang))
}

// paceChoiceTerm states, beside the price of a Pace chosen at checkout, when it
// starts, how long it runs and how it ends.
func paceChoiceTerm(lang string, inMail, card bool) string {
	return paceChoiceStart(lang, card) + " " + paceChangeTerm(lang, inMail)
}

func paceChoiceStart(lang string, card bool) string {
	starts := "It starts, and is paid for, from the 1st of the month after the project is marked complete. Until then it costs nothing."
	if lang == "da" {
		starts = "Pace begynder og betales fra den 1. i måneden efter, at projektet er markeret som færdigt. Indtil da koster det ikke noget."
	}
	if card {
		if lang == "da" {
			return starts + " Betaler du med kort, begynder Pace en måned senere, hvis projektet bliver markeret som færdigt i den måned, du bestiller det, eller lige før den 1."
		}
		return starts + " If you pay by card, Pace starts one month later if the project is marked complete in the month you order it or just before the 1st."
	}
	return starts
}

func (p requestPageData) PaceChoiceStart() string {
	card := p.CardOption
	if p.Order != nil {
		card = p.Order.Collection == "card"
	}
	return paceChoiceStart(p.Lang, card)
}

// MonthlyWithPaceDKK is the monthly total once the chosen Pace runs.
func (m orderMail) MonthlyWithPaceDKK() int64 {
	if m.Pace == nil {
		return m.MonthlyDKK
	}
	return m.MonthlyDKK + m.Pace.TotalDKK()
}

// IncludedAddons are the chosen add-ons the order's totals include, and
// CheckoutPace the chosen Pace, which waits for the completed project.
func (p requestPageData) IncludedAddons() []orderAddon {
	if p.InternalOption {
		return p.PricedAddons
	}
	addons, _ := splitPaceChoice(p.PricedAddons)
	return addons
}

func (p requestPageData) CheckoutPace() *orderAddon {
	if p.InternalOption {
		return nil
	}
	_, pace := splitPaceChoice(p.OrderAddons)
	return pace
}
