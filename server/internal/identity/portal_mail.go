package identity

// cspell:words dertil ordrenummeret ordresiden bestillingen fristen normalt regnes skriftlige aftalegrundlag betingelser betalingsvejledningen fakturaen fortsætte ordren penge testmiljø trin Telefon begyndt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// Mailer sends one email; *mail.Sender is the production one.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

type mailer struct{ Mailer }

func (s *Foundation) sender() *mailer { return s.mail.Load() }

// mailLock makes one replica send each pass; others skip the tick.
const mailLock = 1869820521

// Order confirmations can contain two complete terms copies and a processing
// agreement. Each source document is limited to 64 KiB before the order details.
// This limit also applies to the immutable confirmation read back from the outbox.
const orderConfirmationMaxRunes = 256 * 1024

// Order details have a separate bound. The accepted terms, including any
// processing agreement and project schedule, are already bounded at admission.
const orderConfirmationDetailsMaxRunes = 32000

// EnableMail supplies the site's transactional mail sender.
func (s *Foundation) EnableMail(m Mailer) error {
	if m == nil {
		return errors.New("mail is not configured")
	}
	s.mail.Store(&mailer{m})
	return nil
}

// mailContext is what an email needs from the request that causes it.
type mailContext struct {
	Lang, Portal, TermsHash string
	VAT                     string // the VAT treatment the customer was shown, from saleVAT.Key
	TermsAccepted           bool   // the customer accepted the terms TermsHash names
	PaceEarlyStart          bool   // the customer asked for Pace to start inside its withdrawal period
	Registration            bool   // the portal registers one of our own applications, so there is no checkout to test
}

// orderMail is the data of an order confirmation or withdrawal receipt.
type orderMail struct {
	CardPaymentMethods                                                   string
	OrderID, Scope, Deliverables, OneTimeTerms, MonthlyTerms, Collection string
	Request                                                              string // the request the order belongs to; the link opens it
	OneTimeDKK, MonthlyDKK                                               int64
	MonthlyStart, WithdrawUntil, WorkStartsFrom                          string
	MonthlyBillingNotice                                                 string
	VATNote                                                              string // explains a reverse charge order's prices
	VATSuffix                                                            string // follows each amount: " inkl. moms", or nothing when VATNote says it
	MonthlyAmountTerm, AddonMonthlyTerm, Phone                           string
	Placed, Withdrawn, WithdrawalName                                    string
	FeatureEndNotice                                                     string
	EarlyStart, CompanyTestCheckout                                      bool
	BaseOneTimeDKK, BaseMonthlyDKK                                       int64
	Addons                                                               []orderAddon
	Pace                                                                 *orderAddon // starts after completion, outside the totals
	Launch                                                               *launchPlace
	OneTimeDiscount                                                      *priceDiscount // the agreed discount in the one-time price
	MonthlyDiscount                                                      *priceDiscount // the agreed discount in the monthly price
	Portal, Terms                                                        string
	MaterialsOffered                                                     bool
	Acceptance, ProposalHash, TermsText, TermsHash                       string
	ProposalVersion, ProducerFormat                                      int
	DeliveryWindow, UpdateCoverage                                       string
	AppointmentStart, AppointmentEnd, AppointmentTerms                   string
}

var mailTemplates = template.Must(template.New("mail").Funcs(template.FuncMap{"paceChoiceTerm": paceChoiceTerm, "dkk": dkk}).Parse(`
{{define "order-confirmation-da"}}Din ordre er bekræftet

Ordre: {{.OrderID}}
Afgivet: {{.Placed}}

Betaling og næste trin
----------------------
Betaling: {{if .CompanyTestCheckout}}Stripe i testmiljø. Der trækkes ingen penge.
{{else if eq .Collection "internal"}}0 DKK at betale.
{{else if eq .Collection "card"}}{{.CardPaymentMethods}}
{{else}}faktura. Betalingsvejledningen følger med fakturaen.
{{end}}{{if or .CompanyTestCheckout (eq .Collection "card")}}Åbn ordren i portalen for at fortsætte med betalingen.
{{end}}{{with .Portal}}Se ordren her:
{{.}}
{{end}}{{if ne .Collection "internal"}}
{{if .MaterialsOffered}}Gem logo, tekst og billeder på ordresiden. Du kan også sende dem til ned@devantler.tech med ordrenummeret.
{{else}}Har projektet brug for logo, tekst eller billeder fra dig, så send det til ned@devantler.tech, og skriv ordrenummeret. Skriv også dertil, hvis du har spørgsmål.
{{end -}}
{{end}}

Priser
------
{{with .VATNote}}{{.}}

{{end}}{{if or .BaseOneTimeDKK .OneTimeDiscount}}Engangspris: {{dkk "da" .BaseOneTimeDKK}}{{.VATSuffix}}{{with .OneTimeDiscount}} (normalpris {{dkk "da" .ListDKK}}, rabat −{{dkk "da" .DiscountDKK}}{{with $.Launch}}, introduktionsrabat {{.Percent}} % −{{dkk "da" .DiscountDKK}}{{end}}){{else}}{{with .Launch}} (normalpris {{dkk "da" .ListDKK}}, introduktionsrabat {{.Percent}} % −{{dkk "da" .DiscountDKK}}){{end}}{{end}}{{with .OneTimeTerms}} ({{.}}){{end}}
{{end}}{{if .BaseMonthlyDKK}}Månedspris: {{dkk "da" .BaseMonthlyDKK}}{{.VATSuffix}}{{with .MonthlyDiscount}} (normalpris {{dkk "da" .ListDKK}}, rabat −{{dkk "da" .DiscountDKK}}){{end}}{{if eq .Collection "card"}} forud den 1. i hver måned, tidligst fra {{.MonthlyStart}}{{else if ne .Collection "internal"}} forud den 1. i hver måned fra {{.MonthlyStart}}{{end}}{{with .MonthlyTerms}} ({{.}}){{end}}
{{with .MonthlyAmountTerm}}  {{.}}
{{end}}{{end}}{{range .Addons}}Tilvalg: {{.Title "da"}}: {{dkk "da" .TotalDKK}}{{if .Monthly}} om måneden{{else}} engang{{end}}{{$.VATSuffix}}
{{if .Monthly}}{{with $.AddonMonthlyTerm}}  {{.}}
{{end}}{{end}}{{end}}{{if .Addons}}I alt: {{dkk "da" .OneTimeDKK}} engang og {{dkk "da" .MonthlyDKK}} om måneden{{.VATSuffix}}
{{end}}{{with .Pace}}{{.Title "da"}}: {{dkk "da" .TotalDKK}} om måneden{{$.VATSuffix}}, ud over beløbene ovenfor
  {{paceChoiceTerm "da" true (eq $.Collection "card")}}
  Samlet månedspris, når Pace er begyndt: {{dkk "da" $.MonthlyWithPaceDKK}}{{$.VATSuffix}}
  Du bad om, at Pace begynder den dato, selv om fortrydelsesfristen ikke er udløbet. Du er klar over, at du betaler for det udførte arbejde, hvis du fortryder, og at fortrydelsesretten ophører, når ydelsen er helt udført.
{{end}}{{with .MonthlyBillingNotice}}
{{.}}
{{end}}
Det har du bestilt
------------------
{{if eq .ProducerFormat 2}}Ydelse: Softwareudvikling

{{else if eq .ProducerFormat 3}}Ydelse: Rådgivning
Ønsket start: {{.AppointmentStart}}
Ønsket slut: {{.AppointmentEnd}}
Vilkår for aftalen: {{.AppointmentTerms}}

{{end}}Omfang:
{{.Scope}}

Leverancer:
{{.Deliverables}}{{with .DeliveryWindow}}

Leveringsfrist: {{.}}{{end}}{{with .UpdateCoverage}}

{{.}}{{end}}

Opstart og fortrydelse
----------------------

{{if .EarlyStart}}{{if eq .Collection "internal"}}Arbejdet kan begynde efter godkendelse.{{else}}Du bad om, at arbejdet begynder inden fortrydelsesfristens udløb. Du er klar over, at du betaler for det udførte arbejde, hvis du fortryder, og at du mister fortrydelsesretten, når arbejdet er helt udført.{{end}}{{else if .WorkStartsFrom}}Arbejdet begynder tidligst {{.WorkStartsFrom}}, når fortrydelsesfristen er udløbet.{{else}}Arbejdet begynder, når fortrydelsesfristen er udløbet.{{end}}

{{if .WithdrawUntil}}Du kan fortryde aftalen til og med {{.WithdrawUntil}}.{{else}}Du har normalt 14 dage til at fortryde. Hvis du først modtager de skriftlige oplysninger om fortrydelsesretten efter bestillingen, regnes fristen fra den dag, du modtager dem.{{end}} Åbn forespørgslen under "Dine projektforespørgsler", og vælg "Fortryd aftale". Du kan i stedet skrive til ned@devantler.tech.{{with .Terms}}

Betingelser og standardfortrydelsesformular: {{.}}{{end}}

Venlig hilsen
Devantler Tech · CVR 46830385 · ned@devantler.tech{{with .Phone}} · Telefon {{.}}{{end}}

Aftalegrundlag
--------------
Accept: {{.Acceptance}}
Tilbudsversion: {{.ProposalVersion}}
Tilbuddets SHA256: {{.ProposalHash}}
Betingelsernes SHA256: {{.TermsHash}}

Betingelser og standardfortrydelsesformular
-------------------------------------------
{{.TermsText}}
{{end}}
{{define "order-confirmation-en"}}Your order is confirmed

Order: {{.OrderID}}
Placed: {{.Placed}}

Payment and next steps
----------------------
Payment: {{if .CompanyTestCheckout}}Stripe Test mode. No money is charged.
{{else if eq .Collection "internal"}}0 DKK to pay.
{{else if eq .Collection "card"}}{{.CardPaymentMethods}}
{{else}}invoice. Payment instructions come with the invoice.
{{end}}{{if or .CompanyTestCheckout (eq .Collection "card")}}Open the order in the portal to continue to payment.
{{end}}{{with .Portal}}View your order here:
{{.}}
{{end}}{{if ne .Collection "internal"}}
{{if .MaterialsOffered}}Add your logo, text and photos on the order page. You can also send them to ned@devantler.tech with the order number.
{{else}}If your project needs a logo, text or images from you, send them to ned@devantler.tech with the order number. Write there too if you have questions.
{{end -}}
{{end}}

Prices
------
{{with .VATNote}}{{.}}

{{end}}{{if or .BaseOneTimeDKK .OneTimeDiscount}}One-time price: {{dkk "en" .BaseOneTimeDKK}}{{.VATSuffix}}{{with .OneTimeDiscount}} (list price {{dkk "en" .ListDKK}}, discount −{{dkk "en" .DiscountDKK}}{{with $.Launch}}, {{.Percent}}% introductory discount −{{dkk "en" .DiscountDKK}}{{end}}){{else}}{{with .Launch}} (list price {{dkk "en" .ListDKK}}, {{.Percent}}% introductory discount −{{dkk "en" .DiscountDKK}}){{end}}{{end}}{{with .OneTimeTerms}} ({{.}}){{end}}
{{end}}{{if .BaseMonthlyDKK}}Monthly price: {{dkk "en" .BaseMonthlyDKK}}{{.VATSuffix}}{{with .MonthlyDiscount}} (list price {{dkk "en" .ListDKK}}, discount −{{dkk "en" .DiscountDKK}}){{end}}{{if eq .Collection "card"}} in advance on the 1st of each month, starting no earlier than {{.MonthlyStart}}{{else if ne .Collection "internal"}} in advance on the 1st of each month from {{.MonthlyStart}}{{end}}{{with .MonthlyTerms}} ({{.}}){{end}}
{{with .MonthlyAmountTerm}}  {{.}}
{{end}}{{end}}{{range .Addons}}Add-on: {{.Title "en"}}: {{dkk "en" .TotalDKK}}{{if .Monthly}} a month{{else}} once{{end}}{{$.VATSuffix}}
{{if .Monthly}}{{with $.AddonMonthlyTerm}}  {{.}}
{{end}}{{end}}{{end}}{{if .Addons}}Total: {{dkk "en" .OneTimeDKK}} once and {{dkk "en" .MonthlyDKK}} a month{{.VATSuffix}}
{{end}}{{with .Pace}}{{.Title "en"}}: {{dkk "en" .TotalDKK}} a month{{$.VATSuffix}}, on top of the amounts above
  {{paceChoiceTerm "en" true (eq $.Collection "card")}}
  Monthly total once Pace has started: {{dkk "en" $.MonthlyWithPaceDKK}}{{$.VATSuffix}}
  You asked for Pace to start on that date even if the withdrawal period has not ended. You understand that you pay for the work done if you withdraw, and that the right to withdraw ends once the service is fully performed.
{{end}}{{with .MonthlyBillingNotice}}
{{.}}
{{end}}
What you ordered
----------------
{{if eq .ProducerFormat 2}}Service: Software development

{{else if eq .ProducerFormat 3}}Service: Consultancy
Requested start: {{.AppointmentStart}}
Requested end: {{.AppointmentEnd}}
Appointment terms: {{.AppointmentTerms}}

{{end}}Scope:
{{.Scope}}

Deliverables:
{{.Deliverables}}{{with .DeliveryWindow}}

Delivery window: {{.}}{{end}}{{with .UpdateCoverage}}

{{.}}{{end}}

Start and withdrawal
--------------------

{{if .EarlyStart}}{{if eq .Collection "internal"}}Work can begin after approval.{{else}}You asked for work to begin before the withdrawal period ends. You understand that if you withdraw, you pay for the work done until then, and that you lose the right of withdrawal once the work is completely finished.{{end}}{{else if .WorkStartsFrom}}Work begins on {{.WorkStartsFrom}} at the earliest, after the withdrawal period.{{else}}Work begins after the withdrawal period ends.{{end}}

{{if .WithdrawUntil}}You can withdraw from the agreement until {{.WithdrawUntil}} inclusive.{{else}}You normally have 14 days to withdraw. If you receive the written withdrawal information after ordering, the period runs from the day you receive it.{{end}} Open the request for this order under "Your project requests" and select "Withdraw from contract". You can also write to ned@devantler.tech.{{with .Terms}}

Agreement terms and model withdrawal form: {{.}}{{end}}

Kind regards
Devantler Tech · CVR 46830385 · ned@devantler.tech{{with .Phone}} · Phone {{.}}{{end}}

Agreement record
----------------
Acceptance: {{.Acceptance}}
Proposal version: {{.ProposalVersion}}
Proposal SHA256: {{.ProposalHash}}
Agreement terms SHA256: {{.TermsHash}}

Agreement terms and model withdrawal form
-----------------------------------------
{{.TermsText}}
{{end}}
{{define "withdrawal-receipt-da"}}Vi har modtaget din fortrydelse af ordre {{.OrderID}} den {{.Withdrawn}}.
{{if .WithdrawalName}}Navn: {{.WithdrawalName}}
{{end}}{{with .FeatureEndNotice}}
{{.}}
{{end}}
{{if eq .Collection "internal"}}Aftalen er ophørt. 0 DKK at betale.{{else}}Aftalen er ophørt, og der kommer ingen nye betalinger. {{if .EarlyStart}}Du betaler for det arbejde, der er udført, indtil du fortrød, og du får resten af det, du har betalt, tilbage uden unødig forsinkelse og senest 14 dage efter med samme betalingsmiddel.{{else}}Du får det, du har betalt, tilbage uden unødig forsinkelse og senest 14 dage efter med samme betalingsmiddel.{{end}}{{end}}

Venlig hilsen
Devantler Tech · CVR 46830385 · ned@devantler.tech
{{end}}
{{define "withdrawal-receipt-en"}}We have received your withdrawal from order {{.OrderID}} on {{.Withdrawn}}.
{{if .WithdrawalName}}Name: {{.WithdrawalName}}
{{end}}{{with .FeatureEndNotice}}
{{.}}
{{end}}
{{if eq .Collection "internal"}}The agreement has ended. 0 DKK to pay.{{else}}The agreement has ended and nothing more is charged. {{if .EarlyStart}}You pay for the work done until you withdrew, and you get back the rest of what you have paid without undue delay and within 14 days, by the same payment method.{{else}}You get back what you have paid without undue delay and within 14 days, by the same payment method.{{end}}{{end}}

Kind regards
Devantler Tech · CVR 46830385 · ned@devantler.tech
{{end}}`))

var mailSubjects = map[string]string{
	"order-confirmation-da": "Ordrebekræftelse fra Devantler Tech",
	"order-confirmation-en": "Order confirmation from Devantler Tech",
	"withdrawal-receipt-da": "Kvittering for din fortrydelse",
	"withdrawal-receipt-en": "Receipt for your withdrawal",
}

// Both confirmation templates end with the complete accepted terms and a newline.
func orderConfirmationBodyFits(body, terms string) bool {
	if terms == "" || utf8.RuneCountInString(body) > orderConfirmationMaxRunes {
		return false
	}
	content, finalNewline := strings.CutSuffix(body, "\n")
	details, exactTerms := strings.CutSuffix(content, terms)
	return finalNewline && exactTerms && utf8.RuneCountInString(details)+1 <= orderConfirmationDetailsMaxRunes
}

// queueOrderMail renders one email and queues it in tx for the client's
// contact address, once per order and kind. A new order without a contact or
// complete confirmation fails atomically. Withdrawal itself is never refused
// merely because a contact address or sender is unavailable.
func (s *Foundation) queueOrderMail(ctx context.Context, tx pgx.Tx, client, kind string, mc mailContext, data orderMail) error {
	lang := "en"
	if mc.Lang == "da" {
		lang = "da"
	}
	if strings.HasPrefix(mc.Portal, "https://") {
		data.Portal = mc.Portal + "/sign-in?lang=" + lang + "&request=" + data.Request
	}
	if kind == "order-confirmation" && data.Collection != "internal" && data.Portal != "" && s.websiteMaterialsReady(ctx) {
		offered, err := websiteMaterialsOffered(ctx, tx, data.Request, client)
		if err != nil {
			return err
		}
		data.MaterialsOffered = offered
	}
	if strings.HasPrefix(s.site, "https://") {
		data.Terms = s.site + map[string]string{"da": "/da/terms/", "en": "/terms/"}[lang]
	}
	var body strings.Builder
	if err := mailTemplates.ExecuteTemplate(&body, kind+"-"+lang, data); err != nil {
		return err
	}
	var format, acceptance, version, proposalHash, termsHash, bodyHash any
	if kind == "order-confirmation" {
		if s.sender() == nil || !orderConfirmationBodyFits(body.String(), data.TermsText) {
			return errOrderConfirmation
		}
		termsDigest := sha256.Sum256([]byte(data.TermsText))
		if data.ProducerFormat < 1 || data.ProducerFormat > 3 || data.TermsHash != hex.EncodeToString(termsDigest[:]) {
			return errOrderConfirmation
		}
		if data.ProducerFormat == 3 && (data.AppointmentStart == "" || data.AppointmentEnd == "" || data.AppointmentTerms == "") {
			return errOrderConfirmation
		}
		digest := sha256.Sum256([]byte(body.String()))
		format, acceptance, version = data.ProducerFormat, data.Acceptance, data.ProposalVersion
		proposalHash, termsHash, bodyHash = data.ProposalHash, data.TermsHash, hex.EncodeToString(digest[:])
	}
	// A withdrawal can outlive the editable contact profile. Prefer the current
	// contact, falling back to the order's original confirmation recipient.
	result, err := tx.Exec(ctx, `WITH contact AS (SELECT email FROM portal_contacts WHERE client_id=$6 FOR SHARE), recipients AS (SELECT email AS recipient,0 AS priority FROM contact UNION ALL SELECT recipient,1 FROM portal_mail_outbox WHERE $3='withdrawal-receipt' AND order_id=$2 AND kind='order-confirmation') INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body,producer_format,acceptance_id,proposal_version,proposal_sha256,terms_sha256,body_sha256) SELECT $1,$2,$3,recipient,$4,$5,$7,$8,$9,$10,$11,$12 FROM recipients ORDER BY priority LIMIT 1 ON CONFLICT(order_id,kind) DO NOTHING`,
		secret(), data.OrderID, kind, mailSubjects[kind+"-"+lang], body.String(), client, format, acceptance, version, proposalHash, termsHash, bodyHash)
	if err != nil {
		return errTriageStorage
	}
	if kind == "order-confirmation" && result.RowsAffected() != 1 {
		return errOrderConfirmation
	}
	return nil
}

// finishingMailer completes an email that is on its way when the portal stops, for
// example for a new release. Cutting it off would leave open whether the
// customer got it. The attempt keeps its deadline, and the portal waits for it.
type finishingMailer struct{ Mailer }

func (m finishingMailer) Send(ctx context.Context, message mail.Message) error {
	if err := ctx.Err(); err != nil {
		return err // Stopped before the email was handed over, so nothing was sent.
	}
	attempt := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		attempt, cancel = context.WithDeadline(attempt, deadline)
		defer cancel()
	}
	return m.Mailer.Send(attempt, message)
}

// SendQueuedMail processes workspace invitations, order email, hosting notices, card invoices, offer emails, project emails, emails about code to collect, operator emails, account requests and former account expiry.
// Workspace invitations reserve each attempt and hold unconfirmed submissions.
// Order email schedules its own retry after a failed submission.
// The portal identity gate controls all dispatchers. Expiry uses the per-account lock.
func (s *Foundation) SendQueuedMail(ctx context.Context) error {
	configured := s.sender()
	if configured == nil {
		return errors.New("mail is not configured")
	}
	if !s.ready(ctx) {
		return nil
	}
	m := finishingMailer{configured}
	queuedErr := s.withRunLock(ctx, mailLock, func(conn *pgx.Conn) error {
		return errors.Join(s.sendWorkspaceInvitationNotices(ctx, conn, m), s.sendOrderMail(ctx, conn, m),
			s.sendHostingNoticeReceipts(ctx, conn, m), s.sendHostingNoticeOutcomes(ctx, conn, m), s.sendHostingStatements(ctx, conn, m),
			s.sendInvoiceMail(ctx, conn, m), s.sendOfferMail(ctx, conn, m), s.sendProgressMail(ctx, conn, m), s.sendWorkNotices(ctx, conn, m),
			s.sendQuestionNotices(ctx, conn, m), s.sendSuggestionNotices(ctx, conn, m), s.sendAutomaticNotices(ctx, conn, m),
			s.sendCodeMail(ctx, conn, m), s.sendOperatorMail(ctx, conn, m), s.sendSignUpMail(ctx, conn, m))
	})
	// Expiry holds the identity lock across commits on its own connection.
	return errors.Join(queuedErr, s.processAccountExpiries(ctx, m, time.Now()))
}

func (s *Foundation) sendOrderMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	rows, err := conn.Query(ctx, `SELECT queued.id,queued.recipient,queued.subject,queued.body,queued.change_id,queued.kind FROM (
 SELECT o.id::text,o.recipient,o.subject,o.body,o.queued_at,'' AS change_id,'order' AS kind
 FROM portal_mail_outbox o WHERE NOT EXISTS (SELECT 1 FROM portal_mail_deliveries d WHERE d.outbox_id=o.id)
 UNION ALL
 SELECT p.id::text,p.recipient,p.mail_subject,p.mail_body,p.accepted_at,p.id::text,'confirmation'
 FROM portal_pace_agreements p WHERE NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=p.id AND d.kind='confirmation')
 UNION ALL
 SELECT w.id::text,w.recipient,w.mail_subject,w.mail_body,w.withdrawn_at,w.change_id,'withdrawal'
 FROM portal_pace_withdrawals w WHERE NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=w.change_id AND d.kind='withdrawal')
 ) queued
 LEFT JOIN portal_order_mail_retries r ON r.message_key=queued.kind || ':' || queued.id
 WHERE r.retry_at IS NULL OR r.retry_at<=statement_timestamp()
 ORDER BY coalesce(r.retry_at,queued.queued_at),queued.kind,queued.id LIMIT 20`)
	if err != nil {
		return errTriageStorage
	}
	type queuedMail struct {
		message        mail.Message
		changeID, kind string
	}
	queued, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (queuedMail, error) {
		var item queuedMail
		msg := &item.message
		err := row.Scan(&msg.ID, &msg.To, &msg.Subject, &msg.Body, &item.changeID, &item.kind)
		return item, err
	})
	if err != nil {
		return errTriageStorage
	}
	var sendErr error
	for _, item := range queued {
		if ctx.Err() != nil || !s.ready(ctx) {
			return sendErr
		}
		if err = m.Send(ctx, item.message); err != nil {
			if err = scheduleOrderMailRetry(ctx, conn, item.message.ID, item.kind); err != nil {
				return errTriageStorage
			}
			sendErr = errOrderMailRetry
			continue
		}
		if err = recordOrderMailDelivery(ctx, conn, item.message.ID, item.changeID, item.kind); err != nil {
			return errTriageStorage
		}
	}
	return sendErr
}

var errOrderMailRetry = errors.New("mail: an order email submission will be retried")

func scheduleOrderMailRetry(ctx context.Context, conn *pgx.Conn, id, kind string) error {
	return recordMailOutcome(ctx, conn, `INSERT INTO portal_order_mail_retries AS existing
 (outbox_id,pace_change_id,pace_withdrawal_id,retry_at) VALUES (
 CASE WHEN $2='order' THEN $1::text END,CASE WHEN $2='confirmation' THEN $1::text END,
 CASE WHEN $2='withdrawal' THEN $1::text END,clock_timestamp()+interval '1 minute')
 ON CONFLICT(message_key) DO UPDATE SET failed_attempts=least(existing.failed_attempts+1,4),
 retry_at=clock_timestamp()+CASE existing.failed_attempts
   WHEN 1 THEN interval '5 minutes'
   WHEN 2 THEN interval '15 minutes'
   ELSE interval '1 hour' END`, id, kind)
}

func recordOrderMailDelivery(ctx context.Context, conn *pgx.Conn, id, change, kind string) error {
	if change == "" {
		return recordMailOutcome(ctx, conn, `INSERT INTO portal_mail_deliveries(outbox_id) VALUES($1) ON CONFLICT DO NOTHING`, id)
	}
	return recordMailOutcome(ctx, conn, `INSERT INTO portal_pace_mail_deliveries(change_id,kind) VALUES($1,$2) ON CONFLICT DO NOTHING`, change, kind)
}

// RunMail sends queued email at once and then on every tick until ctx ends.
func (s *Foundation) RunMail(ctx context.Context, every time.Duration) {
	for {
		run, cancel := context.WithTimeout(ctx, 5*time.Minute)
		if err := s.SendQueuedMail(run); err != nil {
			log.Printf("portal: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// orderMailState is one queued email of an order, for the operator's page.
type orderMailState struct {
	Kind        string
	Delivered   *time.Time
	Retrying    bool
	Period      string // of a card invoice that is not yet sent, or the day of a Pace change
	Unconfirmed bool
}

// readOrderMail adds the order's queued emails to an order read in tx.
func readOrderMail(ctx context.Context, tx pgx.Tx, o *projectOrder) error {
	rows, err := tx.Query(ctx, `SELECT o.kind,d.delivered_at,r.outbox_id IS NOT NULL AND d.delivered_at IS NULL,'',false
 FROM portal_mail_outbox o LEFT JOIN portal_mail_deliveries d ON d.outbox_id=o.id
 LEFT JOIN portal_order_mail_retries r ON r.outbox_id=o.id WHERE o.order_id=$1
 UNION ALL SELECT 'invoice',NULL,failed_attempts>0,period,state='unconfirmed'
 FROM portal_invoice_mails WHERE order_id=$1 AND state IN ('queued','unconfirmed')
 UNION ALL SELECT 'pace-confirmation',d.delivered_at,r.pace_change_id IS NOT NULL AND d.delivered_at IS NULL,
 to_char(p.accepted_at AT TIME ZONE 'Europe/Copenhagen','YYYY-MM-DD'),false
 FROM portal_pace_agreements p LEFT JOIN portal_pace_mail_deliveries d ON d.change_id=p.id AND d.kind='confirmation'
 LEFT JOIN portal_order_mail_retries r ON r.pace_change_id=p.id WHERE p.order_id=$1
 UNION ALL SELECT 'pace-withdrawal',d.delivered_at,r.pace_withdrawal_id IS NOT NULL AND d.delivered_at IS NULL,
 to_char(w.withdrawn_at AT TIME ZONE 'Europe/Copenhagen','YYYY-MM-DD'),false
 FROM portal_pace_withdrawals w JOIN portal_pace_agreements p ON p.id=w.change_id
 LEFT JOIN portal_pace_mail_deliveries d ON d.change_id=w.change_id AND d.kind='withdrawal'
 LEFT JOIN portal_order_mail_retries r ON r.pace_withdrawal_id=w.id WHERE p.order_id=$1 ORDER BY 1,4`, o.ID)
	if err != nil {
		return errTriageStorage
	}
	if o.Mail, err = pgx.CollectRows(rows, pgx.RowToStructByPos[orderMailState]); err != nil {
		return errTriageStorage
	}
	return nil
}
