package identity

// cspell:words gemt logofil vælg

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const fixtureWebsiteLogoPath = websiteMaterialsPath + "/logo"

func websiteLogoFixtureForm(t *testing.T, b *browserFixture, lang string) (string, url.Values) {
	t.Helper()
	markup := mustPage(t, b, websiteMaterialsPath+"?lang="+lang)
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	action := fixtureWebsiteLogoPath + "?lang=" + lang
	label := map[string]string{"en": "Choose a logo file", "da": "Vælg en logofil"}[lang]
	for node := range doc.Descendants() {
		if node.Data != "form" || linkAttribute(node, "action") != action {
			continue
		}
		if linkAttribute(node, "method") != "post" || linkAttribute(node, "enctype") != "multipart/form-data" {
			t.Fatalf("the %s logo form cannot send a file", lang)
		}
		for field := range node.Descendants() {
			if field.Data == "input" && linkAttribute(field, "name") == "logo" && linkAttribute(field, "type") == "file" {
				if id := linkAttribute(field, "id"); id != "" && strings.Contains(markup, `<label for="`+id+`">`+label+`</label>`) {
					form := workNativeForm(t, markup, `materials/logo\?lang=`+lang)
					if form.Get("csrf_token") == "" || form.Get("lang") != lang {
						t.Fatalf("the %s logo form is missing its CSRF token or language", lang)
					}
					return action, form
				}
			}
		}
		t.Fatalf("the %s logo form has no explicitly labeled file input", lang)
	}
	t.Fatalf("the %s materials page has no logo form", lang)
	return "", nil
}

func postWebsiteLogoFixture(t *testing.T, b *browserFixture, action string, form url.Values, filename string, file []byte) (int, string, http.Header) {
	t.Helper()
	return postWebsiteFileFixture(t, b, action, "logo", url.Values{"csrf_token": form["csrf_token"], "lang": form["lang"]}, filename, file)
}

// postWebsiteFileFixture sends a form with one file, the way a browser does.
func postWebsiteFileFixture(t *testing.T, b *browserFixture, action, input string, form url.Values, filename string, file []byte) (int, string, http.Header) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for field := range form {
		if err := writer.WriteField(field, form.Get(field)); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile(input, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(file); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+action, &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header = http.Header{"Content-Type": {writer.FormDataContentType()}, "Origin": {b.site.URL}}
	response, err := b.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	result, readErr := io.ReadAll(response.Body)
	if closeErr := response.Body.Close(); readErr != nil || closeErr != nil {
		t.Fatal(readErr, closeErr)
	}
	return response.StatusCode, string(result), response.Header
}

func TestWebsiteMaterialsLogoJourney(t *testing.T) {
	b := websiteMaterialsFixture(t)
	readLogo := func() string {
		t.Helper()
		status, body, header := b.request(http.MethodGet, fixtureWebsiteLogoPath, nil, "")
		if status != http.StatusOK || header.Get("Content-Type") != "image/png" || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("logo preview returned %d, Content-Type %q, Cache-Control %q", status, header.Get("Content-Type"), header.Get("Cache-Control"))
		}
		return body
	}
	saveLogo := func(lang, filename string, data []byte) {
		t.Helper()
		action, form := websiteLogoFixtureForm(t, b, lang)
		status, _, header := postWebsiteLogoFixture(t, b, action, form, filename, data)
		location := websiteMaterialsPath + "?lang=" + lang + "&logo=saved"
		if status != http.StatusSeeOther || header.Get("Location") != location {
			t.Fatalf("saving the %s logo returned %d and Location %q", lang, status, header.Get("Location"))
		}
		page := mustPage(t, b, location)
		message := map[string]string{"en": "Your logo was saved.", "da": "Dit logo er gemt."}[lang]
		if !strings.Contains(page, `src="`+fixtureWebsiteLogoPath) || !strings.Contains(page, `role="status"`) || !strings.Contains(page, message) {
			t.Fatalf("the %s materials page is missing the preview or save confirmation", lang)
		}
	}

	first := newsPhoto(t, color.Transparent)
	saveLogo("en", "logo.png", first)
	original := readLogo()
	preview, err := png.Decode(strings.NewReader(original))
	if err != nil {
		t.Fatal("the uploaded PNG did not produce a readable preview", err)
	}
	if _, _, _, alpha := preview.At(0, 0).RGBA(); alpha != 0 {
		t.Fatal("the PNG preview lost its transparency")
	}

	action, form := websiteLogoFixtureForm(t, b, "en")
	status, body, _ := postWebsiteLogoFixture(t, b, action, form, "broken.png", []byte("a fictional invalid logo"))
	if status != http.StatusBadRequest || !strings.Contains(body, `role="alert"`) ||
		!strings.Contains(body, "Choose a PNG or JPEG file.") || readLogo() != original {
		t.Fatalf("the rejected file returned %d or changed the saved logo", status)
	}

	var jpegFile bytes.Buffer
	if err := jpeg.Encode(&jpegFile, image.NewGray(image.Rect(0, 0, 24, 24)), nil); err != nil {
		t.Fatal(err)
	}
	saveLogo("da", "logo.jpg", jpegFile.Bytes())
	replacement := readLogo()
	updated, err := png.Decode(strings.NewReader(replacement))
	if err != nil || updated.Bounds() != image.Rect(0, 0, 24, 24) {
		t.Fatal("the replacement JPEG did not become the new PNG", err)
	}

	owner := b.client
	triageSignIn(t, b, "logo-stranger", "logo-other-workspace", "client")
	stranger := url.Values{"lang": {"en"}, "csrf_token": {b.csrf(codeTokenPath)}}
	missing := "/portal/requests/" + strings.Repeat("Z", 26) + "/materials/logo"
	privateStatus, privateBody, _ := b.request(http.MethodGet, fixtureWebsiteLogoPath, nil, "")
	missingStatus, missingBody, _ := b.request(http.MethodGet, missing, nil, "")
	if privateStatus != http.StatusNotFound || privateStatus != missingStatus || privateBody != missingBody {
		t.Fatal("the logo preview distinguished another workspace from a missing project")
	}
	privateStatus, privateBody, _ = postWebsiteLogoFixture(t, b, action, stranger, "logo.png", first)
	missingStatus, missingBody, _ = postWebsiteLogoFixture(t, b, missing+"?lang=en", stranger, "logo.png", first)
	if privateStatus != http.StatusNotFound || privateStatus != missingStatus || privateBody != missingBody {
		t.Fatal("the logo upload distinguished another workspace from a missing project")
	}
	b.client = owner

	assertUnavailable := func(reason string) {
		t.Helper()
		if status, _, _ := b.request(http.MethodGet, fixtureWebsiteLogoPath, nil, ""); status != http.StatusNotFound {
			t.Errorf("%s: logo preview returned %d", reason, status)
		}
		if status, _, _ := postWebsiteLogoFixture(t, b, action, form, "logo.png", first); status != http.StatusNotFound {
			t.Errorf("%s: logo upload returned %d", reason, status)
		}
	}
	setWebsiteMaterialsFlags(t, b, false)
	assertUnavailable("materials flag off")
	setWebsiteMaterialsFlags(t, b, true)
	if readLogo() != replacement {
		t.Fatal("a denied upload changed the replacement logo")
	}
	assertWebsiteMaterialsStored(t, b, true)
	withdraw(t, b)
	assertUnavailable("order withdrawn")
	assertWebsiteMaterialsStored(t, b, false)
}
