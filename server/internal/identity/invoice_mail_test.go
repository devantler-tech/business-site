package identity

// cspell:words mailen

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/stripe"
)

const fixturePDF = "%PDF-1.4 fictional invoice"

// renewal pays the month after the subscription started and returns its period.
func renewal(t *testing.T, b *browserFixture, fake *fakeStripe, invoice string, month time.Time) string {
	t.Helper()
	fake.mu.Lock()
	fake.files[invoice] = fixturePDF
	fake.invoices[invoice] = map[string]any{"id": invoice, "number": "DT-0007", "invoice_pdf": fake.address + "/invoice/" + invoice}
	fake.mu.Unlock()
	if status := sendEvent(t, b, "evt_"+invoice, "invoice.paid", map[string]any{"id": invoice, "status": "paid", "billing_reason": "subscription_cycle",
		"amount_paid": 12500, "currency": "dkk", "created": month.Unix(), "parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1"}}}, webhookSecret); status != http.StatusOK {
		t.Fatalf("the renewal event returned %d", status)
	}
	return month.Format("2006-01")
}

func nextMonth() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 5, 0, time.UTC)
}

func invoiceMessages(m *fakeMailer) (found []mail.Message) {
	for _, message := range m.messages() {
		if message.Attachment != nil {
			found = append(found, message)
		}
	}
	return found
}

// invoiceMails also finds an invoice email without its file.
func invoiceMails(m *fakeMailer) (found []mail.Message) {
	for _, message := range m.messages() {
		if strings.HasPrefix(message.ID, "invoice-") {
			found = append(found, message)
		}
	}
	return found
}

func invoiceMailState(t *testing.T, b *browserFixture, period string) string {
	t.Helper()
	var state string
	if err := b.pool.QueryRow(t.Context(), `SELECT state FROM portal_invoice_mails WHERE period=$1`, period).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func retryInvoicesNow(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_invoice_mails SET retry_at=clock_timestamp()-interval '1 second'`)
}

func TestInvoiceMailFollowsEachCardPayment(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	m := mailFixture(t, b)
	fake.mu.Lock()
	fake.paid["cs_test_1"], fake.files["in_once"] = "in_once", fixturePDF
	fake.invoices["in_once"] = map[string]any{"id": "in_once", "number": "DT-0006", "invoice_pdf": fake.address + "/invoice/in_once"}
	fake.mu.Unlock()
	if status := sendEvent(t, b, "evt_once", "checkout.session.completed", map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "paid", "amount_total": 375000, "currency": "dkk"}, webhookSecret); status != http.StatusOK {
		t.Fatalf("the payment event returned %d", status)
	}
	month := nextMonth()
	renewal(t, b, fake, "in_month", month)
	for range 2 { // The second run finds nothing left to send.
		if err := b.svc.SendQueuedMail(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	sent := invoiceMessages(m)
	if len(sent) != 2 {
		t.Fatalf("%d invoices were emailed", len(sent))
	}
	bodies := sent[0].Body + sent[1].Body
	for _, want := range []string{"DT-0006", "3,750 DKK", "one-time amount", "DT-0007", "125 DKK", month.Format("January 2006"), "/requests/" + proposalRequestID + "?lang=en"} {
		if !strings.Contains(bodies, want) {
			t.Errorf("the invoice emails lack %q", want)
		}
	}
	for _, message := range sent {
		if message.To != "client@example.invalid" || string(message.Attachment.Data) != fixturePDF {
			t.Fatalf("unexpected invoice email to %q", message.To)
		}
	}
}

func TestInvoiceMailFollowsTheCustomersChoice(t *testing.T) {
	for name, trial := range map[string]struct {
		emails, address, state string
		to                     []string
	}{
		"off":             {"no", "", "declined", nil},
		"another address": {"yes", "books@example.invalid", "sent", []string{"books@example.invalid"}},
	} {
		t.Run(name, func(t *testing.T) {
			b, fake := subscribedCardOrder(t)
			m := mailFixture(t, b)
			if status := saveBilling(t, b, url.Values{"invoice_emails": {trial.emails}, "invoice_email": {trial.address}}); status != http.StatusSeeOther {
				t.Fatalf("saving the choice returned %d", status)
			}
			if page := mustPage(t, b, "/portal/contact?lang=en"); !strings.Contains(page, `value="`+trial.emails+`" selected`) || !strings.Contains(page, `name="invoice_email" value="`+trial.address+`"`) {
				t.Fatal("the saved choice is not shown again")
			}
			// A form from before the choice existed keeps it.
			if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
				t.Fatalf("saving without the choice returned %d", status)
			}
			period := renewal(t, b, fake, "in_choice", nextMonth())
			if err := b.svc.SendQueuedMail(t.Context()); err != nil {
				t.Fatal(err)
			}
			var to []string
			for _, message := range invoiceMessages(m) {
				to = append(to, message.To)
			}
			if strings.Join(to, ",") != strings.Join(trial.to, ",") || invoiceMailState(t, b, period) != trial.state {
				t.Fatalf("the invoice went to %q in state %q", to, invoiceMailState(t, b, period))
			}
		})
	}
}

func TestInvoiceMailRefusesAnInvalidChoice(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	for name, form := range map[string]url.Values{
		"address":        {"invoice_emails": {"yes"}, "invoice_email": {"not an address"}},
		"choice":         {"invoice_emails": {"maybe"}, "invoice_email": {""}},
		"missing choice": {"invoice_email": {"books@example.invalid"}},
	} {
		if status := saveBilling(t, b, form); status != http.StatusBadRequest {
			t.Errorf("%s returned %d", name, status)
		}
	}
}

func TestInvoicePublicFailure(t *testing.T) {
	for stage, categories := range map[string][]string{
		"invoice retrieval": {
			"call not allowed", "call refused", "file missing", "file moved", "file unreachable",
			"file redirect limit reached", "file redirect destination refused", "file refused", "file invalid", "unknown",
		},
		"mail transport": {
			"invalid message", "server unreachable", "server refused the session", "server refused the greeting",
			"server offers no STARTTLS", "TLS failed", "authentication refused", "sender refused", "recipient refused", "message refused",
			"message not sent", "workload credentials unavailable", "service unreachable", "unknown",
		},
	} {
		for _, category := range categories {
			fault := stage + ": " + category
			if got := invoicePublicFailure(fault); got != fault {
				t.Errorf("valid failure %q returned %q", fault, got)
			}
		}
	}
	for _, fault := range []string{
		"", "other stage: unknown", "mail transport: file invalid", "invoice retrieval: recipient refused",
		"invoice retrieval: file invalid\nfictional detail",
		"invoice retrieval: file redirect destination refused: https://fictional.example.invalid",
		"mail transport: recipient refused: fictional@example.invalid", "mail transport: unknown ",
	} {
		if got := invoicePublicFailure(fault); got != "" {
			t.Errorf("unrecognized failure %q returned %q", fault, got)
		}
	}
}

func wantInvoiceMailFailure(t *testing.T, b *browserFixture, period string, wantAttempts int, wantFault string) {
	t.Helper()
	var attempts int
	var fault string
	var scheduled bool
	if err := b.pool.QueryRow(t.Context(), `SELECT failed_attempts,last_failure,retry_at>updated_at
 FROM portal_invoice_mails WHERE period=$1`, period).Scan(&attempts, &fault, &scheduled); err != nil {
		t.Fatal(err)
	}
	if attempts != wantAttempts || fault != wantFault || !scheduled {
		t.Fatalf("stored %d failures, category %q, scheduled %v; want %d, %q, scheduled",
			attempts, fault, scheduled, wantAttempts, wantFault)
	}
}

func TestInvoiceMailRetriesOnlyWhatWasNotSent(t *testing.T) {
	// The status page shows the reason in fixed words.
	for want, err := range map[string]error{
		"call not allowed":                  &stripe.Error{Status: http.StatusForbidden, Code: "fictional_detail"},
		"call refused":                      &stripe.Error{Status: http.StatusNotFound, Code: "fictional_detail"},
		"file moved":                        stripe.FileError("moved"),
		"file redirect limit reached":       stripe.FileError("redirect limit reached"),
		"file redirect destination refused": stripe.FileError("redirect destination refused"),
		"recipient refused":                 mail.Failure("recipient refused"),
		"unknown":                           errors.New("fictional detail"),
	} {
		if got := invoiceFault(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}

	b, fake := subscribedCardOrder(t)
	m := mailFixture(t, b)
	period := renewal(t, b, fake, "in_retry", nextMonth())
	fake.mu.Lock()
	fake.files["in_retry"] = "<html>not ready</html>"
	fake.mu.Unlock()
	err := b.svc.SendQueuedMail(t.Context())
	if !errors.Is(err, errInvoiceMailRetry) || !strings.Contains(err.Error(), "invoice retrieval: file invalid") ||
		len(invoiceMessages(m)) != 0 || invoiceMailState(t, b, period) != "queued" {
		t.Fatalf("a missing PDF was not kept for later: %v", err)
	}
	wantInvoiceMailFailure(t, b, period, 1, "invoice retrieval: file invalid")
	fake.mu.Lock()
	fake.files["in_retry"] = fixturePDF
	fake.mu.Unlock()
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(invoiceMessages(m)) != 0 {
		t.Fatalf("the retry did not wait: %v", err)
	}

	transportFailure := errors.New("fictional upstream transport detail")
	transportErr := transportFailure
	var attempts int
	if err := b.svc.EnableMail(mailerFunc(func(_ context.Context, message mail.Message) error {
		if message.Attachment != nil {
			attempts++
			return transportErr
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	retryInvoicesNow(t)
	err = b.svc.SendQueuedMail(t.Context())
	if !errors.Is(err, errInvoiceMailRetry) || !strings.Contains(err.Error(), "mail transport: unknown") ||
		strings.Contains(err.Error(), transportFailure.Error()) || invoiceMailState(t, b, period) != "queued" {
		t.Fatalf("a definite transport failure was not safely retried: %v", err)
	}
	wantInvoiceMailFailure(t, b, period, 2, "mail transport: unknown")
	var pdfFailures int
	if err := b.pool.QueryRow(t.Context(), `SELECT pdf_failed_attempts FROM portal_invoice_mails WHERE period=$1`, period).Scan(&pdfFailures); err != nil {
		t.Fatal(err)
	}
	if pdfFailures != 0 {
		t.Fatalf("a successful PDF download left %d PDF failures after transport refused delivery", pdfFailures)
	}

	transportErr = mail.Failure("recipient refused: fictional@example.invalid")
	retryInvoicesNow(t)
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errInvoiceMailRetry) || err.Error() != errInvoiceMailRetry.Error() {
		t.Fatalf("an unrecognized transport failure must return the generic retry error: %v", err)
	}
	wantInvoiceMailFailure(t, b, period, 3, "")

	// An unsettled outcome is never repeated.
	transportErr = mail.ErrDeliveryUnconfirmed
	for range 2 {
		retryInvoicesNow(t)
		_ = b.svc.SendQueuedMail(t.Context())
	}
	if attempts != 3 || invoiceMailState(t, b, period) != "unconfirmed" {
		t.Fatalf("%d attempts left the state %q", attempts, invoiceMailState(t, b, period))
	}
}

// Stripe's file stays out of reach while its invoice can be read (devantler-tech/platform#9289).
func TestInvoiceMailGoesOutWithoutAFileThatKeepsFailing(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	m := mailFixture(t, b)
	period := renewal(t, b, fake, "in_moved", nextMonth())
	link := fake.address + "/invoice/in_moved"
	invoiceLink := func(link string) {
		fake.mu.Lock()
		fake.invoices["in_moved"]["invoice_pdf"] = link
		fake.mu.Unlock()
	}
	fake.mu.Lock()
	fake.files["in_moved"] = "<html>somewhere else</html>"
	fake.mu.Unlock()
	// An invoice from before the migration may already have unrelated retries.
	owner := migrationDB(t)
	rewindInvoiceMailPDFRetries(t, owner)
	fixtureExec(t, owner, `UPDATE portal_invoice_mails
 SET failed_attempts=3,last_failure='mail transport: server unreachable' WHERE period=$1`, period)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 182)
	invoiceLink("")
	retryInvoicesNow(t)
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errInvoiceMailRetry) {
		t.Fatalf("an invoice without a PDF link must wait: %v", err)
	}
	invoiceLink(link)
	for attempt := 1; attempt <= invoiceFileAttempts; attempt++ {
		retryInvoicesNow(t)
		if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errInvoiceMailRetry) || len(invoiceMails(m)) != 0 {
			t.Fatalf("attempt %d did not wait for the file: %v", attempt, err)
		}
		wantInvoiceMailFailure(t, b, period, 4, "invoice retrieval: file invalid")
	}

	// Without a link the portal can't open the invoice either, so the email keeps waiting.
	invoiceLink("")
	retryInvoicesNow(t)
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errInvoiceMailRetry) || len(invoiceMails(m)) != 0 {
		t.Fatalf("an invoice without a link did not wait: %v", err)
	}

	invoiceLink(link)
	for range 2 { // The second run finds nothing left to send.
		retryInvoicesNow(t)
		if err := b.svc.SendQueuedMail(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	sent := invoiceMails(m)
	if len(sent) != 1 || sent[0].Attachment != nil || invoiceMailState(t, b, period) != "sent" {
		t.Fatalf("%d emails went out in state %q", len(sent), invoiceMailState(t, b, period))
	}
	for _, want := range []string{"DT-0007", "The invoice is not attached this time.", "“Get invoice (PDF)”", "/requests/" + proposalRequestID + "?lang=en"} {
		if !strings.Contains(sent[0].Body, want) {
			t.Errorf("the email lacks %q", want)
		}
	}
	notices := map[string]string{
		"en": "The invoice email went out without the PDF.",
		"da": "E-mailen med fakturaen blev sendt uden PDF.",
	}
	triageSignIn(t, b, "file-operator", "file-operator-key", "operator")
	for lang, notice := range notices {
		page := operatorInbox(t, b, lang)
		if !strings.Contains(page, notice) {
			t.Errorf("%s: the operator does not see that the file was missing", lang)
		}
		if strings.Contains(page, `id="mail-attention-title"`) {
			t.Errorf("%s: the sent invoice email was listed with undelivered mail", lang)
		}
	}
	fixtureExec(t, owner, `UPDATE portal_invoice_mails SET updated_at=updated_at-interval '8 days'`)
	for lang, notice := range notices {
		if strings.Contains(operatorInbox(t, b, lang), notice) {
			t.Errorf("%s: the notice remains after a week", lang)
		}
	}
}

func TestInvoiceOpensFromTheOrder(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	period := renewal(t, b, fake, "in_open", nextMonth())
	path := "/requests/" + proposalRequestID + "/invoices/" + period
	if body := receipt(t, b, "en"); !strings.Contains(body, path+`">Get invoice (PDF)`) {
		t.Fatal("the paid month has no invoice link")
	}
	const pdf = "https://pay.stripe.com/invoice/fictional/pdf"
	for link, want := range map[string]int{pdf: http.StatusSeeOther, "https://stripe.com.example.invalid/pdf": http.StatusServiceUnavailable} {
		fake.mu.Lock()
		fake.invoices["in_open"]["invoice_pdf"] = link
		fake.mu.Unlock()
		status, _, header := b.request(http.MethodGet, "/portal"+path, nil, "")
		if status != want || (want == http.StatusSeeOther && header.Get("Location") != pdf) {
			t.Errorf("%s returned %d", link, status)
		}
	}
	for _, other := range []string{"acceptance", "2001-01", "nonsense"} {
		if status, _, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID+"/invoices/"+other, nil, ""); status != http.StatusNotFound {
			t.Errorf("%s returned %d", other, status)
		}
	}
	triageSignIn(t, b, "another-client", "another-client-key", "client")
	if status, _, _ := b.request(http.MethodGet, "/portal"+path, nil, ""); status != http.StatusNotFound {
		t.Fatalf("another customer's invoice returned %d", status)
	}
}

func TestUnavailableInvoiceReturnsToPayment(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	period := renewal(t, b, fake, "in_waiting", nextMonth())
	fake.mu.Lock()
	fake.invoices["in_waiting"]["invoice_pdf"] = ""
	fake.mu.Unlock()
	order := "/portal/requests/" + proposalRequestID
	for _, trial := range []struct{ lang, heading, action string }{
		{"en", "We could not open your invoice", "Back to your order"},
		{"da", "Vi kunne ikke åbne din faktura", "Tilbage til din ordre"},
	} {
		status, body, _ := b.request(http.MethodGet, order+"/invoices/"+period+"?lang="+trial.lang, nil, "")
		back := order + "?lang=" + trial.lang + "#order-payment"
		if status != http.StatusServiceUnavailable || !strings.Contains(body, "<h1>"+trial.heading+"</h1>") ||
			!strings.Contains(body, `href="`+back+`">`+trial.action+"</a>") || strings.Contains(body, "/sign-in") {
			t.Errorf("%s: invoice failure did not lead back to payment (%d)", trial.lang, status)
		}
		if !strings.Contains(mustPage(t, b, back), `id="order-payment"`) {
			t.Errorf("%s: the order has no payment section", trial.lang)
		}
	}
}
