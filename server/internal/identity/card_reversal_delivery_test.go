package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestCardReversalDeliveryRetriesAfterCommitFailure(t *testing.T) {
	const amount = 375000
	for _, event := range []struct {
		name, kind, reference, moneyKind, reason, receipt string
		amountField                                       string
	}{
		{"refund", "charge.refunded", "ch_one", "returned", "refunded", "3,750 DKK — refunded", "amount_refunded"},
		{"dispute", "charge.dispute.created", "du_one", "disputed", "disputed", "3,750 DKK — disputed", "amount"},
	} {
		t.Run(event.name, func(t *testing.T) {
			b, fake := cardOrderFixture(t, amount, 0)
			placeCardOrder(t, b)
			order := orderID(t, b)
			mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(amount, "dkk"))
			fake.mu.Lock()
			fake.intents["pi_one"] = "cs_test_1"
			fake.mu.Unlock()

			owner := migrationDB(t)
			// A deferred trigger interrupts the first commit after the handler has
			// written the event and its effects. The counter survives rollback.
			fixtureExec(t, owner, `
 CREATE SEQUENCE public.fixture_reversal_commit;
 CREATE FUNCTION public.fixture_reversal_commit() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 BEGIN
   IF nextval('public.fixture_reversal_commit'::regclass) = 1 THEN
     RAISE EXCEPTION 'fixture interrupted reversal commit';
   END IF;
   RETURN NEW;
 END; $$;
 CREATE CONSTRAINT TRIGGER fixture_reversal_commit AFTER INSERT ON portal_stripe_events
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.id='evt_reversal')
 EXECUTE FUNCTION public.fixture_reversal_commit()`)
			defer fixtureExec(t, owner, `
 DROP TRIGGER fixture_reversal_commit ON portal_stripe_events;
 DROP FUNCTION public.fixture_reversal_commit();
 DROP SEQUENCE public.fixture_reversal_commit`)

			assertStored := func(wantAttempts int64, wantRows int) {
				t.Helper()
				var attempts int64
				var events, money, reversals int
				err := owner.QueryRow(t.Context(), `SELECT
 (SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM public.fixture_reversal_commit),
 (SELECT count(*) FROM portal_stripe_events WHERE id='evt_reversal' AND type=$1),
 (SELECT count(*) FROM portal_card_money WHERE order_id=$2 AND reference='cs_test_1' AND kind=$3 AND amount_minor=$4),
 (SELECT count(*) FROM portal_charge_reversals WHERE order_id=$2 AND period='acceptance' AND reference=$5 AND reason=$6)`,
					event.kind, order, event.moneyKind, amount, event.reference, event.reason).
					Scan(&attempts, &events, &money, &reversals)
				if err != nil {
					t.Fatal(err)
				}
				if attempts != wantAttempts || events != wantRows || money != wantRows || reversals != wantRows {
					t.Fatalf("commit attempts=%d, events=%d, money=%d, reversals=%d; want %d attempts and %d rows each",
						attempts, events, money, reversals, wantAttempts, wantRows)
				}
			}

			object := map[string]any{"id": event.reference, "payment_intent": "pi_one", event.amountField: amount}
			if status := sendEvent(t, b, "evt_reversal", event.kind, object, webhookSecret); status != http.StatusInternalServerError {
				t.Fatalf("interrupted delivery returned %d, want %d", status, http.StatusInternalServerError)
			}
			assertStored(1, 0)
			if page := receipt(t, b, "en"); !strings.Contains(page, "3,750 DKK — paid") {
				t.Fatal("the failed delivery changed the customer's payment receipt")
			}

			mustSend(t, b, "evt_reversal", event.kind, object)
			assertStored(2, 1)
			// Stripe can deliver the same event again if the acknowledgement is lost.
			mustSend(t, b, "evt_reversal", event.kind, object)
			assertStored(2, 1)
			if page := receipt(t, b, "en"); !strings.Contains(page, event.receipt) {
				t.Fatalf("the customer's receipt does not show %q after redelivery", event.receipt)
			}
		})
	}
}
