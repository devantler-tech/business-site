package identity

// cspell:words aflyse booke flyt ledige tider rebooking

import (
	"strings"
	"testing"
)

func TestAppointmentMoveExplainsCancellationBeforeRebooking(t *testing.T) {
	for _, tc := range []struct{ lang, summary, first, warning, book, confirm string }{
		{"en", "Move or cancel your call", "cancel it first", "no other times", "only book again if “Book an introduction”", "Confirm cancellation"},
		{"da", "Flyt eller aflys samtalen", "først aflyse den", "ingen andre ledige tider", "kun booke igen, hvis “Book en indledende samtale”", "Bekræft aflysning"},
	} {
		item := appointmentHistoryItem{Cancellation: &appointmentCancellation{DeadlineText: "12:00 CET"}}
		page := pageData{Kind: "appointments", Lang: tc.lang, UpcomingAppointments: []appointmentHistoryItem{item}}
		_, markup := serviceQuoteRender(t, "portal.html", page)
		_, details, ok := strings.Cut(markup, `<details class="appointment-cancellation">`)
		if !ok {
			t.Fatal("missing cancellation control")
		}
		prompt, _, _ := strings.Cut(details, "</details>")
		if !strings.Contains(prompt, "<summary>"+tc.summary+"</summary>") || !strings.Contains(prompt, tc.first) || !strings.Contains(prompt, tc.warning) ||
			!strings.Contains(prompt, tc.book) || !strings.Contains(prompt, "12:00 CET") || !strings.Contains(prompt, tc.confirm) ||
			strings.Index(prompt, tc.book) > strings.Index(prompt, tc.confirm) {
			t.Errorf("%s must explain how to move the call before cancellation", tc.lang)
		}
		page.UpcomingAppointments[0].Cancellation = nil
		_, readOnly := serviceQuoteRender(t, "portal.html", page)
		if strings.Contains(readOnly, tc.summary) || strings.Contains(readOnly, tc.first) {
			t.Errorf("%s offered a change without cancellation", tc.lang)
		}
	}
}
