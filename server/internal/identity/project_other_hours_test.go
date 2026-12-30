package identity

// cspell:words Juleaften Ferie

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	otherDaysPath = hoursPath + "/days"
	otherRemoval  = otherDaysPath + "/removal"
)

// otherDaysFixture is a website with a saved week, and a function that gives what it fetches.
func otherDaysFixture(t *testing.T, languages string) (*browserFixture, func() string) {
	t.Helper()
	b, _, feed := newsFixture(t, languages)
	setHoursFlags(t, b, true)
	if strings.Contains(mustPage(t, b, hoursPath+"?lang=en"), otherDaysPath) {
		t.Fatal("days can be added before the usual week")
	}
	if status, _, _ := b.request(http.MethodPost, hoursPath, workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours"), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving the week returned %d", status)
	}
	return b, func() string {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, feed+"/hours", nil, "")
		if status != http.StatusOK {
			t.Fatalf("the website got %d", status)
		}
		return body
	}
}

func TestCustomerAddsDaysWithOtherHours(t *testing.T) {
	b, fetched := otherDaysFixture(t, "da,en")
	if strings.Contains(fetched(), `"days"`) {
		t.Fatal("the website would lose its own days before the customer has any here")
	}
	date := newsToday().AddDate(0, 0, 10).Format(time.DateOnly)
	form := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours/days")
	for name, value := range map[string]string{"date": date, "start-0": "13:00", "end-0": "15:00", "start-1": "09:00", "end-1": "12:00", "reason-da": "Juleaften", "reason-en": "Christmas Eve"} {
		form.Set(name, value)
	}
	for range 2 { // the same form sent again adds nothing
		if status, _, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("adding a day returned %d", status)
		}
	}
	want := `"days":[{"date":"` + date + `","periods":[{"start":"09:00","end":"12:00"},{"start":"13:00","end":"15:00"}],"texts":{"da":"Juleaften","en":"Christmas Eve"}}]}`
	if body := fetched(); !strings.HasSuffix(body, want) {
		t.Fatalf("the website got %s", body)
	}
	if page := mustPage(t, b, hoursPath+"?lang=da"); !strings.Contains(page, "Juleaften</h3>") || !strings.Contains(page, "09:00–12:00, 13:00–15:00") {
		t.Fatal("the page does not show the day")
	}
	form.Set("reason-en", "Closed early")
	if status, page, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusBadRequest || !strings.Contains(page, "already here") {
		t.Fatalf("another change to the same day returned %d", status)
	}
	removal := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "days/removal")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, otherRemoval, removal, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("removing a day returned %d", status)
		}
	}
	if body := fetched(); !strings.HasSuffix(body, `"days":[]}`) {
		t.Fatalf("after the removal the website got %s", body)
	}
	// The form for the removed entry doesn't remove another one that got its date since.
	if status, _, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("adding the day again returned %d", status)
	}
	if status, page, _ := b.request(http.MethodPost, otherRemoval, removal, b.site.URL); status != http.StatusConflict || !strings.Contains(page, "Check the list") {
		t.Fatalf("an old removal form returned %d", status)
	}
	if body := fetched(); !strings.Contains(body, "Closed early") || strings.Contains(body, `"id"`) {
		t.Fatalf("after the old form the website got %s", body)
	}
}

func TestDaysThatCannotBeRightAreRefused(t *testing.T) {
	b, fetched := otherDaysFixture(t, "da")
	today := newsToday()
	form := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours/days")
	form.Set("date", today.Format(time.DateOnly))
	form.Set("reason-da", "Ferie")
	for name, change := range map[string]struct{ field, value, problem string }{
		"yesterday":        {"date", today.AddDate(0, 0, -1).Format(time.DateOnly), "from today"},
		"a typing mistake": {"date", "2207-01-01", "up to two years"},
		"no such day":      {"date", "2028-02-30", "from today"},
		"half a period":    {"start-0", "09:00", "Enter both times"},
		"no reason":        {"reason-da", " ", "Say why"},
		"a long reason":    {"reason-da", strings.Repeat("🎄", 31), "Say why"},
	} {
		t.Run(name, func(t *testing.T) {
			before := form.Get(change.field)
			form.Set(change.field, change.value)
			defer form.Set(change.field, before)
			status, page, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL)
			if status != http.StatusBadRequest || !strings.Contains(page, change.problem) {
				t.Fatalf("returned %d without %q", status, change.problem)
			}
		})
	}
	if strings.Contains(fetched(), `"days"`) {
		t.Fatal("a refused day was saved")
	}
	if status, _, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("today returned %d", status)
	}
	// A language that the website gets later has the reason that is there.
	fixtureExec(t, migrationDB(t), `UPDATE portal_news_sites SET languages='da,en'`)
	if body := fetched(); !strings.Contains(body, `"texts":{"da":"Ferie","en":"Ferie"}`) {
		t.Fatalf("the website got %s", body)
	}
	// A form from before the change has too few reasons.
	form.Set("date", today.AddDate(0, 0, 1).Format(time.DateOnly))
	if status, _, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a form for the old languages returned %d", status)
	}
	// The next change drops the days that have passed.
	fixtureExec(t, migrationDB(t), `UPDATE portal_news_sites SET other_days=jsonb_set(other_days,'{0,date}','"2026-01-01"')`)
	form.Set("reason-en", "Holiday")
	if status, _, _ := b.request(http.MethodPost, otherDaysPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the next day returned %d", status)
	}
	if strings.Contains(fetched(), "2026-01-01") {
		t.Fatal("a day that has passed is still there")
	}
	triageSignIn(t, b, "other-days-customer", "other-days-workspace", "client")
	form.Set("csrf_token", b.csrf(codeTokenPath))
	for _, path := range []string{otherDaysPath, otherRemoval} {
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusNotFound {
			t.Fatalf("another workspace's customer got %d from %s", status, path)
		}
	}
}
