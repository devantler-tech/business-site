package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5/pgxpool"
)

// checkoutProbe runs before Stripe prepares a page, and can lose one reply.
type checkoutProbe struct {
	StripeAPI
	during func(context.Context) error
	lost   bool
}

func (p *checkoutProbe) CreateCheckout(ctx context.Context, key string, checkout stripe.Checkout) (stripe.Session, error) {
	if err := p.during(ctx); err != nil {
		return stripe.Session{}, err
	}
	created, err := p.StripeAPI.CreateCheckout(ctx, key, checkout)
	if p.lost {
		p.lost = false
		return stripe.Session{}, context.DeadlineExceeded
	}
	return created, err
}

// orderWithoutPages is a saved card order for which Stripe refused every page.
func orderWithoutPages(t *testing.T, oneTime, monthly int64) (*browserFixture, *fakeStripe) {
	t.Helper()
	b, fake := cardOrderFixture(t, oneTime, monthly)
	fake.taxRate["active"] = false
	placeCardOrder(t, b)
	fake.mu.Lock()
	fake.taxRate["active"] = true
	fake.mu.Unlock()
	if fixtureOrderCount(t, b) != 1 || len(fake.sessions()) != 0 {
		t.Fatal("expected an order with no payment page")
	}
	return b, fake
}

// restartedCardWorker is a new portal process, started some time after the order.
func restartedCardWorker(t *testing.T, b *browserFixture, pool *pgxpool.Pool, api StripeAPI, after time.Duration) *Foundation {
	t.Helper()
	worker := New(pool, b.f.broker, b.flags.NewClient())
	worker.LinkBillingContactReader(b.svc.billingContactReader())
	cfg := *b.svc.cardBilling()
	cfg.Stripe, cfg.Now = api, func() time.Time { return time.Now().Add(after) }
	if err := worker.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	worker.portal.Store(b.svc.portal.Load())
	return worker
}

// TestCardWorkerPreparesAPageTheOrderNeverGot: an order is saved before Stripe is
// asked for anything, so the customer doesn't have to submit it again. Only the
// customer replaces a page that has expired.
func TestCardWorkerPreparesAPageTheOrderNeverGot(t *testing.T) {
	b, fake := orderWithoutPages(t, 299500, 12500)
	api := b.svc.cardBilling().Stripe
	expect := func(what string, worker *Foundation, want int) {
		t.Helper()
		if err := worker.syncCardRecovery(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := len(fake.sessions()); n != want {
			t.Fatalf("%s: %d payment pages, want %d", what, n, want)
		}
	}
	worker := restartedCardWorker(t, b, b.pool, api, 3*time.Minute)
	expect("the customer's own request may still be running", b.svc, 0)
	expect("a day later, the customer decides", restartedCardWorker(t, b, b.pool, api, 25*time.Hour), 0)
	cardFlags(t, b, false)
	expect("card payment is switched off", worker, 0)
	cardFlags(t, b, true)
	refused := errors.New("no second page yet")
	half := &checkoutProbe{StripeAPI: api, during: func(context.Context) error {
		if len(fake.sessions()) > 0 {
			return refused
		}
		return nil
	}}
	if err := restartedCardWorker(t, b, b.pool, half, 3*time.Minute).syncCardRecovery(t.Context()); !errors.Is(err, refused) {
		t.Fatalf("the second page was not refused: %v", err)
	}
	if !strings.Contains(receipt(t, b, "en"), "/c/pay/cs_test_1") {
		t.Fatal("the first page was lost with the second")
	}
	mustSend(t, b, "evt_expire", "checkout.session.expired", map[string]any{"id": "cs_test_1"})
	expect("only the missing page", worker, 2)
	expect("nothing is missing", worker, 2)
	if fake.sessions()[1].Get("mode") != "subscription" {
		t.Fatal("the worker replaced the page that had expired")
	}
	if body := receipt(t, b, "en"); !strings.Contains(body, "/c/pay/cs_test_2") || !strings.Contains(body, "Start card payment") {
		t.Fatal("the order does not offer the new page and a new start of the expired one")
	}
}

// TestCardWorkerLeavesTheDatabaseFreeWhileStripeAnswers gives the worker a pool of
// one connection, which must be free during the call, including after a lost reply.
func TestCardWorkerLeavesTheDatabaseFreeWhileStripeAnswers(t *testing.T) {
	b, fake := orderWithoutPages(t, 299500, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cfg := b.pool.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	api := b.svc.cardBilling().Stripe
	probe := &checkoutProbe{StripeAPI: api, lost: true, during: pool.Ping}
	worker := restartedCardWorker(t, b, pool, probe, 3*time.Minute)
	if err := worker.syncCardRecovery(ctx); !errors.Is(err, context.DeadlineExceeded) || len(fake.sessions()) != 1 {
		t.Fatalf("%d pages after a lost reply: %v", len(fake.sessions()), err)
	}
	for range 2 {
		if err := worker.syncCardRecovery(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// The page with the lost reply and the page that was saved on the retry.
	if n := len(fake.sessions()); n != 2 {
		t.Fatalf("Stripe prepared %d pages, want 2", n)
	}
	if body := receipt(t, b, "en"); strings.Count(body, "/c/pay/") != 1 || !strings.Contains(body, "/c/pay/cs_test_2") {
		t.Fatal("the order does not offer exactly the recovered page")
	}
}

func TestCardCheckoutAndRecoveryShareTheReverseChargeCustomer(t *testing.T) {
	b, fake, _, register := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "en")

	pool, err := pgxpool.NewWithConfig(t.Context(), b.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := *b.svc.cardBilling()
	worker := restartedCardWorker(t, b, pool, cfg.Stripe, 3*time.Minute)
	if err := worker.EnableEUSales(register); err != nil {
		t.Fatal(err)
	}

	recovery := make(chan error, 1)
	var firstCreation sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/customers" {
			// The browser's Stripe lookup already found no customer. Run recovery
			// before applying the pending create so both paths can see the same gap.
			firstCreation.Do(func() {
				ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
				defer cancel()
				recovery <- worker.syncCardRecovery(ctx)
			})
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	cfg.Stripe, err = stripe.New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
	select {
	case err := <-recovery:
		if err != nil {
			t.Fatalf("recovery while the customer was being created: %v", err)
		}
	default:
		t.Fatal("the customer request did not reach Stripe customer creation")
	}
	if err := worker.syncCardRecovery(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	customers := len(fake.customers)
	fake.mu.Unlock()
	sessions := fake.sessions()
	if customers != 1 || len(sessions) != 2 {
		t.Fatalf("Stripe created %d customers and %d payment pages, want one customer and two pages", customers, len(sessions))
	}
	if sessions[0].Get("mode") != "payment" || sessions[1].Get("mode") != "subscription" {
		t.Fatal("Stripe did not create one payment page per purpose")
	}
	for _, session := range sessions {
		if got := session.Get("customer"); got != "cus_test_1" {
			t.Errorf("the %s page used customer %q", session.Get("mode"), got)
		}
	}
	if body := receipt(t, b, "en"); strings.Count(body, "/c/pay/") != 2 || !strings.Contains(body, "/c/pay/cs_test_1") || !strings.Contains(body, "/c/pay/cs_test_2") {
		t.Fatal("the order does not offer both saved pages")
	}
}
