package identity

// cspell:words åbningstider åbent velkommen mandag tirsdag kursus mødes torvet overtaget skrevet boern fiktiv nyhed nyheder aabningstider børn ø skolen

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const newsPath = "/portal/requests/" + proposalRequestID + "/news"

func setNewsFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-news"),
		[]any{true, true, true, true, true, true, true, true, on})
}

// newsFixture has a customer whose website is open for news in these languages, and the
// address that the website fetches them from.
func newsFixture(t *testing.T, languages string) (b *browserFixture, operator *http.Client, feed string) {
	t.Helper()
	b = billingFixture(t)
	placeInvoiceOrder(t, b)
	customer := b.client
	operator = triageSignIn(t, b, "news-operator", "operator-workspace", "operator")
	setNewsFlags(t, b, true)
	seedProjectHandoffReady(t, migrationDB(t))
	confirmProjectHandoff(t, b, progressOperatorPath)
	feed = openFixtureNews(t, b, languages)
	b.client = customer
	return b, operator, feed
}

// openFixtureNews saves the languages as the operator and returns the website's address.
func openFixtureNews(t *testing.T, b *browserFixture, languages string) string {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "news")
	form.Set("languages", languages)
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/news", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("opening the news returned %d", status)
	}
	address := regexp.MustCompile(`/portal/news/[A-Z2-7]{26}`).FindString(mustPage(t, b, progressOperatorPath+"?lang=en"))
	if address == "" {
		t.Fatal("the operator's page doesn't say where the website fetches the news")
	}
	return address
}

// newsForm is the form on the page, filled in with a Danish post.
func newsForm(t *testing.T, b *browserFixture, query, title, text string) url.Values {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, newsPath+"?lang=en"+query), "news")
	form.Set("title-da", title)
	form.Set("text-da", text)
	return form
}

func postNews(t *testing.T, b *browserFixture, form url.Values, want int) string {
	t.Helper()
	status, page, _ := b.request(http.MethodPost, newsPath, form, b.site.URL)
	if status != want {
		t.Fatalf("saving a post returned %d, want %d", status, want)
	}
	return page
}

// fetchedNews is what the website gets.
func fetchedNews(t *testing.T, b *browserFixture, feed string) []publicNewsPost {
	t.Helper()
	status, body, header := b.request(http.MethodGet, feed, nil, "")
	if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("the website got %d, %s", status, header.Get("Content-Type"))
	}
	var posts []publicNewsPost
	if err := json.Unmarshal([]byte(body), &posts); err != nil {
		t.Fatal(err)
	}
	return posts
}

func TestAWebsiteFetchesThePostsItsCustomerWrites(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("a website without news got %v", posts)
	}
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), newsPath) {
		t.Error("the project doesn't link to its news")
	}

	form := newsForm(t, b, "", "Nye åbningstider", "Vi har åbent <b>hver</b> dag.\r\n\r\nVelkommen.")
	form.Set("day", "2026-11-02")
	postNews(t, b, form, http.StatusSeeOther)
	// A form that is sent twice adds one post.
	postNews(t, b, form, http.StatusSeeOther)
	posts := fetchedNews(t, b, feed)
	if len(posts) != 1 || posts[0].ID != "nye-aabningstider" || posts[0].Date != "2026-11-02" ||
		posts[0].Texts["da"] != (storedNewsText{Title: "Nye åbningstider", Text: "Vi har åbent <b>hver</b> dag.\n\nVelkommen."}) {
		t.Fatalf("the website got %+v", posts)
	}
	if page := mustPage(t, b, newsPath+"?lang=en&post=nye-aabningstider"); strings.Contains(page, "<b>hver</b>") || !strings.Contains(page, "&lt;b&gt;hver&lt;/b&gt;") {
		t.Error("the page doesn't show the text as it was written")
	}

	// A correction keeps the address, also with another title.
	postNews(t, b, newsForm(t, b, "&post=nye-aabningstider", "Lukket mandag", "Vi ses tirsdag."), http.StatusSeeOther)
	posts = fetchedNews(t, b, feed)
	if len(posts) != 1 || posts[0].ID != "nye-aabningstider" || posts[0].Date != "2026-11-02" || posts[0].Texts["da"].Title != "Lukket mandag" {
		t.Fatalf("after the correction the website got %+v", posts)
	}

	removal := workNativeForm(t, mustPage(t, b, newsPath+"?lang=en"), "removal")
	if status, _, _ := b.request(http.MethodPost, newsPath+"/removal", removal, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("removing the post returned %d", status)
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("the website still gets %+v", posts)
	}
}

func TestARefusedPostKeepsWhatTheCustomerWrote(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	tomorrow := newsToday().AddDate(0, 0, 1).Format(time.DateOnly)
	for name, change := range map[string]func(url.Values){
		"a day in the future":          func(form url.Values) { form.Set("day", tomorrow) },
		"no day":                       func(form url.Values) { form.Set("day", "") },
		"no title":                     func(form url.Values) { form.Set("title-da", " ") },
		"a long title":                 func(form url.Values) { form.Set("title-da", strings.Repeat("ø", newsTitleLimit+1)) },
		"a title with too many emojis": func(form url.Values) { form.Set("title-da", strings.Repeat("🎉", newsTitleLimit/2+1)) },
	} {
		form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
		change(form)
		page := postNews(t, b, form, http.StatusBadRequest)
		if !strings.Contains(page, "Vi mødes på torvet.") || !strings.Contains(page, `role="alert"`) {
			t.Errorf("%s: the page lost the text or doesn't say what is wrong", name)
		}
	}
	unknown := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
	unknown.Set("title-en", "A language the website doesn't have")
	if status, _, _ := b.request(http.MethodPost, newsPath, unknown, b.site.URL); status == http.StatusSeeOther {
		t.Error("a field for another language was accepted")
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("a refused post reached the website: %+v", posts)
	}
}

func TestTheLongestPostReachesTheWebsite(t *testing.T) {
	b, _, feed := newsFixture(t, "da,en")
	longest := strings.Repeat("🎉", newsTextLimit)
	form := newsForm(t, b, "", "Kursus", longest)
	form.Set("title-en", "Course")
	form.Set("text-en", longest)
	postNews(t, b, form, http.StatusSeeOther)
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["da"].Text != longest || posts[0].Texts["en"].Text != longest {
		t.Fatal("the website did not get the whole text in both languages")
	}
}

func TestAnOldFormDoesNotReplaceANewerPost(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Kursus", "Første tekst."), http.StatusSeeOther)
	old := newsForm(t, b, "&post=kursus", "Kursus", "Tekst fra den gamle fane.")
	removal := workNativeForm(t, mustPage(t, b, newsPath+"?lang=en"), "removal")
	postNews(t, b, newsForm(t, b, "&post=kursus", "Kursus", "Anden tekst."), http.StatusSeeOther)

	if page := postNews(t, b, old, http.StatusConflict); !strings.Contains(page, "Tekst fra den gamle fane.") {
		t.Error("the page lost the text of the old form")
	}
	if status, _, _ := b.request(http.MethodPost, newsPath+"/removal", removal, b.site.URL); status != http.StatusConflict {
		t.Fatalf("an old form removed the post: %d", status)
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["da"].Text != "Anden tekst." {
		t.Fatalf("the website got %+v", posts)
	}
}

func TestAnotherTextInAFormAlreadySentIsNotLost(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
	postNews(t, b, form, http.StatusSeeOther)
	// The customer goes back in the browser, writes something else and saves again.
	form.Set("text-da", "Vi mødes i skolen.")
	if page := postNews(t, b, form, http.StatusConflict); !strings.Contains(page, "Vi mødes i skolen.") {
		t.Error("the page lost what the customer wrote the second time")
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["da"].Text != "Vi mødes på torvet." {
		t.Fatalf("the website got %+v", posts)
	}
}

func TestALanguageThatComesBackStillHasItsTexts(t *testing.T) {
	b, operator, feed := newsFixture(t, "da,en")
	form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
	form.Set("title-en", "Course")
	form.Set("text-en", "We meet in the square.")
	postNews(t, b, form, http.StatusSeeOther)
	customer := b.client
	for _, languages := range []string{"da", "da,en"} {
		b.client = operator
		openFixtureNews(t, b, languages)
		b.client = customer
		if languages == "da" {
			postNews(t, b, newsForm(t, b, "&post=kursus", "Kursus", "Vi mødes i skolen."), http.StatusSeeOther)
		}
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["da"].Text != "Vi mødes i skolen." || posts[0].Texts["en"].Text != "We meet in the square." {
		t.Fatalf("the website got %+v", posts)
	}
}

func TestAPostWaitsForItsTextInEveryLanguage(t *testing.T) {
	b, operator, feed := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Kursus", "Vi mødes på torvet."), http.StatusSeeOther)
	customer := b.client
	b.client = operator
	if again := openFixtureNews(t, b, "da,en"); again != feed {
		t.Fatal("another choice of languages changed the address")
	}
	b.client = customer
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("the website got a post without a page in English: %+v", posts)
	}
	if !strings.Contains(mustPage(t, b, newsPath+"?lang=en"), "Not shown on the website") {
		t.Error("the customer isn't told that the post waits")
	}
	form := newsForm(t, b, "&post=kursus", "Kursus", "Vi mødes på torvet.")
	form.Set("title-en", "Course")
	form.Set("text-en", "We meet in the square.")
	postNews(t, b, form, http.StatusSeeOther)
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["en"].Title != "Course" {
		t.Fatalf("the website got %+v", posts)
	}
}

func TestOnlyTheCustomerOfTheWebsiteReachesItsNews(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Kursus", "Vi mødes på torvet."), http.StatusSeeOther)
	form := newsForm(t, b, "&post=kursus", "Overtaget", "Skrevet af en anden.")
	customer := b.client

	triageSignIn(t, b, "other-news-client", "other-workspace", "client")
	form.Set("csrf_token", b.csrf(codeTokenPath))
	if status, _, _ := b.request(http.MethodGet, newsPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("another customer read the news page: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, newsPath, form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("another customer changed the post: %d", status)
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 1 || posts[0].Texts["da"].Title != "Kursus" {
		t.Fatalf("the website got %+v", posts)
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/news/"+strings.Repeat("A", 26), nil, ""); status != http.StatusNotFound {
		t.Errorf("an unknown address returned %d", status)
	}

	b.client = customer
	setNewsFlags(t, b, false)
	for _, path := range []string{newsPath, feed} {
		if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
			t.Errorf("%s returned %d while the news is switched off", path, status)
		}
	}
	if strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), newsPath) {
		t.Error("the project links to the news while it is switched off")
	}
}

func TestAProjectWithoutNewsHasNoNewsPage(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	setNewsFlags(t, b, true)
	if status, _, _ := b.request(http.MethodGet, newsPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("the page returned %d before the operator opened it", status)
	}
	if strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), newsPath) {
		t.Error("the project links to news it doesn't have")
	}
}

func TestThePostAddressComesFromItsTitle(t *testing.T) {
	for title, want := range map[string]string{
		"Nye åbningstider":             "nye-aabningstider",
		"Kursus for børn, 8–12 år!":    "kursus-for-boern-8-12-aar",
		"  ??  ":                       "nyhed",
		strings.Repeat("ø", 60):        strings.Repeat("oe", 30),
		strings.Repeat("a", 59) + " b": strings.Repeat("a", 59),
	} {
		if got := newsName(title); got != want {
			t.Errorf("%q became %q, want %q", title, got, want)
		}
	}
	if got := freeNewsName("Kursus", []string{"kursus", "kursus-2"}); got != "kursus-3" {
		t.Errorf("the third post with the same title became %q", got)
	}
}
