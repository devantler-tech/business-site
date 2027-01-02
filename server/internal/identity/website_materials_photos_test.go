package identity

// cspell:words allerede annuller billede billedet fjerne fjernet mere viser vælg

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

const fixtureWebsitePhotosPath = websiteMaterialsPath + "/photos"

var websitePhotoPreview = regexp.MustCompile(`<img class="materials-photo"[^>]* src="[^"]*/materials/photos/([A-Z2-7]{26})"`)

func websitePhotoIDs(page string) []string {
	var ids []string
	for _, match := range websitePhotoPreview.FindAllStringSubmatch(page, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

func onlyWebsitePhoto(t *testing.T, page string) string {
	t.Helper()
	ids := websitePhotoIDs(page)
	if len(ids) != 1 {
		t.Fatalf("the materials page shows %d photos, want 1", len(ids))
	}
	return ids[0]
}

func websitePhotoForm(t *testing.T, b *browserFixture, description string) url.Values {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"), "materials")
	return url.Values{"csrf_token": form["csrf_token"], "lang": {"en"}, "description": {description}}
}

func addWebsitePhotoFixture(t *testing.T, b *browserFixture, description string, file []byte) string {
	t.Helper()
	status, _, header := postWebsiteFileFixture(t, b, fixtureWebsitePhotosPath+"?lang=en", "photo", websitePhotoForm(t, b, description), "photo.png", file)
	if status != http.StatusSeeOther || header.Get("Location") != websiteMaterialsPath+"?lang=en&photo=saved#materials-photos" {
		t.Fatalf("adding a photo returned %d and Location %q", status, header.Get("Location"))
	}
	ids := websitePhotoIDs(mustPage(t, b, websiteMaterialsPath+"?lang=en&photo=saved"))
	if len(ids) == 0 {
		t.Fatal("the materials page does not show the added photo")
	}
	return ids[len(ids)-1]
}

func readWebsitePhotoFixture(t *testing.T, b *browserFixture, id string) string {
	t.Helper()
	status, body, header := b.request(http.MethodGet, fixtureWebsitePhotosPath+"/"+id, nil, "")
	if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" || header.Get("Cache-Control") != "no-store" {
		t.Fatalf("the photo returned %d, Content-Type %q, Cache-Control %q", status, header.Get("Content-Type"), header.Get("Cache-Control"))
	}
	return body
}

func storedWebsitePhotos(t *testing.T) int {
	t.Helper()
	var stored int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_website_photos`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

func websitePhotoConfirmationForm(t *testing.T, page, photo, lang string) (*html.Node, url.Values) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	var dialog, removal *html.Node
	for node := range doc.Descendants() {
		if node.Data == "dialog" && slices.ContainsFunc(node.Attr, func(attr html.Attribute) bool { return attr.Key == "open" }) {
			if dialog != nil {
				t.Fatal("more than one open dialog is shown")
			}
			dialog = node
		}
		if action := linkAttribute(node, "action"); node.Data == "form" && strings.HasPrefix(action, fixtureWebsitePhotosPath+"/") && strings.HasSuffix(action, "/remove") {
			if removal != nil {
				t.Fatal("more than one photo removal form is shown")
			}
			removal = node
		}
	}
	if dialog == nil || linkAttribute(dialog, "id") != "confirm-photo" {
		t.Fatal("the selected photo has no open confirmation dialog")
	}
	if removal == nil || linkAttribute(removal, "action") != fixtureWebsitePhotosPath+"/"+photo+"/remove" || linkAttribute(removal, "method") != "post" {
		t.Fatal("the confirmation has no POST form for the selected photo")
	}
	if !slices.Contains(slices.Collect(dialog.Descendants()), removal) {
		t.Fatal("the removal form is outside the confirmation dialog")
	}
	form := workNativeForm(t, page, "photos/"+photo+"/remove")
	if !slices.Equal(form["confirm"], []string{"yes"}) || !slices.Equal(form["lang"], []string{lang}) || len(form["csrf_token"]) != 1 || form.Get("csrf_token") == "" {
		t.Fatal("the removal form is missing its confirmation, locale or CSRF token")
	}
	return dialog, form
}

func TestWebsiteMaterialsPhotoJourney(t *testing.T) {
	b := websiteMaterialsFixture(t)
	for lang, words := range map[string][]string{
		"en": {"Your photos", "Choose a photo", "What does the photo show?", "Save photo"},
		"da": {"Dine billeder", "Vælg et billede", "Hvad viser billedet?", "Gem billede"},
	} {
		page := mustPage(t, b, websiteMaterialsPath+"?lang="+lang)
		for _, word := range words {
			if !strings.Contains(page, word) {
				t.Errorf("the %s page does not say %q", lang, word)
			}
		}
	}

	// A photo that fills the front page keeps its size.
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 2400, 1350))); err != nil {
		t.Fatal(err)
	}
	front := addWebsitePhotoFixture(t, b, "The <b>shop</b> in March", wide.Bytes())
	page := mustPage(t, b, websiteMaterialsPath+"?lang=en&photo=saved")
	if !strings.Contains(page, "Your photo was saved.") || !strings.Contains(page, `alt="The &lt;b&gt;shop&lt;/b&gt; in March"`) {
		t.Fatal("the page is missing the confirmation or the escaped description")
	}
	original := readWebsitePhotoFixture(t, b, front)
	if size, err := jpeg.DecodeConfig(strings.NewReader(original)); err != nil || size.Width != 2400 || size.Height != 1350 {
		t.Fatalf("the photo became %dx%d: %v", size.Width, size.Height, err)
	}
	second := addWebsitePhotoFixture(t, b, "The bread", newsPhoto(t, color.Black))
	if ids := websitePhotoIDs(mustPage(t, b, websiteMaterialsPath)); len(ids) != 2 || ids[0] != front || ids[1] != second {
		t.Fatalf("the photos are listed as %v", ids)
	}

	// Only the words change when no file is chosen.
	change := func(id, description, filename string, file []byte) (int, string) {
		t.Helper()
		status, body, _ := postWebsiteFileFixture(t, b, fixtureWebsitePhotosPath+"/"+id+"?lang=en", "photo", websitePhotoForm(t, b, description), filename, file)
		return status, body
	}
	if status, _ := change(front, "The shop in April", "", nil); status != http.StatusSeeOther || readWebsitePhotoFixture(t, b, front) != original {
		t.Fatalf("changing the description returned %d or changed the photo", status)
	}
	if page := mustPage(t, b, websiteMaterialsPath+"?lang=en"); !strings.Contains(page, `alt="The shop in April"`) {
		t.Fatal("the new description is not shown")
	}
	if status, _ := change(front, "The shop in May", "new.png", newsPhoto(t, color.White)); status != http.StatusSeeOther || readWebsitePhotoFixture(t, b, front) == original {
		t.Fatalf("replacing the photo returned %d or kept the old one", status)
	}
	replaced := readWebsitePhotoFixture(t, b, front)

	var confirmation url.Values
	for _, trial := range []struct{ lang, photo, description, question, cancel string }{
		{"en", second, "The bread", "Remove this photo?", "Cancel"},
		{"da", front, "The shop in May", "Vil du fjerne billedet?", "Annuller"},
	} {
		home := websiteMaterialsPath + "?lang=" + trial.lang
		page := mustPage(t, b, home)
		for _, photo := range []string{front, second} {
			if !strings.Contains(page, `href="`+home+`&amp;remove-photo=`+photo+`#confirm-photo"`) ||
				strings.Contains(page, `action="`+fixtureWebsitePhotosPath+`/`+photo+`/remove"`) {
				t.Fatalf("the %s page must offer a confirmation link for each photo", trial.lang)
			}
		}
		page = mustPage(t, b, home+"&remove-photo="+trial.photo+"#confirm-photo")
		if !slices.Equal(websitePhotoIDs(page), []string{front, second}) {
			t.Fatalf("opening the %s confirmation did not leave both photos in place", trial.lang)
		}
		dialog, form := websitePhotoConfirmationForm(t, page, trial.photo, trial.lang)
		if text := maintenanceText(dialog); !strings.Contains(text, trial.question) || !strings.Contains(text, trial.description) {
			t.Fatalf("the %s confirmation lost its question or selected photo", trial.lang)
		}
		cancelPath := home + "#materials-photos"
		if !slices.ContainsFunc(slices.Collect(dialog.Descendants()), func(node *html.Node) bool {
			return node.Data == "a" && linkAttribute(node, "href") == cancelPath && maintenanceText(node) == trial.cancel
		}) {
			t.Fatalf("the %s confirmation has no cancel link back to the photos", trial.lang)
		}
		if page := mustPage(t, b, cancelPath); !slices.Equal(websitePhotoIDs(page), []string{front, second}) || strings.Contains(page, `id="confirm-photo"`) {
			t.Fatalf("the %s confirmation and cancel did not return to both photos", trial.lang)
		}
		if trial.lang == "en" {
			confirmation = form
		}
	}
	removePath := fixtureWebsitePhotosPath + "/" + second + "/remove"
	for _, trial := range []struct {
		name    string
		confirm []string
	}{
		{"missing", nil},
		{"wrong", []string{"no"}},
		{"duplicated", []string{"yes", "yes"}},
	} {
		form := url.Values{"csrf_token": confirmation["csrf_token"], "lang": confirmation["lang"], "confirm": trial.confirm}
		if status, _, _ := b.request(http.MethodPost, removePath, form, b.site.URL); status != http.StatusBadRequest {
			t.Fatalf("%s confirmation returned %d, want 400", trial.name, status)
		}
	}
	if ids := websitePhotoIDs(mustPage(t, b, websiteMaterialsPath)); !slices.Equal(ids, []string{front, second}) {
		t.Fatal("an unconfirmed removal changed the saved photos")
	}
	// A second press finds the photo gone, and says the same.
	for range 2 {
		status, _, header := b.request(http.MethodPost, removePath, confirmation, b.site.URL)
		if location := header.Get("Location"); status != http.StatusSeeOther || location != websiteMaterialsPath+"?lang=en&photo=removed#materials-photos" {
			t.Fatalf("removing a photo returned %d and Location %q", status, location)
		}
	}
	if status, _, _ := b.request(http.MethodGet, fixtureWebsitePhotosPath+"/"+second, nil, ""); status != http.StatusNotFound {
		t.Fatalf("the removed photo returned %d", status)
	}
	if status, body := change(second, "The bread again", "", nil); status != http.StatusConflict || !strings.Contains(body, "removed in the meantime") {
		t.Fatalf("changing a removed photo returned %d", status)
	}
	if page := mustPage(t, b, websiteMaterialsPath+"?lang=da&photo=removed"); !strings.Contains(page, "Billedet er fjernet.") || onlyWebsitePhoto(t, page) != front {
		t.Fatal("the page does not confirm the removal")
	}
	if readWebsitePhotoFixture(t, b, front) != replaced {
		t.Fatal("removing one photo changed another")
	}
}

func TestWebsiteMaterialsRefuseAnUnusablePhoto(t *testing.T) {
	b := websiteMaterialsFixture(t)
	saved := addWebsitePhotoFixture(t, b, "The shop", newsPhoto(t, color.Black))
	original := readWebsitePhotoFixture(t, b, saved)
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 2401, 10))); err != nil {
		t.Fatal(err)
	}
	usable := newsPhoto(t, color.White)
	for name, refusal := range map[string]struct {
		description, filename string
		file                  []byte
		status                int
		message               string
	}{
		"unreadable":       {"A fictional door", "broken.png", []byte("not a picture"), http.StatusBadRequest, "Choose a JPEG or PNG file."},
		"too many pixels":  {"A fictional door", "wide.png", wide.Bytes(), http.StatusBadRequest, "2,400 pixels"},
		"too many bytes":   {"A fictional door", "heavy.png", make([]byte, 5*1024*1024), http.StatusRequestEntityTooLarge, "smaller than 4 MB"},
		"no description":   {" ", "door.png", usable, http.StatusBadRequest, "Write what it shows"},
		"long description": {strings.Repeat("a", 151), "door.png", usable, http.StatusBadRequest, "150 characters"},
	} {
		for _, action := range []string{fixtureWebsitePhotosPath, fixtureWebsitePhotosPath + "/" + saved} {
			status, body, _ := postWebsiteFileFixture(t, b, action+"?lang=en", "photo", websitePhotoForm(t, b, refusal.description), refusal.filename, refusal.file)
			if status != refusal.status || !strings.Contains(body, refusal.message) {
				t.Errorf("%s: %s returned %d without %q", name, action, status, refusal.message)
			}
			if status == http.StatusBadRequest && (strings.Count(body, `role="alert"`) != 1 || !strings.Contains(body, `value="`+refusal.description+`"`)) {
				t.Errorf("%s: %s lost the typed description or its one message", name, action)
			}
		}
	}
	status, _, _ := postWebsiteFileFixture(t, b, fixtureWebsitePhotosPath+"?lang=en", "photo", websitePhotoForm(t, b, "A fictional door"), "", nil)
	if status != http.StatusBadRequest {
		t.Errorf("a new photo without a file returned %d", status)
	}
	page := mustPage(t, b, websiteMaterialsPath+"?lang=en")
	if onlyWebsitePhoto(t, page) != saved || !strings.Contains(page, `alt="The shop"`) || readWebsitePhotoFixture(t, b, saved) != original {
		t.Fatal("a refused photo changed the saved one")
	}
}

func TestWebsiteMaterialsHoldTwelvePhotos(t *testing.T) {
	b := websiteMaterialsFixture(t)
	file := newsPhoto(t, color.Black)
	for number := range websitePhotosLimit {
		addWebsitePhotoFixture(t, b, fmt.Sprintf("Photo %d", number+1), file)
	}
	page := mustPage(t, b, websiteMaterialsPath+"?lang=en")
	if len(websitePhotoIDs(page)) != websitePhotosLimit || strings.Contains(page, `id="materials-photo-file"`) || !strings.Contains(page, "You have saved 12 photos.") {
		t.Fatal("a full order still offers another photo")
	}
	// A page that was opened earlier can still send one.
	status, body, _ := postWebsiteFileFixture(t, b, fixtureWebsitePhotosPath+"?lang=da", "photo", url.Values{
		"csrf_token": websitePhotoForm(t, b, "")["csrf_token"], "lang": {"da"}, "description": {"En mere"},
	}, "photo.png", file)
	if status != http.StatusConflict || !strings.Contains(body, "du har allerede 12") || storedWebsitePhotos(t) != websitePhotosLimit {
		t.Fatalf("the thirteenth photo returned %d with %d stored", status, storedWebsitePhotos(t))
	}
}

func TestWebsiteMaterialsPhotosStayPrivate(t *testing.T) {
	b := websiteMaterialsFixture(t)
	file := newsPhoto(t, color.Black)
	photo := addWebsitePhotoFixture(t, b, "The shop", file)
	form := websitePhotoForm(t, b, "The shop")
	removal := url.Values{"csrf_token": form["csrf_token"], "lang": form["lang"], "confirm": {"yes"}}
	type answer struct {
		status int
		body   string
	}
	answers := func(materials string, form, removal url.Values) []answer {
		t.Helper()
		var all []answer
		for _, path := range []string{materials + "/photos", materials + "/photos/" + photo} {
			status, body, _ := postWebsiteFileFixture(t, b, path+"?lang=en", "photo", form, "photo.png", file)
			all = append(all, answer{status, body})
		}
		status, body, _ := b.request(http.MethodGet, materials+"/photos/"+photo, nil, "")
		all = append(all, answer{status, body})
		status, body, _ = b.request(http.MethodGet, materials+"?lang=en&remove-photo="+photo, nil, "")
		all = append(all, answer{status, body})
		status, body, _ = b.request(http.MethodPost, materials+"/photos/"+photo+"/remove", removal, b.site.URL)
		return append(all, answer{status, body})
	}

	owner := b.client
	triageSignIn(t, b, "photo-stranger", "photo-other-workspace", "client")
	token := []string{b.csrf(codeTokenPath)}
	stranger, strangerRemoval := url.Values{"csrf_token": token, "lang": {"en"}, "description": {"Mine"}}, url.Values{"csrf_token": token, "lang": {"en"}, "confirm": {"yes"}}
	missing := answers("/portal/requests/"+strings.Repeat("Z", 26)+"/materials", stranger, strangerRemoval)
	for i, private := range answers(websiteMaterialsPath, stranger, strangerRemoval) {
		if private.status != http.StatusNotFound || private != missing[i] {
			t.Errorf("request %d distinguished another workspace's order from a missing one (%d, %d)", i, private.status, missing[i].status)
		}
	}
	b.client = owner

	closed := func(reason string) {
		t.Helper()
		for i, got := range answers(websiteMaterialsPath, form, removal) {
			if got.status != http.StatusNotFound {
				t.Errorf("%s: request %d returned %d", reason, i, got.status)
			}
		}
	}
	setWebsiteMaterialsFlags(t, b, false)
	closed("materials flag off")
	setWebsiteMaterialsFlags(t, b, true)
	if page := mustPage(t, b, websiteMaterialsPath); onlyWebsitePhoto(t, page) != photo || !strings.Contains(page, `alt="The shop"`) {
		t.Fatal("a refused request changed the photo")
	}
	withdraw(t, b)
	closed("order withdrawn")
	if stored := storedWebsitePhotos(t); stored != 0 {
		t.Fatalf("%d photos remain after the withdrawal", stored)
	}
}

func TestWebsiteMaterialsPhotosExpireAfterDelivery(t *testing.T) {
	b := websiteMaterialsFixture(t)
	photo := addWebsitePhotoFixture(t, b, "The shop", newsPhoto(t, color.Black))
	migrator, now := migrationDB(t), time.Now().UTC()
	delivered := now.AddDate(0, 0, -31)
	fixtureExec(t, migrator, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject,completed_at)
 SELECT id,'fixture','operator',$2 FROM portal_orders WHERE request_id=$1`, proposalRequestID, delivered)
	if status, _, _ := b.request(http.MethodGet, fixtureWebsitePhotosPath+"/"+photo, nil, ""); status != http.StatusNotFound || storedWebsitePhotos(t) != 1 {
		t.Fatalf("the expired photo returned %d before the purge", status)
	}
	if _, err := PurgeExpiredClients(t.Context(), migrator, now); err != nil {
		t.Fatal(err)
	}
	if stored := storedWebsitePhotos(t); stored != 0 {
		t.Fatalf("%d photos remain after the purge", stored)
	}
}
