package identity

import (
	"fmt"
	"strings"
	"time"
)

type modelInvoice struct {
	month int
	bills map[string]*modelBill
}

// Freeze the invoice at issue. A later change of Pace, end or withdrawal
// cannot change what was invoiced, and a late bank payment can still settle it.
type modelBill struct {
	gross  int64
	issued time.Time
	lines  []modelBillLine
	paid   bool
}

type modelBillLine struct {
	description string
	quantity    int
	unit        int64 // including VAT, in øre
}

func (m *billingModel) invoiceStep(action string) error {
	if m.order == "" || m.numina == nil {
		return errInvalidStep
	}
	ledger := &m.invoice
	if ledger.bills == nil {
		ledger.bills = make(map[string]*modelBill)
	}
	switch action {
	case "invoice":
	case "invoice-next":
		ledger.month++
	case "invoice-pay":
		m.numina.pay("paid", "0")
		for _, bill := range ledger.bills {
			bill.paid = true
		}
	case "invoice-fail":
		// Leave matched payments alone when a later transfer is unmatched.
		m.numina.mu.Lock()
		for _, inv := range m.numina.invoices {
			if inv.PaymentState != nil && *inv.PaymentState != "paid" {
				*inv.PaymentState = "covered_by_unmatched_payments"
				inv.OutstandingBalance = &inv.Total
			}
		}
		m.numina.mu.Unlock()
	default:
		return errInvalidStep
	}

	today := m.now.In(copenhagen)
	month := m.first.AddDate(0, ledger.month-1, 0)
	if ledger.month > 0 {
		today = month.In(copenhagen)
	}
	if !m.withdrawn {
		if m.oneTime > 0 && ledger.bills["acceptance"] == nil {
			ledger.bills["acceptance"] = m.acceptanceBill(today)
		}
		if m.monthly > 0 && ledger.month > 0 && (m.last.IsZero() || !month.After(m.last)) {
			period := month.Format("2006-01")
			if ledger.bills[period] == nil {
				ledger.bills[period] = m.monthlyBill(today, period)
			}
		}
	}
	cfg := m.cfg
	cfg.Now = func() time.Time { return today }
	return m.b.svc.SyncInvoiceBilling(m.t.Context(), cfg)
}

func (m *billingModel) acceptanceBill(today time.Time) *modelBill {
	b := &modelBill{gross: m.oneTime, issued: today}
	if m.setup > 0 {
		var description string
		if m.discount > 0 {
			description = fmt.Sprintf("normalpris %d DKK, introduktionsrabat 25 %% −%d DKK", m.setup/100, m.discount/100)
		}
		b.lines = append(b.lines, modelBillLine{description, 1, m.setup - m.discount})
	}
	if m.units > 0 {
		b.lines = append(b.lines, modelBillLine{"Ekstra sprog", m.units, 150000})
	}
	return b
}

func (m *billingModel) monthlyBill(today time.Time, period string) *modelBill {
	b := &modelBill{gross: m.price(period), issued: today}
	b.lines = []modelBillLine{{period, 1, m.hosting}}
	add := func(chosen bool, id, label string, price int64) {
		end := m.ends[id]
		if chosen && (end.IsZero() || period <= end.Format("2006-01")) {
			b.lines = append(b.lines, modelBillLine{label, 1, price})
		}
	}
	add(m.statistics, "statistics", "Besøgsstatistik", 7500)
	add(m.email, "email", "Afsendelse af e-mail", 10000)
	if pace := m.pacePrice(period); pace > 0 {
		label := map[int64]string{50000: "Slow Pace", 150000: "Medium Pace", 300000: "Fast Pace"}[pace]
		b.lines = append(b.lines, modelBillLine{label, 1, pace})
	}
	return b
}

func (m *billingModel) invoicePaid() int64 {
	var paid int64
	for _, bill := range m.invoice.bills {
		if bill.paid {
			paid += bill.gross
		}
	}
	return paid
}

func (m *billingModel) checkInvoices() error {
	rows, err := m.b.pool.Query(m.t.Context(), `SELECT period,gross_minor,net_minor,vat_minor,state,sent,provider_ref,provider_number
 FROM portal_order_charges WHERE order_id=$1`, m.order)
	if err != nil {
		return err
	}
	defer rows.Close()
	m.numina.mu.Lock()
	defer m.numina.mu.Unlock()
	want := len(m.invoice.bills)
	if len(m.numina.invoices) != want || m.numina.sends != want {
		return fmt.Errorf("Numina created %d invoices and sent %d, want %d", len(m.numina.invoices), m.numina.sends, want)
	}
	count := 0
	for rows.Next() {
		count++
		var period, state, ref string
		var gross, net, vat int64
		var number int
		var sent bool
		if err := rows.Scan(&period, &gross, &net, &vat, &state, &sent, &ref, &number); err != nil {
			return err
		}
		bill := m.invoice.bills[period]
		if bill == nil {
			return fmt.Errorf("unexpected invoice for %s", period)
		}
		if gross != bill.gross || net != bill.gross*4/5 || vat != bill.gross/5 {
			return fmt.Errorf("%s charge gross/net/VAT %d/%d/%d, want %d including 25%% VAT", period, gross, net, vat, bill.gross)
		}
		inv := m.numina.invoices[ref]
		if !sent || inv == nil || !inv.Booked || inv.InvoiceNumber == nil || number != *inv.InvoiceNumber || inv.Memo != "Portal reference: portal-"+m.order+"-"+period {
			return fmt.Errorf("%s charge does not match a booked and sent invoice", period)
		}
		if err := bill.check(inv); err != nil {
			return fmt.Errorf("%s: %w", period, err)
		}
		status, wording := "booked", "invoiced, awaiting payment"
		if bill.paid {
			status, wording = "settled", "paid"
		} else if m.withdrawn {
			wording = "invoiced before you withdrew"
		}
		label := period
		if period == "acceptance" {
			label = "Accepted proposal"
		}
		if state != status || !strings.Contains(m.page, "<li>"+label+": "+modelMoney(gross)+" — "+wording) {
			return fmt.Errorf("%s charge and receipt should show %d as %s", period, gross, status)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, list, _ := strings.Cut(m.page, `<ul class="order-charges">`)
	list, _, _ = strings.Cut(list, "</ul>")
	if count != want || strings.Count(list, "<li>") != want {
		return fmt.Errorf("%d charges and %d receipt lines, want %d", count, strings.Count(list, "<li>"), want)
	}
	return nil
}

func (b *modelBill) check(inv *fakeInvoice) error {
	decimal := func(minor int64) string { return fmt.Sprintf("%d.%02d", minor/100, minor%100) }
	if inv.IssueDate != b.issued.Format(time.DateOnly) || inv.Due != b.issued.AddDate(0, 0, 14).Format(time.DateOnly) {
		return fmt.Errorf("issue date %s and due date %s, want %s plus 14 days", inv.IssueDate, inv.Due, b.issued.Format(time.DateOnly))
	}
	if inv.Currency != "DKK" || inv.VAT != "U25" || inv.Total.String() != decimal(b.gross) || len(inv.Items) != len(b.lines) {
		return fmt.Errorf("invoice has %d lines for %s %s, want %d for %s DKK with Danish VAT", len(inv.Items), inv.Total, inv.Currency, len(b.lines), decimal(b.gross))
	}
	for i, want := range b.lines {
		line := inv.Items[i]
		if line.Quantity != want.quantity || line.UnitPrice.String() != decimal(want.unit*4/5) || line.VATCode != "U25" || !strings.Contains(line.Description, want.description) {
			return fmt.Errorf("line %d has %d units at %s net, want %d at %s plus VAT for %q", i+1, line.Quantity, line.UnitPrice, want.quantity, decimal(want.unit*4/5), want.description)
		}
	}
	return nil
}
