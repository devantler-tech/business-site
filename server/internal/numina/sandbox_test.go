//go:build numina_sandbox

// This contract test runs the invoice path of ADR 0030 against a Numina
// SANDBOX company, never the real books. It is the "invoice path" step of
// server/COMMERCE-ACCEPTANCE.md (business-site#1510) and is excluded from the
// normal test run by its build tag.
//
// It refuses to run unless the key's company is the sandbox company named in
// NUMINA_SANDBOX_COMPANY_ID and NUMINA_SANDBOX_CONFIRM is "sandbox". The key is
// read from the file NUMINA_SANDBOX_KEY_FILE and is never printed.
//
//	NUMINA_SANDBOX_KEY_FILE       file holding the sandbox API key
//	NUMINA_SANDBOX_COMPANY_ID     the sandbox company the key must belong to
//	NUMINA_SANDBOX_CONFIRM        must be "sandbox"
//	NUMINA_SANDBOX_SALES_ACCOUNT  sales account number for the invoice line
//	NUMINA_SANDBOX_VAT_CODE       VAT code for the invoice and its line
//	NUMINA_SANDBOX_VAT_PERCENT    the VAT code's rate, e.g. 25
//	NUMINA_BASE_URL               optional; defaults to DefaultBaseURL
//
// go test -tags numina_sandbox -run TestSandboxInvoicePath -count=1 ./internal/numina/
package numina

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sandboxEnv(t *testing.T, name string) string {
	t.Helper()
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		t.Fatalf("%s is required", name)
	}
	return v
}

func TestSandboxInvoicePath(t *testing.T) {
	if os.Getenv("NUMINA_SANDBOX_CONFIRM") != "sandbox" {
		t.Fatal(`NUMINA_SANDBOX_CONFIRM must be "sandbox": this test books invoices`)
	}
	company := sandboxEnv(t, "NUMINA_SANDBOX_COMPANY_ID")
	account, err := strconv.Atoi(sandboxEnv(t, "NUMINA_SANDBOX_SALES_ACCOUNT"))
	if err != nil || account <= 0 {
		t.Fatal("NUMINA_SANDBOX_SALES_ACCOUNT must be a positive account number")
	}
	vatCode := sandboxEnv(t, "NUMINA_SANDBOX_VAT_CODE")
	vatPercent, err := strconv.Atoi(sandboxEnv(t, "NUMINA_SANDBOX_VAT_PERCENT"))
	if err != nil || vatPercent < 0 || vatPercent > 100 {
		t.Fatal("NUMINA_SANDBOX_VAT_PERCENT must be a whole percentage")
	}
	raw, err := os.ReadFile(sandboxEnv(t, "NUMINA_SANDBOX_KEY_FILE"))
	if err != nil {
		t.Fatal("cannot read the key file") // the error would name the path only, but keep logs minimal
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		t.Fatal("the key file is empty")
	}
	baseURL := DefaultBaseURL
	if v := strings.TrimSpace(os.Getenv("NUMINA_BASE_URL")); v != "" {
		baseURL = v
	}
	c, err := New(baseURL, token, nil)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// 1. The key belongs to the sandbox company and carries the invoice scopes.
	me, err := c.Me(ctx)
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	if me.Company.ID != company {
		t.Fatal("the key does not belong to NUMINA_SANDBOX_COMPANY_ID; refusing to write")
	}
	for _, s := range []string{"invoices:read", "invoices:write", "invoices:book", "contacts:read", "contacts:write"} {
		if !slices.Contains(me.Scopes, s) {
			t.Fatalf("the key lacks scope %s", s)
		}
	}

	run := time.Now().UTC().Format("20060102T150405Z")
	today := time.Now().UTC().Format(time.DateOnly)

	// 2. One synthetic contact, read back.
	contact, err := c.CreateContact(ctx, "acceptance-contact-"+run, Contact{Name: "Acceptance " + run, Email: "acceptance-" + strings.ToLower(run) + "@example.com", CountryCode: "DK"})
	if err != nil {
		t.Fatalf("create contact: %v", err)
	}
	got, err := c.GetContact(ctx, contact.ID)
	if err != nil || got.Name != "Acceptance "+run {
		t.Fatalf("read contact back: %v (name %q)", err, got.Name)
	}

	// 3. A draft invoice; a retry with the same key returns the same invoice.
	const netMinor = 10000 // 100.00 DKK excluding VAT
	draft := NewInvoice{
		ContactID:          contact.ID,
		IssueDate:          today,
		DueDate:            time.Now().UTC().AddDate(0, 0, 14).Format(time.DateOnly),
		Currency:           "DKK",
		SalesAccountNumber: account,
		VATCode:            vatCode,
		Items:              []Line{{Description: "Acceptance line " + run, Quantity: 1, UnitPrice: Amount(netMinor), VATCode: vatCode}},
		Memo:               "acceptance " + run,
	}
	key := "acceptance-" + run
	first, err := c.CreateInvoice(ctx, key, draft)
	if err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	again, err := c.CreateInvoice(ctx, key, draft)
	if err != nil {
		t.Fatalf("retry create invoice: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("a retry with the same key created a second invoice (%s, %s)", first.ID, again.ID)
	}

	// 4. Booking assigns a number; booking again is safe and keeps it.
	booked, err := c.BookInvoice(ctx, first.ID)
	if err != nil {
		t.Fatalf("book: %v", err)
	}
	if booked.InvoiceNumber == nil {
		t.Fatal("a booked invoice has no number")
	}
	second, err := c.BookInvoice(ctx, first.ID)
	if err != nil {
		t.Fatalf("book again: %v", err)
	}
	if second.InvoiceNumber == nil || *second.InvoiceNumber != *booked.InvoiceNumber {
		t.Fatal("booking again changed the invoice number")
	}

	// 5. Exact reconciliation: contact, currency and total in minor units.
	read, err := c.GetInvoice(ctx, first.ID)
	if err != nil {
		t.Fatalf("get invoice: %v", err)
	}
	total, ok := Minor(read.Total)
	want := int64(netMinor * (100 + vatPercent) / 100)
	if !ok || total != want || read.Currency != "DKK" || read.ContactID != contact.ID {
		t.Fatalf("booked invoice does not reconcile: total %s (want %s), currency %s, contact match %t",
			read.Total, Amount(want), read.Currency, read.ContactID == contact.ID)
	}
	if read.Settled() {
		t.Fatal("an unpaid invoice reads as settled: the portal would fund it")
	}
	// The funding rule reads the settlement breakdown, so a booked invoice
	// must carry it, with nothing paid yet (#1514).
	if read.Settlement == nil {
		t.Fatal("the booked invoice has no settlement breakdown: the portal could never fund it")
	}
	if paid, ok := Minor(read.Settlement.Paid); !ok || paid != 0 || read.Cancelled() {
		t.Fatal("an unpaid invoice's settlement breakdown is not zero and readable")
	}

	// 6. The invoice is listed for its contact on its issue date.
	list, err := c.ListInvoices(ctx, contact.ID, today, today)
	if err != nil {
		t.Fatalf("list invoices: %v", err)
	}
	if !slices.ContainsFunc(list, func(i Invoice) bool { return i.ID == first.ID }) {
		t.Fatal("the booked invoice is missing from its contact's list")
	}

	// 7. Sending: a sandbox cannot email (403). Record the outcome either way.
	err = c.SendInvoice(ctx, "acceptance-send-"+run, first.ID)
	switch {
	case IsStatus(err, 403):
		t.Log("send: refused with 403, the documented sandbox limitation; mail receipt stays a live gate")
	case err == nil:
		t.Log("send: accepted by the sandbox")
	default:
		t.Fatalf("send: %v", err)
	}
	t.Logf("PASS invoice path: contact, idempotent create, book, reconcile %s DKK, list", Amount(want))
}
