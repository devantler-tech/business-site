package identity

// cspell:words Mandag Tirsdag

import (
	"net/http"
	"strings"
	"testing"
)

const hoursPath = "/portal/requests/" + proposalRequestID + "/hours"

func setHoursFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-news", "portal-opening-hours"),
		[]any{true, true, true, true, true, true, true, true, true, on})
}

func TestAWebsiteFetchesItsOpeningHours(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	fetched := func(want int) string {
		t.Helper()
		status, body, header := b.request(http.MethodGet, feed+"/hours", nil, "")
		if status != want || want == http.StatusOK && !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Fatalf("the website got %d, %s", status, header.Get("Content-Type"))
		}
		return body
	}
	fetched(http.StatusNotFound) // switched off
	setHoursFlags(t, b, true)
	if body := fetched(http.StatusOK); body != `{"week":[],"days":[]}` {
		t.Fatalf("a website without hours got %s", body)
	}
	form := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours")
	for name, value := range map[string]string{"start-0-0": "13:00", "end-0-0": "24:00", "start-0-1": "09:00", "end-0-1": "12:00", "start-6-0": "10:00", "end-6-0": "14:00"} {
		form.Set(name, value)
	}
	if status, _, _ := b.request(http.MethodPost, hoursPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving returned %d", status)
	}
	want := `{"week":[[{"start":"09:00","end":"12:00"},{"start":"13:00","end":"24:00"}],[],[],[],[],[],[{"start":"10:00","end":"14:00"}]],"days":[]}`
	if body := fetched(http.StatusOK); body != want {
		t.Fatalf("the website got %s", body)
	}
	// The list of posts stays as websites know it.
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("the news list changed: %+v", posts)
	}
	// A finished project keeps its hours on the website, until its hosting ends.
	fixtureExec(t, migrationDB(t), endProject)
	if body := fetched(http.StatusOK); body != want {
		t.Fatalf("a closed project gave %s", body)
	}
	fixtureExec(t, migrationDB(t), withdrawProject)
	fetched(http.StatusNotFound)
}

func TestCustomerSavesWeeklyOpeningHours(t *testing.T) {
	b, _, _ := newsFixture(t, "da,en")
	customer := b.client
	if status, _, _ := b.request(http.MethodGet, hoursPath, nil, ""); status != http.StatusNotFound {
		t.Fatalf("opening hours returned %d without their own flag", status)
	}
	setHoursFlags(t, b, true)
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), hoursPath) {
		t.Fatal("the project does not link to its opening hours")
	}
	if page := mustPage(t, b, hoursPath+"?lang=da"); !strings.Contains(page, "Mandag") || !strings.Contains(page, "Tirsdag") {
		t.Fatal("the Danish schedule is missing weekdays")
	}
	form := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours")
	// A week without any open day is a schedule too, and saving it again changes nothing.
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, hoursPath, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("saving a closed week returned %d", status)
		}
	}
	form = workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours")
	if form.Get("revision") == "" {
		t.Error("the closed week was not saved")
	}
	stale := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours")
	form.Set("start-0-0", "09:00")
	form.Set("end-0-0", "12:00")
	form.Set("start-0-1", "11:00")
	form.Set("end-0-1", "24:00")
	status, page, _ := b.request(http.MethodPost, hoursPath, form, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(page, "must not overlap") || !strings.Contains(page, `value="11:00"`) {
		t.Fatal("overlapping hours were not refused with the submitted values")
	}
	form.Set("start-0-1", "13:00")
	form.Set("end-0-1", "12:00")
	status, page, _ = b.request(http.MethodPost, hoursPath, form, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(page, "closing time must be after") {
		t.Fatal("an end before the start was not refused")
	}
	form.Set("end-0-1", "24:00")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, hoursPath, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("saving or retrying valid hours returned %d", status)
		}
	}
	stale.Set("start-0-0", "10:00")
	stale.Set("end-0-0", "14:00")
	if status, _, _ := b.request(http.MethodPost, hoursPath, stale, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a stale edit returned %d", status)
	}
	reloaded := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=da"), "hours")
	if reloaded.Get("start-0-0") != "09:00" || reloaded.Get("end-0-1") != "24:00" || reloaded.Get("start-1-0") != "" {
		t.Fatal("the saved periods or closed day were lost")
	}

	triageSignIn(t, b, "other-hours-customer", "other-hours-workspace", "client")
	reloaded.Set("csrf_token", b.csrf(codeTokenPath))
	if status, _, _ := b.request(http.MethodPost, hoursPath, reloaded, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("saving hours for another workspace returned %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, hoursPath, nil, ""); status != http.StatusNotFound {
		t.Fatalf("another workspace's customer got %d from the hours page", status)
	}
	b.client = customer
	reloaded.Set("csrf_token", b.csrf(codeTokenPath))
	setHoursFlags(t, b, false)
	if status, _, _ := b.request(http.MethodPost, hoursPath, reloaded, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("saving hours returned %d after the flag was switched off", status)
	}
}

func TestOpeningHoursEndWithTheHosting(t *testing.T) {
	b, _, _ := newsFixture(t, "da")
	setHoursFlags(t, b, true)
	form := workNativeForm(t, mustPage(t, b, hoursPath+"?lang=en"), "hours")
	fixtureExec(t, migrationDB(t), withdrawProject)
	if status, _, _ := b.request(http.MethodGet, hoursPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("opening hours returned %d after the hosting ended", status)
	}
	form.Set("start-0-0", "09:00")
	form.Set("end-0-0", "12:00")
	if status, _, _ := b.request(http.MethodPost, hoursPath, form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("saving opening hours returned %d after the hosting ended", status)
	}
}
