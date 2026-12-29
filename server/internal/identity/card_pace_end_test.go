package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCardPaceEndsBeforeTheLastHostingRenewal(t *testing.T) {
	for name, months := range map[string]int{"one renewal left": 1, "no more renewals": 0} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal, order := startedCardPaceFixture(t)
			payFixtureMonth(t, b, clock, order, renewal, 62500)
			submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
			customer := b.client
			form, _ := operatorEndForm(t, b, "notice-operator")
			last := renewal.AddDate(0, months, 0)
			if status, _, _ := b.request(http.MethodPost, orderEndPath, endForm(form, last), b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("giving notice returned %d", status)
			}
			b.client = customer
			if months == 0 {
				syncCardPaceTwice(t, b)
				if len(recorder.calls) != 1 {
					t.Fatal("Stripe received a change after the last billed month")
				}
				return
			}

			recorder.err = errors.New("the provider reply was lost")
			if err := b.svc.SyncCardPace(t.Context()); err == nil || len(recorder.calls) != 2 {
				t.Error("the worker skipped the Pace end during the notice period")
			}
			*clock = last.Add(time.Hour)
			if !strings.Contains(mustPage(t, b, invoicePacePath+"?lang=en"), "Your Pace change is awaiting confirmation from Stripe.") {
				t.Error("the last billed month hid the missing confirmation")
			}
			if status := cardPaceInvoice(t, b, order, last, *clock, 12500); status != http.StatusInternalServerError {
				t.Fatalf("the renewal before confirmation returned %d", status)
			}
			recorder.err = nil
			syncCardPaceTwice(t, b)
			if len(recorder.calls) != 3 {
				t.Fatalf("Stripe received %d changes, want the start, end and one retry", len(recorder.calls))
			}
			got := recorder.calls[2]
			if !got.CancelAt.Equal(last.AddDate(0, 1, 0)) || !got.RenewAt.Equal(last) || len(got.Before) != 2 ||
				len(got.After) != 1 || got.After[0].AmountMinor != 12500 || got.Price != "" {
				t.Fatalf("the last renewal did not keep just hosting and its end date: %+v", got)
			}
			payFixtureMonth(t, b, clock, order, last, 12500)
		})
	}
}
