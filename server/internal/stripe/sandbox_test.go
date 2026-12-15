package stripe

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe/fixture"
)

type sandboxTransport func(*http.Request) (*http.Response, error)

func (transport sandboxTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestSandboxWebhookRequiresTestModeAndItsOwnSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	const sandboxSecret = "whsec_internal_fixture"
	const testEvent = `{"id":"evt_fixture","type":"checkout.session.completed","livemode":false,"data":{"object":{"id":"cs_test_fixture","livemode":false}}}`
	for name, tc := range map[string]struct {
		payload string
		signer  string
	}{
		"test event":     {testEvent, sandboxSecret},
		"live signature": {testEvent, "whsec_live_fixture"},
		"live event":     {strings.Replace(testEvent, `"livemode":false`, `"livemode":true`, 1), sandboxSecret},
		"no event mode":  {strings.Replace(testEvent, `"livemode":false,`, "", 1), sandboxSecret},
		"live object":    {strings.Replace(testEvent, `"livemode":false}}`, `"livemode":true}}`, 1), sandboxSecret},
		"no object mode": {strings.Replace(testEvent, `,"livemode":false}}`, "}}", 1), sandboxSecret},
	} {
		t.Run(name, func(t *testing.T) {
			payload := []byte(tc.payload)
			event, err := VerifySandboxEvent(payload, fixture.Sign(payload, tc.signer, now), sandboxSecret, now)
			if (err == nil) != (name == "test event") || (err == nil && event.ID != "evt_fixture") {
				t.Fatalf("unexpected sandbox event verification: %v", err)
			}
		})
	}
}

func TestSandboxClientRequiresARestrictedTestKeyAndTestCheckout(t *testing.T) {
	for _, key := range []string{"", "fixture", "rk_live_fixture", "sk_live_fixture", "sk_test_fixture", "rk_test_", "rk_test_bad key"} {
		if _, err := NewSandbox(key, nil); err == nil {
			t.Error("sandbox accepted a key that was not a restricted test key")
		}
	}
	const good = `{"id":"cs_test_fixture","url":"https://checkout.stripe.com/c/pay/cs_test_fixture","livemode":false,"mode":"payment","client_reference_id":"company-order"}`
	for name, payload := range map[string]string{
		"test checkout":   good,
		"live checkout":   strings.Replace(good, `"livemode":false`, `"livemode":true`, 1),
		"mode omitted":    strings.Replace(good, `"livemode":false,`, "", 1),
		"live session ID": strings.Replace(good, "cs_test_fixture", "cs_live_fixture", 1),
		"untrusted URL":   strings.Replace(good, "checkout.stripe.com", "checkout.example.invalid", 1),
		"different order": strings.Replace(good, "company-order", "other-order", 1),
		"different mode":  strings.Replace(good, "payment", "subscription", 1),
	} {
		t.Run(name, func(t *testing.T) {
			const key = "rk_test_fixture"
			c, err := NewSandbox(key, sandboxTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != DefaultBaseURL+"/v1/checkout/sessions" || r.Header.Get("Authorization") != "Bearer "+key {
					t.Error("sandbox checkout was not sent to Stripe with its test key")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.CreateCheckout(t.Context(), "fixture", Checkout{
				Mode: "payment", TaxRate: "txr_fixture", ClientReference: "company-order",
				Lines: []Line{{Name: "Internal website", AmountMinor: 600000}},
			})
			if (err == nil) != (name == "test checkout") {
				t.Fatalf("checkout mode or identity was accepted incorrectly: %v", err)
			}
		})
	}
}

func TestSandboxClientRequiresATestTaxRate(t *testing.T) {
	const rate = `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
	for _, tc := range []struct {
		name    string
		payload string
		accept  bool
	}{
		{"test rate", rate, true},
		{"live rate", strings.Replace(rate, `"livemode":false`, `"livemode":true`, 1), false},
		{"missing mode", strings.Replace(rate, `,"livemode":false`, "", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewSandbox("rk_test_fixture", sandboxTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Scheme+"://"+r.URL.Host != DefaultBaseURL || r.URL.Path != "/v1/tax_rates/txr_fixture" ||
					r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
					t.Errorf("unexpected sandbox tax rate request: %s %s", r.Method, r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.payload))}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.GetTaxRate(t.Context(), "txr_fixture"); (err == nil) != tc.accept {
				t.Fatalf("unexpected result reading a sandbox tax rate: %v", err)
			}
		})
	}
}
