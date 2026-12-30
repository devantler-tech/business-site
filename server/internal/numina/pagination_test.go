package numina

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A partial search cannot establish that the contact or invoice from a
// previous, interrupted request is absent. A later pass must search again.
func TestIncompleteListsCannotAuthorizeCreation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset := r.URL.Query().Get("offset")
		if offset == "0" {
			_, _ = io.WriteString(w, `{"contacts":[{"id":"c"}],"invoices":[{"id":"i"}],"has_more":true,"next_offset":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"contacts":[],"invoices":[],"has_more":true,"next_offset":1}`)
	}))
	defer server.Close()
	client, err := New(server.URL, "fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if contacts, err := client.ListContacts(t.Context()); err == nil || contacts != nil {
		t.Error("contact lookup returned a partial result")
	}
	if invoices, err := client.ListInvoices(t.Context(), "c", "2026-01-01", "2026-12-31"); err == nil || invoices != nil {
		t.Error("invoice lookup returned a partial result")
	}
}

func TestListCompletionMustBeExplicit(t *testing.T) {
	for _, body := range []string{
		`{"contacts":[],"invoices":[]}`, `{"has_more":false}`,
		`{"contacts":[{}],"invoices":[{}],"has_more":false}`,
		`{"contacts":[null],"invoices":[null],"has_more":false}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			client, err := New(server.URL, "fixture", server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.ListContacts(t.Context()); err == nil {
				t.Error("incomplete contacts response authorized creation")
			}
			if _, err := client.ListInvoices(t.Context(), "c", "2026-01-01", "2026-12-31"); err == nil {
				t.Error("incomplete invoices response authorized creation")
			}
		})
	}
}
