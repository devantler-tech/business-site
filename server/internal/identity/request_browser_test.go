package identity

import (
	"context"
	"html"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func requestFlag(t *testing.T, b *browserFixture, value any) {
	t.Helper()
	flags := map[string]memprovider.InMemoryFlag{
		"portal-identity": {Key: "portal-identity", State: memprovider.Enabled, DefaultVariant: "value", Variants: map[string]any{"value": true}},
	}
	if value != nil {
		flags["portal-requests"] = memprovider.InMemoryFlag{Key: "portal-requests", State: memprovider.Enabled, DefaultVariant: "value", Variants: map[string]any{"value": value}}
	}
	if err := b.flags.SetProviderAndWait(context.Background(), memprovider.NewInMemoryProvider(flags)); err != nil {
		t.Fatal(err)
	}
}

func clientRequestForm(t *testing.T) (*browserFixture, url.Values) {
	t.Helper()
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	return b, requestForm(t, b)
}

func TestProjectRequestInvalidFormsNeverPersist(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	for _, kind := range []string{"empty", "long title", "long brief", "control", "product", "key", "duplicate", "owner", "timestamp", "origin", "csrf", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			f := requestForm(t, b)
			origin, want := b.site.URL, 400
			switch kind {
			case "empty":
				f.Set("brief", " ")
			case "long title":
				f.Set("title", strings.Repeat("x", 121))
			case "long brief":
				f.Set("brief", strings.Repeat("x", 1201))
			case "control":
				f.Set("title", "Bad\x00title")
			case "product":
				f.Set("product", "paid-work")
			case "key":
				f.Set("submission_key", "../unsafe")
			case "duplicate":
				f.Add("title", "other")
			case "owner":
				f.Set("client_id", "client-b")
			case "timestamp":
				f.Set("submitted_at", "2000-01-01")
			case "origin":
				origin, want = "https://other.example.invalid", 403
			case "csrf":
				f.Set("csrf_token", "bad")
				want = 403
			case "oversized":
				// The first-request form allows 32 KiB for the request and introduction together.
				f.Set("brief", strings.Repeat("x", 32*1024+1))
				want = 403
			}
			s, _, _ := b.request("POST", "/portal/requests", f, origin)
			if s != want {
				t.Fatalf("invalid %s=%d want %d", kind, s, want)
			}
			var n int
			if err := b.pool.QueryRow(b.f.ctx, "SELECT count(*) FROM portal_requests").Scan(&n); err != nil || n != 0 {
				t.Fatal("invalid form persisted", err)
			}
		})
	}
}

func TestProjectRequestFlagAndCurrentMembership(t *testing.T) {
	b, f := clientRequestForm(t)
	s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 303 {
		t.Fatalf("create=%d", s)
	}
	for _, value := range []any{nil, false, "true"} {
		requestFlag(t, b, value)
		for _, path := range []string{"/portal/requests", "/portal/requests/new", h.Get("Location")} {
			s, _, _ := b.request("GET", path, nil, "")
			if s != 404 {
				t.Fatalf("closed flag exposes %s: %d", path, s)
			}
		}
		s, _, _ = b.request("POST", "/portal/requests", f, b.site.URL)
		if s != 404 {
			t.Fatal("closed flag accepts a write")
		}
		_, body, _ := b.request("GET", "/portal/", nil, "")
		if strings.Contains(body, `href="/portal/requests`) {
			t.Fatal("closed flag leaves an intake link")
		}
	}
	requestFlag(t, b, true)
	if err := b.svc.Revoke(b.f.ctx, b.f.issuer, "client-a"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/portal/requests", "/portal/requests/new", h.Get("Location")} {
		s, body, _ := b.request("GET", path, nil, "")
		if s != 403 || strings.Contains(body, "Fictional booking") {
			t.Fatal("revoked member reads requests")
		}
	}
	s, _, _ = b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 403 {
		t.Fatal("revoked member writes")
	}
}

func TestProjectRequestCorrectionsKeepEnteredDetails(t *testing.T) {
	b, form := clientRequestForm(t)
	title := strings.Repeat("x", 121)
	form.Set("title", title)
	form.Set("request_hosting", "include")
	form.Set("request_pace", "unknown")
	form.Set("request_addon", "contact-form")
	status, body, _ := b.request("POST", "/portal/requests", form, b.site.URL)
	for _, want := range []string{
		`href="#request-title"`, "Shorten the title to 120 characters.",
		`aria-describedby="title-limit request-title-error"`, title, form.Get("brief"),
		`href="#request-hosting"`, "Choose an available combination of hosting, Pace and add-ons.",
		`value="include" selected`, `value="contact-form" checked`,
	} {
		if status != 400 || !strings.Contains(body, want) {
			t.Errorf("rejected request status %d, missing %q", status, want)
		}
	}

	form.Set("title", "Fictional booking website")
	form.Set("request_pace", "pace-slow")
	status, _, headers := b.request("POST", "/portal/requests", form, b.site.URL)
	if status != 303 {
		t.Fatal("corrected request was refused", status)
	}
	receipt, _, _ := strings.Cut(headers.Get("Location"), "?")
	path := receipt + "/edit"
	revision := revisionForm(t, b, path)
	revision.Set("lang", "da")
	revision.Set("brief", " ")
	status, body, _ = b.request("POST", path, revision, b.site.URL)
	for _, want := range []string{
		`href="#request-brief"`, "Beskriv, hvad projektet skal hjælpe med.",
		`aria-describedby="brief-limit request-privacy request-brief-error"`, revision.Get("title"),
	} {
		if status != 400 || !strings.Contains(body, want) {
			t.Errorf("rejected revision status %d, missing %q", status, want)
		}
	}
	status, body, _ = b.request("GET", receipt, nil, "")
	if status != 200 || !strings.Contains(body, form.Get("title")) || strings.Contains(body, revision.Get("title")) {
		t.Fatal("invalid revision changed the saved request", status)
	}
	revision.Set("brief", "Kunden skal kunne ændre en aftale.")
	if status, _, _ = b.request("POST", path, revision, b.site.URL); status != 303 {
		t.Fatal("corrected revision was refused", status)
	}
}

func TestProjectRequestClientIsolationAndEscaping(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	a := b.client
	f := requestForm(t, b)
	f.Set("title", `<script>private-a</script>`)
	s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 303 {
		t.Fatalf("create=%d", s)
	}
	location := h.Get("Location")
	_, body, _ := b.request("GET", location, nil, "")
	if strings.Contains(body, `<script>private-a</script>`) || !strings.Contains(body, "&lt;script&gt;private-a&lt;/script&gt;") {
		t.Fatal("receipt did not escape client text")
	}
	other := *a
	var err error
	other.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.client = &other
	b.mu.Lock()
	b.subject = "client-b"
	b.mu.Unlock()
	b.finish(b.startInvited("client-b", "client-b", "client"))
	s, body, _ = b.request("GET", location+"&client_id=client-a", nil, "")
	if s != 404 || strings.Contains(body, "private-a") {
		t.Fatal("second client obtained another receipt")
	}
	s, body, _ = b.request("GET", "/portal/requests?client_id=client-a", nil, "")
	if s != 200 || strings.Contains(body, "private-a") {
		t.Fatal("list uses caller-selected owner")
	}
	// The same opaque retry key is scoped to each server-owned client.
	g := requestForm(t, b)
	g.Set("submission_key", f.Get("submission_key"))
	s, _, h = b.request("POST", "/portal/requests", g, b.site.URL)
	if s != 303 || h.Get("Location") == location {
		t.Fatal("client retry scope was shared")
	}
	b.client = a
	b.mu.Lock()
	b.subject = "operator"
	b.mu.Unlock()
	operator := *a
	operator.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.client = &operator
	b.finish(b.startInvited("operator", "client-a", "operator"))
	s, _, _ = b.request("GET", location, nil, "")
	if s != 403 {
		t.Fatal("operator impersonates a client")
	}
}

func TestProjectRequestConcurrentRetriesCommitOne(t *testing.T) {
	b, f := clientRequestForm(t)
	locations := make(chan string, 6)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
			if s != 303 {
				t.Errorf("concurrent retry=%d", s)
			}
			locations <- h.Get("Location")
		})
	}
	wg.Wait()
	close(locations)
	first := <-locations
	for value := range locations {
		if value != first {
			t.Fatal("concurrent retries split receipts")
		}
	}
	var n int
	if err := b.pool.QueryRow(b.f.ctx, "SELECT count(*) FROM portal_requests").Scan(&n); err != nil || n != 1 {
		t.Fatal("concurrent retries duplicated records", err)
	}
}

var requestKeyInput = regexp.MustCompile(`name="submission_key" value="([^"]+)"`)

func requestForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	s, body, _ := b.request("GET", "/portal/requests/new?lang=en", nil, "")
	if s != 200 {
		t.Fatalf("project request form=%d want 200", s)
	}
	key := requestKeyInput.FindStringSubmatch(body)
	token := csrfInput.FindStringSubmatch(body)
	if len(key) != 2 || len(token) != 2 {
		t.Fatal("native form lacks retry key or CSRF token")
	}
	return url.Values{"submission_key": {key[1]}, "csrf_token": {html.UnescapeString(token[1])}, "lang": {"en"}, "product": {"website"}, "title": {"Fictional booking website"}, "brief": {"Let visitors ask for an appointment. No real customer data."}}
}

// Missing durable request storage, reassigning ownership from the browser or
// returning a fresh receipt on retry all break this real TLS/SQL control.
func TestProjectRequestDurableReceiptAndRetry(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	form := requestForm(t, b)
	s, _, h := b.request("POST", "/portal/requests", form, b.site.URL)
	location := h.Get("Location")
	if s != 303 || !strings.HasPrefix(location, "/portal/requests/") {
		t.Fatalf("submission=%d receipt=%q", s, location)
	}
	s, body, h := b.request("GET", location, nil, "")
	if s != 200 || !strings.Contains(body, "Fictional booking website") || !strings.Contains(body, "No real customer data.") || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("private receipt=%d %s", s, body)
	}
	var before string
	if err := b.pool.QueryRow(b.f.ctx, "SELECT submitted_at::text FROM portal_requests WHERE language='en'").Scan(&before); err != nil {
		t.Fatal(err)
	}
	pool := b.reconnect(context.Background())
	s, _, h = b.request("POST", "/portal/requests", form, b.site.URL)
	if s != 303 || h.Get("Location") != location {
		t.Fatal("retry did not return original durable receipt")
	}
	var n int
	var after string
	if err := pool.QueryRow(b.f.ctx, "SELECT count(*),min(submitted_at)::text FROM portal_requests").Scan(&n, &after); err != nil || n != 1 || before != after {
		t.Fatal("retry duplicated request or changed original submission time", err)
	}
	form.Set("brief", "Different scope")
	s, _, _ = b.request("POST", "/portal/requests", form, b.site.URL)
	if s != 409 {
		t.Fatalf("retry-key payload conflict=%d want 409", s)
	}
}

// TestSendingARequestAgainFromAFreshFormKeepsOne covers Back and a second send:
// the form is new, but the words are the same.
func TestSendingARequestAgainFromAFreshFormKeepsOne(t *testing.T) {
	b, first := clientRequestForm(t)
	send := func(form url.Values) string {
		t.Helper()
		status, _, headers := b.request("POST", "/portal/requests", form, b.site.URL)
		if status != 303 {
			t.Fatalf("submission=%d", status)
		}
		return headers.Get("Location")
	}
	receipt := send(first)
	if again := send(requestForm(t, b)); again != receipt {
		t.Fatalf("the second send opened %q, not %q", again, receipt)
	}
	other := requestForm(t, b)
	other.Set("brief", "A different project.")
	if send(other) == receipt {
		t.Fatal("a request with other words was taken for the first one")
	}
	path, _, _ := strings.Cut(send(other), "?")
	edit := revisionForm(t, b, path+"/edit")
	if status, _, _ := b.request("POST", path+"/edit", edit, b.site.URL); status != 303 {
		t.Fatalf("edit=%d", status)
	}
	again := requestForm(t, b)
	again.Set("brief", other.Get("brief"))
	if send(again) == path+"?lang=en" {
		t.Fatal("the first words opened a request that was edited since")
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE brief<>$1`, other.Get("brief"))
	if send(requestForm(t, b)) == receipt {
		t.Fatal("a closed request was opened again instead of saving a new one")
	}
	var saved int
	if err := b.pool.QueryRow(b.f.ctx, "SELECT count(*) FROM portal_requests").Scan(&saved); err != nil || saved != 4 {
		t.Fatalf("%d requests were saved: %v", saved, err)
	}
}

func TestProjectRequestDanishCharacterLimits(t *testing.T) {
	b, f := clientRequestForm(t)
	f.Set("title", strings.Repeat("æ", 120))
	f.Set("brief", strings.Repeat("ø", 1200))
	f.Set("lang", "da")
	s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 303 || !strings.HasSuffix(h.Get("Location"), "?lang=da") {
		t.Fatalf("valid Danish character bounds=%d", s)
	}
	s, body, _ := b.request("GET", h.Get("Location"), nil, "")
	if s != 200 || !strings.Contains(body, "Forespørgsel modtaget") || !strings.Contains(body, f.Get("brief")) {
		t.Fatal("Danish receipt lost brief")
	}
}

func TestProjectRequestInvalidFormKeepsSafeDraft(t *testing.T) {
	b, f := clientRequestForm(t)
	f.Set("product", "wrong")
	s, body, _ := b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 400 || !strings.Contains(body, `value="Fictional booking website"`) || !strings.Contains(body, f.Get("brief")) || !strings.Contains(body, `name="submission_key" value="`+f.Get("submission_key")+`"`) {
		t.Fatal("validation discarded safe request draft")
	}
}

func TestProjectRequestReceiptNamesSelectedProduct(t *testing.T) {
	for _, tc := range []struct{ product, label string }{{"website", "Website"}, {"app", "Web app"}, {"service", "Service or integration"}} {
		t.Run(tc.product, func(t *testing.T) {
			b, f := clientRequestForm(t)
			f.Set("product", tc.product)
			s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
			if s != 303 {
				t.Fatalf("create=%d", s)
			}
			_, body, _ := b.request("GET", h.Get("Location"), nil, "")
			if !strings.Contains(body, "<dd>"+tc.label+"</dd>") {
				t.Fatal("receipt loses the selected offering")
			}
		})
	}
}

func TestProjectRequestCountsRawCharactersBeforeNormalization(t *testing.T) {
	for _, tc := range []struct {
		field string
		limit int
	}{{"title", 120}, {"brief", 1200}} {
		t.Run(tc.field, func(t *testing.T) {
			b, f := clientRequestForm(t)
			f.Set(tc.field, " "+strings.Repeat("a", tc.limit))
			s, _, _ := b.request("POST", "/portal/requests", f, b.site.URL)
			if s != 400 {
				t.Fatalf("raw %s over native limit accepted=%d", tc.field, s)
			}
		})
	}
}

func TestProjectRequestNativeLineBreakCountingAndRetry(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	f := requestForm(t, b)
	// Textarea values expose LF; a native form encodes their breaks as CRLF.
	f.Set("brief", strings.Repeat("a\r\n", 600))
	s, _, h := b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 303 {
		t.Fatalf("valid native multiline bound rejected=%d", s)
	}
	location := h.Get("Location")
	f.Set("brief", strings.Repeat("a\n", 600))
	s, _, h = b.request("POST", "/portal/requests", f, b.site.URL)
	if s != 303 || h.Get("Location") != location {
		t.Fatal("equivalent native line endings change receipt")
	}
	var brief string
	if err := b.pool.QueryRow(b.f.ctx, "SELECT brief FROM portal_requests").Scan(&brief); err != nil || brief != strings.TrimSpace(strings.Repeat("a\n", 600)) {
		t.Fatal("stored brief did not use the canonical textarea value", err)
	}
}
