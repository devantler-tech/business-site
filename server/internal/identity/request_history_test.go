package identity

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCustomerRequestHistoryMakesTheWholeRowALink(t *testing.T) {
	pages, err := renderedMaintenancePages("requests.html")
	if err != nil {
		t.Fatal(err)
	}
	states := maintenanceCases["requests.html"]
	for i, lang := range []string{"en", "da"} {
		page := pages[i*len(states)+slices.Index(states, "populated-list")].markup
		path := "/portal/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ?lang=" + lang
		row := regexp.MustCompile(`(?s)<a class="request-history-row" href="` + regexp.QuoteMeta(path) + `">(.*?)</a>`)
		matches := row.FindAllStringSubmatch(page, -1)
		if len(matches) != 1 || strings.Count(page, `href="`+path+`"`) != 1 {
			t.Fatalf("%s request history must offer one full-row link to the request", lang)
		}
		if !strings.Contains(matches[0][1], "Fictional request") ||
			!strings.Contains(matches[0][1], `class="request-list-status"`) ||
			!strings.Contains(matches[0][1], `<time datetime="2026-10-01T12:00:00Z">2026-10-01</time>`) {
			t.Errorf("%s row leaves the title, status, or date outside the link", lang)
		}
		heading := regexp.MustCompile(`(?s)<div class="request-history-heading">\s*<h1>.*?</h1>\s*<a class="button" href="/portal/requests/new\?lang=` + lang + `">`)
		if !heading.MatchString(page) {
			t.Errorf("%s request history does not place New request beside the heading", lang)
		}
	}
}

func TestCustomerRequestHistoryCanOpenOlderReceipts(t *testing.T) {
	b := acceptanceFixture(t)
	customer := b.client
	triageSignIn(t, b, "history-other-client", "history-other-workspace", "client")
	other := b.client
	b.client = customer

	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	insert := func(id, workspace, title string, submitted time.Time) {
		t.Helper()
		if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests
 (id,client_id,submission_key,product,title,brief,submitted_at) VALUES($1,$2,$3,'website',$4,'Fictional request',$5)`,
			id, workspace, secret(), title, submitted); err != nil {
			t.Fatal("seed fictional request history", err)
		}
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	id := func(i int) string { return strings.Repeat("Z", 24) + string(alphabet[i/32]) + string(alphabet[i%32]) }
	for i := range 52 {
		insert(id(i), "private-client-key", fmt.Sprintf("Fictional project %02d", i), at)
	}
	insert(id(55), "history-other-workspace", "Other workspace request", at)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures
 (request_id,client_id,client_issuer,client_subject,agreed_notice) VALUES($1,'private-client-key',$2,'consent-client','Cancelled in fixture')`,
		id(51), b.svc.broker.issuer); err != nil {
		t.Fatal("seed fictional cancellation", err)
	}

	links := regexp.MustCompile(`href="(/portal/requests/(Z{24}[A-Z2-7]{2})\?lang=(?:en|da))"`)
	seen := map[string]string{}
	var pagePaths []string
	next := "/portal/requests?lang=en"
	for page := 0; next != ""; page++ {
		if page == 4 {
			t.Fatal("the request history forms a pagination loop")
		}
		pagePaths = append(pagePaths, next)
		status, body, headers := b.request(http.MethodGet, next, nil, "")
		if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
			t.Fatalf("private history returned %d or lost private caching", status)
		}
		if strings.Contains(body, "Other workspace request") || strings.Contains(body, id(55)) {
			t.Fatal("another workspace's request appeared in the history")
		}
		if (historyLink(body, "prev") != "") != (page > 0) {
			t.Errorf("page %d offered an incorrect newer link", page)
		}
		for _, match := range links.FindAllStringSubmatch(body, -1) {
			if seen[match[2]] != "" {
				t.Fatal("a request appeared twice while paging")
			}
			seen[match[2]] = match[1]
		}
		next = historyLink(body, "next")
		if page == 0 {
			if next == "" || !strings.Contains(body, "Proposal ready for review") {
				t.Fatal("the first page lost the active offer or older requests link")
			}
			insert(id(54), "private-client-key", "Recently submitted request", time.Now().Add(time.Second))
		}
		if next == "" && !strings.Contains(body, "Cancelled requests") {
			t.Error("the last page did not make cancelled requests reachable")
		}
	}
	if len(seen) != 52 || len(pagePaths) != 3 {
		t.Fatalf("wanted 52 original project links on three pages, got %d on %d", len(seen), len(pagePaths))
	}
	receipt := mustPage(t, b, seen[id(51)])
	if !strings.Contains(receipt, "Fictional project 51") || !strings.Contains(receipt, "cancelled this request") {
		t.Error("the older cancelled receipt could not be opened")
	}

	path, err := url.Parse(pagePaths[1])
	if err != nil {
		t.Fatal(err)
	}
	query := path.Query()
	query.Set("lang", "da")
	path.RawQuery = query.Encode()
	danish := mustPage(t, b, path.String())
	newer := historyLink(danish, "prev")
	query.Set("lang", "en")
	path.RawQuery = query.Encode()
	if !strings.Contains(danish, "Nyere forespørgsler") || !strings.Contains(danish, "Ældre forespørgsler") ||
		!strings.Contains(html.UnescapeString(danish), `href="`+path.String()+`" lang="en"`) || newer == "" {
		t.Fatal("the Danish middle page lost navigation or its position when changing language")
	}
	if page := mustPage(t, b, newer); !strings.Contains(page, "Fictional project 00") {
		t.Error("following the newer link lost the preceding requests")
	}

	b.client = other
	status, body, _ := b.request(http.MethodGet, pagePaths[1], nil, "")
	if (status != http.StatusOK && status != http.StatusSeeOther) || strings.Contains(body, "Fictional project") {
		t.Fatal("replaying a page link revealed requests from another workspace")
	}
}

func TestCustomerRequestHistoryRecoversFromInvalidPageLinks(t *testing.T) {
	b := acceptanceFixture(t)
	stale := encodeTriageCursor(projectRequest{ID: proposalRequestID, Submitted: time.Unix(1, 0).UTC()})
	for _, path := range []string{
		"/portal/requests?lang=da&before=invalid",
		"/portal/requests?lang=da&before=&before=invalid",
		"/portal/requests?lang=da&before=invalid&after=invalid",
		"/portal/requests?lang=da&before=" + stale,
	} {
		status, _, headers := b.request(http.MethodGet, path, nil, "")
		if status != http.StatusSeeOther || headers.Get("Location") != "/portal/requests?lang=da" ||
			headers.Get("Cache-Control") != "no-store" {
			t.Errorf("invalid history link returned %d or did not return to the private first page", status)
		}
	}
}

func historyLink(body, relation string) string {
	pattern := regexp.MustCompile(`href="([^"]+)" rel="` + relation + `"`)
	if match := pattern.FindStringSubmatch(body); match != nil {
		return html.UnescapeString(match[1])
	}
	return ""
}
