// Package webapp composes the immutable public output and reserved portal routes.
package webapp

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

// Artifact holds a validated, bounded snapshot. Requests never open mutable files.
type Artifact struct {
	files map[string][]byte
	// scheduled holds the later versions of the site, earliest first.
	scheduled []scheduledSite
	// now is replaced only by tests.
	now         func() time.Time
	digest      string
	releaseLink []byte
}

// ErrArtifact reports validation failure without exposing local source paths.
var ErrArtifact = errors.New("public artifact is invalid")

// maxArtifactBytes bounds the distinct content of the package. The scheduled versions repeat
// most of each other's files, and a repeated file is kept and counted once.
const maxArtifactBytes = 128 << 20
const trustpilotPath = "/trustpilot/"
const danishNotFoundPath = "da/404.html"

// publicPath reserves the private namespaces at any depth and rejects source,
// credentials and hidden files. Only the public discovery directory is exempt.
func publicPath(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\%\x00") {
		return false
	}
	for i, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") && (i != 0 || part != ".well-known") {
			return false
		}
		if part == "portal" || part == "server" || part == "go.mod" || part == "go.sum" {
			return false
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".sql", ".pem", ".key":
		return false
	}
	return true
}

// Load snapshots regular public files, refuses links/special files and binds the
// exact path/length/bytes to a deterministic digest. It fails closed on read errors.
func Load(source fs.FS) (*Artifact, error) {
	if source == nil {
		return nil, ErrArtifact
	}
	a := &Artifact{files: make(map[string][]byte), now: time.Now}
	later := make(map[string]map[string][]byte)
	hash := sha256.New()
	contents := make(map[[sha256.Size]byte][]byte)
	var total int64
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return ErrArtifact
		}
		if name == "." {
			return nil
		}
		folder, served, valid := scheduledPath(name)
		if !valid || entry.Type()&fs.ModeSymlink != 0 {
			return ErrArtifact
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return ErrArtifact
		}
		f, err := source.Open(name)
		if err != nil {
			return ErrArtifact
		}
		data, readErr := io.ReadAll(io.LimitReader(f, maxArtifactBytes+1))
		closeErr := f.Close()
		if readErr != nil || closeErr != nil {
			return ErrArtifact
		}
		content := sha256.Sum256(data)
		if kept, repeated := contents[content]; repeated {
			data = kept
		} else {
			contents[content] = data
			total += int64(len(data))
		}
		if total > maxArtifactBytes {
			return ErrArtifact
		}
		for _, marker := range []string{"portal_login_attempts", "portal_invitations", "portal_memberships", "portal_proposals", "portal_proposal_visibility", "portal_proposal_reviews", "portal_proposal_acceptances", "portal_invoices", "portal_credit_transfers", "portal_credit_revisions", "PORTAL_TEST_DATABASE_URL", "portal_fixture_owner", "fixture-only"} {
			if bytes.Contains(data, []byte(marker)) {
				return ErrArtifact
			}
		}
		if folder == "" {
			a.files[name] = data
		} else {
			if later[folder] == nil {
				later[folder] = make(map[string][]byte)
			}
			later[folder][served] = data
		}
		// hash.Hash.Write always consumes the input and returns a nil error.
		_, _ = fmt.Fprintf(hash, "%s\x00%d\x00", name, len(data))
		hash.Write(data)
		return nil
	})
	if err != nil || len(a.files["index.html"]) == 0 || len(a.files["da/index.html"]) == 0 {
		return nil, ErrArtifact
	}
	if a.scheduled, err = layOver(a.files, later); err != nil {
		return nil, err
	}
	a.digest = hex.EncodeToString(hash.Sum(nil))
	return a, nil
}

// Digest identifies the snapshotted public paths and bytes, not a deployment.
func (a *Artifact) Digest() string { return a.digest }

// miss emits a non-cacheable denial without reflecting the requested path.
func miss(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, "Not found\n")
	}
}

// unsafePath rejects encoded, ambiguous or uncleaned paths before any routing.
// EscapedPath also catches encodings Go leaves out of RawPath, such as %3F,
// which would otherwise decode into a redirect target's query or fragment.
func unsafePath(r *http.Request) bool {
	p := r.URL.Path
	return r.URL.RawPath != "" || strings.Contains(r.URL.EscapedPath(), "%") || !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\%\x00") || strings.Contains(p, "//") || path.Clean(p) != strings.TrimSuffix(p, "/") && p != "/"
}

// servePrivate delegates the portal unchanged and reports whether it took the request.
func servePrivate(w http.ResponseWriter, r *http.Request, portal http.Handler) bool {
	p := r.URL.Path
	if p != "/portal" && !strings.HasPrefix(p, "/portal/") {
		return false
	}
	if portal == nil {
		miss(w, r)
	} else {
		portal.ServeHTTP(w, r)
	}
	return true
}

// readOnly answers health and method refusals and reports whether it did.
func readOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	if r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, "ok\n")
		}
		return true
	}
	return false
}

// Hosts names the public site's host and the portal's own host.
type Hosts struct{ Public, Portal string }

// requestHost is the request's lowercase host name without port or trailing dot.
func requestHost(r *http.Request) string {
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// redirect sends a GET or HEAD to a fixed origin, keeping only the checked path and query.
func redirect(w http.ResponseWriter, r *http.Request, target string, status int) {
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", target)
	w.WriteHeader(status)
}

// HostHandler serves one runtime under two hosts without showing a page twice.
// The portal lives at the root of its own host: "/", "/sign-in" and so on go to
// the portal, which must be built for that host (its callback is "/callback").
// There, a public page redirects to the public host and an old "/portal…" address
// redirects permanently to the same path without the prefix. On every other host
// (the public host, its www name, a staging name or a health probe's address),
// "/portal…" redirects to the portal host's root-based path and public pages are
// served; www additionally redirects to the public host.
func (a *Artifact) HostHandler(portal http.Handler, hosts Hosts) http.Handler {
	public := a.Handler(nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if unsafePath(r) {
			miss(w, r)
			return
		}
		p := r.URL.Path
		private := p == "/portal" || strings.HasPrefix(p, "/portal/")
		switch requestHost(r) {
		case hosts.Portal:
			switch {
			case p == "/healthz":
				readOnly(w, r)
			case p == trustpilotPath:
				public.ServeHTTP(w, r)
			case private:
				if !readOnly(w, r) {
					redirect(w, r, rootPath(p), http.StatusMovedPermanently)
				}
			case p != "/" && a.serves(p):
				if !readOnly(w, r) {
					redirect(w, r, "https://"+hosts.Public+p, http.StatusFound)
				}
			default:
				servePortal(w, r, portal)
			}
		case "www." + hosts.Public:
			if !readOnly(w, r) {
				redirect(w, r, "https://"+hosts.Public+p, http.StatusMovedPermanently)
			}
		default:
			if !private {
				public.ServeHTTP(w, r)
			} else if !readOnly(w, r) {
				redirect(w, r, "https://"+hosts.Portal+rootPath(p), http.StatusFound)
			}
		}
	})
}

// rootPath is the portal host's address for a "/portal…" path.
func rootPath(p string) string {
	if p == "/portal" {
		return "/"
	}
	return strings.TrimPrefix(p, "/portal")
}

// servePortal hands a request to the portal unchanged, or denies it while the
// portal is not configured.
func servePortal(w http.ResponseWriter, r *http.Request, portal http.Handler) {
	if portal == nil {
		miss(w, r)
		return
	}
	portal.ServeHTTP(w, r)
}

// serves reports whether the public site has a page or file at p, using the same
// lookup as Handler, so the portal host can send public addresses to the public host.
func (a *Artifact) serves(p string) bool {
	name := strings.TrimPrefix(p, "/")
	if name == "" {
		name = "index.html"
	} else if strings.HasSuffix(name, "/") {
		name += "index.html"
	}
	if name == danishNotFoundPath || !publicPath(name) {
		return false
	}
	files := a.current()
	if _, found := files[name]; found {
		return true
	}
	_, folder := files[name+"/index.html"]
	return folder && !strings.HasSuffix(p, "/")
}

// notFound answers a public miss with the built error document for that locale.
// Older public artifacts fall back to the English document.
func notFound(w http.ResponseWriter, r *http.Request, files map[string][]byte) {
	page, found := files["404.html"]
	lang := "en"
	if strings.HasPrefix(r.URL.Path, "/da/") {
		if localized, ok := files[danishNotFoundPath]; ok {
			page, found, lang = localized, true, "da"
		}
	}
	if !found {
		miss(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", lang)
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(page)
	}
}

// acceptsGzip reports whether the request names gzip without refusing it.
func acceptsGzip(r *http.Request) bool {
	for offer := range strings.SplitSeq(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		coding, weight, _ := strings.Cut(offer, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		_, value, weighted := strings.Cut(weight, "=")
		if !weighted {
			return true
		}
		quality, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return err == nil && quality > 0
	}
	return false
}

// writeGzip sends one complete public document compressed.
func writeGzip(w http.ResponseWriter, r *http.Request, data []byte) {
	var body bytes.Buffer
	zip := gzip.NewWriter(&body)
	_, _ = zip.Write(data) // A bytes.Buffer never returns an error.
	_ = zip.Close()
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body.Bytes())
	}
}

// Handler delegates canonical /portal requests unchanged before public lookup.
// It has no directory listings or SPA fallback. A folder requested without its
// trailing slash redirects permanently to the slash form, as GitHub Pages did,
// so each page has one address.
func (a *Artifact) Handler(portal http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		p := r.URL.Path
		if unsafePath(r) {
			miss(w, r)
			return
		}
		if servePrivate(w, r, portal) || readOnly(w, r) {
			return
		}
		if p == trustpilotPath {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Location", "https://www.trustpilot.com/review/devantler.tech")
			w.WriteHeader(http.StatusFound)
			return
		}
		name := strings.TrimPrefix(p, "/")
		if name == "" {
			name = "index.html"
		} else if strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		if !publicPath(name) {
			miss(w, r)
			return
		}
		// One request sees one version of the site, also at the moment it changes.
		files := a.current()
		data, found := files[name]
		if !found && !strings.HasSuffix(p, "/") {
			if _, folder := files[name+"/index.html"]; folder {
				// p passed unsafePath, so it is one absolute path on this host.
				redirect(w, r, p+"/", http.StatusMovedPermanently)
				return
			}
		}
		if !found || name == danishNotFoundPath {
			notFound(w, r, files)
			return
		}
		if len(a.releaseLink) != 0 && strings.HasSuffix(name, ".html") && bytes.Contains(data, []byte(releaseMarker)) {
			data = bytes.Replace(data, []byte(releaseMarker), a.releaseLink, 1)
		}
		contentType := mime.TypeByExtension(path.Ext(name))
		if path.Ext(name) == ".mp4" {
			// The production image has no list of file types, and Go does not know films by itself.
			contentType = "video/mp4"
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		if strings.HasSuffix(name, ".html") {
			// Let proxies count requests without injecting browser analytics into the document.
			w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate, no-transform")
			// no-transform also stops proxies from compressing, so the document is compressed here.
			w.Header().Set("Vary", "Accept-Encoding")
			if acceptsGzip(r) && r.Header.Get("Range") == "" {
				writeGzip(w, r, data)
				return
			}
		} else if strings.HasPrefix(name, "_app/immutable/") {
			// The build puts a content hash in these names, so a name never gets new content.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, path.Base(name), time.Time{}, bytes.NewReader(data))
	})
}
