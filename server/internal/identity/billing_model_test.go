package identity

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A seed always gives the same steps. Run more of them, one range at a time, on
// the disposable fixture to stay inside the ordinary 90s test bound, e.g.
//
//	go test -p=1 -count=1 -timeout=90s -run '^TestCustomerBillingHistories$' . -args -billing-seed=128 -billing-count=32
var (
	billingSeed    = flag.Uint64("billing-seed", 0, "first billing sequence")
	billingCount   = flag.Int("billing-count", 0, "number of consecutive sequences (default: small mixed sample)")
	errInvalidStep = errors.New("missing prerequisite")
)

type billingCase struct {
	setup, hosting                  int64
	vat                             string
	card, launch, statistics, email bool
	units                           int
	choice                          string
}

type billingModel struct {
	billingCase
	t                          *testing.T
	b, operator                *browserFixture
	owner                      *pgxpool.Pool
	fake                       *fakeStripe
	numina                     *fakeNumina
	cfg                        InvoiceBilling
	form                       url.Values
	order, page                string
	now, first, last           time.Time
	ends                       map[string]time.Time
	endMail                    map[string][]string
	mails                      map[string]string
	oneTime, monthly, discount int64
	taken, takenSteps          int
	withdrawn, settled         bool
	knownRefund, knownPace     bool
	owed                       int64
	stripeLedger
	invoice modelInvoice
	pace    modelPace
}

func (m *billingModel) amount(inclusive int64) int64 {
	if m.vat == "eu-reverse" {
		return inclusive * 4 / 5
	}
	return inclusive
}

func (m *billingModel) basePrice(period string) int64 {
	price := m.monthly
	for addon, last := range m.ends {
		if period > last.Format("2006-01") {
			if addon == "statistics" {
				price -= m.amount(7500)
			} else {
				price -= m.amount(10000)
			}
		}
	}
	return price
}

func (m *billingModel) price(period string) int64 {
	return m.basePrice(period) + m.pacePrice(period)
}

func modelMoney(minor int64) string {
	digits := strconv.FormatInt(minor/100, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if minor%100 != 0 {
		digits += fmt.Sprintf(".%02d", minor%100)
	}
	return digits + " DKK"
}

// An accepted proposal and sessions are expensive. Share only those inputs
// within a block. Every replay gets clean billing tables and fresh providers.
const proposalBlock = 32

func modelProposal(block uint64) billingCase {
	c := billingCase{vat: []string{"danish", "danish", "eu-private", "eu-reverse"}[block%4]}
	switch block / 4 % 3 {
	case 0:
		c.setup = 1500000
	case 1:
		c.hosting = 80000
	case 2:
		c.setup, c.hosting = 1500000, 80000
	}
	// A negotiated price exercises whole-krone discount rounding. Abroad
	// every price, including the discount, must remain whole without VAT.
	if block/12%2 != 0 && c.vat == "danish" {
		if c.setup > 0 {
			c.setup = 299500
		}
		if c.hosting > 0 {
			c.hosting = 9900
		}
	}
	return c
}

func (c billingCase) generate(seed uint64) (*billingModel, []string) {
	r := rand.New(rand.NewPCG(seed, 2094))
	c.card = c.vat != "danish" || r.IntN(2) == 0
	c.launch = r.IntN(2) == 0
	// A hosting-only offer can still have a one-time language add-on.
	if c.setup > 0 || seed%4 == 0 {
		c.units = r.IntN(6)
	}
	if c.hosting > 0 {
		c.statistics, c.email = r.IntN(2) == 0, r.IntN(2) == 0
	}
	tryPace := c.vat == "danish" && c.hosting > 0 && r.IntN(3) == 0
	if tryPace && r.IntN(2) == 0 {
		c.choice = []string{"pace-slow", "pace-medium", "pace-fast"}[r.IntN(3)]
	}
	m := &billingModel{billingCase: c, ends: map[string]time.Time{}}
	if c.launch && c.hosting > 0 && c.setup > 0 {
		m.taken = []int{0, 49, 50}[seed%3]
		if m.taken < 50 {
			m.discount = m.amount((c.setup/100 + 2) / 4 * 100)
		}
	}
	m.oneTime = m.amount(c.setup+int64(c.units)*150000) - m.discount
	m.monthly = m.amount(c.hosting)
	if c.statistics {
		m.monthly += m.amount(7500)
	}
	if c.email {
		m.monthly += m.amount(10000)
	}
	var actions []string
	if c.vat == "danish" && seed%17 == 0 {
		actions = append(actions, "outside-eu")
	}
	if m.taken == 49 && seed%2 == 0 {
		actions = append(actions, "launch-ended")
	}
	if r.IntN(4) == 0 {
		actions = append(actions, "no-early-start")
	}
	actions = append(actions, "order")
	if r.IntN(5) == 0 {
		actions = append(actions, "order-again")
	}
	if tryPace {
		return m, append(actions, m.paceSteps(r)...)
	}
	if c.card && c.hosting > 0 && (seed%13 == 0 || seed%11 == 0) {
		if m.oneTime > 0 {
			actions = append(actions, "pay")
		}
		if seed%11 == 0 {
			actions = append(actions, "subscribe")
			if c.statistics {
				actions = append(actions, "end-statistics")
			}
			return m, append(actions, "first-month", "renew", []string{"customer-end", "operator-end"}[r.IntN(2)], "replay-renew", "renew-next")
		}
		return m, append(actions, "stripe-stop", "subscribe", "renew", "stripe-stop", "stripe-stop", "renew-next")
	}
	var payments []string
	if m.card {
		payments = m.stripeSteps(r)
	} else {
		payments = append(payments, "invoice")
		if r.IntN(2) == 0 {
			payments = append(payments, "invoice-fail")
		}
		if r.IntN(2) == 0 {
			payments = append(payments, "invoice-pay")
		}
	}
	var ending []string
	if c.hosting > 0 {
		if c.statistics && r.IntN(2) == 0 {
			ending = append(ending, "end-statistics")
		}
		if c.email && r.IntN(2) == 0 {
			ending = append(ending, "end-email")
		}
		r.Shuffle(len(ending), func(i, j int) { ending[i], ending[j] = ending[j], ending[i] })
	}
	switch r.IntN(4) {
	case 0, 1:
		if c.hosting > 0 {
			ending = append(ending, []string{"customer-end", "operator-end", "operator-notice"}[r.IntN(3)])
		}
	case 2:
		ending = append(ending, "withdraw")
		if r.IntN(2) == 0 {
			ending = append(ending, "settle")
		}
	}
	// Don't attempt a fresh checkout after withdrawal. Renewals delivered
	// after an end can still have been issued by the provider.
	earliest := slices.Index(payments, "retry") + 1
	at := earliest + r.IntN(len(payments)-earliest+1)
	actions = append(actions, payments[:at]...)
	actions = append(actions, ending...)
	actions = append(actions, payments[at:]...)
	if !c.card && c.hosting > 0 {
		actions = append(actions, "invoice-next")
		if r.IntN(2) == 0 {
			actions = append(actions, "invoice-pay", "invoice-next")
		}
	}
	return m, actions
}

func TestCustomerBillingHistories(t *testing.T) {
	if *billingCount < 0 {
		t.Fatal("negative sequence count")
	}
	if *billingCount == 0 && *billingSeed == 0 {
		// Exercise all three proposal shapes, both collection methods and
		// VAT treatments including reverse charge in an ordinary suite run.
		for _, seed := range []uint64{0, 64, 74, 138, 154, 256, 309, 352} {
			runBillingRange(t, seed, 1)
		}
		return
	}
	runBillingRange(t, *billingSeed, max(1, *billingCount))
}

func runBillingRange(t *testing.T, start uint64, count int) {
	seed := start
	var refunds, latePace int
	for remaining := count; remaining > 0; {
		block := seed / proposalBlock
		size := min(remaining, proposalBlock-int(seed%proposalBlock))
		ok := t.Run(fmt.Sprint(block), func(t *testing.T) {
			c := modelProposal(block)
			b, _ := cardOrderWithoutCountryFixture(t, c.setup, c.hosting)
			owner := migrationDB(t)
			var version int
			if err := b.pool.QueryRow(t.Context(), "SELECT current_setting('server_version_num')::int/10000").Scan(&version); err != nil || version != 17 {
				t.Fatal("billing model requires the disposable PostgreSQL 17 fixture")
			}
			flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-card-pace", "portal-pace-purchases", "portal-eu-sales")
			setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true, true, true, true})
			if err := b.svc.EnableEUSales(&fixtureVATRegister{}); err != nil {
				t.Fatal(err)
			}
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
				t.Fatal(err)
			}
			switch c.vat {
			case "eu-reverse":
				mustSaveBilling(t, b, germanCompany)
			case "eu-private":
				mustSaveBilling(t, b, germanPrivate)
			}
			customer := b.client
			op := triageSignIn(t, b, "model-operator", "operator-workspace", "operator")
			operator := &browserFixture{t: t, client: op, site: b.site, svc: b.svc, pool: b.pool}
			b.client = customer
			for range size {
				m, steps := c.generate(seed)
				m.endMail = map[string][]string{}
				if !t.Run(fmt.Sprint(seed), func(t *testing.T) {
					m.t, m.b, m.operator, m.owner = t, b, operator, owner
					if err := m.walk(steps); err != nil {
						t.Fatalf("billing seed=%d case=%+v steps=%v: %v", seed, m.billingCase, steps[:m.takenSteps], err)
					}
				}) {
					t.FailNow()
				}
				if m.knownRefund {
					refunds++
				}
				if m.knownPace {
					latePace++
				}
				seed++
			}
		})
		if !ok {
			return
		}
		remaining -= size
	}
	t.Logf("passed %d sequences starting at seed %d, known #2091 discrepancies: %d refund receipts, %d Pace reviews", count, start, refunds, latePace)
}

func (m *billingModel) walk(actions []string) error {
	t, b := m.t, m.b
	fixtureExec(t, m.owner, `
 DELETE FROM portal_card_money; DELETE FROM portal_charge_reversals;
 DELETE FROM portal_card_cancellations; DELETE FROM portal_order_ends;
 DELETE FROM portal_addon_removals; DELETE FROM portal_addon_ends; DELETE FROM portal_order_addons;
 DELETE FROM portal_launch_places; DELETE FROM portal_mail_deliveries; DELETE FROM portal_mail_outbox;
 DELETE FROM portal_withdrawal_settlements; DELETE FROM portal_order_completions;
 DELETE FROM portal_withdrawal_cancellations; DELETE FROM portal_order_withdrawals;
 DELETE FROM portal_card_refund_observations; DELETE FROM portal_stripe_events;
 DELETE FROM portal_card_checkouts; DELETE FROM portal_invoice_mails;
 DELETE FROM portal_order_charges; DELETE FROM portal_orders; DELETE FROM portal_numina_contacts;`)
	if m.launch {
		withLaunch(t, 50)
		if m.taken > 0 {
			fixtureExec(t, m.owner, `INSERT INTO portal_launch_places(place,percent,list_minor,discount_minor)
 SELECT n,25,600000,150000 FROM generate_series(1,$1::int) n`, m.taken)
		}
	}
	m.numina, m.cfg = newFakeNumina(t)
	b.svc.LinkBillingContactReader(m.cfg.Numina)
	m.fake = cardBillingFixture(t, b)
	m.now = time.Now()
	cfg := *b.svc.cardBilling()
	cfg.Now = func() time.Time { return m.now }
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		return err
	}
	local := m.now.In(copenhagen)
	m.first = time.Date(local.Year(), local.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	if err := m.review(); err != nil {
		return err
	}
	for i, a := range actions {
		m.takenSteps = i + 1
		if m.order == "" && a != "order" && a != "no-early-start" && a != "outside-eu" && a != "launch-ended" {
			return errInvalidStep
		}
		if err := m.act(a); err != nil {
			return fmt.Errorf("%s: %w", a, err)
		}
		if m.order != "" {
			if err := m.check(); err != nil {
				return fmt.Errorf("%s: %w", a, err)
			}
		}
		m.now = m.now.Add(time.Second)
	}
	return nil
}

func (m *billingModel) act(action string) error {
	switch {
	case action == "first-month":
		if !m.subscribed {
			return errInvalidStep
		}
		m.now = m.first.Add(time.Hour)
		return nil
	case action == "launch-ended":
		fixtureExec(m.t, m.owner, `INSERT INTO portal_launch_places(place,percent,list_minor,discount_minor) VALUES(50,25,600000,150000)`)
		status, _, h := m.b.request("POST", invoicePacePath+"/orders", m.form, m.b.site.URL)
		var placed bool
		if err := m.b.pool.QueryRow(m.t.Context(), "SELECT EXISTS(SELECT FROM portal_orders)").Scan(&placed); err != nil {
			return err
		}
		if status != 303 || !strings.Contains(h.Get("Location"), "launch=ended") || placed || len(m.fake.sessions()) > 0 {
			return fmt.Errorf("a changed launch price needs a new review")
		}
		m.oneTime += m.discount
		m.discount = 0
		return m.review()
	case action == "outside-eu":
		mustSaveBilling(m.t, m.b, outsideEUOnly)
		page := receipt(m.t, m.b, "en")
		status, _, h := m.b.request("POST", invoicePacePath+"/orders", m.form, m.b.site.URL)
		mustSaveBilling(m.t, m.b, nil)
		if strings.Contains(page, `name="collection"`) || !strings.Contains(page, "separate assessment") || status != 303 || !strings.Contains(h.Get("Location"), "vat=changed") || len(m.fake.sessions()) != 0 || m.numina.contactCreates != 0 {
			return fmt.Errorf("a non-EU project needs separate assessment before ordering")
		}
		return m.review()
	case action == "order" || action == "order-again" || action == "no-early-start":
		return m.place(action)
	case strings.HasPrefix(action, "invoice"):
		return m.invoiceStep(action)
	case strings.HasPrefix(action, "pace-") || action == "complete":
		return m.paceStep(action)
	case strings.HasPrefix(action, "end-") || strings.HasPrefix(action, "operator-") || action == "customer-end" || action == "withdraw" || action == "settle":
		return m.end(action)
	default:
		return m.stripeStep(action)
	}
}

func (m *billingModel) check() error {
	status, page, _ := m.b.request("GET", invoicePacePath+"?lang=en", nil, "")
	if status != 200 {
		return fmt.Errorf("receipt HTTP %d", status)
	}
	m.page = page
	if err := m.checkOrder(); err != nil {
		return err
	}
	if err := m.checkEnd(); err != nil {
		return err
	}
	if err := m.checkPace(page); err != nil {
		return err
	}
	if m.card {
		return m.checkStripe()
	}
	return m.checkInvoices()
}
