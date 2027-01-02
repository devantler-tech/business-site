package identity

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Catalogue prices in øre. Expected labels and arithmetic here deliberately
// do not come from the production order, discount or VAT helpers.
type modelLine struct {
	id, name string
	quantity int
	amount   int64
}

func (m *billingModel) addons() []modelLine {
	var lines []modelLine
	if m.units > 0 {
		name := "Extra language"
		if m.units > 1 {
			name += fmt.Sprintf(" × %d", m.units)
		}
		lines = append(lines, modelLine{"language", name, m.units, m.amount(150000)})
	}
	if m.statistics {
		lines = append(lines, modelLine{"statistics", "Visitor statistics", 1, m.amount(7500)})
	}
	if m.email {
		lines = append(lines, modelLine{"email", "Email sending", 1, m.amount(10000)})
	}
	return lines
}

func (m *billingModel) total() string {
	return modelMoney(m.oneTime) + " once and " + modelMoney(m.monthly) + " a month"
}

func (m *billingModel) review() error {
	query := url.Values{"lang": {"en"}}
	m.fake.items = make(map[string][]string)
	var items []string
	for _, a := range m.addons() {
		query.Add("addon", a.id)
		if a.quantity > 1 {
			query.Set("units-"+a.id, strconv.Itoa(a.quantity))
		}
		items = append(items, "<dt>"+a.name+"</dt><dd>"+modelMoney(a.amount*int64(a.quantity)))
		if a.id != "language" {
			m.fake.items["sub_1"] = append(m.fake.items["sub_1"], a.id)
		}
	}
	if len(items) > 0 {
		items = append(items, `<dd class="checkout-total">`+m.total())
	}
	if m.choice != "" {
		query.Set("pace", m.choice)
		items = append(items, "Monthly total with Pace</dt><dd class=\"checkout-total\">"+modelMoney(m.monthly+modelTiers[m.choice]))
	}
	if m.setup > 0 {
		items = append(items, "One-time price</dt><dd>"+modelMoney(m.amount(m.setup)))
	}
	if m.monthly > 0 {
		items = append(items, "Monthly price</dt><dd>"+modelMoney(m.amount(m.hosting)))
	}
	if m.discount > 0 {
		items = append(items, "Introductory discount</dt><dd>−"+modelMoney(m.discount), "One-time price with discount</dt><dd>"+modelMoney(m.amount(m.setup)-m.discount))
	}
	status, body, _ := m.b.request("GET", invoicePacePath+"?"+query.Encode(), nil, "")
	_, summary, _ := strings.Cut(body, `id="order-boundary"`)
	if status != 200 || !strings.Contains(summary, `/orders"`) {
		return fmt.Errorf("no order form, HTTP %d", status)
	}
	for _, item := range items {
		if !strings.Contains(summary, item) {
			return fmt.Errorf("checkout missing %q", item)
		}
	}
	m.form = workNativeForm(m.t, summary, "requests/"+proposalRequestID+"/orders")
	method := "invoice"
	if m.card {
		method = "card"
	}
	if !strings.Contains(summary, `name="collection" value="`+method+`"`) || (m.vat != "danish" && strings.Contains(summary, `name="collection" value="invoice"`)) {
		return fmt.Errorf("wrong collection choices for %s", m.vat)
	}
	m.form.Set("collection", method)
	return nil
}

func (m *billingModel) place(action string) error {
	form := m.form
	if action == "no-early-start" {
		if m.order != "" {
			return errInvalidStep
		}
		form = url.Values{}
		copyForm(form, m.form)
		form.Del("early_start")
	}
	status, _, _ := m.b.request("POST", invoicePacePath+"/orders", form, m.b.site.URL)
	if action == "no-early-start" {
		var changed bool
		if err := m.b.pool.QueryRow(m.t.Context(), `SELECT EXISTS(SELECT FROM portal_orders) OR EXISTS(SELECT FROM portal_mail_outbox)`).Scan(&changed); err != nil {
			return err
		}
		if status != 409 || changed || len(m.fake.sessions()) != 0 {
			return fmt.Errorf("missing early start consent, HTTP %d or side effects", status)
		}
		return nil
	}
	if status != 303 {
		return fmt.Errorf("order refused, HTTP %d", status)
	}
	if m.order == "" {
		return m.b.pool.QueryRow(m.t.Context(), "SELECT id FROM portal_orders").Scan(&m.order)
	}
	return nil
}

func (m *billingModel) checkOrder() error {
	var one, monthly, discount int64
	var vat, method string
	var first, placed time.Time
	var early bool
	var addons int
	err := m.b.pool.QueryRow(m.t.Context(), `SELECT o.one_time_minor,o.monthly_minor,o.vat_treatment,o.collection,o.monthly_from,
 o.placed_at,coalesce(o.early_start_at=o.placed_at,false),coalesce(l.discount_minor,0),
 (SELECT count(*) FROM portal_order_addons WHERE order_id=o.id)
 FROM portal_orders o LEFT JOIN portal_launch_places l ON l.order_id=o.id WHERE o.id=$1`, m.order).
		Scan(&one, &monthly, &vat, &method, &first, &placed, &early, &discount, &addons)
	if err != nil {
		return err
	}
	if one != m.oneTime || monthly != m.monthly || !early || !first.Equal(m.first) || method != m.form.Get("collection") || vat != m.vat || discount != m.discount || addons != len(m.addons()) {
		return fmt.Errorf("stored order %d/%d discount=%d VAT=%s start=%s early=%t addons=%d", one, monthly, discount, vat, first, early, addons)
	}
	rows, err := m.b.pool.Query(m.t.Context(), "SELECT kind,body FROM portal_mail_outbox WHERE order_id=$1", m.order)
	if err != nil {
		return err
	}
	defer rows.Close()
	m.mails = map[string]string{}
	for rows.Next() {
		var kind, body string
		if err := rows.Scan(&kind, &body); err != nil {
			return err
		}
		if m.mails[kind] != "" {
			return fmt.Errorf("repeated %s", kind)
		}
		m.mails[kind] = body
	}
	if err := rows.Err(); err != nil {
		return err
	}
	mail := m.mails["order-confirmation"]
	facts := []string{"Order: " + m.order, "Placed: " + placed.In(copenhagen).Format("2006-01-02 15:04")}
	if m.setup > 0 {
		facts = append(facts, "One-time price: "+modelMoney(m.amount(m.setup)-m.discount))
	}
	if m.discount > 0 {
		facts = append(facts, "25% introductory discount −"+modelMoney(m.discount))
	}
	if m.hosting > 0 {
		facts = append(facts, "Monthly price: "+modelMoney(m.amount(m.hosting)), m.first.Format("2006-01"))
	}
	if m.choice != "" {
		facts = append(facts, "Monthly total once Pace has started: "+modelMoney(m.monthly+modelTiers[m.choice]))
	}
	if m.vat == "eu-reverse" {
		facts = append(facts, "Reverse charge", "DE123456789")
	} else {
		facts = append(facts, "including VAT")
	}
	for _, a := range m.addons() {
		line := a.name + ": " + modelMoney(a.amount*int64(a.quantity))
		facts = append(facts, "Add-on: "+line)
		if !strings.Contains(m.page, "<dd>"+line) {
			return fmt.Errorf("receipt missing add-on %q", line)
		}
	}
	if addons > 0 {
		facts = append(facts, "Total: "+m.total())
	}
	for _, fact := range facts {
		if !strings.Contains(mail, fact) {
			return fmt.Errorf("confirmation missing %q", fact)
		}
	}
	if m.subscribed && !m.withdrawn {
		period := m.now.UTC().Format("2006-01")
		if !m.last.IsZero() {
			period = min(period, m.last.Format("2006-01"))
		}
		monthly = m.price(period)
	}
	for label, value := range map[string]int64{"One-time amount": one, "Monthly amount": monthly} {
		if value == 0 {
			continue
		}
		if !strings.Contains(m.page, label+"</dt><dd>"+modelMoney(value)) && !strings.Contains(m.page, label+" · "+modelMoney(value)) {
			return fmt.Errorf("receipt missing %s of %d", label, value)
		}
	}
	return nil
}
