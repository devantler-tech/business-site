package identity

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func orderIntakeFixture(t *testing.T, b *browserFixture, paused any) {
	t.Helper()
	flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-order-intake-paused")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, paused})
}

func TestOrderIntakePauseRefusesNewOrdersWithoutChangingTheProposal(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "en")
	path := "/portal/requests/" + proposalRequestID
	orderIntakeFixture(t, b, true)
	for _, trial := range []struct{ lang, notice string }{
		{"en", "New orders are paused."},
		{"da", "Bestilling er sat på pause."},
	} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+trial.lang, nil, "")
		if status != http.StatusOK || strings.Contains(body, "/orders\"") ||
			!strings.Contains(body, trial.notice) || !strings.Contains(body, "A fictional first iteration") {
			t.Errorf("%s paused checkout did not keep the proposal and explain the pause", trial.lang)
		}
	}
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusServiceUnavailable {
		t.Errorf("a new order and its effects were admitted during the pause: %d", status)
	}
	orderIntakeFixture(t, b, "invalid")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusServiceUnavailable {
		t.Errorf("a non-boolean flag value admitted a new order: %d", status)
	}
	assertNoOrderIntakeEffects(t, b)

	orderIntakeFixture(t, b, false)
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the same proposal could not be ordered after resuming: %d", status)
	}
}

func TestOrderIntakePausePreservesExistingWithdrawalAndRetry(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "en")
	path := "/portal/requests/" + proposalRequestID
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("order refused before pause: %d", status)
	}
	_, original, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
	orderIntakeFixture(t, b, true)
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("committed order could not be retried during the pause: %d", status)
	}
	for _, lang := range []string{"en", "da"} {
		_ = withdrawalForm(t, b, lang)
		if status, body, _ := b.request(http.MethodGet, path+"/agreement?lang="+lang, nil, ""); status != http.StatusOK || body == "" || body != original {
			t.Errorf("%s lost the original confirmation during the pause", lang)
		}
	}
	withdraw := withdrawalForm(t, b, "da")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, withdrawalPath, withdraw, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("withdrawal or its retry was refused during the pause: %d", status)
		}
	}
	var orders, receipts int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_orders),
 (SELECT count(*) FROM portal_mail_outbox WHERE kind='withdrawal-receipt')`).Scan(&orders, &receipts); err != nil || orders != 1 || receipts != 1 {
		t.Fatalf("expected one order and one durable withdrawal receipt, got %d and %d: %v", orders, receipts, err)
	}
	mailer := &fakeMailer{}
	messages := deliverFixtureMail(t, b, mailer)
	if len(messages) != 2 || messages[1].Subject != "Kvittering for din fortrydelse" || len(deliverFixtureMail(t, b, mailer)) != 2 {
		t.Fatal("the existing order and its withdrawal did not each send one receipt")
	}
}

func TestOrderWithdrawalWithBillingPathsDisabled(t *testing.T) {
	b, _, _ := danishOrderFixture(t)
	billingFlags(t, b, false)
	withdrawalForm(t, b, "da")
	form := withdrawalForm(t, b, "en")
	path := "/portal/requests/" + proposalRequestID
	for _, lang := range []string{"en", "da"} {
		body := receipt(t, b, lang)
		agreement := strings.Index(body, `href="`+path+`/agreement"`)
		action := strings.Index(body, `<details class="order-withdrawal">`)
		if agreement == -1 || action <= agreement || strings.Index(body, `id="order-payment"`) <= action {
			t.Errorf("%s withdrawal was not shown between the order confirmation and payment details", lang)
		}
		if !strings.Contains(body, orderFactsWordings[lang].invoiceReceipt) {
			t.Errorf("%s active order lost the bank-transfer instructions", lang)
		}
	}
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("disabled billing exposed a new order endpoint: %d", status)
	}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, withdrawalPath, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("withdrawal or its retry needed a payment provider: %d", status)
		}
	}
	for _, trial := range []struct {
		lang, outcome, history, renewal string
	}{
		{"en", "You withdrew from the agreement on", "Payment history", "invoiced in advance"},
		{"da", "Du fortrød aftalen den", "Tidligere betalinger", "faktureres forud"},
	} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+trial.lang, nil, "")
		agreement := strings.Index(body, `href="`+path+`/agreement"`)
		outcome := strings.Index(body, trial.outcome)
		if status != http.StatusOK || agreement == -1 || outcome <= agreement || strings.Index(body, `id="order-payment">`+trial.history) <= outcome {
			t.Errorf("%s withdrawal receipt did not follow the original confirmation and precede payment history: %d", trial.lang, status)
		}
		if strings.Contains(body, orderFactsWordings[trial.lang].invoiceReceipt) || strings.Contains(body, trial.renewal) {
			t.Errorf("%s withdrawal receipt still showed future payment instructions", trial.lang)
		}
	}
	var receipts int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_mail_outbox WHERE kind='withdrawal-receipt'`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("expected one durable withdrawal acknowledgement, got %d: %v", receipts, err)
	}
}

type orderIntakePauseAtCommit struct {
	openfeature.FeatureProvider
	reads atomic.Int32
}

func (p *orderIntakePauseAtCommit) BooleanEvaluation(ctx context.Context, flag string, fallback bool, data openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	if flag == "portal-order-intake-paused" {
		return openfeature.BoolResolutionDetail{Value: p.reads.Add(1) > 1}
	}
	return p.FeatureProvider.BooleanEvaluation(ctx, flag, fallback, data)
}

func TestOrderIntakePauseAtCommitRollsBackNewOrder(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "en")
	flags := map[string]memprovider.InMemoryFlag{}
	for _, key := range append(acceptanceFlagNames(), "portal-invoice-billing") {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	p := &orderIntakePauseAtCommit{FeatureProvider: memprovider.NewInMemoryProvider(flags)}
	if err := b.flags.SetProviderAndWait(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusServiceUnavailable || p.reads.Load() < 2 {
		t.Errorf("pause at the final order checkpoint was missed: %d, %d reads", status, p.reads.Load())
	}
	assertNoOrderIntakeEffects(t, b)
}

func TestOrderIntakePauseWaitKeepsFinalProviderAuthorization(t *testing.T) {
	for _, event := range []openfeature.EventType{openfeature.ProviderError, openfeature.ProviderStale} {
		t.Run(string(event), func(t *testing.T) {
			b := billingFixture(t)
			form := orderForm(t, b, "en")
			values := acceptanceMemoryFlags()
			values["portal-invoice-billing"] = memprovider.InMemoryFlag{State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
			values["portal-order-intake-paused"] = memprovider.InMemoryFlag{State: memprovider.Enabled, DefaultVariant: "off", Variants: map[string]any{"off": false}}
			events := make(chan openfeature.Event, 1)
			wait := &finalRequestProvider{
				FeatureProvider: memprovider.NewInMemoryProvider(values), key: "portal-order-intake-paused", blockAt: 2,
				blocked: make(chan struct{}), release: make(chan struct{}),
			}
			unblock := installAcceptanceWait(t, b, &approvalEventProvider{finalRequestProvider: wait, events: events}, wait.release)
			settled := make(chan struct{})
			callback := func(openfeature.EventDetails) { close(settled) }
			b.svc.flags.AddHandler(event, &callback)
			t.Cleanup(func() { b.svc.flags.RemoveHandler(event, &callback) })

			result := make(chan int, 1)
			go func() {
				status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
				result <- status
			}()
			select {
			case <-wait.blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("the order did not reach its final intake evaluation")
			}
			events <- openfeature.Event{EventType: event}
			select {
			case <-settled:
			case <-time.After(5 * time.Second):
				t.Fatal("the SDK state did not settle")
			}
			unblock()
			select {
			case status := <-result:
				if status != http.StatusForbidden {
					t.Errorf("an unhealthy SDK did not deny the order: %d", status)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the order did not finish")
			}
			assertNoOrderIntakeEffects(t, b)
		})
	}
}

func assertNoOrderIntakeEffects(t *testing.T, b *browserFixture) {
	t.Helper()
	var changes int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_orders) +
 (SELECT count(*) FROM portal_order_charges) +
 (SELECT count(*) FROM portal_mail_outbox) +
 (SELECT count(*) FROM portal_launch_places) +
 (SELECT count(*) FROM portal_card_checkouts)`).Scan(&changes); err != nil || changes != 0 {
		t.Fatalf("paused checkout changed %d order, billing, launch or mail records: %v", changes, err)
	}
}
