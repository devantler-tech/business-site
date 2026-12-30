package identity

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
)

// The original order never includes Pace. Each change replaces the tier
// from its start month, and withdrawing it restores the prior agreement.
type modelPace struct {
	completed bool
	plans     []modelPlan
	provider  *modelPaceProvider
}

type modelPlan struct {
	tier      string
	start     time.Time
	total     int64
	withdrawn bool
	refundDue bool
}

var modelTiers = map[string]int64{"pace-slow": 50_000, "pace-medium": 150_000, "pace-fast": 300_000, "pace-none": 0}

func (m *billingModel) pacePrice(period string) int64 {
	var amount int64
	for _, plan := range m.pace.plans {
		if !plan.withdrawn && plan.start.Format("2006-01") <= period {
			amount = modelTiers[plan.tier]
		}
	}
	return amount
}

func (m *billingModel) paceSteps(r *rand.Rand) []string {
	var steps []string
	if m.card {
		steps = append(steps, "subscribe")
	}
	add := func(actions ...string) { steps = append(steps, actions...) }
	if m.statistics && r.IntN(3) == 0 {
		add("end-statistics")
	}
	if m.email && r.IntN(3) == 0 {
		add("end-email")
	}
	if m.choice != "" && r.IntN(5) == 0 {
		add("pace-none", "complete")
		if m.card {
			add("pace-month", "renew", "pace-month", "renew-next")
		} else {
			add("invoice", "invoice-next")
		}
		return steps
	}
	add("complete")
	if m.card {
		// A card ordered with the project starts Pace only after the
		// first hosting invoice, even with same-month completion.
		add("pace-month", "renew")
	}
	tiers := []string{"pace-slow", "pace-medium", "pace-fast"}
	tier := m.choice
	if tier == "" {
		tier = tiers[r.IntN(len(tiers))]
		if r.IntN(3) == 0 {
			add("pace-start-missing")
		}
		add(tier)
	}
	if !m.card {
		switch r.IntN(4) {
		case 0:
			add("pace-none")
		case 1:
			add("pace-withdraw")
		}
		add("invoice", "invoice-next")
		if r.IntN(2) == 0 {
			add("invoice-pay")
		}
		return steps
	}
	add("pace-sync")
	if r.IntN(5) == 0 {
		// Withdrawing a second purchase must not reopen an unpaid one,
		// even when both were for the same tier and start month.
		add("pace-withdraw", "pace-sync", tiers[r.IntN(len(tiers))], "pace-sync",
			"pace-month", "renew-next", "pace-withdraw", "pace-sync")
		return steps
	}
	if r.IntN(4) == 0 {
		add("pace-withdraw", "pace-sync", "pace-month", "renew-next")
		return steps
	}
	add("pace-month", "renew-next")
	if r.IntN(6) == 0 {
		add("customer-end", "renew-third")
		return steps
	}
	if r.IntN(6) == 0 {
		add("pace-end-near-renewal")
		return steps
	}
	if r.IntN(5) == 0 {
		// A withdrawal after the first paid month keeps that invoice
		// intact and restores the previous bill from the next renewal.
		add("pace-withdraw", "pace-sync", "pace-month", "renew-third")
		return steps
	}
	next := tiers[r.IntN(len(tiers))]
	if next == tier {
		next = "pace-none"
	}
	add(next, "pace-sync")
	if next != "pace-none" {
		switch r.IntN(4) {
		case 0:
			add("pace-none", "pace-sync")
		case 1:
			add("pace-withdraw", "pace-sync")
		}
	}
	add("pace-month", "renew-third")
	if r.IntN(2) == 0 {
		add("pace-month", "renew-fourth")
	}
	return steps
}

// Extend the existing card recorder with the third catalogue price.
type modelPaceProvider struct{ cardPaceRecorder }

func (p *modelPaceProvider) ResolvePacePrice(ctx context.Context, name, tier string, amount int64) (string, error) {
	if name == "Fast Pace" && tier == "pace-fast" && amount == 300_000 {
		return "price_fast", nil
	}
	return p.cardPaceRecorder.ResolvePacePrice(ctx, name, tier, amount)
}

func (m *billingModel) paceStep(action string) error {
	p := &m.pace
	if m.card && p.provider == nil {
		cfg := *m.b.svc.cardBilling()
		p.provider = &modelPaceProvider{cardPaceRecorder{StripeAPI: cfg.Stripe}}
		cfg.Stripe = p.provider
		if err := m.b.svc.EnableCardBilling(cfg); err != nil {
			return err
		}
	}
	switch action {
	case "complete":
		if p.completed {
			return errInvalidStep
		}
		const path = "/portal/operator/requests/" + proposalRequestID
		status, page, _ := m.operator.request(http.MethodGet, path+"?lang=en", nil, "")
		if status != 200 || !strings.Contains(page, path+`/order-completion"`) {
			return fmt.Errorf("completion form unavailable (%d)", status)
		}
		form := workNativeForm(m.t, page, "order-completion")
		if status, _, _ := m.operator.request(http.MethodPost, path+"/order-completion", form, m.operator.site.URL); status != 303 {
			return fmt.Errorf("completion status %d", status)
		}
		p.completed = true
		if m.choice != "" && len(p.plans) == 0 && (!m.card || m.subscribed && !m.now.Before(m.first)) {
			m.planPace(m.choice)
		}
		return nil
	case "pace-month", "pace-sync":
		if !m.card || !m.subscribed {
			return errInvalidStep
		}
		if action == "pace-month" {
			now := m.now.UTC()
			m.now = time.Date(now.Year(), now.Month()+1, 1, 1, 0, 0, 0, time.UTC)
			if m.now.Before(m.first) {
				m.now = m.first.Add(time.Hour)
			}
		}
		if m.choice != "" && p.completed && len(p.plans) == 0 && !m.now.Before(m.first) {
			m.planPace(m.choice)
		}
		return m.syncModelPace()
	case "pace-end-near-renewal":
		if !m.card || m.pacePrice(m.now.UTC().Format("2006-01")) == 0 {
			return errInvalidStep
		}
		now := m.now.UTC()
		m.now = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Add(-6 * time.Minute)
		return m.changeModelPace(action)
	case "pace-withdraw":
		if len(p.plans) == 0 {
			return errInvalidStep
		}
		last := &p.plans[len(p.plans)-1]
		if last.withdrawn || last.tier == "pace-none" {
			return errInvalidStep
		}
		if !strings.Contains(m.page, `/pace-change/withdrawal"`) {
			return fmt.Errorf("missing withdrawal for %s", last.tier)
		}
		form := workNativeForm(m.t, m.page, "pace-change/withdrawal")
		form.Set("name", "Fixture Buyer")
		if status, _, _ := m.b.request(http.MethodPost, invoicePacePath+"/pace-change/withdrawal", form, m.b.site.URL); status != 303 {
			return fmt.Errorf("Pace withdrawal status %d", status)
		}
		last.withdrawn = true
		if m.card {
			last.refundDue = m.stripePaidPeriod(last.start.Format("2006-01")) == last.total
			return m.checkPaceRefunds()
		}
		return nil
	default:
		return m.changeModelPace(action)
	}
}

func (m *billingModel) checkPaceRefunds() error {
	want := 0
	for _, plan := range m.pace.plans {
		if plan.refundDue {
			want++
		}
	}
	status, page, _ := m.operator.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if got := strings.Count(page, "Refund what was paid for Pace"); status != 200 || got != want {
		return fmt.Errorf("operator got %d Pace refund reminders (%d), want %d", got, status, want)
	}
	return nil
}

func (m *billingModel) planPace(tier string) modelPlan {
	start := m.first
	if m.card {
		now := m.now.UTC()
		start = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		if tier != "pace-none" && !now.Before(start.Add(-7*time.Minute)) {
			start = start.AddDate(0, 1, 0)
		}
	}
	plan := modelPlan{tier: tier, start: start, total: m.basePrice(start.Format("2006-01")) + modelTiers[tier]}
	m.pace.plans = append(m.pace.plans, plan)
	return plan
}

func (m *billingModel) changeModelPace(action string) error {
	tier := action
	lateEnd := action == "pace-end-near-renewal"
	if lateEnd {
		tier = "pace-none"
	}
	refuse := action == "pace-start-missing"
	if refuse {
		tier = "pace-slow"
	}
	if _, ok := modelTiers[tier]; !ok {
		return errInvalidStep
	}
	if tier == "pace-none" {
		if len(m.pace.plans) == 0 && m.choice == "" {
			return errInvalidStep
		}
	} else if !m.pace.completed || m.card && (!m.subscribed || m.now.Before(m.first)) {
		return errInvalidStep
	}
	status, page, _ := m.b.request(http.MethodGet, invoicePacePath+"?lang=en&pace="+tier, nil, "")
	if status != 200 || !strings.Contains(page, invoicePacePath+`/pace-change"`) {
		return fmt.Errorf("missing %s review (%d)", tier, status)
	}
	plan := m.planPace(tier)
	var current int64
	if m.card && !m.now.Before(m.first) {
		current = m.stripePaidPeriod(m.now.UTC().Format("2006-01"))
	}
	review := strings.Join(strings.Fields(page), " ")
	// #2091 owns the seven-minute card cutoff. Count precisely that
	// discrepancy, while still checking both amounts on the review.
	label := func(start time.Time) string {
		return `<time datetime="` + start.Format("2006-01") + `">` + start.Format("January 2006") + "</time>"
	}
	if lateEnd && !strings.Contains(review, label(plan.start)) && strings.Contains(review, label(plan.start.AddDate(0, 1, 0))) {
		m.knownPace = true
		plan.start = plan.start.AddDate(0, 1, 0)
	}
	for _, fact := range []string{
		"This month incl. VAT</dt> <dd>" + modelMoney(current) + "</dd>",
		"New monthly total incl. VAT</dt> <dd>" + modelMoney(plan.total) + "</dd>",
		label(plan.start),
	} {
		if !strings.Contains(review, fact) {
			return fmt.Errorf("%s review missing %q", tier, fact)
		}
	}
	if lateEnd {
		m.pace.plans = m.pace.plans[:len(m.pace.plans)-1]
		return nil
	}
	form := workNativeForm(m.t, page, "pace-change")
	want := http.StatusSeeOther
	if refuse {
		form.Del("early_start")
		want = http.StatusConflict
		m.pace.plans = m.pace.plans[:len(m.pace.plans)-1]
	}
	if status, _, headers := m.b.request(http.MethodPost, invoicePacePath+"/pace-change", form, m.b.site.URL); status != want || strings.Contains(headers.Get("Location"), "pace-review=changed") {
		return fmt.Errorf("Pace review %s status %d, want %d", action, status, want)
	}
	return nil
}

func (m *billingModel) syncModelPace() error {
	provider := m.pace.provider
	before := len(provider.calls)
	if err := m.b.svc.SyncCardPace(m.t.Context()); err != nil {
		return err
	}
	now := m.now.UTC()
	renewal := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	period := renewal.Format("2006-01")
	want := m.basePrice(period) + m.pacePrice(period)
	if len(provider.calls) > before+1 {
		return fmt.Errorf("Stripe received %d changes for %s", len(provider.calls)-before, period)
	}
	if len(provider.calls) == 0 {
		if m.pacePrice(period) != 0 {
			return fmt.Errorf("Stripe missed %s change", period)
		}
		return nil
	}
	change := provider.calls[len(provider.calls)-1]
	var gross int64
	for _, line := range change.After {
		gross += line.AmountMinor
	}
	if gross != want || change.Order != m.order || change.Subscription != "sub_1" || len(provider.calls) > before && !change.RenewAt.Equal(renewal) {
		return fmt.Errorf("Stripe renewal %s at %d, want %s at %d", change.RenewAt.Format("2006-01"), gross, period, want)
	}
	return nil
}

func (m *billingModel) checkPace(page string) error {
	if !m.pace.completed && len(m.pace.plans) == 0 {
		return nil
	}
	rows, err := m.b.pool.Query(m.t.Context(), `SELECT p.addon_id,p.addon_minor,p.monthly_minor,p.effective_month,p.mail_body,w.mail_body,p.early_start_at=p.accepted_at OR p.addon_id='pace-none'
 FROM portal_pace_agreements p LEFT JOIN portal_pace_withdrawals w ON w.change_id=p.id
 WHERE p.order_id=$1 ORDER BY p.accepted_at`, m.order)
	if err != nil {
		return err
	}
	defer rows.Close()
	for _, plan := range m.pace.plans {
		var tier, body string
		var amount, total int64
		var start time.Time
		var withdrawal *string
		var consent bool
		if !rows.Next() {
			return fmt.Errorf("missing %s agreement", plan.tier)
		}
		if err := rows.Scan(&tier, &amount, &total, &start, &body, &withdrawal, &consent); err != nil {
			return err
		}
		label := plan.start.Format("January 2006")
		if tier != plan.tier || amount != modelTiers[plan.tier] || total != plan.total || !start.Equal(plan.start) || !consent || (withdrawal != nil) != plan.withdrawn {
			return fmt.Errorf("Pace %s %d monthly %d in %s, want %+v", tier, amount, total, start, plan)
		}
		if !strings.Contains(body, label) || !strings.Contains(body, modelMoney(total)) || amount > 0 && !strings.Contains(body, modelMoney(amount)) || withdrawal != nil && !strings.Contains(*withdrawal, m.order) {
			return fmt.Errorf("Pace email disagrees with %s agreement in %s", tier, label)
		}
	}
	if rows.Next() {
		return fmt.Errorf("duplicate Pace agreement")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := len(m.pace.plans) - 1; i >= 0; i-- {
		plan := m.pace.plans[i]
		if plan.withdrawn {
			continue
		}
		if plan.start.After(m.now) {
			fact := "starts in " + plan.start.Format("January 2006") + " at " + modelMoney(modelTiers[plan.tier])
			if plan.tier == "pace-none" {
				// Before the first card renewal there is no running
				// plan to end. Only the waiting choice disappears.
				if m.card && m.now.Before(m.first) {
					if strings.Contains(page, "You ordered ") || len(m.pace.provider.calls) > 0 {
						return fmt.Errorf("a cancelled Pace choice survived before the first card renewal")
					}
					break
				}
				fact = "Pace ends from " + plan.start.Format("January 2006") + ". Your monthly total from then is " + modelMoney(plan.total)
			}
			if !strings.Contains(page, fact) {
				return fmt.Errorf("Pace receipt missing %q", fact)
			}
		}
		break
	}
	return nil
}
