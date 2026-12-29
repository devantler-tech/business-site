package runtimeapp

// cspell:ignore livemode

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type stripeCheckTransport func(*http.Request) (*http.Response, error)

func (transport stripeCheckTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func stripeProjectionFile(t *testing.T, projection string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "projection.json")
	if err := os.WriteFile(file, []byte(projection), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestCompanyStripeVerificationChecksOnlyTheSandboxTaxRate(t *testing.T) {
	const projection = `{"apiKey":"rk_test_fixture","taxRate":"txr_fixture"}`
	const rate = `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
	const unsuitable = "test tax rate unavailable or unsuitable"
	for _, test := range []struct {
		name, projection, response string
		statusCode, calls          int
		want                       string
	}{
		{name: "suitable rate", projection: projection, response: rate, statusCode: 200, calls: 1},
		{name: "live key", projection: strings.Replace(projection, "rk_test_", "rk_live_", 1), want: "restricted test key rejected"},
		{name: "unknown projection property", projection: strings.Replace(projection, "apiKey", "extra", 1), want: "credential projection unavailable"},
		{name: "invalid rate ID", projection: strings.Replace(projection, "txr_fixture", "automatic", 1), want: unsuitable},
		{name: "live rate", projection: projection, response: strings.Replace(rate, `"livemode":false`, `"livemode":true`, 1), statusCode: 200, calls: 1, want: unsuitable},
		{name: "exclusive rate", projection: projection, response: strings.Replace(rate, `"inclusive":true`, `"inclusive":false`, 1), statusCode: 200, calls: 1, want: unsuitable},
		{name: "inactive rate", projection: projection, response: strings.Replace(rate, `"active":true`, `"active":false`, 1), statusCode: 200, calls: 1, want: unsuitable},
		{name: "wrong percentage", projection: projection, response: strings.Replace(rate, `"percentage":25`, `"percentage":20`, 1), statusCode: 200, calls: 1, want: unsuitable},
		{name: "provider denial", projection: projection, response: `{"error":{"code":"provider_private_diagnostic"}}`, statusCode: 403, calls: 1, want: unsuitable},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := stripeProjectionFile(t, test.projection)
			calls := 0
			transport := stripeCheckTransport(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.Method != http.MethodGet || request.URL.Scheme != "https" || request.URL.Host != "api.stripe.com" ||
					request.URL.Path != "/v1/tax_rates/txr_fixture" || request.URL.RawQuery != "" ||
					request.Header.Get("Authorization") != "Bearer rk_test_fixture" {
					t.Fatal("sent a request other than the authenticated test tax rate read")
				}
				return &http.Response{StatusCode: test.statusCode, Body: io.NopCloser(strings.NewReader(test.response))}, nil
			})
			err := verifyCompanyStripeTest(t.Context(), file, transport)
			if calls != test.calls {
				t.Fatalf("made %d requests, want %d", calls, test.calls)
			}
			if test.want == "" {
				if err != nil {
					t.Fatalf("suitable tax rate was refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrCompanyStripeTestVerification) || err.Error() != ErrCompanyStripeTestVerification.Error()+": "+test.want {
				t.Fatalf("unexpected diagnostic: %v", err)
			}
		})
	}
}

func TestCompanyStripeCheckoutRefusesNonTestProjections(t *testing.T) {
	for _, projection := range []string{
		`{"apiKey":"rk_live_fixture","taxRate":"txr_fixture"}`,
		`{"apiKey":"sk_test_fixture","taxRate":"txr_fixture"}`,
		`{"apiKey":"rk_test_fixture","taxRate":"txr_fixture","extra":true}`,
	} {
		err := verifyCompanyStripeCheckout(t.Context(), stripeProjectionFile(t, projection), stripeCheckTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("sent a request with an invalid projection")
			return nil, nil
		}))
		if !errors.Is(err, ErrCompanyStripeCheckoutVerification) || strings.Contains(err.Error(), "fixture") {
			t.Fatal("projection was accepted or disclosed")
		}
	}
}

func TestCompanyStripeCheckoutReportsEveryRefusal(t *testing.T) {
	file := stripeProjectionFile(t, `{"apiKey":"rk_test_fixture","taxRate":"txr_fixture"}`)
	err := verifyCompanyStripeCheckout(t.Context(), file, stripeCheckTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"private_detail"}}`))}, nil
	}))
	if !errors.Is(err, ErrCompanyStripeCheckoutVerification) || strings.Contains(err.Error(), "private_detail") {
		t.Fatal("expected a safe checkout failure")
	}
	for _, step := range []string{"tax rate", "private payment: create", "business subscription: create", "EU company customer"} {
		if !strings.Contains(err.Error(), step) {
			t.Errorf("missing refusal for %s", step)
		}
	}
}

func TestCompanyStripePaceVerificationNamesAMissingPermission(t *testing.T) {
	for name, test := range map[string]struct{ projection, want string }{
		"live key":         {`{"apiKey":"rk_live_fixture","taxRate":"txr_fixture"}`, "restricted test key rejected"},
		"no projection":    {`{}`, "restricted test key rejected"},
		"extra property":   {`{"apiKey":"rk_test_fixture","taxRate":"txr_fixture","extra":"x"}`, "credential projection unavailable"},
		"refused by clock": {`{"apiKey":"rk_test_fixture","taxRate":"txr_fixture"}`, "test clock: the key is not permitted: stripe: status 403 fixture_code"},
	} {
		t.Run(name, func(t *testing.T) {
			file := stripeProjectionFile(t, test.projection)
			err := verifyCompanyStripePace(t.Context(), file, stripeCheckTransport(func(request *http.Request) (*http.Response, error) {
				status, body := 403, `{"error":{"code":"fixture_code","message":"private detail"}}`
				if request.URL.Path == "/v1/tax_rates/txr_fixture" {
					status, body = 200, `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			if !errors.Is(err, ErrCompanyStripePaceVerification) || err.Error() != ErrCompanyStripePaceVerification.Error()+": "+test.want {
				t.Fatalf("unexpected diagnostic: %v", err)
			}
		})
	}
}
