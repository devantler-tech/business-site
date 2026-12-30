package identity

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/jackc/pgx/v5/pgxpool"
)

// cutNumina cuts the connection during one of the portal's calls to Numina.
type cutNumina struct {
	fake   *fakeNumina
	at     int  // the call to cut, counted from 1; 0 cuts none
	before bool // cut before Numina sees the call, not after it has done the work
	stop   context.CancelFunc
	copies int // more copies of the portal that work at the same time

	mu    sync.Mutex
	calls []string
}

func (c *cutNumina) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.calls = append(c.calls, r.Method+" "+r.URL.Path)
	cut := len(c.calls) == c.at
	c.mu.Unlock()
	if !cut {
		c.fake.ServeHTTP(w, r)
		return
	}
	if !c.before {
		c.fake.ServeHTTP(httptest.NewRecorder(), r)
	}
	if c.stop != nil {
		c.stop()
	}
	panic(http.ErrAbortHandler)
}

// invoiceOutcome is what the customer and the bookkeeping end up with.
type invoiceOutcome struct {
	Contacts, Sends   int
	Invoices, Charges string
}

// TestInvoicesFinishOnceAfterEveryInterruptedCall cuts each call that creates,
// books and sends the first two invoices of an order: before and after Numina
// has done the work, with the portal stopping or only losing the answer. The
// next runs must reach the result of an undisturbed one.
func TestInvoicesFinishOnceAfterEveryInterruptedCall(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	owner := migrationDB(t)
	want, calls := invoicesAfterCut(t, b, owner, &cutNumina{}, false)
	if want.Contacts != 1 || want.Sends != 2 || strings.Count(want.Invoices, "booked=true") != 2 || strings.Count(want.Charges, "booked sent=true") != 2 {
		t.Fatalf("the undisturbed run is incomplete: %+v", want)
	}
	// Two copies of the portal at once share the work instead of doing it twice.
	if got, _ := invoicesAfterCut(t, b, owner, &cutNumina{copies: 1}, false); got != want {
		t.Errorf("two copies at once:\n got %+v\nwant %+v", got, want)
	}
	for at := range calls {
		for _, before := range []bool{true, false} {
			for _, stops := range []bool{true, false} {
				got, _ := invoicesAfterCut(t, b, owner, &cutNumina{at: at + 1, before: before}, stops)
				if got != want {
					t.Errorf("%s cut (before=%t, portal stops=%t):\n got %+v\nwant %+v", calls[at], before, stops, got, want)
				}
			}
		}
	}
}

// invoicesAfterCut bills the order from the start, cutting one call, and then
// continues in a new process.
func invoicesAfterCut(t *testing.T, b *browserFixture, owner *pgxpool.Pool, cut *cutNumina, stops bool) (invoiceOutcome, []string) {
	t.Helper()
	fixtureExec(t, owner, `DELETE FROM portal_order_charges`)
	fixtureExec(t, owner, `DELETE FROM portal_numina_contacts`)
	fake, cfg := newFakeNumina(t)
	cut.fake = fake
	server := httptest.NewServer(cut)
	defer server.Close()
	client, err := numina.New(server.URL, "fixture-token", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Numina = client
	cfg.Now = func() time.Time { return firstOfNextMonth(time.Now()).Add(36 * time.Hour) }

	running, stop := context.WithCancel(t.Context())
	defer stop()
	if stops {
		cut.stop = stop
	}
	var others sync.WaitGroup
	for range cut.copies {
		others.Go(func() {
			if err := New(b.pool, b.svc.broker, b.svc.flags).SyncInvoiceBilling(running, cfg); err != nil {
				t.Error(err)
			}
		})
	}
	if err := b.svc.SyncInvoiceBilling(running, cfg); err != nil && cut.at == 0 {
		t.Error(err)
	}
	others.Wait()
	cut.mu.Lock()
	calls := slices.Clone(cut.calls)
	cut.mu.Unlock()
	if len(calls) < cut.at {
		t.Fatalf("call %d was not reached", cut.at)
	}
	restarted := New(b.pool, b.svc.broker, b.svc.flags)
	for range 2 {
		if err := restarted.SyncInvoiceBilling(t.Context(), cfg); err != nil {
			t.Error(err)
		}
	}

	got := invoiceOutcome{Contacts: len(fake.contacts), Sends: fake.sends}
	var invoices []string
	for _, inv := range fake.invoices {
		invoices = append(invoices, fmt.Sprintf("%s %s booked=%t", inv.Memo, inv.Total, inv.Booked))
	}
	slices.Sort(invoices)
	got.Invoices = strings.Join(invoices, "; ")
	if err := b.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(period||' '||gross_minor||' '||state||' sent='||sent,'; ' ORDER BY period),'')
 FROM portal_order_charges`).Scan(&got.Charges); err != nil {
		t.Fatal(err)
	}
	return got, calls
}
