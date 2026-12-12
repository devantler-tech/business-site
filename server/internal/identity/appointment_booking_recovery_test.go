package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

func TestIntroductionPickerRetriesTheSameWeekAfterCalendarFailure(t *testing.T) {
	b, start, policy := introductionBrowserFixture(t)
	var unavailable atomic.Bool
	unavailable.Store(true)
	const privateError = "fictional provider details"
	b.svc.introBooking.provider = booking.CombineBusy(policy.provider,
		appointmentBusyFunc(func(ctx context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
			if unavailable.Load() {
				return booking.BusySnapshot{}, errors.New(privateError)
			}
			return policy.provider.Busy(ctx, coverage)
		}))
	selectedStart := start.AddDate(0, 0, 2)
	selected := selectedStart.Format(time.DateOnly)
	for _, trial := range []struct{ lang, message, retry string }{
		{"en", "We couldn't check available times.", "Try again"},
		{"da", "Vi kunne ikke tjekke de ledige tider.", "Prøv igen"},
	} {
		path := introductionPickerPath + "?lang=" + trial.lang + "&date=" + selected
		status, body, headers := b.request(http.MethodGet, path, nil, "")
		retry := `href="` + strings.ReplaceAll(path, "&", "&amp;") + `">` + trial.retry + `</a>`
		if status != http.StatusServiceUnavailable || headers.Get("Cache-Control") != "no-store" ||
			!strings.Contains(body, trial.message) || !strings.Contains(body, retry) ||
			!strings.Contains(body, `id="booking-date" name="date" type="date" value="`+selected+`"`) ||
			!strings.Contains(body, `class="booking-weeks"`) {
			t.Errorf("%s unavailable calendar did not preserve the private week and its retry: %d", trial.lang, status)
		}
		if strings.Contains(body, privateError) || strings.Contains(body, `name="start"`) ||
			strings.Contains(body, "There are no available times this week.") || strings.Contains(body, "Der er ingen ledige tider i denne uge.") {
			t.Errorf("%s treated a calendar failure as availability or exposed provider details", trial.lang)
		}
	}

	unavailable.Store(false)
	path := introductionPickerPath + "?lang=en&date=" + selected
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK || !strings.Contains(body, selectedStart.UTC().Format(time.RFC3339)) ||
		strings.Contains(body, start.UTC().Format(time.RFC3339)) || strings.Contains(body, "Try again") {
		t.Errorf("retrying the restored calendar did not show only the selected day's slots: %d", status)
	}
}

func TestIntroductionPickerDoesNotRenderRetryAfterAccessIsRevoked(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	migrator := migrationDB(t)
	var revoked atomic.Bool
	b.svc.introBooking.provider = appointmentBusyFunc(func(ctx context.Context, _ booking.Interval) (booking.BusySnapshot, error) {
		result, err := migrator.Exec(ctx, `UPDATE portal_memberships SET revoked=true
 WHERE client_id='booking-workspace' AND subject='booking-client' AND role='client'`)
		revoked.Store(err == nil && result.RowsAffected() == 1)
		return booking.BusySnapshot{}, booking.ErrUnavailable
	})
	path := introductionPickerPath + "?lang=en&date=" + start.Format(time.DateOnly)
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if !revoked.Load() || status != http.StatusForbidden || strings.Contains(body, "Try again") ||
		strings.Contains(body, `id="booking-date"`) {
		t.Errorf("revoked customer received private calendar navigation: %d", status)
	}
}
