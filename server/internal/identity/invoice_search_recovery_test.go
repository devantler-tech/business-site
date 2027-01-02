package identity

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

func TestInvoiceBillingInterruptedCreationAndIncompleteSearch(t *testing.T) {
	b, provider, cfg := danishOrderFixture(t)
	provider.failCreateReply = true // The draft exists but Numina released the key.
	if b.svc.SyncInvoiceBilling(t.Context(), cfg) == nil || provider.count() != 1 {
		t.Fatal("expected one draft with a lost reply")
	}

	// Numina says there is another page but omits the continuation offset.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/invoices" {
			_, _ = io.WriteString(w, `{"invoices":[],"has_more":true}`)
			return
		}
		provider.ServeHTTP(w, r)
	}))
	defer server.Close()
	partial := cfg
	client, err := numina.New(server.URL, "fixture-token", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	partial.Numina = client
	if err := b.svc.SyncInvoiceBilling(t.Context(), partial); err == nil || provider.count() != 1 || provider.sends != 0 {
		t.Fatalf("incomplete search left %d invoices and %d sends", provider.count(), provider.sends)
	}
	if _, sent := bookedAfterSync(t, b, cfg); !sent || provider.count() != 1 || provider.sends != 1 {
		t.Fatal("a complete search did not recover and send the original draft once")
	}
}
