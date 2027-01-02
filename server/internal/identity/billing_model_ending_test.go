package identity

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (m *billingModel) end(step string) error {
	if m.withdrawn && step != "settle" || !m.last.IsZero() {
		return errInvalidStep
	}
	now := m.now.UTC()
	if !m.card {
		now = m.now.In(copenhagen)
	}
	last := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	b, page, path := m.b, m.page, invoicePacePath
	if step == "settle" || strings.HasPrefix(step, "operator-") {
		b = m.operator
		path = "/portal/operator/requests/" + proposalRequestID
		status, body, _ := b.request("GET", path+"?lang=en", nil, "")
		if status != 200 {
			return fmt.Errorf("operator page: %d", status)
		}
		page = body
	}
	var form url.Values
	switch step {
	case "withdraw":
		if !strings.Contains(page, withdrawalPath+`"`) {
			return fmt.Errorf("missing withdrawal form")
		}
		form = workNativeForm(m.t, page, "requests/"+proposalRequestID+"/withdrawal")
		form.Set("name", "Fixture Buyer")
		path = withdrawalPath
		m.withdrawn = true
		m.endMail["withdrawal-receipt"] = []string{"Name: Fixture Buyer", "within 14 days"}
	case "settle":
		if !m.withdrawn {
			return errInvalidStep
		}
		m.settled = true
		m.owed = (m.oneTime + m.monthly) / 400 * 100
		path = settlementPath
		if !strings.Contains(page, path+`"`) {
			return fmt.Errorf("missing settlement form")
		}
		form = workNativeForm(m.t, page, "withdrawal-settlement")
		form.Set("owed_dkk", strconv.FormatInt(m.owed/100, 10))
	case "end-statistics", "end-email":
		id := strings.TrimPrefix(step, "end-")
		if !strings.Contains(page, `&amp;end=`+id+`"`) {
			return fmt.Errorf("missing %s end", id)
		}
		form, page = addonEndForm(m.t, b, id)
		path += "/addon-end"
		m.ends[id] = last
		amount := m.amount(7500)
		if id == "email" {
			amount = m.amount(10000)
		}
		left := m.price(last.AddDate(0, 1, 0).Format("2006-01"))
		if !strings.Contains(page, modelMoney(amount)+" per month stops after "+last.Format("2006-01")+". The remaining monthly amount is "+modelMoney(left)) {
			return fmt.Errorf("wrong end review for %s", id)
		}
		m.endMail["addon-end:"+id] = append(m.lastPayment(last, amount), "continue at "+modelMoney(left))
	case "customer-end", "operator-end", "operator-notice":
		query := "?lang=en&end=hosting"
		if step == "operator-notice" {
			last = last.AddDate(0, 1, 0)
		}
		if step != "customer-end" {
			query += "&last_month=" + monthPeriod(last)
		}
		page = mustPage(m.t, b, path+query)
		path += "/order-end"
		if !strings.Contains(page, path+`"`) {
			return fmt.Errorf("missing end form")
		}
		form = workNativeForm(m.t, page, "requests/"+proposalRequestID+"/order-end")
		m.last = last
		amount := m.price(last.AddDate(0, 1, 0).Format("2006-01"))
		if step == "customer-end" && !strings.Contains(page, modelMoney(amount)+" per month stops after "+last.Format("2006-01")) {
			return fmt.Errorf("wrong hosting end review")
		}
		m.endMail["billing-end"] = m.lastPayment(last, amount)
	default:
		return errInvalidStep
	}
	if code, _, h := b.request("POST", path, form, b.site.URL); code != 303 || strings.Contains(h.Get("Location"), "changed") {
		return fmt.Errorf("end request HTTP %d", code)
	}
	return nil
}

func (m *billingModel) lastPayment(last time.Time, amount int64) []string {
	if last.Before(m.first) {
		return []string{"before the first monthly payment"}
	}
	if m.card && !m.subscribed {
		return []string{"ends after " + last.Format("January 2006")}
	}
	return []string{"last month you pay for is " + last.Format("January 2006"), "no longer pay " + modelMoney(amount)}
}

func (m *billingModel) checkEnd() error {
	if len(m.mails) != len(m.endMail)+1 {
		return fmt.Errorf("got %d order emails, expected %d", len(m.mails), len(m.endMail)+1)
	}
	for kind, facts := range m.endMail {
		for _, fact := range facts {
			if !strings.Contains(m.mails[kind], fact) {
				return fmt.Errorf("%s missing %q", kind, fact)
			}
		}
	}
	if !m.last.IsZero() && !strings.Contains(m.page, "Monthly billing ends</dt><dd>after "+m.last.Format("2006-01")) {
		return fmt.Errorf("wrong last billed month")
	}
	for id, last := range m.ends {
		if !strings.Contains(m.page, "ended after "+last.Format("2006-01")) {
			return fmt.Errorf("wrong end date for %s", id)
		}
		if m.subscribed && !slices.Contains(m.fake.removed, "si_"+id) {
			return fmt.Errorf("%s still billed by Stripe", id)
		}
		period := last.AddDate(0, 1, 0).Format("2006-01")
		if !m.withdrawn && m.last.IsZero() && !strings.Contains(m.page, "Monthly amount from "+period+"</dt><dd>"+modelMoney(m.price(period))) {
			return fmt.Errorf("missing reduced price after %s", id)
		}
	}
	if m.withdrawn {
		var at time.Time
		var owed *int64
		err := m.b.pool.QueryRow(m.t.Context(), `SELECT withdrawn_at,owed_minor FROM portal_order_withdrawals LEFT JOIN portal_withdrawal_settlements USING(order_id) WHERE order_id=$1`, m.order).Scan(&at, &owed)
		if err != nil {
			return err
		}
		if !strings.Contains(m.mails["withdrawal-receipt"], at.In(copenhagen).Format("2006-01-02 15:04")) || (owed != nil) != m.settled {
			return fmt.Errorf("wrong withdrawal receipt or settlement")
		}
		if m.settled {
			paid := m.invoicePaid() + m.stripePaid()
			if *owed != m.owed || !strings.Contains(m.page, "You pay "+modelMoney(m.owed)+" for the work done") || strings.Contains(m.page, "the rest is refunded") != (paid > m.owed) {
				return fmt.Errorf("withdrawal should retain %d from %d", m.owed, paid)
			}
		}
	}
	if m.card {
		cancels := stripeCancels(m.fake)
		if m.subscribed && (m.withdrawn || !m.last.IsZero() && m.endMail["card-stopped"] == nil) {
			at := m.last.AddDate(0, 1, 0)
			if m.withdrawn {
				at = m.first
			}
			if len(cancels) != 1 || cancels[0].Get("cancel_at") != strconv.FormatInt(at.Unix(), 10) {
				return fmt.Errorf("expected one cancellation at %s", at)
			}
		} else if len(cancels) != 0 {
			return fmt.Errorf("unexpected cancellation")
		}
	}
	return nil
}
