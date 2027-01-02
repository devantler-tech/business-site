package webapp

import (
	"compress/gzip"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// publicFixture supplies only synthetic bilingual pages and a public asset.
func publicFixture() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                        {Data: []byte("<h1>English public site</h1>")},
		"da/index.html":                     {Data: []byte("<h1>Dansk public site</h1>")},
		"projects/index.html":               {Data: []byte("<h1>Projects</h1>")},
		"404.html":                          {Data: []byte("<h1>Page not found</h1>")},
		"assets/site.css":                   {Data: []byte("body { color: navy; }")},
		".well-known/site-publication.json": {Data: []byte(`{"repository":"devantler-tech/business-site"}`)},
	}
}

// loadPublicFixture loads the synthetic public artifact or stops the test.
func loadPublicFixture(t *testing.T) *Artifact {
	t.Helper()
	a, err := Load(publicFixture())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestTrustpilotProfileHandoff(t *testing.T) {
	a := loadPublicFixture(t)
	hosted := a.HostHandler(nil, Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"})
	for _, handler := range []struct {
		name, base string
		handler    http.Handler
	}{
		{"single host", "https://example.test", a.Handler(nil)},
		{"public host", "https://devantler.tech", hosted},
		{"portal host", "https://portal.devantler.tech", hosted},
	} {
		t.Run(handler.name, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				w := httptest.NewRecorder()
				// Caller-supplied queries never reach the review provider.
				handler.handler.ServeHTTP(w, httptest.NewRequest(method, handler.base+"/trustpilot/?next=https://example.test", nil))
				if w.Code != http.StatusFound || w.Header().Get("Location") != "https://www.trustpilot.com/review/devantler.tech" {
					t.Fatalf("%s handoff: got %d %q", method, w.Code, w.Header().Get("Location"))
				}
				if w.Body.Len() != 0 || w.Header().Get("Referrer-Policy") != "no-referrer" ||
					w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
					t.Fatalf("%s handoff returned unexpected privacy headers or a body", method)
				}
			}
			for _, tc := range []struct {
				method, path string
				status       int
			}{
				{http.MethodPost, "/trustpilot/", http.StatusMethodNotAllowed},
				{http.MethodGet, "/trustpilot%2f", http.StatusNotFound},
			} {
				w := httptest.NewRecorder()
				handler.handler.ServeHTTP(w, httptest.NewRequest(tc.method, handler.base+tc.path, nil))
				if w.Code != tc.status || w.Header().Get("Location") != "" {
					t.Fatalf("%s %s: got %d %q", tc.method, tc.path, w.Code, w.Header().Get("Location"))
				}
			}
		})
	}
}

// TestPublicRoutesAndClosedPortal preserves visitor routes while reserving private paths.
func TestPublicRoutesAndClosedPortal(t *testing.T) {
	a := loadPublicFixture(t)
	h := a.Handler(nil)
	for _, tc := range []struct {
		method, path string
		status       int
		contains     string
	}{
		{"GET", "/", 200, "English"}, {"GET", "/da/", 200, "Dansk"},
		{"GET", "/projects", 301, ""}, {"GET", "/projects/", 200, "Projects"}, {"HEAD", "/projects/", 200, ""},
		{"GET", "/assets/site.css", 200, "navy"},
		{"GET", "/.well-known/site-publication.json", 200, "business-site"},
		{"GET", "/missing", 404, "Page not found"}, {"HEAD", "/missing", 404, ""}, {"GET", "/assets/", 404, "Page not found"},
		{"POST", "/", 405, ""}, {"GET", "/portal", 404, ""},
		{"GET", "/portal/sign-in", 404, ""}, {"GET", "/portal/operator", 404, ""},
		{"GET", "/portal.js", 404, ""}, {"GET", "/healthz", 200, "ok"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("status=%d body=%q; want %d containing %q", w.Code, w.Body, tc.status, tc.contains)
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("HEAD has body")
			}
			private := tc.path == "/portal" || strings.HasPrefix(tc.path, "/portal/")
			if private && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private miss is cacheable")
			}
			if private && strings.Contains(w.Body.String(), "Page not found") {
				t.Fatal("private miss shows the public 404 page")
			}
			if tc.status == 301 && w.Header().Get("Location") != tc.path+"/" {
				t.Fatalf("folder redirect location=%q; want %q", w.Header().Get("Location"), tc.path+"/")
			}
			if tc.status == 200 && strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") &&
				w.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate, no-transform" {
				t.Fatalf("public document must reach visitors without edge modification: %v", w.Header())
			}
			if tc.path == "/assets/site.css" && w.Header().Get("Cache-Control") != "" {
				t.Fatalf("static asset caching changed: %v", w.Header())
			}
			if tc.status == 404 && !private && (w.Header().Get("Content-Type") != "text/html; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store, no-transform") {
				t.Fatalf("public miss headers=%v; want an uncached HTML page", w.Header())
			}
		})
	}
}

// cspell:words llms
func TestPublicLLMSFile(t *testing.T) {
	const body = "# Example site\n\n> An example public site.\n"
	files := publicFixture()
	files["llms.txt"] = &fstest.MapFile{Data: []byte(body)}
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	h := a.HostHandler(nil, Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://devantler.tech/llms.txt", nil))
	contentType := w.Header().Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if w.Code != http.StatusOK || err != nil || mediaType != "text/plain" || w.Body.String() != body {
		t.Fatalf("public llms.txt returned status=%d content type=%q body=%q", w.Code, contentType, w.Body)
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://portal.devantler.tech/llms.txt", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://devantler.tech/llms.txt" || w.Body.Len() != 0 {
		t.Fatalf("portal llms.txt returned status=%d location=%q body=%q", w.Code, w.Header().Get("Location"), w.Body)
	}
}

// TestPublicDocumentCompression keeps one document identical for every visitor.
func TestPublicDocumentCompression(t *testing.T) {
	files := publicFixture()
	page := strings.Repeat("<p>English public site</p>", 200)
	files["index.html"] = &fstest.MapFile{Data: []byte(page)}
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, accept, byteRange string
		compressed                bool
	}{
		{"GET", "gzip, deflate, br", "", true}, {"GET", "br, GZIP;q=0.5", "", true}, {"HEAD", "gzip", "", true},
		{"GET", "", "", false}, {"GET", "br", "", false}, {"GET", "gzip;q=0, br", "", false},
		{"GET", "gzip;q=wrong", "", false}, {"GET", "gzip", "bytes=0-2", false},
	} {
		r := httptest.NewRequest(tc.method, "/", nil)
		r.Header.Set("Accept-Encoding", tc.accept)
		if tc.byteRange != "" {
			r.Header.Set("Range", tc.byteRange)
		}
		w := httptest.NewRecorder()
		a.Handler(nil).ServeHTTP(w, r)
		if compressed := w.Header().Get("Content-Encoding") == "gzip"; compressed != tc.compressed {
			t.Fatalf("%+v: headers=%v", tc, w.Header())
		}
		if w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
			w.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate, no-transform" {
			t.Fatalf("%+v: headers=%v", tc, w.Header())
		}
		if tc.method == "HEAD" {
			if w.Body.Len() != 0 {
				t.Fatal("HEAD has body")
			}
			continue
		}
		if !tc.compressed {
			if tc.byteRange == "" && w.Body.String() != page {
				t.Fatalf("%+v: document changed", tc)
			}
			continue
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) || w.Body.Len() >= len(page)/4 {
			t.Fatalf("%+v: compressed size=%d headers=%v", tc, w.Body.Len(), w.Header())
		}
		unzip, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(unzip); err != nil || string(body) != page {
			t.Fatalf("%+v: document changed: %v", tc, err)
		}
	}
}

// TestHashedAssetsAreKept leaves every other file's caching to the proxy.
func TestHashedAssetsAreKept(t *testing.T) {
	files := publicFixture()
	files["_app/immutable/assets/font.abc123.woff2"] = &fstest.MapFile{Data: []byte("font")}
	files["_app/version.json"] = &fstest.MapFile{Data: []byte("{}")}
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	for route, want := range map[string]string{
		"/_app/immutable/assets/font.abc123.woff2": "public, max-age=31536000, immutable",
		"/_app/immutable/assets/missing.woff2":     "no-store, no-transform",
		"/_app/version.json":                       "",
	} {
		w := httptest.NewRecorder()
		a.Handler(nil).ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Fatalf("%s: Cache-Control=%q; want %q", route, got, want)
		}
	}
}

// TestFilmsPlayInEveryBrowser keeps the type Safari needs, and the parts of a file it asks for.
func TestFilmsPlayInEveryBrowser(t *testing.T) {
	files := publicFixture()
	files["_app/immutable/assets/film.abc123.mp4"] = &fstest.MapFile{Data: []byte("moving pictures")}
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/_app/immutable/assets/film.abc123.mp4", nil)
	r.Header.Set("Range", "bytes=0-5")
	w := httptest.NewRecorder()
	a.Handler(nil).ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "moving" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("status %d, body %q, type %q", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
}

// cspell:words fundet
func TestPublicNotFoundKeepsLocale(t *testing.T) {
	files := publicFixture()
	files["da/404.html"] = &fstest.MapFile{Data: []byte("<h1>Siden blev ikke fundet</h1>")}
	localized, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	older := loadPublicFixture(t)
	portal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Portal fallback"))
	})
	hosts := Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"}
	hosted := localized.HostHandler(portal, hosts)
	for _, tc := range []struct {
		name, method, url, lang, body string
		handler                       http.Handler
	}{
		{"Danish", http.MethodGet, "https://devantler.tech/da/ukendt/", "da", "<h1>Siden blev ikke fundet</h1>", hosted},
		{"Danish HEAD", http.MethodHead, "https://devantler.tech/da/ukendt/", "da", "", hosted},
		{"Danish error document", http.MethodGet, "https://devantler.tech/da/404.html", "da", "<h1>Siden blev ikke fundet</h1>", hosted},
		{"English", http.MethodGet, "https://devantler.tech/day/missing/", "en", "<h1>Page not found</h1>", hosted},
		{"Older artifact", http.MethodGet, "https://devantler.tech/da/ukendt/", "en", "<h1>Page not found</h1>", older.HostHandler(portal, hosts)},
		{"Private host", http.MethodGet, "https://portal.devantler.tech/da/404.html", "", "Portal fallback", hosted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.url, nil))
			if w.Code != http.StatusNotFound || w.Body.String() != tc.body || w.Header().Get("Content-Language") != tc.lang {
				t.Fatalf("status=%d language=%q body=%q; want 404 language=%q body=%q",
					w.Code, w.Header().Get("Content-Language"), w.Body.String(), tc.lang, tc.body)
			}
			if tc.lang != "" && (w.Header().Get("Cache-Control") != "no-store, no-transform" || w.Header().Get("Content-Type") != "text/html; charset=utf-8") {
				t.Fatalf("error document response headers = %v", w.Header())
			}
		})
	}
}

// TestRejectsUnsafeArtifact rejects private files, links and incomplete bilingual output.
func TestRejectsUnsafeArtifact(t *testing.T) {
	for _, name := range []string{"portal/index.html", "server/key.txt", ".env", ".git/config", "assets/.secret", "identity.sql", "source.go", "go.mod", "private.pem", "key.key"} {
		t.Run(name, func(t *testing.T) {
			files := publicFixture()
			files[name] = &fstest.MapFile{Data: []byte("private")}
			if _, err := Load(files); err == nil {
				t.Fatal("unsafe artifact accepted")
			}
		})
	}
	files := publicFixture()
	files["linked.css"] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("assets/site.css")}
	if _, err := Load(files); err == nil {
		t.Fatal("symlink accepted")
	}
	files = publicFixture()
	delete(files, "da/index.html")
	if _, err := Load(files); err == nil {
		t.Fatal("missing Danish accepted")
	}
	files = publicFixture()
	files["asset.json"] = &fstest.MapFile{Data: []byte("portal_login_attempts")}
	if _, err := Load(files); err == nil {
		t.Fatal("identity data accepted")
	}
	files = publicFixture()
	files["asset.json"] = &fstest.MapFile{Data: []byte("portal_proposals")}
	if _, err := Load(files); err == nil {
		t.Fatal("private proposal storage accepted")
	}
}

// TestPublicArtifactRejectsProposalVisibilityStorage guards the static boundary.
func TestPublicArtifactRejectsProposalVisibilityStorage(t *testing.T) {
	files := publicFixture()
	files["asset.json"] = &fstest.MapFile{Data: []byte("portal_proposal_visibility")}
	if _, err := Load(files); err == nil {
		t.Fatal("private proposal sharing storage accepted")
	}
}

func TestPublicArtifactRejectsProposalConsentStorage(t *testing.T) {
	for _, table := range []string{"portal_proposal_reviews", "portal_proposal_acceptances", "portal_invoices", "portal_credit_transfers", "portal_credit_revisions"} {
		files := publicFixture()
		files["asset.json"] = &fstest.MapFile{Data: []byte(table)}
		if _, err := Load(files); err == nil {
			t.Fatal("private consent storage accepted")
		}
	}
}

// TestSnapshotAndDigestBindActualPublicBytes detects changes without serving mutable files.
func TestSnapshotAndDigestBindActualPublicBytes(t *testing.T) {
	files := publicFixture()
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	first := a.Digest()
	files["index.html"].Data = []byte("changed after startup")
	b, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	if first == b.Digest() {
		t.Fatal("changed public bytes retain digest")
	}
	w := httptest.NewRecorder()
	a.Handler(nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(w.Body.String(), "English") {
		t.Fatal("artifact is not a read-only snapshot")
	}
	if len(first) != 64 {
		t.Fatal("digest is not a full SHA256")
	}
}

// TestPrivateRoutingNeverFallsBackOrRedirects preserves handler authority and rejects ambiguity.
func TestPrivateRoutingNeverFallsBackOrRedirects(t *testing.T) {
	a := loadPublicFixture(t)
	calls := 0
	portal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
	})
	h := a.Handler(portal)
	for _, path := range []string{"/portal", "/portal/", "/portal/sign-in"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader("csrf_token=fixture")))
		if w.Code != 403 || w.Header().Get("Location") != "" {
			t.Fatal("private handler replaced or redirected")
		}
	}
	if calls != 3 {
		t.Fatal("portal requests not delegated unchanged")
	}
	for _, path := range []string{"//portal/sign-in", "/%70ortal/sign-in", "/portal%2fsign-in", "/assets/../portal/sign-in", "/%252e%252e/.env", "/assets/%2e%2e/.env", "/.env", "/%2fportal", "/portal\\sign-in"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 || w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unsafe path %q: %d headers=%v", path, w.Code, w.Header())
		}
	}
	if calls != 3 {
		t.Fatal("ambiguous path reached private handler")
	}
}

// TestHostHandlerShowsEachPageOnOneHost serves the public site and the portal
// from one runtime, redirecting each host's foreign paths to the other host.
func TestHostHandlerShowsEachPageOnOneHost(t *testing.T) {
	a := loadPublicFixture(t)
	calls := 0
	portal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusTeapot)
	})
	h := a.HostHandler(portal, Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"})
	for _, tc := range []struct {
		method, host, path string
		status             int
		location, contains string
	}{
		// The portal lives at the root of its own host and sends public pages away.
		{"GET", "portal.devantler.tech", "/", 418, "", ""},
		{"GET", "Portal.Devantler.Tech:443", "/?lang=da", 418, "", ""},
		{"HEAD", "portal.devantler.tech", "/", 418, "", ""},
		{"GET", "portal.devantler.tech", "/sign-in?lang=da", 418, "", ""},
		{"POST", "portal.devantler.tech", "/sign-in", 418, "", ""},
		{"POST", "portal.devantler.tech", "/stripe/webhook", 418, "", ""},
		{"GET", "portal.devantler.tech", "/da/", 302, "https://devantler.tech/da/", ""},
		{"GET", "portal.devantler.tech", "/projects", 302, "https://devantler.tech/projects", ""},
		{"GET", "portal.devantler.tech", "/assets/site.css?v=1", 302, "https://devantler.tech/assets/site.css?v=1", ""},
		{"GET", "portal.devantler.tech", "/healthz", 200, "", "ok"},
		// An old "/portal…" address moves permanently to the same path without the prefix.
		{"GET", "portal.devantler.tech", "/portal", 301, "/", ""},
		{"GET", "portal.devantler.tech", "/portal/", 301, "/", ""},
		{"GET", "portal.devantler.tech", "/portal/requests/new?lang=da", 301, "/requests/new?lang=da", ""},
		{"HEAD", "portal.devantler.tech", "/portal/sign-in", 301, "/sign-in", ""},
		{"POST", "portal.devantler.tech", "/portal/sign-in", 405, "", ""},
		{"POST", "portal.devantler.tech", "/portal/stripe/webhook", 405, "", ""},
		// The public host serves pages and sends portal paths to the portal host.
		{"GET", "devantler.tech", "/", 200, "", "English"},
		{"GET", "devantler.tech.", "/da/", 200, "", "Dansk"},
		{"GET", "devantler.tech", "/portal", 302, "https://portal.devantler.tech/", ""},
		{"GET", "devantler.tech", "/portal/sign-in?lang=da", 302, "https://portal.devantler.tech/sign-in?lang=da", ""},
		{"POST", "devantler.tech", "/portal/sign-in", 405, "", ""},
		{"GET", "devantler.tech", "/missing", 404, "", "Page not found"},
		{"GET", "devantler.tech", "/projects?lang=da", 301, "/projects/?lang=da", ""},
		// www has one canonical name.
		{"GET", "www.devantler.tech", "/projects", 301, "https://devantler.tech/projects", ""},
		{"GET", "www.devantler.tech", "/portal/", 301, "https://devantler.tech/portal/", ""},
		// A staging name or a probe's address behaves like the public host.
		{"GET", "business-site.platform.devantler.tech", "/", 200, "", "English"},
		{"GET", "10.0.0.7:8080", "/healthz", 200, "", "ok"},
		{"GET", "10.0.0.7:8080", "/portal/", 302, "https://portal.devantler.tech/", ""},
	} {
		t.Run(tc.method+" "+tc.host+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Host = tc.host
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || w.Header().Get("Location") != tc.location || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("status=%d location=%q body=%q; want %d %q containing %q", w.Code, w.Header().Get("Location"), w.Body, tc.status, tc.location, tc.contains)
			}
			if (tc.status == 301 || tc.status == 302) && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("host redirect is cacheable")
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("HEAD has body")
			}
		})
	}
	if calls != 6 {
		t.Fatalf("portal handler calls = %d, want 6", calls)
	}
	// Unsafe spellings never become redirects to another origin, on any host.
	for _, host := range []string{"portal.devantler.tech", "devantler.tech", "www.devantler.tech"} {
		for _, path := range []string{"//evil.example/", "/%2f%2f127.0.0.1/", "/%3Fx=1", "/%23x", "/%20", "/caf%C3%A9", "/assets/../portal/sign-in", "/portal\\sign-in", "/%70ortal/sign-in"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Host = host
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 404 || w.Header().Get("Location") != "" {
				t.Fatalf("unsafe %s%s: %d location=%q", host, path, w.Code, w.Header().Get("Location"))
			}
		}
	}
	if calls != 6 {
		t.Fatal("ambiguous path reached private handler")
	}
}

// TestHostHandlerKeepsAnUnconfiguredPortalClosed denies every portal address on the
// portal host while no portal is configured, and still moves old addresses.
func TestHostHandlerKeepsAnUnconfiguredPortalClosed(t *testing.T) {
	h := loadPublicFixture(t).HostHandler(nil, Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"})
	for _, tc := range []struct {
		method, path, location string
		status                 int
	}{
		{"GET", "/", "", 404}, {"GET", "/sign-in", "", 404}, {"POST", "/sign-in", "", 404},
		{"POST", "/stripe/webhook", "", 404}, {"POST", "/portal/stripe/webhook", "", 405},
		{"GET", "/portal/", "/", 301}, {"GET", "/da/", "https://devantler.tech/da/", 302},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = "portal.devantler.tech"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Location") != tc.location {
			t.Fatalf("%s %s: status=%d location=%q; want %d %q", tc.method, tc.path, w.Code, w.Header().Get("Location"), tc.status, tc.location)
		}
		if tc.status >= 400 && (w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("%s %s: closed portal leaked a redirect or cacheable miss: %v", tc.method, tc.path, w.Header())
		}
	}
}
