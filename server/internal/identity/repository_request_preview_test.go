package identity

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

func TestRepositoryRequestPreview(t *testing.T) {
	b, fake := repositoriesFixture(t)
	ada := authenticateExistingMember(t, b, "ada")
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	const path = repositoriesPath + "/request-preview"
	form := url.Values{"repository": {"31"}, "lang": {"en"}, "csrf_token": {b.csrf(repositoriesPath + "?lang=en")}}
	flags := []string{"portal-identity", "portal-repositories", "portal-requests"}
	for i, flag := range flags {
		t.Run("without "+flag, func(t *testing.T) {
			values := []any{true, true, true}
			values[i] = nil
			setFixturePortalFlags(t, b, flags, values)
			status, _, _ := b.request(http.MethodPost, path, form, b.site.URL)
			if status != http.StatusNotFound || len(fake.settingsAsked) != 0 {
				t.Errorf("preview returned %d and read settings %d times", status, len(fake.settingsAsked))
			}
		})
	}
	setFixturePortalFlags(t, b, flags, []any{true, true, true})

	t.Run("another workspace", func(t *testing.T) {
		bo := joinWorkspace(t, b, "bo", "client-bo", "client")
		foreign := exampleRepository
		foreign.RepositoryID = 32
		if err := b.svc.connectRepository(t.Context(), bo, "client-bo", foreign); err != nil {
			t.Fatal(err)
		}
		status, _, _ := b.postRepositories(path, url.Values{"repository": {"32"}})
		if status != http.StatusNotFound || len(fake.settingsAsked) != 0 {
			t.Errorf("foreign repository returned %d and read settings %d times", status, len(fake.settingsAsked))
		}
	})

	connected := fake.choices[0].Connection
	t.Run("unsent form", func(t *testing.T) {
		fake.settings = []byte(`applications:
  - key: booking-app
    title: Fictional booking app
    product: app
    address: https://booking.example.test/
`)
		fake.settingsFound = true
		for range 2 {
			status, body, headers := b.request(http.MethodPost, path, form, b.site.URL)
			if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
				t.Fatalf("preview returned %d with cache control %q", status, headers.Get("Cache-Control"))
			}
			checkRepositoryRequestForm(t, body)
			if count := fixtureCount(t, "portal_requests"); count != 0 {
				t.Fatalf("preview saved %d requests", count)
			}
		}
		if !slices.Equal(fake.settingsAsked, []repository.Connection{connected, connected}) {
			t.Errorf("settings reads = %v, want the connected repository on both previews", fake.settingsAsked)
		}
	})

	const privateText = "unpublished-settings-marker"
	for _, test := range []struct{ name, settings string }{
		{name: "missing file"},
		{name: "invalid file", settings: "applications: [" + privateText},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake.settings = []byte(test.settings)
			fake.settingsFound = test.settings != ""
			fake.settingsAsked = nil
			status, body, _ := b.request(http.MethodPost, path, form, b.site.URL)
			if status != http.StatusOK || !strings.Contains(body, `id="connected-repositories"`) || !strings.Contains(body, `href="/portal/requests/new?lang=en"`) ||
				strings.Contains(body, privateText) || requestKeyInput.MatchString(body) {
				t.Errorf("preview returned %d without a private fallback to manual requests", status)
			}
			if !slices.Equal(fake.settingsAsked, []repository.Connection{connected}) {
				t.Errorf("settings reads = %v, want one read of the connected repository", fake.settingsAsked)
			}
		})
	}
}

func checkRepositoryRequestForm(t *testing.T, body string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for node := range doc.Descendants() {
		if node.Data != "form" || linkAttribute(node, "method") != "post" || linkAttribute(node, "action") != "/portal/requests" {
			continue
		}
		values := serviceQuoteFormValues(node)
		if values.Get("csrf_token") == "" || values.Get("submission_key") == "" || values.Get("title") != "Fictional booking app" || values.Get("product") != "app" {
			t.Error("the request form lacks the prefilled application or its submission controls")
		}
		brief := serviceQuoteControls(node)["brief"]
		if len(brief) != 1 || brief[0].Data != "textarea" || serviceQuoteHasAttr(brief[0], "readonly") || serviceQuoteHasAttr(brief[0], "disabled") ||
			!strings.Contains(values.Get("brief"), "https://booking.example.test/") {
			t.Error("the request form lacks an editable brief containing the application address")
		}
		return
	}
	t.Fatal("the preview lacks the native request form")
}
