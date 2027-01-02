package identity

// cspell:words fundet ændring

import (
	"net/http"
	"strings"
)

const (
	// orderRefused answers an attempt that was refused before it saved an order.
	orderRefused      = "order-refused"
	paceChangeRefused = "pace-change-refused"
	// orderUnconfirmed answers an order whose outcome the portal cannot know.
	orderUnconfirmed   = "order-unconfirmed"
	invoiceUnavailable = "invoice-unavailable"
	// formRefused answers any other form that was refused, such as an expired one.
	formRefused = "form-refused"
	// pageRefused answers a signed-in person whose page was not opened, because of
	// missing access or a failed read. The portal does not say which.
	pageRefused = "page-refused"
	pageMissing = "not-found"
)

// submittedOrder returns the request named by a client's order form.
func submittedOrder(r *http.Request) (string, bool) {
	rest, requests := strings.CutPrefix(r.URL.Path, "/portal/requests/")
	id, orders := strings.CutSuffix(rest, "/orders")
	return id, r.Method == http.MethodPost && requests && orders && opaqueRequestID.MatchString(id)
}

// requestPage is the way back to the request that a path belongs to, or to the
// portal's first page.
func requestPage(r *http.Request) string {
	if rest, ok := strings.CutPrefix(r.URL.Path, "/portal/requests/"); ok {
		if id, _, _ := strings.Cut(rest, "/"); opaqueRequestID.MatchString(id) {
			return "/portal/requests/" + id
		}
	}
	return "/portal/"
}

// refusalKind replaces the shared sign-in and outage pages for a submitted form.
// An "error" is always answered before this attempt saves an order. "unavailable"
// is not: the save itself, or the session after it, may be what failed. Neither
// says that no order exists. The same form also retries a saved order and starts
// its payment again.
func refusalKind(r *http.Request, kind string) string {
	if kind != "error" && kind != "unavailable" {
		return kind
	}
	if _, order := submittedOrder(r); order {
		if kind == "error" {
			return orderRefused
		}
		return orderUnconfirmed
	}
	if kind == "error" && r.Method == http.MethodPost && r.URL.Path != "/portal/sign-in/retry" && !inCompanyWorkspace(r.Context()) {
		return formRefused
	}
	return kind
}

// refusalPage adds the heading and the way back of a refusal page.
func (b *browser) refusalPage(d *pageData, r *http.Request, kind string) {
	path, title, danish := requestPage(r), "", ""
	switch kind {
	case orderRefused, orderUnconfirmed:
		title, danish = "Nothing was ordered this time", "Der blev ikke bestilt noget denne gang"
		if kind == orderUnconfirmed {
			title, danish = "Check whether your order was placed", "Kontrollér, om din bestilling blev afgivet"
		}
	case formRefused:
		// The public report is open to people without an invitation.
		if r.URL.Path == issueReportPath || r.URL.Path == hostingNoticePath || r.URL.Path == signUpPath {
			path = r.URL.Path
		}
		title, danish = "Open the page again", "Åbn siden igen"
		d.UnsentTexts = b.unsentTexts(r)
	case pageRefused:
		path = "/portal/"
		title, danish = "The page could not be opened", "Siden kunne ikke åbnes"
	case pageMissing:
		path = "/portal/"
		title, danish = "Page not found", "Siden blev ikke fundet"
	case paceChangeRefused:
		title, danish = "Your Pace change was not saved", "Din ændring af Pace blev ikke gemt"
	case invoiceUnavailable:
		title, danish = "We could not open your invoice", "Vi kunne ikke åbne din faktura"
	default:
		return
	}
	other := "da"
	d.Title, d.Intro = title, ""
	if d.Lang == "da" {
		d.Title, other = danish, "en"
	}
	d.RetryURL = b.visible(path) + "?lang=" + d.Lang
	if kind == pageMissing {
		// Stay on the missing page without copying the unknown address into the HTML.
		d.LanguageURL = "?lang=" + other
		return
	}
	d.LanguageURL = b.visible(path) + "?lang=" + other
}

// customerTextFields are the customer form fields that take time to write.
var customerTextFields = []string{"title", "brief", "current", "keep", "reason", "details", "title-da", "text-da", "title-en", "text-en", "business", "services", "contact", "other"}

// unsentTexts returns what a customer wrote in a refused form. A sign-in lasts 30
// minutes, and a form sent after that would otherwise lose the text. Only the
// portal's own pages get it back, so another site cannot put words on this page.
func (b *browser) unsentTexts(r *http.Request) []string {
	if r.Header.Get("Origin") != b.origin || strings.HasPrefix(r.URL.Path, "/portal/operator/") {
		return nil
	}
	var texts []string
	for _, field := range customerTextFields {
		if text := strings.TrimSpace(r.PostForm.Get(field)); text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

// missingPages shows a person a page where a handler answers with the plain-text
// "404 page not found". The status stays the same, and every missing page looks
// alike, so it does not tell whether an address exists.
type missingPages struct {
	http.ResponseWriter
	b        *browser
	r        *http.Request
	replaced bool
}

// withMissingPages leaves machine clients and files as they are: only a browser
// opening a page or sending a form asks for HTML.
func (b *browser) withMissingPages(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	if len(r.Header.Values("Authorization")) > 0 || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return w
	}
	return &missingPages{ResponseWriter: w, b: b, r: r}
}

func (m *missingPages) WriteHeader(status int) {
	if m.replaced {
		return
	}
	if status != http.StatusNotFound || !strings.HasPrefix(m.Header().Get("Content-Type"), "text/plain") ||
		!m.b.foundation.ready(m.r.Context()) {
		m.ResponseWriter.WriteHeader(status)
		return
	}
	m.replaced = true
	m.Header().Del("Content-Length")
	r, kind := m.r, pageMissing
	if r.Method == http.MethodPost {
		kind = formRefused
		if _, order := submittedOrder(r); order {
			kind = orderRefused
		}
		// The form names the language, and may not have been read or limited yet.
		r.Body = http.MaxBytesReader(m.ResponseWriter, r.Body, 8192)
		_ = r.ParseForm()
	}
	m.b.renderPortalPage(m.ResponseWriter, status, m.b.data(r, kind, "", ""))
}

// Write drops the plain text that the page replaced.
func (m *missingPages) Write(p []byte) (int, error) {
	if m.replaced {
		return len(p), nil
	}
	return m.ResponseWriter.Write(p)
}

func (m *missingPages) Unwrap() http.ResponseWriter { return m.ResponseWriter }
