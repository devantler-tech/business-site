package stripe

// cspell:words livemode

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestSandboxOfferCatalogPlansAppliesAndReuses(t *testing.T) {
	catalog := newOfferCatalogFixture(t)
	client := catalog.client(t)

	plan, err := client.ReconcileSandboxOfferProducts(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan, []SandboxOfferProductAction{
		{Offer: "website", ID: "prod_devantler_test_website", Action: "create"},
		{Offer: "app", ID: "prod_devantler_test_app", Action: "create"},
		{Offer: "service", ID: "prod_devantler_test_service", Action: "create"},
	}) || len(catalog.created) != 0 {
		t.Fatalf("unexpected read-only plan: %#v", plan)
	}

	got, err := client.ReconcileSandboxOfferProducts(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	for i := range plan {
		plan[i].Action = "created"
	}
	if !slices.Equal(got, plan) || len(catalog.created) != 3 {
		t.Fatalf("unexpected apply result: %#v", got)
	}

	got, err = client.ReconcileSandboxOfferProducts(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	for i := range plan {
		plan[i].Action = "reuse"
	}
	if !slices.Equal(got, plan) || len(catalog.created) != 3 {
		t.Fatalf("unexpected second apply result: %#v", got)
	}
}

func TestSandboxOfferCatalogChecksAllProductsBeforeWriting(t *testing.T) {
	for name, payload := range map[string]string{
		"live":          `{"object":"product","id":"prod_devantler_test_service","name":"Portal test: Integration","active":true,"livemode":true,"metadata":{"portal_sandbox_offer":"service"}}`,
		"no mode":       `{"object":"product","id":"prod_devantler_test_service","name":"Portal test: Integration","active":true,"metadata":{"portal_sandbox_offer":"service"}}`,
		"unowned":       `{"object":"product","id":"prod_devantler_test_service","name":"Portal test: Integration","active":true,"livemode":false}`,
		"wrong product": `{"object":"product","id":"prod_unrelated","name":"Portal test: Integration","active":true,"livemode":false,"metadata":{"portal_sandbox_offer":"service"}}`,
		"inactive":      `{"object":"product","id":"prod_devantler_test_service","name":"Portal test: Integration","active":false,"livemode":false,"metadata":{"portal_sandbox_offer":"service"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			catalog := newOfferCatalogFixture(t)
			catalog.products["prod_devantler_test_service"] = payload
			_, err := catalog.client(t).ReconcileSandboxOfferProducts(t.Context(), true)
			if err == nil || len(catalog.created) != 0 {
				t.Fatalf("conflicting product should refuse all writes, error: %v", err)
			}
		})
	}
}

func TestSandboxOfferCatalogRequiresSandboxClientAndExactMissingResponse(t *testing.T) {
	client, err := New(DefaultBaseURL, "fixture", sandboxTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("sent a request using a non-sandbox client")
		return nil, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReconcileSandboxOfferProducts(t.Context(), true); err == nil {
		t.Fatal("non-sandbox client was accepted")
	}

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests} {
		client, err := NewSandbox("rk_test_fixture", sandboxTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet {
				t.Fatal("an ambiguous lookup triggered a write")
			}
			return offerCatalogResponse(status, `{"error":{"code":"unexpected"}}`), nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.ReconcileSandboxOfferProducts(t.Context(), true); err == nil {
			t.Fatalf("lookup HTTP %d was treated as a missing product", status)
		}
	}
}

func TestSandboxOfferCatalogRecoversAfterLostCreateResponse(t *testing.T) {
	catalog := newOfferCatalogFixture(t)
	catalog.loseResponse = true
	client := catalog.client(t)
	if _, err := client.ReconcileSandboxOfferProducts(t.Context(), true); err == nil || len(catalog.created) != 1 {
		t.Fatalf("did not stop after the lost create response: %v", err)
	}
	got, err := client.ReconcileSandboxOfferProducts(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Action != "reuse" || len(catalog.created) != 3 {
		t.Fatalf("apply did not reuse the existing product and create the rest: %#v", got)
	}
}

func TestSandboxOfferCatalogRequiresCreateReadback(t *testing.T) {
	catalog := newOfferCatalogFixture(t)
	catalog.omitOnCreate = true
	_, err := catalog.client(t).ReconcileSandboxOfferProducts(t.Context(), true)
	if err == nil || len(catalog.created) != 1 {
		t.Fatalf("expected a missing product after create to stop apply, error: %v", err)
	}
}

type offerCatalogFixture struct {
	t            *testing.T
	products     map[string]string
	created      []string
	loseResponse bool
	omitOnCreate bool
}

func newOfferCatalogFixture(t *testing.T) *offerCatalogFixture {
	t.Helper()
	return &offerCatalogFixture{t: t, products: make(map[string]string)}
}

func (f *offerCatalogFixture) client(t *testing.T) *Client {
	t.Helper()
	client, err := NewSandbox("rk_test_fixture", sandboxTransport(f.request))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func (f *offerCatalogFixture) request(r *http.Request) (*http.Response, error) {
	f.t.Helper()
	if r.URL.Scheme != "https" || r.URL.Host != "api.stripe.com" ||
		r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
		f.t.Fatal("sent a request outside the expected Stripe test client")
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/products/") {
		if body, ok := f.products[strings.TrimPrefix(r.URL.Path, "/v1/products/")]; ok {
			return offerCatalogResponse(http.StatusOK, body), nil
		}
		return offerCatalogResponse(http.StatusNotFound, `{"error":{"code":"resource_missing"}}`), nil
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/products" || r.ParseForm() != nil {
		f.t.Fatalf("unexpected operation: %s %s", r.Method, r.URL.Path)
	}
	offer, id := r.PostForm.Get("metadata[portal_sandbox_offer]"), r.PostForm.Get("id")
	if id != "prod_devantler_test_"+offer || r.PostForm.Get("active") != "true" ||
		r.PostForm.Has("default_price_data") || r.Header.Get("Idempotency-Key") != "portal-sandbox-offer-catalog-v1-"+offer {
		f.t.Fatalf("unexpected product request for %s", offer)
	}
	if _, exists := f.products[id]; exists {
		f.t.Fatal("attempted to recreate an existing product")
	}
	body, err := json.Marshal(map[string]any{
		"id": id, "object": "product", "name": r.PostForm.Get("name"),
		"active": true, "livemode": false, "metadata": map[string]string{"portal_sandbox_offer": offer},
	})
	if err != nil {
		f.t.Fatal(err)
	}
	if !f.omitOnCreate {
		f.products[id] = string(body)
	}
	f.created = append(f.created, id)
	if f.loseResponse {
		f.loseResponse = false
		return nil, errors.New("fixture: response lost")
	}
	return offerCatalogResponse(http.StatusOK, string(body)), nil
}

func offerCatalogResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}
