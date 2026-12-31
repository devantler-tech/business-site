package identity

// cspell:words ændringsønsker gået opsagt opsigelsen eventuelle findes stoppet Kortabonnementet beholde hurtigst muligt ydelser ydelserne månedlige beløb derefter tilvalget kortabonnement afsluttet trukket beholder leveret gælder

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// endingMail is what a customer is told when something they pay for monthly ends.
// last is the last month they pay for, and addon is nil when all of it ends.
type endingMail struct {
	order    projectOrder
	addon    *orderAddon
	last     time.Time
	byClient bool // the customer ended it, not the operator
}

func (m endingMail) kind() string {
	if m.addon != nil {
		return "addon-end:" + m.addon.ID
	}
	if m.byClient && m.order.End != nil {
		return "earlier-billing-end"
	}
	return "billing-end"
}

// lastPayment says what is known about the last month: that it is paid or will be,
// that nothing is charged, or neither. A card is charged only once the customer has
// set up the monthly payment, and a renewal can fail.
func (m endingMail) lastPayment(now time.Time) string {
	o := m.order
	if o.MonthlyFrom.After(m.last) {
		return "none"
	}
	if o.Collection != "card" {
		return "paid"
	}
	charged, paid := false, false
	for _, c := range o.Charges {
		charged = charged || c.Period != "acceptance"
		paid = paid || c.Period == m.last.Format("2006-01") && c.State == "settled" && c.Reversal == ""
	}
	future := m.last.After(o.renewalMonth(now))
	switch {
	case paid || o.Subscribed && future:
		return "paid"
	case !o.Subscribed && !charged && !future:
		return "none"
	}
	return "unknown"
}

func endingSubject(lang string, addon bool) string {
	switch {
	case addon && lang == "da":
		return "Dit månedlige tilvalg stopper"
	case addon:
		return "Your monthly add-on is ending"
	case lang == "da":
		return "Dine månedlige ydelser stopper"
	default:
		return "Your monthly services are ending"
	}
}

func (m endingMail) text(lang string, now time.Time) (subject, body string) {
	o, danish := m.order, lang == "da"
	gross, items := o.monthlyPricing(m.last.AddDate(0, 1, 0).Format("2006-01"))
	month, what, vat := m.last.Format("January 2006"), "hosting", " "+o.VAT.AmountVAT(lang)
	if len(items) > 0 {
		what = "hosting and the monthly add-ons"
	}
	if danish {
		month = danishMonths[m.last.Month()-1] + " " + m.last.Format("2006")
		if len(items) > 0 {
			what = "hosting og de månedlige tilvalg"
		}
	}
	amount := gross / 100
	if m.addon != nil {
		what, amount = m.addon.Title(lang), m.addon.TotalDKK()
	}

	subject = endingSubject(lang, m.addon != nil)
	body = fmt.Sprintf("We have recorded the end of %s on order %s.", what, o.ID)
	if m.byClient {
		body = fmt.Sprintf("You have ended %s on order %s.", what, o.ID)
	}
	if danish {
		body = fmt.Sprintf("Vi har registreret opsigelsen af %s på ordre %s.", what, o.ID)
		if m.byClient {
			body = fmt.Sprintf("Du har opsagt %s på ordre %s.", what, o.ID)
		}
	}
	payment := m.lastPayment(now)
	switch {
	case o.Collection == "internal" && danish:
		body += fmt.Sprintf("\n\nDen sidste måned er %s. Du betaler 0 DKK.", month)
	case o.Collection == "internal":
		body += fmt.Sprintf("\n\nThe last month is %s. You pay 0 DKK.", month)
	case payment == "none" && danish:
		body += "\n\nDet stopper før den første månedlige betaling, så du skal ikke betale noget for det."
	case payment == "none":
		body += "\n\nIt ends before the first monthly payment, so you pay nothing for it."
	case payment == "unknown" && danish:
		body += fmt.Sprintf("\n\nDet stopper efter %s. Derefter bliver der ikke trukket flere månedlige beløb for det.", month)
	case payment == "unknown":
		body += fmt.Sprintf("\n\nIt ends after %s. No more monthly amounts are charged for it after that.", month)
	case danish:
		body += fmt.Sprintf("\n\nDen sidste måned, du betaler for, er %s. Derefter betaler du ikke længere %s%s om måneden for det.", month, dkk(lang, amount), vat)
	default:
		body += fmt.Sprintf("\n\nThe last month you pay for is %s. After that, you no longer pay %s%s a month for it.", month, dkk(lang, amount), vat)
	}
	switch {
	case m.addon == nil:
		body += "\n\n" + featureEndNotice(lang)
	case m.addon != nil && o.Collection == "internal" && danish:
		body += "\n\nHosting og eventuelle øvrige tilvalg fortsætter."
	case m.addon != nil && o.Collection == "internal":
		body += "\n\nHosting and any other add-ons continue."
	case m.addon != nil && danish:
		body += fmt.Sprintf("\n\nHosting og eventuelle øvrige tilvalg fortsætter for %s%s om måneden.", dkk(lang, gross/100-amount), vat)
	case m.addon != nil:
		body += fmt.Sprintf("\n\nHosting and any other add-ons continue at %s%s a month.", dkk(lang, gross/100-amount), vat)
	}
	if danish {
		body += "\n\nDu beholder det arbejde, du har betalt for. Fakturaer og betalinger, der allerede findes, gælder fortsat."
		if m.addon == nil {
			body += "\n\nNår din hosting ophører, har du mindst 30 dage til at skrive til os og få dit indhold, dine data og din kode udleveret gratis."
			if o.Collection != "internal" {
				body += "\n\nMå vi spørge om én ting? Hvad kunne vi have gjort bedre? Skriv gerne en linje til adressen herunder. Du behøver ikke svare."
			}
		}
	} else {
		body += "\n\nYou keep the work you have paid for. Existing invoices and payments still apply."
		if m.addon == nil {
			body += "\n\nWhen hosting ends, you have at least 30 days to write to us for a free copy of your content, data and code."
			if o.Collection != "internal" {
				body += "\n\nMay we ask one thing? What could we have done better? Please write a line to the address below. You don't have to answer."
			}
		}
	}
	return subject, body
}

func featureEndNotice(lang string) string {
	if lang == "da" {
		return "Når hostingen ophører, annullerer vi de ændringsønsker til projektet, som vi ikke er gået i gang med."
	}
	return "When hosting ends, we cancel feature requests for this project that we have not started."
}

// stripeEndText is for a subscription that Stripe ended, for example after failed
// payments. It names no paid month, because the last one may be unpaid.
func stripeEndText(order, lang string) (subject, body string) {
	if lang == "da" {
		return "Din månedlige kortbetaling er stoppet", fmt.Sprintf("Kortabonnementet på ordre %s er afsluttet. Der bliver ikke trukket flere månedlige beløb på dit kort.\n\nVil du beholde hosting og eventuelle månedlige tilvalg, eller er det en fejl, så skriv til os hurtigst muligt.", order) + "\n\n" + featureEndNotice(lang)
	}
	return "Your monthly card payment has stopped", fmt.Sprintf("The card subscription on order %s has ended. No more monthly amounts will be charged to your card.\n\nIf you want to keep hosting and any monthly add-ons, or if this is a mistake, please write to us as soon as you can.", order) + "\n\n" + featureEndNotice(lang)
}

// orderLanguage is the language the customer ordered in.
func orderLanguage(ctx context.Context, tx pgx.Tx, order string) (string, error) {
	lang := "en"
	err := tx.QueryRow(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM portal_mail_outbox WHERE order_id=$1
 AND kind='order-confirmation' AND subject LIKE 'Ordrebekræftelse%') THEN 'da' ELSE 'en' END`, order).Scan(&lang)
	if err != nil {
		return "", errTriageStorage
	}
	return lang, nil
}

// queueEndingMail queues the email in the transaction that records the end, once
// for each kind. Without any address the end still stands, as a withdrawal does.
func queueEndingMail(ctx context.Context, tx pgx.Tx, order, kind, lang, subject, body string) error {
	if _, err := tx.Exec(ctx, `WITH contact AS (SELECT c.email FROM portal_contacts c JOIN portal_orders o ON o.client_id=c.client_id WHERE o.id=$2 FOR SHARE OF c),
 recipients AS (SELECT email AS recipient,0 AS priority FROM contact WHERE email<>''
  UNION ALL SELECT recipient,1 FROM portal_mail_outbox WHERE order_id=$2 AND kind='order-confirmation')
 INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body)
 SELECT $1,$2,$3,recipient,$4,$5 FROM recipients ORDER BY priority LIMIT 1 ON CONFLICT(order_id,kind) DO NOTHING`,
		secret(), order, kind, subject, signedEndingMail(lang, body)); err != nil {
		return errTriageStorage
	}
	return nil
}

func signedEndingMail(lang, body string) string {
	signOff := "Kind regards"
	if lang == "da" {
		signOff = "Venlig hilsen"
	}
	return body + "\n\n" + mailContact(lang) + "\n\n" + signOff + "\nDevantler Tech · CVR 46830385 · ned@devantler.tech\n"
}

// queue tells the customer in lang, or in the language of the order when lang is empty.
func (m endingMail) queue(ctx context.Context, tx pgx.Tx, lang string) error {
	if lang == "" {
		var err error
		if lang, err = orderLanguage(ctx, tx, m.order.ID); err != nil {
			return err
		}
	}
	subject, body := m.text(lang, time.Now())
	return queueEndingMail(ctx, tx, m.order.ID, m.kind(), lang, subject, body)
}
