package identity

import (
	"net/url"
	"strings"
	"testing"
)

func TestProjectRequestQuotesIncludePreferences(t *testing.T) {
	b, form := clientRequestForm(t)
	form.Set("request_hosting", "include")
	form.Set("request_pace", "pace-slow")
	form["request_addon"] = []string{"contact-form", "language"}
	status, _, headers := b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 303 {
		t.Fatalf("submit with request options: %d", status)
	}
	location := headers.Get("Location")
	status, body, _ := b.request("GET", location, nil, "")
	for _, want := range []string{"Managed hosting", "Slow Pace", "Contact form", "Extra language"} {
		if status != 200 || !strings.Contains(body, want) {
			t.Fatalf("request receipt status %d, missing %q", status, want)
		}
	}
	form["request_addon"] = []string{"language", "contact-form"}
	status, _, headers = b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 303 || headers.Get("Location") != location {
		t.Fatal("retry with the same options did not return the saved request")
	}
	form.Set("request_addon", "language")
	status, _, _ = b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 409 {
		t.Fatalf("changed options on retry: %d", status)
	}
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "client-b", "client-b", "client")
	if status, _, _ = b.request("GET", location, nil, ""); status != 404 {
		t.Fatalf("request options leaked across workspaces: %d", status)
	}
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	status, body, _ = b.request("GET", strings.Replace(location, "/portal/requests/", "/portal/operator/requests/", 1), nil, "")
	for _, want := range []string{"Requested options", "Managed hosting", "Slow Pace", "Contact form", "Extra language"} {
		if status != 200 || !strings.Contains(body, want) {
			t.Fatalf("operator brief status %d, missing %q", status, want)
		}
	}
}

func TestProjectRequestRejectsUnavailablePreferences(t *testing.T) {
	b, _ := clientRequestForm(t)
	for _, changes := range []url.Values{
		{"request_addon": {"accounts"}},
		{"request_addon": {"contact-form", "contact-form"}},
		{"request_pace": {"pace-fast"}, "request_hosting": {"standalone"}},
		{"request_pace": {"statistics"}, "request_hosting": {"include"}},
		{"project_order": {"ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, "request_addon": {"language"}},
		{"product": {"other"}, "request_hosting": {"include"}},
	} {
		form := requestForm(t, b)
		for name, values := range changes {
			form[name] = values
		}
		status, _, _ := b.request("POST", "/portal/requests", form, b.site.URL)
		if status != 400 {
			t.Fatalf("submit incompatible options %v: %d", changes, status)
		}
	}
}
