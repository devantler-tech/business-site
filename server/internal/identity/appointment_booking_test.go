package identity

import (
	"context"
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
	laterHour, laterMinute := 16, 30
	if later.Weekday() == time.Saturday || later.Weekday() == time.Sunday {
		laterHour, laterMinute = 9, 0
	}
	laterOffset := time.Duration(laterHour*60+laterMinute) * time.Minute
	offset := time.Duration(near.Hour()*60+near.Minute()) * time.Minute
	end := min(offset+time.Hour, 24*time.Hour)
	policy.policy.Openings = []booking.Opening{
		{Date: near.Format(time.DateOnly), Start: offset, End: end},
		{Date: later.Format(time.DateOnly), Start: laterOffset, End: laterOffset + time.Hour},
	}
	b.svc.introBooking = &policy
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-booking"}, []any{true, true, true})
	b.as("booking-client")
	b.finish(b.startInvited("booking-client", "booking-workspace", "client"))
	const path = "/portal/appointments/new"
	status, body, _ := b.request("GET", path+"?lang=en&date="+near.Format(time.DateOnly), nil, "")
	if status != http.StatusOK || strings.Contains(body, near.UTC().Format(time.RFC3339)) {
		t.Fatalf("picker offered a time before a hold could finish: %d", status)
	}
	status, body, _ = b.request(http.MethodGet, path+"?lang=en&date="+later.Format(time.DateOnly), nil, "")
	nextDay := time.Date(later.Year(), later.Month(), later.Day(), laterHour, laterMinute, 0, 0, copenhagen).UTC().Format(time.RFC3339)
	if status != http.StatusOK || !strings.Contains(body, nextDay) {
		t.Fatalf("picker omitted a later time that can be held: %d", status)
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

func TestIntroductionPickerSelectsTheFirstAvailableDay(t *testing.T) {
	monday := time.Date(2026, 12, 14, 20, 0, 0, 0, copenhagen)
	tuesday := monday.AddDate(0, 0, 1)
	wednesday := monday.AddDate(0, 0, 2)
	slots := []booking.Interval{
		{Start: tuesday, End: tuesday.Add(30 * time.Minute)},
		{Start: wednesday, End: wednesday.Add(30 * time.Minute)},
	}
	for _, trial := range []struct {
		name, requestedDate, want string
		slots                     []booking.Interval
	}{
		{"first available", "", "2026-12-15", slots},
		{"explicit empty day", "2026-12-14", "2026-12-14", slots},
		{"explicit available day", "2026-12-16", "2026-12-16", slots},
		{"empty week", "", "2026-12-14", nil},
	} {
		t.Run(trial.name, func(t *testing.T) {
			week, valid := introductionSearchWeek(monday, trial.requestedDate, "", 30)
			if !valid {
				t.Fatal("expected a date within the booking horizon")
			}
			days := groupAppointmentSlots(week.Days, trial.slots, "en")
			if got := week.displayDate(trial.requestedDate, days); got != trial.want {
				t.Errorf("selected date = %s, want %s", got, trial.want)
			}
		})
	}
}

func TestIntroductionPickerKeepsTheCurrentWeekAfterMonday(t *testing.T) {
	b, _, _ := introductionBrowserFixture(t)
	zero := time.Duration(0)
	b.svc.introBooking.policy.LeadTime = &zero
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			now := time.Now().In(copenhagen)
			monday := now.AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
			mondayDate := monday.Format(time.DateOnly)
			status, body, _ := b.request(http.MethodGet, introductionPickerPath+"?week="+mondayDate+"&lang="+lang, nil, "")
			if status != http.StatusOK || !strings.Contains(body, `<html lang="`+lang+`">`) ||
				!strings.Contains(body, `id="booking-date"`) {
				t.Fatalf("the week link should still show this week's calendar: %d", status)
			}
			tomorrow := now.AddDate(0, 0, 1)
			if tomorrow.Weekday() != time.Monday {
				hour, minute := 16, 30
				if tomorrow.Weekday() == time.Saturday || tomorrow.Weekday() == time.Sunday {
					hour, minute = 9, 0
				}
				start := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), hour, minute, 0, 0, copenhagen)
				if !strings.Contains(body, `name="start" value="`+start.UTC().Format(time.RFC3339)+`"`) {
					t.Fatal("an available time later in this week was omitted")
				}
			}
			if mondayDate != now.Format(time.DateOnly) {
				past := time.Date(monday.Year(), monday.Month(), monday.Day(), 16, 30, 0, 0, copenhagen)
				if strings.Contains(body, `name="start" value="`+past.UTC().Format(time.RFC3339)+`"`) {
					t.Fatal("the current week offered a time on an elapsed day")
				}
				status, _, _ := b.request(http.MethodGet, introductionPickerPath+"?date="+mondayDate+"&lang="+lang, nil, "")
				if status != http.StatusNotFound {
					t.Fatalf("a direct request for an elapsed date returned %d", status)
				}
			}
			status, _, _ = b.request(http.MethodGet, introductionPickerPath+"?week="+monday.AddDate(0, 0, -7).Format(time.DateOnly)+"&lang="+lang, nil, "")
			if status != http.StatusNotFound {
				t.Fatalf("a fully elapsed week returned %d", status)
			}
		})
	}
}

func TestIntroductionSearchWeekClipsTheBookingWindow(t *testing.T) {
	wednesday := time.Date(2026, 12, 16, 17, 0, 0, 0, copenhagen)
	for _, trial := range []struct {
		name, weekDate, selected, monday, availableStart, availableEnd string
	}{
		{"current week", "2026-12-14", "2026-12-16", "2026-12-14", "2026-12-16", "2026-12-21"},
		{"last week", "2027-01-03", "2026-12-31", "2026-12-28", "2026-12-28", "2027-01-01"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			week, valid := introductionSearchWeek(wednesday, "", trial.weekDate, 16)
			if !valid || week.Selected.Format(time.DateOnly) != trial.selected ||
				week.Days.Start.Format(time.DateOnly) != trial.monday ||
				week.Available.Start.Format(time.DateOnly) != trial.availableStart ||
				week.Available.End.Format(time.DateOnly) != trial.availableEnd {
				t.Fatalf("week %s produced unexpected available dates: %+v", trial.weekDate, week)
			}
		})
	}
	for _, weekDate := range []string{"2026-12-07", "2027-01-04"} {
		if _, valid := introductionSearchWeek(wednesday, "", weekDate, 16); valid {
			t.Fatalf("week %s fell outside the entire booking window", weekDate)
		}
	}
	if _, valid := introductionSearchWeek(wednesday, "2027-01-01", "", 16); valid {
		t.Fatal("a direct request for a date outside the window was accepted")
	}
}

func TestIntroductionPickerLetsCustomersJumpToADate(t *testing.T) {
	b, start, policy := introductionBrowserFixture(t)
	today := time.Now().In(copenhagen)
	last := today.AddDate(0, 0, policy.policy.HorizonDays-1).Format(time.DateOnly)
	selected := start.AddDate(0, 0, 2).Format(time.DateOnly)
	b.svc.introBooking.policy.ClosedDates = []string{selected}
	for _, trial := range []struct{ lang, other, label, slotDate string }{
		{"en", "da", "Show day", start.Format("Mon 2 Jan")},
		{"da", "en", "Vis dag", "Man " + start.Format("02.01")},
	} {
		path := introductionPickerPath + "?lang=" + trial.lang + "&date=" + selected
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `<form class="booking-date" method="get">`) ||
			!strings.Contains(body, `id="booking-date" name="date" type="date" value="`+selected+`"`) ||
			!strings.Contains(body, `min="`+today.Format(time.DateOnly)+`" max="`+last+`"`) ||
			!strings.Contains(body, `?lang=`+trial.other+`&amp;date=`+selected+`"`) ||
			!strings.Contains(body, `?week=`+selected+`&amp;lang=`+trial.lang+`"`) ||
			!strings.Contains(body, `?date=`+start.Format(time.DateOnly)+`&amp;lang=`+trial.lang+`#booking-selected-day"`) ||
			strings.Count(body, `id="booking-selected-day"`) != 1 ||
			!strings.Contains(body, trial.label) || strings.Count(body, `class="booking-day"`) != 1 {
			t.Fatalf("%s date selection or its available times were missing: %d", trial.lang, status)
		}
		if strings.Count(body, `aria-current="date"`) != 1 || strings.Contains(body, `class="booking-action"`) ||
			strings.Contains(body, `name="start"`) {
			t.Errorf("%s let the customer book a different day from the one selected", trial.lang)
		}
		status, body, _ = b.request(http.MethodGet, introductionPickerPath+"?lang="+trial.lang+"&date="+start.Format(time.DateOnly), nil, "")
		if status != http.StatusOK || !strings.Contains(body, `class="booking-action"`) ||
			!strings.Contains(body, `aria-label="`+trial.slotDate+`, 16:30"`) {
			t.Errorf("%s booking options did not identify the selected day and time", trial.lang)
		}
	}
	after := today.AddDate(0, 0, policy.policy.HorizonDays).Format(time.DateOnly)
	if status, _, _ := b.request(http.MethodGet, introductionPickerPath+"?date="+after, nil, ""); status != http.StatusNotFound {
		t.Fatalf("the booking page admitted a date after the booking window: %d", status)
	}
}

func TestIntroductionWeekNavigationOpensTheFirstAvailableDay(t *testing.T) {
	b, monday, _ := introductionBrowserFixture(t)
	mondayDate := monday.Format(time.DateOnly)
	tuesday := monday.AddDate(0, 0, 1)
	saturday := time.Date(monday.Year(), monday.Month(), monday.Day()+5, 9, 0, 0, 0, copenhagen)
	previous := monday.AddDate(0, 0, -7).Format(time.DateOnly)
	b.svc.introBooking.policy.ClosedDates = []string{mondayDate}
	for _, trial := range []struct{ lang, other string }{{"en", "da"}, {"da", "en"}} {
		lang := trial.lang
		page := mustPage(t, b, introductionPickerPath+"?date="+previous+"&lang="+lang)
		if !strings.Contains(page, `?week=`+mondayDate+`&amp;lang=`+lang+`"`) {
			t.Fatalf("%s week navigation did not keep week and date selection distinct", lang)
		}
		page = mustPage(t, b, introductionPickerPath+"?week="+mondayDate+"&lang="+lang)
		_, afterPicker, pickerFound := strings.Cut(page, `<form class="booking-picker" data-view="week"`)
		picker, _, pickerClosed := strings.Cut(afterPicker, "</form>")
		if !pickerFound || !pickerClosed || !strings.Contains(picker, `<nav class="booking-day-navigation"`) {
			t.Errorf("%s day shortcuts must share the reservation button's scroll area", lang)
		}
		if !strings.Contains(page, `id="booking-date" name="date" type="date" value="`+tuesday.Format(time.DateOnly)+`"`) ||
			!strings.Contains(page, `name="start" value="`+tuesday.UTC().Format(time.RFC3339)+`"`) ||
			!strings.Contains(page, `name="start" value="`+saturday.UTC().Format(time.RFC3339)+`"`) ||
			strings.Contains(page, `name="start" value="`+monday.UTC().Format(time.RFC3339)+`"`) ||
			strings.Count(page, `class="booking-action"`) != 1 ||
			strings.Contains(page, `aria-current="date"`) ||
			!strings.Contains(page, `?lang=`+trial.other+`&amp;week=`+mondayDate+`"`) ||
			!strings.Contains(page, `?week=`+previous+`&amp;lang=`+lang+`"`) {
			t.Fatalf("%s week did not offer Tuesday and Saturday together with one reservation action", lang)
		}
		if strings.Count(page, `class="booking-agenda-day"`) != 7 {
			t.Errorf("%s appointment calendar did not render all seven dates", lang)
		}
		for _, day := range []time.Time{tuesday, saturday} {
			headingLink := `<h2><a href="` + introductionPickerPath + `?date=` + day.Format(time.DateOnly) + `&amp;lang=` + lang + `#booking-selected-day">`
			if !strings.Contains(page, headingLink) {
				t.Errorf("%s appointment calendar heading did not link to %s", lang, day.Format(time.DateOnly))
			}
		}
		if strings.Contains(page, `<h2><a href="`+introductionPickerPath+`?date=`+mondayDate) {
			t.Errorf("%s appointment calendar linked the closed Monday", lang)
		}
	}
	for _, query := range []string{"?week=", "?week=invalid", "?week=" + mondayDate + "&date=" + mondayDate} {
		if status, _, _ := b.request(http.MethodGet, introductionPickerPath+query, nil, ""); status != http.StatusNotFound {
			t.Fatalf("invalid or ambiguous week returned %d", status)
		}
	}
	b.svc.introBooking.provider = appointmentBusyFunc(func(context.Context, booking.Interval) (booking.BusySnapshot, error) {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	})
	status, page, _ := b.request(http.MethodGet, introductionPickerPath+"?week="+mondayDate+"&lang=da", nil, "")
	if status != http.StatusServiceUnavailable || !strings.Contains(page, `?lang=da&amp;week=`+mondayDate+`"`) ||
		strings.Contains(page, `name="start"`) {
		t.Fatal("retry lost the selected week or displayed unverified times")
	}
}

func TestIntroductionPickerShowsOneEmptyStateForAnUnavailableWeek(t *testing.T) {
	first := time.Date(2026, 12, 7, 0, 0, 0, 0, copenhagen)
	week := booking.Interval{Start: first, End: first.AddDate(0, 0, 7)}
	for _, trial := range []struct{ lang, message string }{
		{"en", "There are no available times this week."},
		{"da", "Der er ingen ledige tider i denne uge."},
	} {
		page := pageData{
			Kind: "appointment-booking", Lang: trial.lang,
			AppointmentDate: first.Format(time.DateOnly), AppointmentNextDay: week.End.Format(time.DateOnly),
			AppointmentSlotDays: groupAppointmentSlots(week, nil, trial.lang),
		}
		var rendered strings.Builder
		if err := browserPage.ExecuteTemplate(&rendered, "portal.html", page); err != nil {
			t.Fatal(err)
		}
		body := rendered.String()
		if strings.Count(body, trial.message) != 1 || strings.Contains(body, `class="booking-day"`) ||
			strings.Contains(body, `name="start"`) || !strings.Contains(body, "week=2026-12-14&amp;lang="+trial.lang) {
			t.Errorf("%s unavailable week should show one message and keep week navigation", trial.lang)
		}
	}
}

func TestIntroductionPickerLabelsAWeekAcrossNewYear(t *testing.T) {
	first := time.Date(2026, 12, 28, 0, 0, 0, 0, copenhagen)
	week := booking.Interval{Start: first, End: first.AddDate(0, 0, 7)}
	friday := first.AddDate(0, 0, 4).Add(16*time.Hour + 30*time.Minute)
	saturday := first.AddDate(0, 0, 5).Add(9 * time.Hour)
	slots := []booking.Interval{
		{Start: friday, End: friday.Add(30 * time.Minute)},
		{Start: saturday, End: saturday.Add(30 * time.Minute)},
	}
	for _, trial := range []struct{ lang, startLabel, endLabel, fridayLabel string }{
		{"en", "28 Dec", "3 Jan", "Fri 1 Jan"},
		{"da", "28.12", "03.01", "Fre 01.01"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			page := pageData{
				Lang: trial.lang, AppointmentDate: friday.Format(time.DateOnly),
				AppointmentSlotDays: groupAppointmentSlots(week, slots, trial.lang),
			}
			var rendered strings.Builder
			for _, name := range []string{"appointment-week-toolbar", "appointment-week-navigation", "appointment-day"} {
				if err := browserPage.ExecuteTemplate(&rendered, name, page); err != nil {
					t.Fatal(err)
				}
			}
			body := rendered.String()
			rangeLabel := `<time datetime="2026-12-28">` + trial.startLabel + `</time> – <time datetime="2027-01-03">` + trial.endLabel + `</time>`
			if !strings.Contains(body, rangeLabel) {
				t.Fatal("the week range did not identify both months")
			}
			context := `<span class="booking-day-context">` + trial.fridayLabel + `</span>`
			if !strings.Contains(body, `<strong>1</strong>`) || !strings.Contains(body, context) {
				t.Fatal("the compact date lost the day number or its full accessible date")
			}
			if !strings.Contains(body, `?date=2027-01-02&amp;lang=`+trial.lang+`#booking-selected-day`) ||
				strings.Count(body, `class="booking-day"`) != 1 || strings.Count(body, `name="start"`) != 1 ||
				!strings.Contains(body, friday.UTC().Format(time.RFC3339)) || strings.Contains(body, saturday.UTC().Format(time.RFC3339)) {
				t.Fatal("customers must see the whole week's dates and only the selected day's times")
			}
		})
	}
}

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

func bookFixtureIntroduction(t *testing.T, b *browserFixture, start time.Time) string {
	t.Helper()
	form := firstIntroductionForm(t, b, start)
	status, _, _ := b.request(http.MethodPost, introductionPickerPath, form, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("booking returned %d", status)
	}
	return form.Get("reservation")
}

func TestCustomerBooksAnAvailableIntroduction(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	b.svc.introBooking.policy.Openings[0].Start = 9 * time.Hour
	const path = introductionPickerPath
	page := mustPage(t, b, path+"?lang=en&week="+start.Format(time.DateOnly))
	form := workNativeForm(t, page, "appointments/new")
	form.Set("start", start.UTC().Format(time.RFC3339))
	beforeWorkEnds := time.Date(start.Year(), start.Month(), start.Day(), 16, 15, 0, 0, copenhagen)
	outside := cloneValues(form)
	outside.Set("start", beforeWorkEnds.UTC().Format(time.RFC3339))
	if status, _, _ := b.request(http.MethodPost, path, outside, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a weekday opening admitted an appointment before work ends: %d", status)
	}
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
	date := start.Format(time.DateOnly)
	for _, lang := range []string{"en", "da"} {
		competing.Set("lang", lang)
		status, body, _ = b.request(http.MethodPost, path, competing, b.site.URL)
		if status != http.StatusConflict {
			t.Fatalf("direct submission of an occupied time: %d", status)
		}
		if !strings.Contains(body, `href="`+path+`?lang=`+lang+`&amp;date=`+date+`"`) {
			t.Errorf("%s booking conflict did not return to the attempted date", lang)
		}
	}
}

func TestPrivatePreviewIntroductionCompletesInItsFictionalCalendar(t *testing.T) {
	b := newBrowserFixture(t)
	demo, _ := unifiedPreviewFixture(t, b.pool)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	start, policy := appointmentHoldFixture(t)
	policy.calendarBinding = strings.Repeat("a", 64)
	b.svc.introBooking = &policy
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-appointment-history", "portal-appointment-booking"}, []any{true, true, true})
	if err := b.svc.LinkClientPreview(demo, func(ctx context.Context) error { return CheckSchemaCurrent(ctx, demo) }); err != nil {
		t.Fatal(err)
	}
	b.atRoot()
	b.as(sharedOperator)
	callback := b.startAt("/sign-in?lang=en")
	if status, _, headers := b.request("GET", callback, nil, ""); status != http.StatusSeeOther || headers.Get("Location") != "/?lang=en" {
		t.Fatalf("shared operator sign-in returned %d", status)
	}
	preview := url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}}
	if status, _, _ := b.request("POST", "/preview", preview, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not enter preview: %d", status)
	}
	const picker = "/appointments/new"
	status, body, _ := b.request("GET", picker+"?lang=en&date="+start.Format(time.DateOnly), nil, "")
	if status != http.StatusOK {
		t.Fatalf("fictional appointment picker returned %d", status)
	}
	form := workNativeForm(t, body, "appointments/new")
	form.Set("start", start.UTC().Format(time.RFC3339))
	for range 2 {
		if status, _, _ = b.request("POST", picker, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("booking or its retry in preview returned %d", status)
		}
	}
	status, body, _ = b.request("GET", "/appointments?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Confirmed") || strings.Contains(body, "Calendar confirmation pending") {
		t.Fatalf("the fictional booking did not reach its completed state: %d", status)
	}
	var observations int
	if err := demo.QueryRow(t.Context(), `SELECT count(*) FROM portal_appointment_calendar_observations WHERE outcome='created'`).Scan(&observations); err != nil || observations != 1 {
		t.Fatalf("the preview did not record exactly one fictional confirmation: %v", err)
	}
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_appointment_calendar_intents`).Scan(&observations); err != nil || observations != 0 {
		t.Fatalf("the fictional booking reached the ordinary store: %v", err)
	}
	leave := url.Values{"csrf_token": {b.csrf("/")}, "lang": {"en"}}
	if status, _, _ := b.request("POST", "/preview/leave", leave, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not return from preview: %d", status)
	}
	preview.Set("csrf_token", b.csrf("/operator"))
	if status, _, _ := b.request("POST", "/preview", preview, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the existing fictional workspace blocked returning to preview: %d", status)
	}
	status, body, _ = b.request("GET", "/appointments?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Bekræftet") {
		t.Fatalf("the booking did not stay confirmed in the fictional workspace: %d", status)
	}
}
