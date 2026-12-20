package identity

// cspell:words aflyste kalenderen

import (
	"html"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
)

func TestAppointmentHistoryListsOnlyCurrentWorkspace(t *testing.T) {
	b := newBrowserFixture(t)
	const first, second = "calendar-client-one", "calendar-client-two"
	b.invite(first, first, "client")
	b.invite(second, second, "client")
	b.as(first)
	b.finish(b.start())
	const path = "/portal/appointments"
	if status, _, _ := b.request("GET", path, nil, ""); status != http.StatusNotFound {
		t.Fatalf("appointment history opened with its switch off: status=%d", status)
	}

	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history"}, []any{true, true})
	seedAppointmentWorkspaces(t, b.pool, first, second)
	start, policy := appointmentHoldFixture(t)
	addHistoryIntroduction(t, b, policy, first, start, true)
	status, home, _ := b.request("GET", "/portal/?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(home, `href="`+path+`?lang=en"`) ||
		strings.Contains(html.UnescapeString(home), start.Format(time.RFC3339)) {
		t.Fatalf("the overview did not keep a working appointments link after cancellation: status=%d", status)
	}
	const history = `<details class="appointment-history">`
	status, body, _ := b.request("GET", path+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "You have no upcoming appointments.") ||
		!strings.Contains(body, history) || !strings.Contains(body, "Past and cancelled appointments") {
		t.Fatalf("the cancelled-only page did not keep its history behind a disclosure: status=%d", status)
	}
	next := start.Add(time.Hour)
	addHistoryIntroduction(t, b, policy, first, next, false)
	unrelated := start.Add(2 * time.Hour)
	addHistoryIntroduction(t, b, policy, second, unrelated, false)
	status, home, _ = b.request("GET", "/portal/?lang=en&workspace="+second, nil, "")
	home = html.UnescapeString(home)
	if status != http.StatusOK || !strings.Contains(home, path+"?lang=en") ||
		!strings.Contains(home, next.Format(time.RFC3339)) || !strings.Contains(home, "Confirmed") ||
		strings.Contains(home, start.Format(time.RFC3339)) || strings.Contains(home, unrelated.Format(time.RFC3339)) {
		t.Fatalf("the overview did not show only the next appointment in the current workspace: status=%d", status)
	}

	status, body, headers := b.request("GET", path+"?lang=en&workspace="+second, nil, "")
	if status != http.StatusOK || !strings.Contains(headers.Get("Cache-Control"), "no-store") {
		t.Fatalf("appointment history was unavailable or cacheable: status=%d", status)
	}
	body = html.UnescapeString(body)
	upcoming, cancelled := strings.Index(body, next.Format(time.RFC3339)), strings.Index(body, start.Format(time.RFC3339))
	disclosure := strings.Index(body, history)
	if upcoming < 0 || disclosure <= upcoming || cancelled <= disclosure || !strings.Contains(body, "Confirmed") || !strings.Contains(body, "Cancelled") ||
		strings.Contains(body, unrelated.Format(time.RFC3339)) || strings.Contains(body, second) {
		t.Fatal("history lost its upcoming and cancelled entries or crossed a workspace boundary")
	}
	status, danish, _ := b.request("GET", path+"?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(danish, history) || !strings.Contains(danish, "Tidligere og aflyste aftaler") {
		t.Fatalf("the Danish appointment history was not available: status=%d", status)
	}

	b.signOut()
	b.as(second)
	b.finish(b.start())
	status, home, _ = b.request("GET", "/portal/?lang=da", nil, "")
	home = html.UnescapeString(home)
	if status != http.StatusOK || !strings.Contains(home, "Næste aftale") || !strings.Contains(home, "Bekræftet") ||
		!strings.Contains(home, unrelated.Format(time.RFC3339)) || strings.Contains(home, next.Format(time.RFC3339)) {
		t.Fatalf("the next appointment on the Danish overview crossed a workspace boundary: status=%d", status)
	}
	status, body, _ = b.request("GET", path+"?lang=da", nil, "")
	body = html.UnescapeString(body)
	if status != http.StatusOK || !strings.Contains(body, "Dine aftaler") || !strings.Contains(body, "Bekræftet") || strings.Contains(body, history) ||
		!strings.Contains(body, unrelated.Format(time.RFC3339)) || strings.Contains(body, next.Format(time.RFC3339)) {
		t.Fatal("the second workspace did not receive only its own localized appointment")
	}

	b.signOut()
	if status, _, _ := b.request("GET", path, nil, ""); status != http.StatusUnauthorized {
		t.Fatalf("signed-out appointment history status=%d", status)
	}
	const operator = "calendar-operator"
	b.invite(operator, first, "operator")
	b.as(operator)
	b.finish(b.start())
	if status, _, _ := b.request("GET", path+"?workspace="+first, nil, ""); status != http.StatusForbidden {
		t.Fatalf("operator reached a workspace's client appointment history: status=%d", status)
	}
}

func TestAppointmentOverviewRefusesARevokedSessionAfterReading(t *testing.T) {
	const subject = "appointment-overview-reader"
	b, start := appointmentHistoryFixture(t, subject, false)
	status, body := requestAfterReadRevocation(t, b, "FROM portal_appointment_introductions i JOIN", "/portal/?lang=en", subject)
	if status != http.StatusForbidden || strings.Contains(html.UnescapeString(body), start.Format(time.RFC3339)) {
		t.Fatalf("a revoked session received the upcoming appointment: status=%d", status)
	}
}

func TestAppointmentHistoryRefusesARevokedSessionAfterReading(t *testing.T) {
	const subject = "appointment-history-reader"
	b, start := appointmentHistoryFixture(t, subject, false)

	status, body := requestAfterReadRevocation(t, b, "FROM portal_appointment_introductions i JOIN", "/portal/appointments", subject)
	if status != http.StatusServiceUnavailable || strings.Contains(html.UnescapeString(body), start.Format(time.RFC3339)) {
		t.Fatalf("a revoked session received private appointment history: status=%d", status)
	}
}

func TestIntroductionCalendarConfirmationEndsAtTheReservedStart(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	form := firstIntroductionForm(t, b, start)
	if status, _, _ := b.request(http.MethodPost, introductionPickerPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("booking returned %d", status)
	}

	locales := []struct{ lang, pending, unconfirmed string }{
		{"en", "Calendar confirmation pending", "Booking was never confirmed"},
		{"da", "Afventer bekræftelse i kalenderen", "Samtalen blev ikke bekræftet"},
	}
	for _, trial := range []struct {
		name       string
		minutesAgo int
		past       bool
	}{
		{name: "before start"},
		{name: "after start", minutesAgo: 5},
		{name: "after end", minutesAgo: 45, past: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if trial.minutesAgo != 0 {
				// Move this fictional fixture through time without waiting or
				// giving the runtime role permission to edit appointment history.
				result, err := migrationDB(t).Exec(t.Context(), `WITH shifted AS (
 SELECT date_trunc('second',statement_timestamp())-make_interval(mins=>$2)-starts_at AS elapsed
 FROM portal_appointment_revisions WHERE reservation_id=$1
 )
 UPDATE portal_appointment_revisions
 SET starts_at=starts_at+elapsed,ends_at=ends_at+elapsed,
     held_until=held_until+elapsed,recorded_at=recorded_at+elapsed
 FROM shifted WHERE reservation_id=$1`, form.Get("reservation"), trial.minutesAgo)
				if err != nil || result.RowsAffected() != 1 {
					t.Fatalf("could not age the fictional booking: %v", err)
				}
			}
			for _, locale := range locales {
				status, body, _ := b.request(http.MethodGet, "/portal/appointments?lang="+locale.lang, nil, "")
				want, unwanted := locale.pending, locale.unconfirmed
				if trial.minutesAgo != 0 {
					want, unwanted = locale.unconfirmed, locale.pending
				}
				if status != http.StatusOK || !strings.Contains(body, want) || strings.Contains(body, unwanted) ||
					strings.Contains(body, `<details class="appointment-history">`) != trial.past {
					t.Errorf("%s appointment in %s did not show %q in the expected section: status=%d", trial.name, locale.lang, want, status)
				}
			}
		})
	}
}

func appointmentHistoryFixture(t *testing.T, subject string, cancellation bool) (*browserFixture, time.Time) {
	t.Helper()
	b := newBrowserFixture(t)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-cancellation"}, []any{true, true, cancellation})
	b.invite(subject, subject, "client")
	b.as(subject)
	b.finish(b.start())
	seedAppointmentWorkspaces(t, b.pool, subject)
	start, policy := appointmentHoldFixture(t)
	addHistoryIntroduction(t, b, policy, subject, start, false)
	return b, start
}

func TestAppointmentHistoryMakesTheAutumnClockChangeUnambiguous(t *testing.T) {
	start := time.Date(2026, 10, 25, 0, 45, 0, 0, time.UTC).In(copenhagen)
	end := start.Add(30 * time.Minute)
	item := appointmentHistoryLabel(start, end, false, false, "da")
	if item.Date != "25.10.2026" || item.StartTime != "02:45 CEST" || item.EndTime != "02:15 CET" ||
		item.Start != "2026-10-25T02:45:00+02:00" || item.End != "2026-10-25T02:15:00+01:00" {
		t.Fatalf("the fall clock change is ambiguous: %+v", item)
	}
}

func addHistoryIntroduction(t *testing.T, b *browserFixture, policy appointmentHoldPolicy, client string, start time.Time, cancel bool) {
	t.Helper()
	ctx := t.Context()
	reservation := secret()
	slot := booking.Interval{Start: start, End: start.Add(introductionDuration)}
	err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		if _, err := policy.append(ctx, tx, reservation, client, 0, slot, appointmentQuoteRef{}); err != nil {
			return err
		}
		if _, err := policy.confirmIntroduction(ctx, tx, reservation, client, 1); err != nil {
			return err
		}
		if cancel {
			_, err := cancelIntroduction(ctx, tx, reservation, client, 1)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal("create a fictional history appointment", err)
	}
}
