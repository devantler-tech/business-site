package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestVisitorsCanReportEverydayProblems(t *testing.T) {
	b := newBrowserFixture(t)
	const path = "/portal/report-a-problem"
	const inbox = "/portal/operator/reports"
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusOK ||
		!strings.Contains(body, "mailto:") || strings.Contains(body, "submission_key") {
		t.Fatalf("the problem form did not show an email fallback before activation: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, path, url.Values{"lang": {"en"}}, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("the form took submissions before activation: %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-issue-reports"}, []any{true, true})
	status, body, headers := b.request(http.MethodGet, path+"?lang=da", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Meld et problem") || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("the Danish public form returned %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/hosting/report", nil, ""); status != http.StatusNotFound {
		t.Fatalf("everyday reporting activated the hosted content form: %d", status)
	}
	form := url.Values{
		"submission_key": {"CCCCCCCCCCCCCCCCCCCCCCCCCC"},
		"lang":           {"en"},
		"category":       {"display"},
		"location":       {"Project requests"},
		"reason":         {"The new request button wraps across the card on a phone."},
	}
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("the problem form accepted a submission without CSRF: %d", status)
	}
	form.Set("csrf_token", b.csrf(path))
	for range 2 {
		status, body, _ = b.request(http.MethodPost, path, form, b.site.URL)
		if status != http.StatusCreated || !strings.Contains(body, form.Get("submission_key")) ||
			strings.Contains(body, form.Get("reason")) {
			t.Fatalf("the anonymous submission did not return a private, repeatable receipt: %d", status)
		}
	}
	form.Set("submission_key", "DDDDDDDDDDDDDDDDDDDDDDDDDD")
	form.Set("category", "child-safety")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the everyday form accepted a hosted content category: %d", status)
	}
	for _, test := range []struct {
		lang, other, signIn string
	}{
		{"en", "da", "Sign in to the operator portal"},
		{"da", "en", "Log ind på operatørportalen"},
	} {
		status, body, headers := b.request(http.MethodGet, inbox+"?lang="+test.lang, nil, "")
		if status != http.StatusUnauthorized || headers.Get("Cache-Control") != "no-store" ||
			!strings.Contains(body, "<h1>"+test.signIn+"</h1>") ||
			!strings.Contains(body, `href="/portal/sign-in?lang=`+test.lang+`"`) ||
			!strings.Contains(body, `href="/portal/operator/reports?lang=`+test.other+`"`) ||
			strings.Contains(body, form.Get("reason")) || strings.Contains(body, "operator/customers?") {
			t.Errorf("%s anonymous inbox did not offer shared sign-in with no report data: %d", test.lang, status)
		}
	}
	triageSignIn(t, b, "fixture-issue-customer", "fixture-issue-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, "/portal/?lang=en", nil, ""); status != http.StatusOK ||
		!strings.Contains(body, path+"?lang=en") {
		t.Fatalf("the client portal footer did not link to problem reporting: %d", status)
	}
	for _, test := range []struct {
		lang, title string
	}{
		{"en", "Operator access required"},
		{"da", "Adgang for operatører"},
	} {
		status, body, headers := b.request(http.MethodGet, inbox+"?lang="+test.lang, nil, "")
		if status != http.StatusForbidden || headers.Get("Cache-Control") != "no-store" ||
			!strings.Contains(body, "<h1>"+test.title+"</h1>") ||
			!strings.Contains(body, `href="/portal/?lang=`+test.lang+`"`) ||
			strings.Contains(body, "Project requests") || strings.Contains(body, form.Get("reason")) {
			t.Errorf("%s customer inbox did not link back to the portal without showing report data: %d", test.lang, status)
		}
	}
	triageSignIn(t, b, "fixture-issue-operator", "operator-workspace", "operator")
	status, body, _ = b.request(http.MethodGet, inbox, nil, "")
	if status != http.StatusOK || strings.Count(body, "Project requests") != 1 || !strings.Contains(body, "Layout or display") ||
		strings.Contains(body, form.Get("reason")) {
		t.Fatalf("the operator inbox did not list the report once without its private details: %d", status)
	}
	status, body, _ = b.request(http.MethodGet, inbox+"?report=CCCCCCCCCCCCCCCCCCCCCCCCCC", nil, "")
	if status != http.StatusOK || !strings.Contains(body, form.Get("reason")) || !strings.Contains(body, "Project requests") {
		t.Fatalf("the operator could not open the problem report: %d", status)
	}
}
