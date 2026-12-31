package identity

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"

	"github.com/alexedwards/scs/v2"
)

func TestOperatorRetiredBookmarks(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	for path, want := range map[string]string{
		"/portal/operator/practice":              operatorRequestInbox,
		"/portal/operator/practice/requests":     operatorRequestInbox,
		"/portal/operator/practice/requests/old": operatorRequestInbox,
		"/portal/preview/outside":                "/portal/operator",
		"/portal/operator/support":               "/portal/operator",
	} {
		status, _, headers := b.request("GET", path+"?lang=da&q=old", nil, "")
		if status != http.StatusSeeOther || headers.Get("Location") != want+"?lang=da" {
			t.Errorf("%s returned %d %q", path, status, headers.Get("Location"))
		}
	}
	form := url.Values{"csrf_token": {b.csrf("/portal/operator")}}
	for _, action := range []string{"proposals", "proposal-visibility"} {
		if status, _, _ := b.request("POST", "/portal/operator/practice/requests/old/"+action, form, b.site.URL); status != http.StatusNotFound {
			t.Errorf("%s returned %d", action, status)
		}
	}
	triageSignIn(t, b, customerSubject, "fixture-client", "client")
	if status, _, _ := b.request("GET", "/portal/operator/practice/requests", nil, ""); status != http.StatusForbidden {
		t.Errorf("customer bookmark returned %d", status)
	}
}

// The data column after POST /portal/preview in the 6b9c9a82 browser
// fixture. No cookie or session token. Rebind the operator to this run so
// neither an expired login nor a stale membership can explain the denial.
func TestOperatorRetiredSessionCannotRegainAccess(t *testing.T) {
	const record = `
JX8DAQL/gAABAgEIRGVhZGxpbmUB/4IAAQZWYWx1ZXMB/4QAAAAQ/4EFAQEEVGltZQH/ggAAACf/
gwQBARdtYXBbc3RyaW5nXWludGVyZmFjZSB7fQH/hAABDAEQAAD+AXP/gAEPAQAAAA7ix5SdAAAA
AAA8AQgEbGFuZwZzdHJpbmcMBAACZGEecHJldmlld19tZW1iZXJzaGlwX2luY2FybmF0aW9uBnN0
cmluZwwmACQzNWQ0MDBjNy1lOTMxLTRlNzMtOGYzYi1mZmRiN2RiYTY5YWQMX19yZW1lbWJlck1l
BGJvb2wCAgAABmlzc3VlcgZzdHJpbmcMGQAXaHR0cHM6Ly8xMjcuMC4wLjE6NDI5MDcHc3ViamVj
dAZzdHJpbmcMNQAzQ2hJME5UWTNPRGt3TVRJek5EVTJOemc1TURFU0VHTjFjM1J2YldWeUxYcHBk
R0ZrWld3B2V4cGlyZXMFaW50NjQEBgD81ms7OhZtZW1iZXJzaGlwX2luY2FybmF0aW9uBnN0cmlu
ZwwmACRjMGM2NzAxYi03MWIzLTRhNzYtOGE2Yi1kODJlZWM5ZWMzNGUSY3VzdG9tZXJfc2lnbmVk
X2luBGJvb2wCAgAAAA==
`
	data, err := base64.StdEncoding.DecodeString(record)
	if err != nil {
		t.Fatal(err)
	}
	codec := scs.GobCodec{}
	_, values, err := codec.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if marker, ok := values["preview_membership_incarnation"].(string); !ok || marker == "" {
		t.Fatal("missing old session marker")
	}
	for _, path := range []string{"/portal/operator", "/portal/requests", companyEnterPath} {
		b := newOperatorBrowserFixture(t)
		form := url.Values{"csrf_token": {b.csrf("/portal/operator")}, "lang": {"en"}}
		cookie := b.cookie()
		key := serviceSessionKey(b)
		var current []byte
		if err := b.pool.QueryRow(t.Context(), "SELECT data FROM portal_sessions WHERE token=$1", key).Scan(&current); err != nil {
			t.Fatal(err)
		}
		deadline, live, err := codec.Decode(current)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"issuer", "subject", "membership_incarnation", "expires"} {
			values[k] = live[k]
		}
		encoded, err := codec.Encode(deadline, values)
		if err != nil {
			t.Fatal(err)
		}
		fixtureExec(t, b.pool, "UPDATE portal_sessions SET data=$2 WHERE token=$1", key, encoded)
		method := "POST"
		if path == "/portal/operator" {
			method, form = "GET", nil
		}
		status, _, headers := b.request(method, path+"?lang=en", form, b.site.URL)
		if status != http.StatusSeeOther || headers.Get("Location") != "/portal/sign-in?lang=en" {
			t.Fatalf("old session on %s returned %d %q", path, status, headers.Get("Location"))
		}
		var exists bool
		if err := b.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM portal_sessions WHERE token=$1)", key).Scan(&exists); err != nil || exists {
			t.Fatal("retired session survived", err)
		}
		u, _ := url.Parse(b.site.URL)
		cookie.Path = "/"
		b.client.Jar.SetCookies(u, []*http.Cookie{cookie})
		if status, _, _ := b.request("GET", "/portal/operator", nil, ""); status == http.StatusOK {
			t.Fatal("replayed cookie restored operator access")
		}
	}
}
