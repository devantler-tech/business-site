package identity

// cspell:words arkivkontrollen bestod

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/webapp"
)

func TestHostingIntakeTemplate(t *testing.T) {
	const name = "private/<file>.txt"
	var output bytes.Buffer
	page := hostingIntakePage{
		pageData: pageData{Lang: "en", CSRF: "fixture-token", Title: "Check a project archive"},
		Path:     hostingIntakePath + "?lang=en",
		Problem:  "Change a file and try again.",
		Files:    []string{name},
	}
	if err := pages(internalRoot, "", webapp.ReleaseVersion{}).ExecuteTemplate(&output, "hosting-intake.html", page); err != nil {
		t.Fatal(err)
	}
	markup := output.String()
	form := workNativeForm(t, markup, `hosting-intake\?lang=en`)
	if form.Get("csrf_token") != "fixture-token" || form.Get("lang") != "en" ||
		!strings.Contains(markup, `enctype="multipart/form-data"`) || !strings.Contains(markup, "private/&lt;file&gt;.txt") || strings.Contains(markup, name) {
		t.Fatal("the archive form lost its native controls or escaped filename")
	}
}

func fixtureHostingZIP(t *testing.T, name string) []byte {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	file, err := archive.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("Fictional project material")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestHostingIntakeArchive(t *testing.T) {
	for _, trial := range []struct {
		name   string
		status int
	}{
		{"index.html", http.StatusOK},
		{".env", http.StatusUnprocessableEntity},
	} {
		t.Run(trial.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			input, err := form.CreateFormFile("archive", "project.zip")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := input.Write(fixtureHostingZIP(t, trial.name)); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, hostingIntakePath, &body)
			request.Header.Set("Content-Type", form.FormDataContentType())
			if err := request.ParseMultipartForm(0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = request.MultipartForm.RemoveAll() })
			status, reason, files := checkHostingArchive(request)
			if status != trial.status || (trial.name == ".env" && (len(files) != 1 || files[0] != trial.name)) {
				t.Fatalf("archive check returned %d, %q, %q", status, reason, files)
			}
		})
	}
}

func TestHostingIntakeBrowser(t *testing.T) {
	browser, _ := clientRequestForm(t)
	const requests = "/portal/requests/new"
	if strings.Contains(mustPage(t, browser, requests), existingProjectPath) {
		t.Fatal("the default-off hosting request is linked from the request page")
	}
	if status, _, _ := browser.request(http.MethodGet, hostingIntakePath, nil, ""); status != http.StatusNotFound {
		t.Fatalf("default-off archive check returned %d", status)
	}

	flags := []string{"portal-identity", "portal-requests", "portal-hosting-intake"}
	setFixturePortalFlags(t, browser, flags, []any{true, true, true})
	if !strings.Contains(mustPage(t, browser, existingProjectPath), hostingIntakePath) {
		t.Fatal("the enabled archive check is missing from the hosting request")
	}
	valid := fixtureHostingZIP(t, "index.html")
	for _, trial := range []struct{ lang, success string }{
		{"en", "Your ZIP passed the archive check."},
		{"da", "Din ZIP-fil bestod arkivkontrollen."},
	} {
		action := hostingIntakePath + "?lang=" + trial.lang
		form := workNativeForm(t, mustPage(t, browser, action), `hosting-intake\?lang=`+trial.lang)
		status, body, header := postWebsiteFileFixture(t, browser, action, "archive", form, "project.zip", valid)
		if status != http.StatusOK || !strings.Contains(body, trial.success) || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("the %s archive check returned %d without a private confirmation", trial.lang, status)
		}
	}

	action := hostingIntakePath + "?lang=en"
	form := workNativeForm(t, mustPage(t, browser, action), `hosting-intake\?lang=en`)
	status, body, _ := postWebsiteFileFixture(t, browser, action, "archive", form, "project.zip", fixtureHostingZIP(t, ".env"))
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, ".env") || strings.Contains(body, "Fictional project material") {
		t.Fatalf("private-file refusal returned %d without the safe filename", status)
	}
	badToken := url.Values{"csrf_token": {"invalid"}, "lang": {"en"}}
	if status, _, _ := postWebsiteFileFixture(t, browser, action, "archive", badToken, "project.zip", valid); status != http.StatusForbidden {
		t.Fatalf("invalid CSRF returned %d", status)
	}
	setFixturePortalFlags(t, browser, flags, []any{true, true, false})
	if status, _, _ := postWebsiteFileFixture(t, browser, action, "archive", form, "project.zip", valid); status != http.StatusNotFound {
		t.Fatalf("closed gate accepted a stale archive form with status %d", status)
	}
	var requestsCount int
	if err := browser.pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_requests").Scan(&requestsCount); err != nil || requestsCount != 0 {
		t.Fatalf("archive check stored %d requests: %v", requestsCount, err)
	}
}
