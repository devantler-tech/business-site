package identity

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// Keep what Stripe actually collected separate from what was due. A wrong
// amount, or money collected after the final month, must still be accounted for.
type stripeLedger struct {
	subscribed, failed, retried bool
	processing                  bool
	issued                      map[string]int64
	payments                    map[string]*modelPayment // by period, or by reference for extra payments
	invoiceBox                  fakeMailer
}

type modelPayment struct {
	ref                            string
	paid, refunded, failed, latest int64
	settled                        bool
}

func (m *billingModel) stripePaidPeriod(period string) int64 {
	if p := m.payments[period]; p != nil && p.settled {
		return p.paid - p.refunded
	}
	return 0
}

func (m *billingModel) stripePaid() int64 {
	var result int64
	for period := range m.payments {
		result += m.stripePaidPeriod(period)
	}
	return result
}

// Interleave independent one-time and monthly events while preserving the
// prerequisites within each stream. Early events are retried with the same ID.
func (m *billingModel) stripeSteps(r *rand.Rand) []string {
	pick := func(paths ...[]string) []string { return paths[r.IntN(len(paths))] }
	var once, months, steps []string
	if m.oneTime > 0 {
		once = pick([]string{"processing", "fail", "late-processing", "retry", "pay"}, []string{"fail", "retry", "late-processing", "pay"},
			[]string{"processing", "pay"}, []string{"pay"}, []string{"early-refund", "pay", "refund-part"}, []string{"wrong-pay"},
			[]string{"wrong-pay", "refund-all", "late-paid", "retry", "pay"}, []string{"fail", "retry", "pay", "double-pay"})
		once = append(once, pick(nil, []string{"replay-pay"}, []string{"refund-all"}, []string{"refund-all", "refund-failed", "late-refund"},
			[]string{"refund-part", "refund-all", "refund-failed", "late-refund", "refund-all"}, []string{"refund-part", "late-refund"})...)
	}
	if m.monthly > 0 {
		months = pick([]string{"renew", "subscribe", "renew"}, []string{"subscribe", "renew-next", "renew"},
			[]string{"subscribe", "renew"}, []string{"subscribe", "wrong-renew"})
		months = append(months, pick(nil, []string{"replay-renew"}, []string{"refund-month"}, []string{"renew-next"})...)
	}
	for len(once)+len(months) > 0 {
		stream := &months
		if r.IntN(len(once)+len(months)) < len(once) {
			stream = &once
		}
		steps = append(steps, (*stream)[0])
		*stream = (*stream)[1:]
	}
	return steps
}

func (m *billingModel) stripeEvent(id, kind string, data map[string]any, want int) error {
	got := sendEventAt(m.t, m.b, "/portal/stripe/webhook", "evt_"+strings.ReplaceAll(id, "-", "_"), kind, data, webhookSecret, m.now)
	if got != want {
		return fmt.Errorf("%s %s returned %d, want %d", kind, id, got, want)
	}
	return nil
}

func (m *billingModel) stripeStep(step string) error {
	if m.payments == nil {
		m.payments = make(map[string]*modelPayment)
	}
	monthly := 1
	if m.oneTime > 0 {
		monthly++
	}
	session := "cs_test_1"
	if m.retried {
		session = "cs_test_2"
		if m.monthly > 0 {
			session = "cs_test_3"
		}
	}
	switch step {
	case "stripe-stop":
		want := 500
		if m.subscribed {
			want = 200
			m.last = m.first
			m.endMail["card-stopped"] = []string{"No more monthly amounts will be charged to your card."}
		}
		return m.stripeEvent("stop", "customer.subscription.deleted", map[string]any{
			"id": "sub_1", "ended_at": m.first.AddDate(0, 1, 0).Unix(),
			"metadata": map[string]string{"portal_order": m.order},
		}, want)
	case "processing", "late-processing", "fail":
		event := "checkout.session.completed"
		if step == "processing" {
			m.processing = true
		}
		if step == "fail" {
			m.failed = true
			event = "checkout.session.async_payment_failed"
		}
		return m.stripeEvent(step, event, map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "unpaid", "amount_total": m.oneTime, "currency": "dkk"}, 200)
	case "retry":
		p := m.payments["acceptance"]
		if m.withdrawn || m.retried || (!m.failed && (p == nil || p.settled || p.paid != p.refunded)) {
			return errInvalidStep
		}
		if p != nil {
			m.payments[p.ref] = p
			delete(m.payments, "acceptance")
		}
		if code, _, _ := m.b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", m.form, m.b.site.URL); code != 303 {
			return fmt.Errorf("checkout retry returned %d", code)
		}
		m.retried = true
		return nil
	case "pay", "wrong-pay", "replay-pay", "double-pay", "late-paid":
		amount := m.oneTime
		if step == "double-pay" {
			if m.payments["acceptance"] == nil || !m.retried || !m.failed {
				return errInvalidStep
			}
			session = "cs_test_1"
		}
		id := "paid_" + session
		if step == "wrong-pay" {
			amount--
		}
		if step == "replay-pay" || step == "late-paid" {
			p := m.payments["acceptance"]
			if p == nil {
				return errInvalidStep
			}
			amount = p.paid
			if step == "late-paid" {
				id = "late_" + session
			}
		}
		kind := "checkout.session.completed"
		if m.processing && !m.retried {
			kind = "checkout.session.async_payment_succeeded"
		}
		if err := m.stripeEvent(id, kind, map[string]any{"id": session, "mode": "payment", "payment_status": "paid", "amount_total": amount, "currency": "dkk"}, 200); err != nil {
			return err
		}
		if step == "double-pay" {
			return m.collectCard(session, session, amount, false)
		}
		return m.collectCard("acceptance", session, amount, amount == m.oneTime)
	case "subscribe":
		m.subscribed = true
		return m.stripeEvent("subscription", "checkout.session.completed", map[string]any{"id": fmt.Sprintf("cs_test_%d", monthly), "mode": "subscription", "subscription": "sub_1", "amount_total": 0, "payment_status": "no_payment_required", "currency": "dkk"}, 200)
	case "renew", "wrong-renew", "replay-renew", "renew-next", "renew-third", "renew-fourth":
		offset := map[string]int{"renew-next": 1, "renew-third": 2, "renew-fourth": 3}[step]
		month := m.first.AddDate(0, offset, 0)
		period := month.Format("2006-01")
		due := m.price(period)
		paid := due
		if step == "wrong-renew" {
			paid--
		}
		if step == "replay-renew" {
			if m.payments[period] == nil {
				return errInvalidStep
			}
			paid = m.payments[period].paid
		}
		id := "in_" + month.Format("200601")
		// Redelivery cannot change the amount on an already issued invoice,
		// even if the customer ended an add-on between deliveries.
		if m.issued == nil {
			m.issued = make(map[string]int64)
		}
		if prior, ok := m.issued[id]; ok {
			paid = prior
		}
		m.issued[id] = paid
		event := map[string]any{"id": id, "status": "paid", "billing_reason": "subscription_cycle", "created": month.Unix(), "amount_paid": paid, "currency": "dkk",
			"parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1", "metadata": map[string]string{"portal_order": m.order}}}}
		if !m.subscribed {
			return m.stripeEvent(id, "invoice.paid", event, 500)
		}
		if err := m.stripeEvent(id, "invoice.paid", event, 200); err != nil {
			return err
		}
		return m.collectCard(period, id, paid, paid == due && !m.withdrawn && (m.last.IsZero() || !month.After(m.last)))
	case "early-refund", "refund-part", "refund-all", "refund-failed", "late-refund", "refund-month":
		period := "acceptance"
		if step == "refund-month" {
			period = m.first.Format("2006-01")
		}
		p := m.payments[period]
		if step == "early-refund" {
			p = &modelPayment{ref: session, paid: m.oneTime}
		}
		if p == nil {
			return errInvalidStep
		}
		return m.refundCard(step, p)
	default:
		return errInvalidStep
	}
}

func (m *billingModel) collectCard(period, ref string, paid int64, settled bool) error {
	if m.payments[period] != nil {
		return nil
	}
	m.payments[period] = &modelPayment{ref: ref, paid: paid, settled: settled}
	if !settled {
		return nil
	}
	id := "in_" + ref
	if period != "acceptance" {
		id = ref
	}
	m.fake.mu.Lock()
	m.fake.paid[ref] = id
	m.fake.files[id] = fmt.Sprintf("%s %s %d", fixturePDF, period, paid)
	m.fake.invoices[id] = map[string]any{"id": id, "number": id, "amount_paid": paid, "currency": "dkk", "invoice_pdf": m.fake.address + "/invoice/" + id}
	m.fake.mu.Unlock()
	ctx := m.t.Context()
	conn, err := m.b.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	return m.b.svc.sendInvoiceMail(ctx, conn.Conn(), &m.invoiceBox)
}

// The fixture provides payment references over HTTP. Add the refund list
// Stripe reports when an earlier refund fails, including any replacement.
type modelRefundList struct {
	StripeAPI
	refunds []stripe.Refund
}

func (l modelRefundList) ListChargeRefunds(_ context.Context, charge string) ([]stripe.Refund, error) {
	if charge != l.refunds[0].Charge {
		return nil, fmt.Errorf("wrong refund lookup %s", charge)
	}
	return l.refunds, nil
}

func (m *billingModel) refundCard(step string, p *modelPayment) error {
	intent, charge := "pi_"+p.ref, "ch_"+p.ref
	m.fake.mu.Lock()
	m.fake.intents[intent] = p.ref
	m.fake.mu.Unlock()
	id, kind, want := step, "charge.refunded", 200
	switch step {
	case "early-refund", "refund-part":
		p.refunded = p.paid / 2
		p.latest = p.refunded
		id = "refund-part"
		if step == "early-refund" {
			want = 500
		}
	case "refund-all", "refund-month":
		p.latest = p.paid - p.refunded
		p.refunded = p.paid
	case "refund-failed":
		if p.latest == 0 {
			return errInvalidStep
		}
		p.failed = p.latest
		p.refunded -= p.failed
		kind = "refund.failed"
	case "late-refund":
		if p.refunded+p.failed == 0 {
			return errInvalidStep
		}
	}
	amount := p.refunded
	if step == "late-refund" {
		amount += p.failed
	}
	data := map[string]any{"id": charge, "payment_intent": intent, "amount_refunded": amount}
	if p.failed > 0 {
		id += "_after_failure"
		failed := stripe.Refund{ID: "re_failed", Charge: charge, PaymentIntent: intent, Amount: p.failed, Currency: "dkk", Status: "failed", FailureReason: "declined"}
		if step == "refund-failed" {
			data = map[string]any{"id": failed.ID, "charge": charge, "payment_intent": intent, "amount": p.failed, "currency": "dkk", "status": "failed", "failure_reason": failed.FailureReason}
		}
		original := *m.b.svc.cardBilling()
		billing := original
		list := modelRefundList{StripeAPI: original.Stripe, refunds: []stripe.Refund{failed}}
		if p.refunded > 0 {
			list.refunds = append(list.refunds, stripe.Refund{ID: "re_ok", Charge: charge, PaymentIntent: intent, Amount: p.refunded, Currency: "dkk", Status: "succeeded"})
		}
		billing.Stripe = list
		if err := m.b.svc.EnableCardBilling(billing); err != nil {
			return err
		}
		defer func() {
			if err := m.b.svc.EnableCardBilling(original); err != nil {
				m.t.Error(err)
			}
		}()
	}
	return m.stripeEvent(id+"_"+p.ref, kind, data, want)
}

func (m *billingModel) checkStripe() error {
	if !m.card {
		return nil
	}
	if p := m.payments["acceptance"]; !m.withdrawn && p != nil && !p.settled && p.refunded == p.paid && !strings.Contains(m.page, "Start card payment") {
		return fmt.Errorf("refund removed the option to pay the correct amount")
	}
	want := []int64{}
	if m.oneTime > 0 {
		want = append(want, m.oneTime)
	}
	if m.monthly > 0 {
		want = append(want, m.monthly)
	}
	if m.retried {
		want = append(want, m.oneTime)
	}
	sessions := m.fake.sessions()
	if len(sessions) != len(want) {
		return fmt.Errorf("got %d checkouts, want %d", len(sessions), len(want))
	}
	for i, s := range sessions {
		var total int64
		recurring := m.monthly > 0 && (i == 0 && m.oneTime == 0 || i == 1 && m.oneTime > 0)
		if recurring {
			if s.Get("mode") != "subscription" || s.Get("subscription_data[billing_cycle_anchor]") != strconv.FormatInt(m.first.Unix(), 10) || s.Get("subscription_data[proration_behavior]") != "none" {
				return fmt.Errorf("subscription must renew from %v without proration", m.first)
			}
		} else if s.Get("mode") != "payment" || s.Get("invoice_creation[enabled]") != "true" {
			return fmt.Errorf("one-time checkout lacks invoice")
		}
		rate := "txr_moms25"
		if m.vat == "eu-reverse" {
			rate = ""
			if s.Get("customer") != "cus_test_1" {
				return fmt.Errorf("reverse charge checkout %d uses a different customer", i)
			}
		}
		lines := map[string]int64{"": want[i]}
		for _, addon := range m.addons() {
			if (addon.id != "language") == recurring {
				lines[addon.id] = addon.amount * int64(addon.quantity)
				lines[""] -= lines[addon.id]
			}
		}
		for line := 0; ; line++ {
			key := fmt.Sprintf("line_items[%d]", line)
			if !s.Has(key + "[quantity]") {
				break
			}
			unit, err := strconv.ParseInt(s.Get(key+"[price_data][unit_amount]"), 10, 64)
			qty, e := strconv.ParseInt(s.Get(key+"[quantity]"), 10, 64)
			if err != nil || e != nil || qty < 1 || unit < 1 || s.Get(key+"[price_data][currency]") != "dkk" || s.Get(key+"[tax_rates][0]") != rate ||
				(s.Get(key+"[price_data][recurring][interval]") == "month") != recurring {
				return fmt.Errorf("checkout %d line %d has wrong amount, period or VAT", i, line)
			}
			addon := s.Get(key + "[price_data][product_data][metadata][portal_addon]")
			if unit*qty != lines[addon] {
				return fmt.Errorf("checkout %d line %q charges %d, want %d", i, addon, unit*qty, lines[addon])
			}
			delete(lines, addon)
			total += unit * qty
		}
		if total != want[i] {
			return fmt.Errorf("checkout %d charges %d, want %d", i, total, want[i])
		}
	}
	return m.checkCardPayments()
}

func (m *billingModel) checkCardPayments() error {
	rows, err := m.b.pool.Query(m.t.Context(), `WITH `+returnedCardMoney+`
 SELECT period,ref,gross,net,vat,state,mail,coalesce(r.minor,0) FROM (
 SELECT c.period,c.provider_ref AS ref,c.gross_minor AS gross,c.net_minor AS net,c.vat_minor AS vat,c.state,i.state AS mail
 FROM portal_order_charges c LEFT JOIN portal_invoice_mails i USING(order_id,period) WHERE c.order_id=$1
 UNION ALL SELECT period,reference,amount_minor,0,0,'unfunded','' FROM portal_card_money WHERE order_id=$1 AND kind='unfunded'
 ) payments LEFT JOIN returned r ON r.reference=payments.ref`, m.order)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	byRef := make(map[string]*modelPayment)
	for _, p := range m.payments {
		byRef[p.ref] = p
	}
	for rows.Next() {
		var period, ref, state, mail string
		var gross, net, vat, returned int64
		if err := rows.Scan(&period, &ref, &gross, &net, &vat, &state, &mail, &returned); err != nil {
			return err
		}
		p := byRef[ref]
		if p == nil || p.paid != gross || p.settled != (state == "settled") {
			return fmt.Errorf("unexpected %s card payment %s %d", state, ref, gross)
		}
		if returned != p.refunded {
			return fmt.Errorf("card payment %s returned %d, want %d", ref, returned, p.refunded)
		}
		delete(byRef, ref)
		if !p.settled {
			continue
		}
		count++
		tax := gross / 5
		if m.vat == "eu-reverse" {
			tax = 0
		}
		if p != m.payments[period] || vat != tax || net != gross-tax || mail != "sent" {
			return fmt.Errorf("wrong charge %s net %d VAT %d mail %s", period, net, vat, mail)
		}
		label, covers := "Accepted proposal", "one-time amount"
		if period != "acceptance" {
			month, _ := time.Parse("2006-01", period)
			label, covers = period, month.Format("January 2006")
		}
		status := "paid"
		if p.refunded == gross {
			status = "refunded"
		} else if p.refunded > 0 {
			status += ", " + modelMoney(p.refunded) + " refunded"
		}
		want := label + ": " + modelMoney(gross) + " — " + status
		_, suffix, ok := strings.Cut(m.page, want)
		if !ok || strings.HasPrefix(suffix, ",") {
			// #2091 owns the receipt still showing the pre-failure total.
			// Count only that exact mismatch. The ledger must already agree.
			before := label + ": " + modelMoney(gross) + " — refunded"
			if p.failed == 0 || p.refunded+p.failed != gross || !strings.Contains(m.page, before) {
				return fmt.Errorf("expected charge on receipt %q", want)
			}
			m.knownRefund = true
		}
		found := false
		for _, message := range m.invoiceBox.messages() {
			if strings.Contains(message.Body, "Payment for: "+covers+"\n") && strings.Contains(message.Body, "Amount: "+modelMoney(gross)+" ") &&
				message.Attachment != nil && string(message.Attachment.Data) == fmt.Sprintf("%s %s %d", fixturePDF, period, gross) {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("missing invoice mail for %s amount %d", period, gross)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(byRef) != 0 || len(m.invoiceBox.messages()) != count {
		return fmt.Errorf("%d missing payments, %d emails for %d invoices", len(byRef), len(m.invoiceBox.messages()), count)
	}
	first := ""
	for period, p := range m.payments {
		if p.settled && period != "acceptance" && (first == "" || period < first) {
			first = period
		}
	}
	if strings.Contains(m.page, `id="checkout-amount-monthly"`) {
		const prefix = "The first monthly payment covered "
		if first == "" && strings.Contains(m.page, prefix) || first != "" && !strings.Contains(m.page, prefix+`<time datetime="`+first+`">`+first+"</time>") {
			return fmt.Errorf("wrong first paid month, want %q", first)
		}
	}
	if len(m.payments) > 0 {
		return m.checkRefundFollowUp()
	}
	return nil
}

func (m *billingModel) checkRefundFollowUp() error {
	expected := map[string]int64{}
	if due := m.stripePaid() - m.owed; m.withdrawn && due > 0 {
		expected[""] = due
	}
	for _, p := range m.payments {
		if !p.settled && p.paid > p.refunded {
			expected[p.ref] = p.paid - p.refunded
		}
	}
	rows, err := m.b.pool.Query(m.t.Context(), "SELECT reference,minor FROM ("+paymentAttentionRows+") a WHERE kind<>'subscription'", m.b.f.issuer, "model-operator", "", proposalRequestID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		var amount int64
		if err := rows.Scan(&ref, &amount); err != nil {
			return err
		}
		if want, ok := expected[ref]; !ok || want != amount {
			return fmt.Errorf("operator refund %s %d, want %d", ref, amount, want)
		}
		delete(expected, ref)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(expected) > 0 {
		return fmt.Errorf("missing refund follow-up %v", expected)
	}
	return nil
}
