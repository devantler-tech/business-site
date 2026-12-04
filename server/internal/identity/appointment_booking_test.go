package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

func TestIntroductionPickerOnlyShowsTimesThatCanBeHeld(t *testing.T) {
	b := newBrowserFixture(t)
	_, policy := appointmentHoldFixture(t)
	policy.calendarBinding = strings.Repeat("a", 64)
	zero := time.Duration(0)
	policy.policy.LeadTime = &zero
	near := time.Now().In(copenhagen).Truncate(time.Minute).Add(5 * time.Minute)
	later := near.AddDate(0, 0, 1)
	offset := time.Duration(near.Hour()*60+near.Minute()) * time.Minute
	end := min(offset+time.Hour, 24*time.Hour)
	policy.policy.Openings = []booking.Opening{
		{Date: near.Format(time.DateOnly), Start: offset, End: end},
		{Date: later.Format(time.DateOnly), Start: 9 * time.Hour, End: 10 * time.Hour},
	}
	b.svc.introBooking = &policy
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-booking"}, []any{true, true, true})
	b.as("booking-client")
	b.finish(b.startInvited("booking-client", "booking-workspace", "client"))
	const path = "/portal/appointments/new"
	status, body, _ := b.request("GET", path+"?lang=en&date="+near.Format(time.DateOnly), nil, "")
	nextDay := time.Date(later.Year(), later.Month(), later.Day(), 9, 0, 0, 0, copenhagen).UTC().Format(time.RFC3339)
	if status != http.StatusOK || strings.Contains(body, near.UTC().Format(time.RFC3339)) || !strings.Contains(body, nextDay) {
		t.Fatalf("picker offered a time before a hold could finish, or omitted a later time: %d", status)
	}
}

func introductionBrowserFixture(t *testing.T) (*browserFixture, time.Time, appointmentHoldPolicy) {
	t.Helper()
	b := newBrowserFixture(t)
	start, policy := appointmentHoldFixture(t)
	policy.calendarBinding = strings.Repeat("a", 64)
	b.svc.introBooking = &policy
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-booking"}, []any{true, true, true})
	b.as("booking-client")
	b.finish(b.startInvited("booking-client", "booking-workspace", "client"))
	seedAppointmentWorkspaces(t, b.pool, "booking-workspace")
	return b, start, policy
}

const introductionPickerPath = "/portal/appointments/new"

func firstIntroductionForm(t *testing.T, b *browserFixture, start time.Time) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", introductionPickerPath+"?lang=en&date="+start.Format(time.DateOnly), nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Book an introduction") {
		t.Fatalf("available-time picker: %d", status)
	}
	form := workNativeForm(t, body, "appointments/new")
	form.Set("start", start.UTC().Format(time.RFC3339))
	return form
}

func TestCustomerBooksAnAvailableIntroduction(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	form := firstIntroductionForm(t, b, start)
	const path = introductionPickerPath
	for range 2 {
		status, _, _ := b.request("POST", path, form, b.site.URL)
		if status != http.StatusSeeOther {
			t.Fatalf("reserve or retry a free introduction: %d", status)
		}
	}
	var introductions, intents int
	err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_appointment_introductions),
 (SELECT count(*) FROM portal_appointment_calendar_intents)`).Scan(&introductions, &intents)
	if err != nil || introductions != 1 || intents != 1 {
		t.Fatalf("expected one introduction and one calendar intent, got %d and %d: %v", introductions, intents, err)
	}
	status, body, _ := b.request("GET", "/portal/appointments?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Calendar confirmation pending") ||
		strings.Contains(body, `href="/portal/appointments/new?`) {
		t.Errorf("a reserved introduction should show its status without offering a second booking: %d", status)
	}
	for _, lang := range []string{"en", "da"} {
		status, _, headers := b.request("GET", path+"?lang="+lang, nil, "")
		if status != http.StatusSeeOther || headers.Get("Location") != "/portal/appointments?lang="+lang {
			t.Errorf("an earlier booking link should return to appointments (%s): %d", lang, status)
		}
	}
	form.Set("start", start.Add(time.Hour).UTC().Format(time.RFC3339))
	if status, _, _ = b.request("POST", path, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("changed booking replay: %d", status)
	}
	if status, _, _ = b.request("POST", path, url.Values{"start": {"arbitrary"}}, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("booking without CSRF token: %d", status)
	}
	triageSignIn(t, b, "competing-client", "competing-workspace", "client")
	seedAppointmentWorkspaces(t, b.pool, "competing-workspace")
	status, body, _ = b.request("GET", path+"?lang=en&date="+start.Format(time.DateOnly), nil, "")
	occupied := start.UTC().Format(time.RFC3339)
	if status != http.StatusOK || strings.Contains(body, occupied) {
		t.Fatalf("already reserved time was offered to a second client: %d", status)
	}
	competing := workNativeForm(t, body, "appointments/new")
	competing.Set("start", occupied)
	if status, _, _ = b.request("POST", path, competing, b.site.URL); status != http.StatusConflict {
		t.Fatalf("direct submission of an occupied time: %d", status)
	}
}
