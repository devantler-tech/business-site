//go:build portalvisual

package identity

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestPortalKeyboardJourney runs separately from the ordinary Go suite. Each
// browser starts with a shared offer, no acceptance and no payment. Only the
// fictional card provider and the operator act outside the customer's browser.
func TestPortalKeyboardJourney(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			b := sharingFixture(t)
			operator := b.client
			acceptanceFixtureForDraft(t, b)
			b.client = operator
			confirmationFixture(t, b)
			insertFixtureClientContact(t, b)
			linkFixtureBillingContact(t, b, "private-client-key")
			provider := cardBillingFixture(t, b)
			setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-project-progress"),
				[]any{true, true, true, true, true, true, true, true, true})
			origin := startVisualGateway(t, b, "consent-client")
			runKeyboardBrowser(t, b, provider, origin, lang)

			var ends, feedback int
			err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_order_ends WHERE source='client'),
 (SELECT count(*) FROM portal_project_feedback WHERE outcome='problem')`).Scan(&ends, &feedback)
			if err != nil || ends != 1 || feedback != 1 || chargeStates(t, b)["acceptance"] != "settled" {
				t.Fatal("expected a paid order, a customer cancellation and one feedback record", err)
			}
		})
	}
}

func runKeyboardBrowser(t *testing.T, b *browserFixture, provider *fakeStripe, origin, lang string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../../scripts/portal-keyboard.mjs", origin, lang, proposalRequestID)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			cancel()
		}
		if err := cmd.Wait(); err != nil {
			t.Error("keyboard journey failed", err)
		}
	}()

	// Playwright intercepts both .invalid links. Only when Enter opens each
	// link do we send the corresponding signed event to the real TLS handler.
	scanner := bufio.NewScanner(output)
	for i, mode := range []string{"payment", "subscription"} {
		id := fmt.Sprintf("cs_test_%d", i+1)
		if !scanner.Scan() || scanner.Text() != id {
			t.Fatalf("the browser did not open the %s checkout", mode)
		}
		sessions := provider.sessions()
		if len(sessions) != 2 || sessions[i].Get("mode") != mode {
			t.Fatal("unexpected checkout sessions")
		}
		event := map[string]any{"id": id, "mode": mode, "currency": "dkk"}
		if mode == "payment" {
			event["payment_status"], event["amount_total"] = "paid", 299500
		} else {
			event["payment_status"], event["amount_total"], event["subscription"] = "no_payment_required", 0, "sub_1"
		}
		if sendEvent(t, b, "evt_"+id, "checkout.session.completed", event, webhookSecret) != http.StatusOK {
			t.Fatal("the card fixture did not confirm checkout")
		}
		if mode == "subscription" {
			recordDelivery(t, b, "complete")
		}
		back, err := url.Parse(sessions[i].Get("success_url"))
		if err != nil || back.Scheme+"://"+back.Host != b.site.URL {
			t.Fatal("expected a return to the local portal")
		}
		if _, err := fmt.Fprintln(input, back.RequestURI()); err != nil {
			t.Fatal(err)
		}
	}
	_ = input.Close()
	if !scanner.Scan() || scanner.Text() != "finished" || scanner.Scan() || scanner.Err() != nil {
		t.Fatal("expected keyboard confirmation of ending and feedback")
	}
}
