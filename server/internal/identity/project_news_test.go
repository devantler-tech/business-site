package identity

// cspell:words aftenen åbningstider åbent velkommen mandag tirsdag kursus mødes torvet overtaget skrevet boern fiktiv nyhed nyheder aabningstider børn ø skolen første foerste anden tekst rettet tredje når ikke frem kunde

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/picture"
	"github.com/jackc/pgx/v5/pgxpool"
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
		if !strings.Contains(page, "Vi mødes på torvet.") || !strings.Contains(page, `role="alert"`) || !strings.Contains(page, `data-unsaved="true"`) {
			t.Errorf("%s: the page lost the text, or doesn't say what is wrong or that nothing is saved", name)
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

// postNewsPicture sends the form as a browser does when it has a file field. An empty file
// is what a browser sends when nobody chose one.
func postNewsPicture(t *testing.T, b *browserFixture, form url.Values, file []byte, want int) string {
	t.Helper()
	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	for name := range form {
		if err := parts.WriteField(name, form.Get(name)); err != nil {
			t.Fatal(err)
		}
	}
	name := ""
	if file != nil {
		name = "IMG_0001.jpg"
	}
	part, err := parts.CreateFormFile("picture", name)
	if err == nil {
		_, err = part.Write(file)
	}
	if err == nil {
		err = parts.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+newsPath, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", parts.FormDataContentType())
	req.Header.Set("Origin", b.site.URL)
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	if res.StatusCode != want {
		t.Fatalf("saving a post with a picture returned %d, want %d", res.StatusCode, want)
	}
	return string(page)
}

// newsPhoto is a small picture in one colour.
func newsPhoto(t *testing.T, shade color.Color) []byte {
	t.Helper()
	photo := image.NewRGBA(image.Rect(0, 0, 40, 30))
	draw.Draw(photo, photo.Bounds(), image.NewUniform(shade), image.Point{}, draw.Src)
	var file bytes.Buffer
	if err := png.Encode(&file, photo); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func TestAWebsiteFetchesThePictureOfAPost(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
	form.Set("words-da", "Torvet en mandag")
	postNewsPicture(t, b, form, newsPhoto(t, color.Black), http.StatusSeeOther)
	posts := fetchedNews(t, b, feed)
	if len(posts) != 1 || !newsPicture.MatchString(posts[0].Picture) || posts[0].Texts["da"].Picture != "Torvet en mandag" {
		t.Fatalf("the website got %+v", posts)
	}
	first := feed + "/" + posts[0].Picture
	status, body, header := b.request(http.MethodGet, first, nil, "")
	if _, format, err := image.DecodeConfig(strings.NewReader(body)); status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" || err != nil || format != "jpeg" {
		t.Fatalf("the picture returned %d, %s, %v", status, header.Get("Content-Type"), err)
	}
	// The website refuses a picture that its name doesn't fit.
	if sum := sha256.Sum256([]byte(body)); !strings.HasSuffix(first, "-"+hex.EncodeToString(sum[:6])+".jpg") {
		t.Errorf("%s doesn't say what is in the picture", first)
	}

	// A correction without a file keeps the picture, and another picture has another address.
	kept := newsForm(t, b, "&post=kursus", "Kursus i maj", "Vi mødes på torvet.")
	kept.Set("words-da", "Torvet")
	postNewsPicture(t, b, kept, nil, http.StatusSeeOther)
	if posts = fetchedNews(t, b, feed); feed+"/"+posts[0].Picture != first || posts[0].Texts["da"].Picture != "Torvet" {
		t.Fatalf("after the correction the website got %+v", posts)
	}
	other := newsForm(t, b, "&post=kursus", "Kursus i maj", "Vi mødes på torvet.")
	other.Set("words-da", "Torvet om aftenen")
	postNewsPicture(t, b, other, newsPhoto(t, color.White), http.StatusSeeOther)
	if posts = fetchedNews(t, b, feed); posts[0].Picture == "" || feed+"/"+posts[0].Picture == first {
		t.Fatalf("after the new picture the website got %+v", posts)
	}
	if status, _, _ := b.request(http.MethodGet, first, nil, ""); status != http.StatusNotFound {
		t.Errorf("the old picture is still there: %d", status)
	}

	second := feed + "/" + posts[0].Picture
	without := newsForm(t, b, "&post=kursus", "Kursus i maj", "Vi mødes på torvet.")
	without.Set("remove-picture", "yes")
	without.Set("words-da", "Torvet om aftenen")
	postNewsPicture(t, b, without, nil, http.StatusSeeOther)
	if posts = fetchedNews(t, b, feed); posts[0].Picture != "" || posts[0].Texts["da"].Picture != "" {
		t.Fatalf("the website still gets the picture: %+v", posts)
	}
	if status, _, _ := b.request(http.MethodGet, second, nil, ""); status != http.StatusNotFound {
		t.Errorf("the removed picture is still there: %d", status)
	}
}

func TestARefusedPictureLeavesThePostAlone(t *testing.T) {
	b, _, feed := newsFixture(t, "da")
	wide := image.NewGray(image.Rect(0, 0, picture.Side+1, 1))
	var large bytes.Buffer
	if err := png.Encode(&large, wide); err != nil {
		t.Fatal(err)
	}
	for name, refused := range map[string]struct {
		file        []byte
		words, says string
	}{
		"a file that is no picture": {[]byte("<script>alert(1)</script>"), "Torvet", "not a picture we can use"},
		"a picture too large":       {large.Bytes(), "Torvet", "Choose a smaller one"},
		"a picture without words":   {newsPhoto(t, color.Black), "", "Choose the picture again"},
	} {
		form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
		form.Set("words-da", refused.words)
		if page := postNewsPicture(t, b, form, refused.file, http.StatusBadRequest); !strings.Contains(page, refused.says) || !strings.Contains(page, "Vi mødes på torvet.") {
			t.Errorf("%s: the page lost the text or doesn't say %q", name, refused.says)
		}
	}
	if posts := fetchedNews(t, b, feed); len(posts) != 0 {
		t.Fatalf("a refused picture reached the website: %+v", posts)
	}
}

func TestNewsAfterHostingEnds(t *testing.T) {
	for _, end := range []string{"last month", "shorter notice", "withdrawal"} {
		t.Run(end, func(t *testing.T) {
			b, operator, feed := newsFixture(t, "da")
			owner := migrationDB(t)
			form := newsForm(t, b, "", "Kursus", "Vi mødes på torvet.")
			form.Set("words-da", "Torvet")
			postNewsPicture(t, b, form, newsPhoto(t, color.Black), http.StatusSeeOther)
			edit := newsForm(t, b, "&post=kursus", "Kursus", "Anden tekst.")
			customer := b.client
			b.client = operator
			open := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "news")
			open.Set("languages", "en")
			b.client = customer

			// A scheduled end doesn't take the website down.
			month := currentMonth(time.Now())
			fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','fixture','operator' FROM portal_orders`, month.AddDate(0, 1, 0))
			posts := fetchedNews(t, b, feed)
			if len(posts) != 1 || posts[0].Picture == "" {
				t.Fatal("news disappeared during notice")
			}
			picture := feed + "/" + posts[0].Picture
			if status, _, _ := b.request(http.MethodGet, picture, nil, ""); status != http.StatusOK {
				t.Fatalf("picture during notice returned %d", status)
			}

			var ended time.Time
			if end == "withdrawal" {
				if err := owner.QueryRow(t.Context(), `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders RETURNING withdrawn_at`).Scan(&ended); err != nil {
					t.Fatal(err)
				}
			} else {
				fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$1,monthly_from=$2`, month.AddDate(0, -2, 0), month.AddDate(0, -1, 0))
				if end == "shorter notice" {
					fixtureExec(t, owner, shortenHostingNotice, month.AddDate(0, -1, 0))
				} else {
					fixtureExec(t, owner, `UPDATE portal_order_ends SET last_month=$1`, month.AddDate(0, -1, 0))
				}
				ended = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, copenhagen)
			}
			for _, path := range []string{feed, picture, newsPath} {
				if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
					t.Errorf("news after hosting ended returned %d", status)
				}
			}
			if status, _, _ := b.request(http.MethodPost, newsPath, edit, b.site.URL); status != http.StatusNotFound {
				t.Errorf("an old editing form returned %d", status)
			}
			b.client = operator
			if strings.Contains(mustPage(t, b, progressOperatorPath+"?lang=en"), `id="project-news"`) {
				t.Error("the operator can still open the news")
			}
			until := ended.UTC().AddDate(0, 0, 30)
			for _, at := range []time.Time{until.Add(-time.Microsecond), until, until} {
				if _, err := PurgeExpiredClients(t.Context(), owner, at); err != nil {
					t.Fatal(err)
				}
				var sites, posts, pictures int
				err := owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_news_sites),count(*),count(picture) FROM portal_news_posts`).Scan(&sites, &posts, &pictures)
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				if at.Before(until) {
					want = 1
				}
				if sites != want || posts != want || pictures != want {
					t.Errorf("at %s: %d sites, %d posts and %d pictures", at, sites, posts, pictures)
				}
			}
			if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/news", open, b.site.URL); status != http.StatusConflict {
				t.Errorf("an old form reopening the news returned %d", status)
			}
		})
	}
}

func TestNewsHandoverSurvivesFormerClientPurge(t *testing.T) {
	b, _, _ := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Kursus", "Vi mødes på torvet."), http.StatusSeeOther)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`)
	fixtureExec(t, owner, `UPDATE portal_memberships SET revoked=true WHERE client_id IN (SELECT client_id FROM portal_orders)`)
	if n := purgeAged(t, owner); n != 0 {
		t.Fatal("the former client lost their news during handover")
	}
}

func TestNewsForAnInternalOrderWithoutPayment(t *testing.T) {
	b := internalOrderFixture(t, "devantler-tech")
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech')`)
	feature, _ := placePaceOrder(t, b, "internal")
	setNewsFlags(t, b, true)
	address := secret()
	fixtureExec(t, owner, `INSERT INTO portal_news_sites(request_id,client_id,address,languages)
 SELECT request_id,client_id,$1,'da' FROM portal_orders`, address)
	postNews(t, b, newsForm(t, b, "", "Kursus", "Vi mødes på torvet."), http.StatusSeeOther)
	if _, err := PurgeExpiredClients(t.Context(), owner, time.Now().AddDate(0, 1, 1)); err != nil {
		t.Fatal(err)
	}
	if len(fetchedNews(t, b, "/portal/news/"+address)) != 1 {
		t.Error("the internal project lost its news")
	}
	var closed bool
	if err := owner.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_request_closures WHERE request_id=$1)`, feature).Scan(&closed); err != nil || closed {
		t.Fatal("the internal project's request must stay open", err)
	}
}

const newsLateSubject = "En nyhed når ikke frem til hjemmesiden"

// followFixtureNews tells the portal the address of the website, as the operator.
func followFixtureNews(t *testing.T, b *browserFixture, operator *http.Client, website string, want int) {
	t.Helper()
	saveFixtureNewsSite(t, b, operator, "da", website, want)
}

func saveFixtureNewsSite(t *testing.T, b *browserFixture, operator *http.Client, languages, website string, want int) {
	t.Helper()
	customer := b.client
	defer func() { b.client = customer }()
	b.client = operator
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "news")
	form.Set("languages", languages)
	form.Set("website", website)
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/news", form, b.site.URL); status != want {
		t.Fatalf("saving the website %q returned %d, want %d", website, status, want)
	}
}

func assertNewsStatus(t *testing.T, b *browserFixture, want ...string) {
	t.Helper()
	statuses := regexp.MustCompile(`On the website</a>|On its way to the website|Not on the website yet`).FindAllString(mustPage(t, b, newsPath+"?lang=en"), -1)
	if strings.Join(statuses, ",") != strings.Join(want, ",") {
		t.Errorf("the posts say %q, want %q", statuses, want)
	}
}

func TestThePageSaysWhichPostsAreOnTheWebsite(t *testing.T) {
	const shown, coming = "On the website</a>", "On its way to the website"
	b, operator, feed := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Første", "Tekst."), http.StatusSeeOther)
	assertNewsStatus(t, b)
	for _, wrong := range []string{"http://kunde.dk", "https://kunde.dk/side", "https://kunde", "javascript:alert(1)"} {
		followFixtureNews(t, b, operator, wrong, http.StatusBadRequest)
	}
	followFixtureNews(t, b, operator, "https://Kunde.dk/", http.StatusSeeOther)
	assertNewsStatus(t, b, coming)

	first := fetchedNews(t, b, feed)[0].Saved
	// The list alone doesn't mean that the website shows it. Nor does an answer from the future.
	fetchedNews(t, b, feed+"?shown=2999-01-01T00:00:00.000000Z")
	fetchedNews(t, b, feed+"?shown=now")
	assertNewsStatus(t, b, coming)
	fetchedNews(t, b, feed+"?shown="+first)
	assertNewsStatus(t, b, shown)
	if page := mustPage(t, b, newsPath+"?lang=en"); !strings.Contains(page, `href="https://kunde.dk/nyheder/foerste/"`) {
		t.Error("the post doesn't link to the website")
	}

	// A new post is on its way, and the older one stays on the website.
	form := newsForm(t, b, "", "Anden", "Tekst.")
	form.Set("day", "2026-01-02")
	postNews(t, b, form, http.StatusSeeOther)
	assertNewsStatus(t, b, shown, coming)
	second := fetchedNews(t, b, feed+"?shown="+first)[1].Saved
	fetchedNews(t, b, feed+"?shown="+second)
	// An older answer that comes late takes nothing back.
	fetchedNews(t, b, feed+"?shown="+first)
	assertNewsStatus(t, b, shown, shown)

	// A correction isn't there until the website has the new text.
	postNews(t, b, newsForm(t, b, "&post=foerste", "Rettet", "Ny tekst."), http.StatusSeeOther)
	assertNewsStatus(t, b, coming, shown)

	// Another website has none of them yet, however old they are. The same address changes nothing.
	fetchedNews(t, b, feed+"?shown="+fetchedNews(t, b, feed)[0].Saved)
	followFixtureNews(t, b, operator, "https://kunde.dk", http.StatusSeeOther)
	assertNewsStatus(t, b, shown, shown)
	fixtureExec(t, migrationDB(t), `UPDATE portal_news_posts SET saved_at=saved_at-interval '7 hours'`)
	followFixtureNews(t, b, operator, "https://ny.kunde.dk", http.StatusSeeOther)
	assertNewsStatus(t, b, coming, coming)
}

func TestTheOperatorIsToldWhenAPostDoesNotReachTheWebsite(t *testing.T) {
	b, operator, feed := newsFixture(t, "da")
	followFixtureNews(t, b, operator, "https://kunde.dk", http.StatusSeeOther)
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	postNews(t, b, newsForm(t, b, "", "Nyhed", "Tekst."), http.StatusSeeOther)
	owner := migrationDB(t)
	// Only the news is recent in this fixture, so nothing else is announced.
	fixtureExec(t, owner, `INSERT INTO portal_operator_mails(kind,request_id,version,state) SELECT kind,id,0,'sent' FROM portal_requests,unnest(ARRAY['request','order']) kind
 UNION ALL SELECT 'accepted',request_id,proposal_version,'sent' FROM portal_proposal_acceptances`)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	age := func(age string) {
		t.Helper()
		fixtureExec(t, owner, `UPDATE portal_news_posts SET saved_at=clock_timestamp()-interval '`+age+`'`)
		for range 2 { // The second run finds nothing new.
			deliverFixtureMail(t, b, m)
		}
	}
	// Without the feature no website can fetch, so nothing is late.
	setNewsFlags(t, b, false)
	age("7 hours")
	setNewsFlags(t, b, true)
	assertOperatorSubjects(t, m)
	age("5 hours")
	assertOperatorSubjects(t, m)
	assertNewsStatus(t, b, "On its way to the website")
	age("7 hours")
	assertOperatorSubjects(t, m, newsLateSubject)
	assertNewsStatus(t, b, "Not on the website yet")
	// A new post isn't late because an older one is.
	postNews(t, b, newsForm(t, b, "", "Ny", "Tekst."), http.StatusSeeOther)
	assertNewsStatus(t, b, "On its way to the website", "Not on the website yet")
	fetchedNews(t, b, feed+"?shown="+fetchedNews(t, b, feed)[0].Saved)
	assertNewsStatus(t, b, "On the website</a>", "On the website</a>")
}

// lateNewsFixture has a post that has waited seven hours for its website.
func lateNewsFixture(t *testing.T) (b *browserFixture, feed string, owner *pgxpool.Pool) {
	t.Helper()
	b, operator, feed := newsFixture(t, "da")
	followFixtureNews(t, b, operator, "https://kunde.dk", http.StatusSeeOther)
	postNews(t, b, newsForm(t, b, "", "Nyhed", "Tekst."), http.StatusSeeOther)
	owner = migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_news_posts SET saved_at=clock_timestamp()-interval '7 hours'`)
	return b, feed, owner
}

func TestNobodyIsToldAboutAPostTheWebsiteCannotHave(t *testing.T) {
	for name, change := range map[string]string{
		"no address":         `UPDATE portal_news_sites SET website=NULL`,
		"not every language": `UPDATE portal_news_sites SET languages='da,en'`,
		"already there":      `UPDATE portal_news_sites SET shown_at=(SELECT saved_at FROM portal_news_posts)`,
		"hosting ended": `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`,
		"closed workspace": `INSERT INTO portal_workspaces(id) SELECT client_id FROM portal_news_sites ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) SELECT client_id,clock_timestamp() FROM portal_news_sites
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, owner := lateNewsFixture(t)
			fixtureExec(t, owner, change)
			fixtureExec(t, owner, queueLateNewsMail)
			var queued int
			if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails WHERE kind='news-late'`).Scan(&queued); err != nil || queued != 0 {
				t.Errorf("%d emails are queued: %v", queued, err)
			}
		})
	}
}

func TestAPostSavedRightAfterAnotherIsAnnouncedToo(t *testing.T) {
	b, _, owner := lateNewsFixture(t)
	postNews(t, b, newsForm(t, b, "", "Anden", "Tekst."), http.StatusSeeOther)
	fixtureExec(t, owner, `UPDATE portal_news_posts SET saved_at=date_trunc('minute',clock_timestamp())-interval '7 hours'
 +CASE post WHEN 'nyhed' THEN interval '5 seconds' ELSE interval '8 seconds' END`)
	announced := func(want int) {
		t.Helper()
		var queued int
		for range 2 { // The second run finds nothing new.
			fixtureExec(t, owner, queueLateNewsMail)
		}
		if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails WHERE kind='news-late'`).Scan(&queued); err != nil || queued != want {
			t.Errorf("%d emails are queued, want %d: %v", queued, want, err)
		}
	}
	announced(1)
	fixtureExec(t, owner, `UPDATE portal_news_sites SET shown_at=(SELECT min(saved_at) FROM portal_news_posts)`)
	announced(2)
}

func TestALateNoticeIsDroppedWhenThePostArrives(t *testing.T) {
	b, feed, owner := lateNewsFixture(t)
	fixtureExec(t, owner, queueLateNewsMail)
	fixtureExec(t, owner, `DELETE FROM portal_operator_mails WHERE kind<>'news-late'`)
	fetchedNews(t, b, feed+"?shown="+fetchedNews(t, b, feed)[0].Saved)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	for _, message := range m.messages() {
		if message.Subject == newsLateSubject {
			t.Error("the operator was told about a post that is on the website")
		}
	}
}

func TestOtherLanguagesPutEveryPostOnItsWayAgain(t *testing.T) {
	b, operator, feed := newsFixture(t, "da")
	followFixtureNews(t, b, operator, "https://kunde.dk", http.StatusSeeOther)
	for _, title := range []string{"Første", "Anden"} {
		postNews(t, b, newsForm(t, b, "", title, "Tekst."), http.StatusSeeOther)
	}
	// Both languages leave out the posts without an English text. A bilingual one is new and arrives.
	saveFixtureNewsSite(t, b, operator, "da,en", "https://kunde.dk", http.StatusSeeOther)
	form := newsForm(t, b, "", "Tredje", "Tekst.")
	form.Set("title-en", "Third")
	form.Set("text-en", "Text.")
	postNews(t, b, form, http.StatusSeeOther)
	fetchedNews(t, b, feed+"?shown="+fetchedNews(t, b, feed)[0].Saved)
	assertNewsStatus(t, b, "On the website</a>")
	saveFixtureNewsSite(t, b, operator, "da", "https://kunde.dk", http.StatusSeeOther)
	const coming = "On its way to the website"
	assertNewsStatus(t, b, coming, coming, coming)
	var order []string
	for _, post := range fetchedNews(t, b, feed) {
		order = append(order, post.ID)
	}
	if strings.Join(order, " ") != "tredje anden foerste" {
		t.Errorf("the posts changed places: %v", order)
	}
}
