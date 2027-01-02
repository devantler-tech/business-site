package identity

// cspell:words fortrudt fradrag modtog tilbagebetaler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// invoiceMailBatch bounds one run, so other queued email is not kept waiting.
const invoiceMailBatch = 20

// invoiceFileAttempts is how often Stripe's file may fail before the email goes out without it.
// The customer's own browser can still open the invoice from the portal, unless Stripe gave no link.
const invoiceFileAttempts = 3

var (
	errInvoiceMailRetry = errors.New("mail: an invoice email will be retried")
	chargePeriod        = regexp.MustCompile(`^(acceptance|[0-9]{4}-(0[1-9]|1[0-2]))$`)
	danishMonths        = [...]string{"januar", "februar", "marts", "april", "maj", "juni", "juli", "august", "september", "oktober", "november", "december"}
)

// queueInvoiceMail queues the invoice of a newly paid card charge in the
// payment's own transaction.
func queueInvoiceMail(ctx context.Context, tx pgx.Tx, order, period string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO portal_invoice_mails(order_id,period) VALUES($1,$2) ON CONFLICT DO NOTHING`, order, period); err != nil {
		return errTriageStorage
	}
	return nil
}

type invoiceMail struct {
	Order, Period, Request, Reference string
	GrossMinor                        int64
	Danish                            bool
	Treatment                         string
	Withdrawn                         bool
	PDFFailedAttempts                 int
}

// sendInvoiceMail emails Stripe's invoice for each paid card charge, unless the
// customer has switched these emails off.
func (s *Foundation) sendInvoiceMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	portal := s.portal.Load()
	if portal == nil || !s.cardBillingReady(ctx) {
		return nil
	}
	if _, err := conn.Exec(ctx, `UPDATE portal_invoice_mails i SET state='declined',updated_at=clock_timestamp()
 FROM portal_orders o LEFT JOIN portal_contacts c ON c.client_id=o.client_id
 WHERE o.id=i.order_id AND i.state='queued' AND NOT coalesce(c.invoice_emails,false)`); err != nil {
		return errTriageStorage
	}
	rows, err := conn.Query(ctx, `SELECT i.order_id,i.period,o.request_id,c.provider_ref,c.gross_minor,
 EXISTS (SELECT 1 FROM portal_mail_outbox q WHERE q.order_id=o.id AND q.kind='order-confirmation' AND q.subject LIKE 'Ordrebekræftelse%'),o.vat_treatment,
 EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id),i.pdf_failed_attempts
 FROM portal_invoice_mails i JOIN portal_orders o ON o.id=i.order_id
 JOIN portal_order_charges c ON c.order_id=i.order_id AND c.period=i.period
 WHERE i.state='queued' AND i.retry_at<=statement_timestamp() AND c.provider_ref IS NOT NULL
 ORDER BY i.retry_at,i.order_id,i.period LIMIT $1`, invoiceMailBatch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[invoiceMail])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, item := range queued {
		if !s.cardBillingReady(ctx) {
			return result
		}
		err := s.sendInvoice(ctx, conn, m, *portal, item)
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		if errors.Is(err, errTriageStorage) {
			return err
		}
		if err != nil {
			result = err
		}
	}
	return result
}

// sendInvoice sends one invoice. The attempt is recorded before it is made, and
// only a definite failure returns it to the queue. An email without the file keeps
// the reason, which the operator's page shows.
func (s *Foundation) sendInvoice(ctx context.Context, conn *pgx.Conn, m Mailer, portal string, item invoiceMail) error {
	api := s.cardBilling().Stripe
	invoice, err := paidInvoice(ctx, api, item.Reference)
	if err != nil {
		return retryInvoiceMail(ctx, conn, item, "invoice retrieval", invoiceFault(err), false)
	}
	pdf, err := api.InvoicePDF(ctx, invoice)
	pdfDownloaded := err == nil
	missing := ""
	if err != nil {
		var file stripe.FileError
		pdfFailed := errors.As(err, &file) && file != "missing"
		if !pdfFailed || item.PDFFailedAttempts < invoiceFileAttempts {
			return retryInvoiceMail(ctx, conn, item, "invoice retrieval", invoiceFault(err), pdfFailed)
		}
		missing = invoicePublicFailure("invoice retrieval: " + invoiceFault(err))
	}
	var recipient string
	err = conn.QueryRow(ctx, `UPDATE portal_invoice_mails i SET state='unconfirmed',updated_at=clock_timestamp(),
 pdf_failed_attempts=CASE WHEN $3 THEN 0 ELSE i.pdf_failed_attempts END
 FROM portal_orders o JOIN portal_contacts c ON c.client_id=o.client_id
 WHERE o.id=i.order_id AND i.order_id=$1 AND i.period=$2 AND i.state='queued' AND c.invoice_emails
 RETURNING coalesce(nullif(c.invoice_email,''),c.email)`, item.Order, item.Period, pdfDownloaded).Scan(&recipient)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Switched off while the invoice was read.
	}
	if err != nil {
		return errTriageStorage
	}
	err = m.Send(ctx, invoiceMessage(item, invoice.Number, recipient, portal, pdf))
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		return retryInvoiceMail(ctx, conn, item, "mail transport", invoiceFault(err), false)
	}
	return updateInvoiceMail(ctx, conn, item, `state='sent',last_failure=$3`, missing)
}

// mailRetryDelay is the wait after a definite failure, from the attempts that failed before it.
const mailRetryDelay = `CASE failed_attempts WHEN 0 THEN interval '1 minute' WHEN 1 THEN interval '5 minutes'
 WHEN 2 THEN interval '15 minutes' ELSE interval '1 hour' END`

// invoiceFault classifies a provider error for invoicePublicFailure to check.
func invoiceFault(err error) string {
	var (
		file stripe.FileError
		call *stripe.Error
		send mail.Failure
	)
	switch {
	case errors.As(err, &file):
		return "file " + string(file)
	case errors.As(err, &call) && (call.Status == http.StatusUnauthorized || call.Status == http.StatusForbidden):
		return "call not allowed"
	case errors.As(err, &call):
		return "call refused"
	case errors.As(err, &send):
		return string(send)
	}
	return "unknown"
}

// invoicePublicFailure admits only the fixed invoice failure categories for storage and display.
func invoicePublicFailure(fault string) string {
	switch fault {
	case "invoice retrieval: call not allowed", "invoice retrieval: call refused",
		"invoice retrieval: file missing", "invoice retrieval: file moved", "invoice retrieval: file unreachable",
		"invoice retrieval: file redirect limit reached", "invoice retrieval: file redirect destination refused",
		"invoice retrieval: file refused", "invoice retrieval: file invalid", "invoice retrieval: unknown",
		"mail transport: invalid message", "mail transport: server unreachable",
		"mail transport: server refused the session", "mail transport: server refused the greeting",
		"mail transport: server offers no STARTTLS", "mail transport: TLS failed",
		"mail transport: authentication refused", "mail transport: sender refused", "mail transport: recipient refused",
		"mail transport: message refused", "mail transport: message not sent",
		"mail transport: workload credentials unavailable", "mail transport: service unreachable", "mail transport: unknown":
		return fault
	default:
		return ""
	}
}

func retryInvoiceMail(ctx context.Context, conn *pgx.Conn, item invoiceMail, stage, fault string, pdfFailed bool) error {
	fault = invoicePublicFailure(stage + ": " + fault)
	if err := updateInvoiceMail(ctx, conn, item, `state='queued',failed_attempts=least(failed_attempts+1,4),
 pdf_failed_attempts=CASE WHEN $4 THEN least(pdf_failed_attempts+1,$5) ELSE pdf_failed_attempts END,
 retry_at=clock_timestamp()+`+mailRetryDelay+`,last_failure=$3`, fault, pdfFailed, invoiceFileAttempts); err != nil {
		return err
	}
	if fault == "" {
		return errInvoiceMailRetry
	}
	return fmt.Errorf("%w: %s", errInvoiceMailRetry, fault)
}

// updateInvoiceMail records an outcome. set is one of the fixed assignments above.
func updateInvoiceMail(ctx context.Context, conn *pgx.Conn, item invoiceMail, set string, values ...any) error {
	args := append([]any{item.Order, item.Period}, values...)
	return recordMailOutcome(ctx, conn, `UPDATE portal_invoice_mails SET `+set+`,updated_at=clock_timestamp() WHERE order_id=$1 AND period=$2`, args...)
}

// recordMailOutcome saves an outcome even when sending used up the run's time or
// the portal is stopping. Without it, the next start would send the email again.
func recordMailOutcome(ctx context.Context, conn *pgx.Conn, update string, key ...any) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, update, key...); err != nil {
		return errTriageStorage
	}
	return nil
}

// paidInvoice reads the invoice behind a charge's reference: a renewal's own
// invoice, or the one Stripe made for a one-time Checkout Session.
func paidInvoice(ctx context.Context, api StripeAPI, reference string) (stripe.Invoice, error) {
	if strings.HasPrefix(reference, "cs_") {
		var err error
		if reference, err = api.CheckoutInvoice(ctx, reference); err != nil {
			return stripe.Invoice{}, err
		}
	}
	return api.GetInvoice(ctx, reference)
}

// invoiceMessage attaches the invoice, or says where to get it when pdf is empty.
func invoiceMessage(item invoiceMail, number, recipient, portal string, pdf []byte) mail.Message {
	link := portal + "/requests/" + item.Request
	attach := func(name string) *mail.Attachment {
		if len(pdf) == 0 {
			return nil
		}
		return &mail.Attachment{Name: name, ContentType: "application/pdf", Data: pdf}
	}
	month, err := time.Parse("2006-01", item.Period)
	if item.Danish {
		covers := "engangsbeløb"
		if err == nil {
			covers = danishMonths[month.Month()-1] + " " + month.Format("2006")
		}
		file := "Fakturaen er vedhæftet som PDF."
		if len(pdf) == 0 {
			file = "Fakturaen er ikke vedhæftet denne gang. Åbn din ordre i portalen, og vælg “Hent faktura (PDF)” ud for betalingen."
		}
		refund := ""
		if item.Withdrawn {
			refund = "\n\nDu har fortrudt aftalen. Vi tilbagebetaler det, du har betalt, med fradrag af en eventuel betaling for udført arbejde, uden unødig forsinkelse og senest 14 dage efter, at vi modtog din fortrydelse."
		}
		return mail.Message{ID: "invoice-" + item.Order + "-" + item.Period, To: recipient, Subject: "Din faktura fra Devantler Tech",
			Body: "Tak for din betaling. " + file + "\n\nFakturanummer: " + number + "\nBeløb: " + dkk("da", item.GrossMinor/100) + " " + saleVAT{Treatment: item.Treatment}.AmountVAT("da") + "\nBetaling for: " + covers + refund +
				"\n\nDu finder alle dine fakturaer i portalen:\n\n" + link + "?lang=da\n\nUnder dine kontaktoplysninger i portalen kan du slå disse mails fra eller vælge en anden modtager.\n\n" + mailContact("da") + "\n",
			Attachment: attach("faktura-devantler-tech.pdf")}
	}
	covers := "one-time amount"
	if err == nil {
		covers = month.Format("January 2006")
	}
	file := "The invoice is attached as a PDF."
	if len(pdf) == 0 {
		file = "The invoice is not attached this time. Open your order in the portal and choose “Get invoice (PDF)” next to the payment."
	}
	refund := ""
	if item.Withdrawn {
		refund = "\n\nYou have withdrawn from the agreement. We refund what you have paid, less any payment for work done, without undue delay and within 14 days of receiving your withdrawal."
	}
	return mail.Message{ID: "invoice-" + item.Order + "-" + item.Period, To: recipient, Subject: "Your invoice from Devantler Tech",
		Body: "Thank you for your payment. " + file + "\n\nInvoice number: " + number + "\nAmount: " + dkk("en", item.GrossMinor/100) + " " + saleVAT{Treatment: item.Treatment}.AmountVAT("en") + "\nPayment for: " + covers + refund +
			"\n\nYou can find all your invoices in the portal:\n\n" + link + "?lang=en\n\nIn your contact details in the portal, you can switch these emails off or choose another recipient.\n\n" + mailContact("en") + "\n",
		Attachment: attach("invoice-devantler-tech.pdf")}
}

// openInvoice sends a workspace member to Stripe's PDF of one of its paid card
// charges. Stripe's links expire, so each visit asks for a new one.
func (b *browser) openInvoice(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.triageError(w, r, ErrDenied)
		return
	}
	client, err := b.foundation.requestClient(ctx, b.principal(ctx))
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	request, period := r.PathValue("id"), r.PathValue("period")
	if !opaqueRequestID.MatchString(request) || !chargePeriod.MatchString(period) || !b.foundation.cardBillingReady(ctx) {
		http.NotFound(w, r)
		return
	}
	var reference string
	err = b.foundation.pool.QueryRow(ctx, `SELECT c.provider_ref FROM portal_orders o JOIN portal_order_charges c ON c.order_id=o.id
 WHERE o.request_id=$1 AND o.client_id=$2 AND o.collection='card' AND c.period=$3 AND c.state='settled' AND c.provider_ref IS NOT NULL`,
		request, client, period).Scan(&reference)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	invoice, err := paidInvoice(ctx, b.foundation.cardBilling().Stripe, reference)
	if err != nil || !stripe.OwnURL(invoice.PDF) {
		b.render(w, r, http.StatusServiceUnavailable, invoiceUnavailable, "", "")
		return
	}
	if !b.foundation.requestsReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, client, "client", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	http.Redirect(w, r, invoice.PDF, http.StatusSeeOther)
}
