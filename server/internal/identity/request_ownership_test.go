package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestOrderRefusesAnotherCustomer gives a second customer the address of an order
// and the complete forms its owner was given, with that customer's own CSRF token.
func TestOrderRefusesAnotherCustomer(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	owner := b.client
	stranger := triageSignIn(t, b, "stranger-client", "stranger-workspace", "client")
	b.client = owner
	refused := func(path string, form url.Values) {
		t.Helper()
		b.client = stranger
		defer func() { b.client = owner }()
		form = cloneValues(form)
		form.Set("csrf_token", b.csrf("/portal/"))
		if status, body, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusNotFound || strings.Contains(body, "Fictional proposal request") {
			t.Errorf("%s by another customer returned %d, want 404 without the request", path, status)
		}
	}
	recorded := func(want [3]int) {
		t.Helper()
		var got [3]int
		if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders),
 (SELECT count(*) FROM portal_order_ends),(SELECT count(*) FROM portal_order_withdrawals)`).Scan(&got[0], &got[1], &got[2]); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("orders, ends and withdrawals = %v, want %v", got, want)
		}
	}

	order := orderForm(t, b, "en")
	order["addon"] = []string{"statistics:1:75"}
	refused(path+"/orders", order)
	recorded([3]int{})

	// The owner's own order proves that the refused form was complete.
	if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the owner's order returned %d", status)
	}
	refused(clientEndPath, clientEndForm(t, b, "en", currentMonth(time.Now()).Format("2006-01")))
	refused(withdrawalPath, withdrawalForm(t, b, "en"))
	recorded([3]int{1, 0, 0})

	b.client = stranger
	if status, body, _ := b.request(http.MethodGet, path+"?lang=en", nil, ""); status != http.StatusNotFound || strings.Contains(body, "Fictional proposal request") {
		t.Errorf("another customer opened the order with status %d, want 404", status)
	}
}

// TestProposalWriteRefusesAnotherCustomer calls the request lock directly. Most
// queries after it name the customer too, so ending and withdrawing from an order
// would be refused even if the lock did not check the customer.
func TestProposalWriteRefusesAnotherCustomer(t *testing.T) {
	b := acceptanceFixture(t)
	for _, trial := range []struct {
		subject, workspace string
		want               error
	}{
		{"owning-client", "private-client-key", nil},
		{"stranger-client", "stranger-workspace", pgx.ErrNoRows},
	} {
		p := enroll(t, b.svc, b.f, trial.subject, trial.workspace, "client")
		tx, _, err := b.svc.beginClientProposalWrite(t.Context(), p, proposalRequestID)
		if tx != nil {
			rollbackProposalWrite(t.Context(), tx)
		}
		if !errors.Is(err, trial.want) {
			t.Errorf("%s got error %v from the request lock, want %v", trial.subject, err, trial.want)
		}
	}
}
