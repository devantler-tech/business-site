package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func TestOperatorOfferDetailShowsOnlyRelevantHistory(t *testing.T) {
	for _, locale := range []struct{ lang, history string }{
		{"en", "<h2>Saved versions</h2>"},
		{"da", "<h2>Tidligere versioner</h2>"},
	} {
		t.Run(locale.lang, func(t *testing.T) {
			stages := []struct {
				name   string
				saved  bool
				shared int
			}{
				{name: "new request"},
				{name: "private draft", saved: true},
				{name: "shared offer", saved: true, shared: 1},
			}
			for _, stage := range stages {
				t.Run(stage.name, func(t *testing.T) {
					page := triagePageData{
						pageData:          pageData{Lang: locale.lang},
						Requests:          []projectRequest{{ID: proposalRequestID}},
						Detail:            true,
						ProposalsEnabled:  true,
						SharingEnabled:    true,
						AcceptanceEnabled: true,
						BillingEnabled:    true,
						Visibility:        proposalVisibility{Active: stage.shared},
					}
					if stage.saved {
						page.Proposals = []projectProposal{{Version: 1}}
						page.ExpectedVersion = 1
					}
					var markup strings.Builder
					if err := browserPage.ExecuteTemplate(&markup, "triage.html", page); err != nil {
						t.Fatal(err)
					}
					body := markup.String()
					if !strings.Contains(body, `id="offer-editor-title"`) {
						t.Fatal("offer editor is missing")
					}
					if got := strings.Contains(body, locale.history); got != stage.saved {
						t.Errorf("history heading visible = %v", got)
					}
					if got := strings.Contains(body, `<h3>Version 1</h3>`); got != stage.saved {
						t.Errorf("saved version visible = %v", got)
					}
					if got := strings.Contains(body, `id="acceptance-heading"`); got != (stage.shared != 0) {
						t.Errorf("customer acceptance visible = %v", got)
					}
				})
			}
		})
	}
}

func TestOperatorOfferHistoryKeepsCurrentVersionsExpanded(t *testing.T) {
	for _, locale := range []struct {
		lang, disclosure, latest, shared, previous string
	}{
		{"en", "Show offer", "Latest draft", "Shared with customer", "Previously shared"},
		{"da", "Vis tilbud", "Seneste udkast", "Delt med kunden", "Tidligere delt"},
	} {
		t.Run(locale.lang, func(t *testing.T) {
			for _, reviewVersion := range []int{0, 1} {
				t.Run(fmt.Sprint(reviewVersion), func(t *testing.T) {
					page := triagePageData{
						pageData:         pageData{Lang: locale.lang},
						Requests:         []projectRequest{{ID: proposalRequestID, Revision: 1}},
						Detail:           true,
						ProposalsEnabled: true,
						SharingEnabled:   true,
						ExpectedVersion:  4,
						ReviewVersion:    reviewVersion,
						Visibility:       proposalVisibility{Active: 3, Shared: map[int]*proposalShare{2: {}, 3: {}}},
						Proposals: []projectProposal{
							{Version: 4, RequestRevision: 1, Scope: "Current private scope"},
							{Version: 3, RequestRevision: 1, Scope: "Customer-visible scope"},
							{Version: 2, RequestRevision: 1, Scope: "Earlier shared scope"},
							{Version: 1, RequestRevision: 1, Scope: "Earlier private scope"},
						},
					}
					var markup strings.Builder
					if err := browserPage.ExecuteTemplate(&markup, "triage.html", page); err != nil {
						t.Fatal(err)
					}
					body := markup.String()
					for _, version := range []struct {
						number    int
						status    string
						collapsed bool
						scope     string
					}{
						{4, locale.latest, false, "Current private scope"},
						{3, locale.shared, false, "Customer-visible scope"},
						{2, locale.previous, true, "Earlier shared scope"},
						{1, "", reviewVersion != 1, "Earlier private scope"},
					} {
						heading := fmt.Sprintf("<h3>Version %d</h3>", version.number)
						if version.number == reviewVersion {
							heading = `id="review-offer-version"`
						}
						_, section, found := strings.Cut(body, heading)
						section, _, closed := strings.Cut(section, "</article>")
						if !found || !closed || !strings.Contains(section, version.scope) {
							t.Fatalf("version %d or its scope is missing", version.number)
						}
						if version.status != "" && !strings.Contains(section, version.status) {
							t.Errorf("version %d has no %q label", version.number, version.status)
						}
						disclosure := `<details class="offer-terms">`
						if got := strings.Contains(section, disclosure); got != version.collapsed {
							t.Errorf("version %d collapsed = %v, want %v", version.number, got, version.collapsed)
						}
						if version.collapsed {
							_, content, _ := strings.Cut(section, disclosure)
							inside, _, _ := strings.Cut(content, "</details>")
							if !strings.Contains(inside, "<summary>"+locale.disclosure+"</summary>") ||
								!strings.Contains(inside, version.scope) {
								t.Errorf("version %d cannot reveal details from its localized disclosure", version.number)
							}
						}
						if version.number == 1 && !strings.Contains(section, `name="proposal_version" value="1"`) {
							t.Error("earlier private version lost its existing sharing action")
						}
					}
				})
			}
		})
	}
}

func TestOperatorOrderDescribesPaymentProvider(t *testing.T) {
	for _, example := range []struct {
		lang, name, collection, paymentCopy string
		oneTime, monthly                    int64
	}{
		{"en", "one-time", "card", "Payment: Card or MobilePay through Stripe.", 600000, 0},
		{"da", "one-time", "card", "Betaling: Kort eller MobilePay via Stripe.", 600000, 0},
		{"en", "monthly", "card", "Payment: Card through Stripe.", 0, 30000},
		{"da", "monthly", "card", "Betaling: Kort via Stripe.", 0, 30000},
		{"en", "invoice", "invoice", "The client pays by invoice. The portal creates, books and sends each invoice in Numina and reads the payment from there.", 600000, 30000},
		{"da", "invoice", "invoice", "Kunden betaler via faktura. Portalen opretter, bogfører og sender hver faktura i Numina og læser betalingen derfra.", 600000, 30000},
	} {
		t.Run(example.lang+"/"+example.name, func(t *testing.T) {
			page := triagePageData{
				pageData:          pageData{Lang: example.lang},
				Requests:          []projectRequest{{ID: proposalRequestID}},
				Detail:            true,
				ProposalsEnabled:  true,
				AcceptanceEnabled: true,
				BillingEnabled:    true,
				ExpectedVersion:   50,
				Order:             &projectOrder{Collection: example.collection, OneTimeMinor: example.oneTime, MonthlyMinor: example.monthly},
			}
			var markup strings.Builder
			if err := browserPage.ExecuteTemplate(&markup, "triage.html", page); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(markup.String(), "<p>"+example.paymentCopy+"</p>") {
				t.Fatal("order detail does not identify the expected payment provider")
			}
		})
	}
}

// triageFlags keeps each release boundary independently controllable; changing
// one gate must not silently replace the other two with absent flags.
func triageFlags(t *testing.T, b *browserFixture, identity, requests, triage any) {
	t.Helper()
	flags := map[string]memprovider.InMemoryFlag{}
	for name, value := range map[string]any{"portal-identity": identity, "portal-requests": requests, "portal-triage": triage} {
		if value != nil {
			flags[name] = memprovider.InMemoryFlag{Key: name, State: memprovider.Enabled, DefaultVariant: "value", Variants: map[string]any{"value": value}}
		}
	}
	if err := b.flags.SetProviderAndWait(context.Background(), memprovider.NewInMemoryProvider(flags)); err != nil {
		t.Fatal(err)
	}
}

// SQL fixtures use the existing immutable request table and no new authority.
func seedTriageRequest(t *testing.T, b *browserFixture, id, title string, submitted time.Time) {
	t.Helper()
	_, err := b.pool.Exec(b.f.ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at) VALUES($1,'private-client-key',$1,'app',$2,'<script>hostile-brief</script>\nhttps://example.invalid/inert', $3)`, id, title, submitted)
	if err != nil {
		t.Fatal(err)
	}
}

func TestOperatorInboxDetailDurabilityAndClientDenial(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	id := "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	seedTriageRequest(t, b, id, "Fictional private request", time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC))
	paths := []string{"/portal/operator/requests", "/portal/operator/requests/" + id, "/portal/operator/requests/BBBBBBBBBBBBBBBBBBBBBBBBBB"}
	for _, subject := range []string{"anonymous", "client-a", "client-b"} {
		if subject != "anonymous" {
			triageSignIn(t, b, subject, subject, "client")
		}
		for _, path := range paths {
			status, body, _ := b.request("GET", path+"?role=operator&client_id=private-client-key", nil, "")
			if status != 403 || strings.Contains(body, "Fictional private request") || strings.Contains(body, "hostile-brief") {
				t.Fatalf("%s reads operator data at %s: %d", subject, path, status)
			}
		}
	}
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	b.reconnect(context.Background())
	status, body, headers := b.request("GET", paths[1]+"?lang=da", nil, "")
	if status != 200 || !strings.Contains(body, "Ikke godkendt til arbejde") || !strings.Contains(body, "Fictional private request") || !strings.Contains(body, "2026-01-02T03:04:05.123456Z") || !strings.Contains(body, "&lt;script&gt;hostile-brief&lt;/script&gt;") || strings.Contains(body, "<script>hostile") || strings.Contains(body, "private-client-key") || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("durable escaped Danish detail missing: %d %s", status, body)
	}
	if status, _, _ = b.request("GET", paths[2], nil, ""); status != 404 {
		t.Fatal("operator missing record is not 404")
	}
	if status, _, _ = b.request("GET", "/portal/requests/"+id, nil, ""); status != 403 {
		t.Fatal("operator obtained client receipt authority")
	}
	if err := b.svc.Revoke(b.f.ctx, b.f.issuer, "operator"); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if status, _, _ = b.request("GET", path, nil, ""); status != 403 {
			t.Fatal("revoked operator retains inbox authority")
		}
	}
}

func TestOperatorInboxFlagsAreIndependentAndFailClosed(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	for _, gate := range []string{"identity", "requests", "triage"} {
		for _, value := range []any{nil, false, "true"} {
			identity, requests, triage := any(true), any(true), any(true)
			switch gate {
			case "identity":
				identity = value
			case "requests":
				requests = value
			case "triage":
				triage = value
			}
			triageFlags(t, b, identity, requests, triage)
			for _, path := range []string{"/portal/operator/requests", "/portal/operator/requests/AAAAAAAAAAAAAAAAAAAAAAAAAA"} {
				status, _, h := b.request("GET", path, nil, "")
				if status != 404 || len(h.Values("Set-Cookie")) != 0 {
					t.Fatalf("closed %s=%v exposes route/cookie: %d", gate, value, status)
				}
			}
			_, shell, _ := b.request("GET", "/portal/operator", nil, "")
			if strings.Contains(shell, `href="/portal/operator/requests`) {
				t.Fatal("closed gate leaves inbox link")
			}
		}
	}
}

func TestOperatorInboxShowsWorkspaceAndRecordedOfferStatus(t *testing.T) {
	b := sharingFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('private-client-key','North & Co')`); err != nil {
		t.Fatal(err)
	}
	operator := b.client
	expectStatus := func(lang, want string) {
		t.Helper()
		status, body, headers := b.request(http.MethodGet, "/portal/operator/requests?lang="+lang, nil, "")
		_, after, found := strings.Cut(body, `href="/portal/operator/requests/`+proposalRequestID+"?lang="+lang+`"`)
		row, _, closed := strings.Cut(after, "</li>")
		if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" || !found || !closed {
			t.Fatalf("private %s inbox row unavailable: %d", lang, status)
		}
		if !strings.Contains(row, "North &amp; Co") || !strings.Contains(row, want) ||
			strings.Contains(row, "private-client-key") || strings.Contains(row, "A fictional first iteration") {
			t.Errorf("%s inbox row lacks the workspace or current status %q", lang, want)
		}
	}
	expectStatus("en", "Draft offer")
	expectStatus("da", "Udkast til tilbud")
	acceptanceFlags(t, b, true, true, true, false, true, true)
	expectStatus("en", "Request received")
	acceptanceFlags(t, b, true, true, true, true, true, true)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	expectStatus("en", "Waiting for customer")
	expectStatus("da", "Afventer kunden")
	acceptanceFlags(t, b, true, true, true, true, false, true)
	expectStatus("en", "Request received")
	acceptanceFlags(t, b, true, true, true, true, true, true)

	triageSignIn(t, b, "inbox-customer", "private-client-key", "client")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("offer acceptance returned %d", status)
	}
	if status, body, _ := b.request(http.MethodGet, "/portal/operator/requests", nil, ""); status != http.StatusForbidden || strings.Contains(body, "North &amp; Co") {
		t.Fatalf("customer received operator inbox data: %d", status)
	}
	b.client = operator
	expectStatus("en", "Offer accepted")
	expectStatus("da", "Tilbud accepteret")
	acceptanceFlags(t, b, true, true, true, true, true, false)
	expectStatus("en", "Offer shared")
}

func TestOperatorInboxKeepsPendingCustomerDecisionWhenAnOfferIsDrafted(t *testing.T) {
	b := sharingFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	draft := proposalForm(t, b)
	draft.Set("scope", "A new private offer draft for review")
	saveFixtureProposal(t, b, draft)

	page := mustPage(t, b, "/portal/operator/requests?lang=en")
	_, results, _ := strings.Cut(page, `<ul class="request-list"`)
	if strings.Contains(results, "Draft offer") || !strings.Contains(results, "Waiting for customer") {
		t.Fatal("the inbox hid the pending customer decision")
	}
	for _, filter := range []struct {
		name string
		want bool
	}{{"waiting", true}, {"needs-offer", false}} {
		inbox := mustPage(t, b, "/portal/operator/requests?offer="+filter.name)
		if strings.Contains(inbox, "/portal/operator/requests/"+proposalRequestID) != filter.want {
			t.Errorf("the pending offer did not match the %s filter", filter.name)
		}
	}
}

func TestOperatorInboxStableBoundedPagination(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	tied := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	var ids []string
	for i := range 45 {
		id := strings.Repeat("A", 24) + string(alphabet[i/32]) + string(alphabet[i%32])
		ids = append(ids, id)
		seedTriageRequest(t, b, id, fmt.Sprintf("Fictional request %02d", i), tied)
	}
	// Expected ordering follows PostgreSQL's text collation, not insertion order.
	// Use the fixture IDs sorted independently below, retaining time precision.
	sort.Strings(ids)
	link := regexp.MustCompile(`href="/portal/operator/requests/([A-Z2-7]{26})\?lang=en(?:&amp;cursor=[A-Za-z0-9_-]+)?"`)
	next := regexp.MustCompile(`href="([^"]+)" rel="next"`)
	path, seen, page := "/portal/operator/requests", []string{}, 0
	for {
		status, body, _ := b.request("GET", path, nil, "")
		if status != 200 {
			t.Fatalf("page %d=%d", page, status)
		}
		matches := link.FindAllStringSubmatch(body, -1)
		if len(matches) > 20 || (page < 2 && len(matches) != 20) {
			t.Fatalf("unbounded/wrong page size: %d", len(matches))
		}
		for _, match := range matches {
			seen = append(seen, match[1])
		}
		page++
		if page == 1 {
			seedTriageRequest(t, b, "ZZZZZZZZZZZZZZZZZZZZZZZZZZ", "Newer request", tied.Add(time.Microsecond))
		}
		m := next.FindStringSubmatch(body)
		if len(m) == 0 {
			break
		}
		if page > 3 {
			t.Fatal("pagination never terminates")
		}
		path = html.UnescapeString(m[1])
		_, translated, _ := b.request("GET", path, nil, "")
		if !strings.Contains(translated, "cursor=") || !strings.Contains(translated, "lang=da") {
			t.Fatal("language switch drops page cursor")
		}
	}
	ids = append(ids, "ZZZZZZZZZZZZZZZZZZZZZZZZZZ")
	if len(seen) != 46 || strings.Join(seen, ",") != strings.Join(ids, ",") || page != 3 {
		t.Fatalf("records duplicated/skipped/reordered across ties: %v", seen)
	}
}

func TestOperatorInboxRejectsMalformedCursorWithoutDisclosure(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	for _, query := range []string{"cursor=", "cursor=invalid", "cursor=a&cursor=b", "cursor=" + strings.Repeat("a", 400), "cursor=%ZZ"} {
		status, body, _ := b.request("GET", "/portal/operator/requests?"+query, nil, "")
		if status != 400 || strings.Contains(body, "SELECT") {
			t.Fatalf("bad cursor accepted/leaked: %s %d", query, status)
		}
	}
	for _, raw := range []string{"2|2026-01-02T03:04:05Z|AAAAAAAAAAAAAAAAAAAAAAAAAA", "1|bad-time|AAAAAAAAAAAAAAAAAAAAAAAAAA", "1|2026-01-02T03:04:05.123456789Z|AAAAAAAAAAAAAAAAAAAAAAAAAA", "1|2026-01-02T04:04:05+01:00|AAAAAAAAAAAAAAAAAAAAAAAAAA", "1|2026-01-02T03:04:05Z|../bad-id"} {
		query := base64.RawURLEncoding.EncodeToString([]byte(raw))
		if status, _, _ := b.request("GET", "/portal/operator/requests?cursor="+query, nil, ""); status != 400 {
			t.Fatalf("malformed cursor payload accepted: %q", raw)
		}
	}
}

func TestOperatorInboxSearchesTitlesAndWorkspacesAcrossPages(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	const inbox = "/portal/operator/requests"
	const revised = "ZZZZZZZZZZZZZZZZZZZZZZZZZZ"
	const revisedTitle = "Harbor & Maps"
	tied := time.Date(2026, 3, 5, 9, 0, 0, 0, time.UTC)
	fixtureExec(t, b.pool, `INSERT INTO portal_workspaces(id) VALUES ('private-client-key') ON CONFLICT DO NOTHING`)
	fixtureExec(t, b.pool, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES ('private-client-key','North & Co')`)
	for i := 0; i < triagePageSize+1; i++ {
		id := strings.Repeat("A", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, fmt.Sprintf("Customer request %02d", i), tied)
	}
	seedTriageRequest(t, b, revised, "Original project title", tied.Add(time.Minute))
	fixtureExec(t, b.pool, `INSERT INTO portal_request_revisions
 (request_id,client_id,revision,submission_key,client_incarnation,product,title,brief,request_hosting,request_pace,request_addons)
 VALUES ($1,'private-client-key',1,'DDDDDDDDDDDDDDDDDDDDDDDDDD','10000000-0000-4000-8000-000000000001',
         'app',$2,'Private revised brief','','',ARRAY[]::text[])`, revised, revisedTitle)
	fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES ('YYYYYYYYYYYYYYYYYYYYYYYYYY','other-client','YYYYYYYYYYYYYYYYYYYYYYYYYY','app','Unrelated request','north & co harbor & maps',$1)`, tied.Add(-time.Minute))

	path := func(lang, term string) string {
		return inbox + "?" + url.Values{"lang": {lang}, "q": {term}}.Encode()
	}
	const workspaceTerm = "north & co"
	first := mustPage(t, b, path("en", workspaceTerm))
	next := regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(first)
	if len(next) != 2 || !strings.Contains(first, "Customer request 00") || strings.Contains(first, "Customer request 20") ||
		strings.Contains(first, "Unrelated request") {
		t.Fatal("workspace search did not filter the complete inbox before paging")
	}
	nextURL := html.UnescapeString(next[1])
	if parsed, err := url.Parse(nextURL); err != nil || parsed.Query().Get("q") != workspaceTerm {
		t.Fatal("next page lost the active search")
	}
	second := mustPage(t, b, nextURL)
	if !strings.Contains(second, "Customer request 20") || !strings.Contains(second, html.EscapeString(revisedTitle)) ||
		strings.Contains(second, "Customer request 00") {
		t.Fatal("matching requests were repeated or lost on the next page")
	}
	alternate := regexp.MustCompile(`href="([^"]+)" lang="da">Dansk`).FindStringSubmatch(second)
	if len(alternate) != 2 || !strings.Contains(mustPage(t, b, html.UnescapeString(alternate[1])), "Customer request 20") {
		t.Fatal("language switch lost the matching page")
	}

	for _, lang := range []string{"en", "da"} {
		term := strings.ToLower(revisedTitle)
		results := mustPage(t, b, path(lang, term))
		detailLink := regexp.MustCompile(`href="(` + inbox + `/` + revised + `\?[^"]+)"`).FindStringSubmatch(results)
		if len(detailLink) != 2 || !strings.Contains(results, html.EscapeString(revisedTitle)) ||
			strings.Contains(results, "Customer request 00") || strings.Contains(results, "Private revised brief") {
			t.Fatalf("%s title search did not isolate the revised request", lang)
		}
		detail := html.UnescapeString(detailLink[1])
		if parsed, err := url.Parse(detail); err != nil || parsed.Query().Get("q") != term {
			t.Fatalf("%s request link lost the search", lang)
		}
		backPage := mustPage(t, b, detail)
		back := regexp.MustCompile(`class="operator-request-back" href="([^"]+)"`).FindStringSubmatch(backPage)
		if len(back) != 2 {
			t.Fatalf("%s detail lost its return-to-search link", lang)
		}
		if parsed, err := url.Parse(html.UnescapeString(back[1])); err != nil || parsed.Path != inbox ||
			parsed.Query().Get("lang") != lang || parsed.Query().Get("q") != term {
			t.Fatalf("%s detail back link lost the search", lang)
		}
	}
	for _, term := range []string{"Original project title", "%"} {
		if body := mustPage(t, b, path("en", term)); !strings.Contains(body, "No project requests match this search.") ||
			strings.Contains(body, html.EscapeString(revisedTitle)) {
			t.Fatalf("outdated or wildcard term %q unexpectedly matched", term)
		}
	}
	for _, query := range []string{"q=a&q=b", "q=%00", "q=%FF", "q=" + strings.Repeat("a", 121)} {
		if status, _, _ := b.request("GET", inbox+"?"+query, nil, ""); status != http.StatusBadRequest {
			t.Fatalf("malformed search returned %d", status)
		}
	}
	triageSignIn(t, b, "customer-search-control", "private-client-key", "client")
	if status, body, _ := b.request("GET", path("en", workspaceTerm), nil, ""); status != http.StatusForbidden ||
		strings.Contains(body, "Customer request 00") {
		t.Fatalf("customer could search the operator inbox: %d", status)
	}
}

func TestOperatorInboxFiltersOffersBeforePaging(t *testing.T) {
	b := sharingFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	const inbox = "/portal/operator/requests"
	oldest := strings.Repeat("C", 25) + "A"
	const latest = "ZZZZZZZZZZZZZZZZZZZZZZZZZZ"
	const needle = "Harbor & Maps"
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := range triagePageSize + 1 {
		id := strings.Repeat("C", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, "Closed "+needle, start)
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 VALUES($1,'private-client-key','https://fixture.invalid','fixture-operator')`, id)
		id = strings.Repeat("B", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, "Active "+needle, start.Add(time.Minute))
	}
	seedTriageRequest(t, b, latest, needle, start.Add(2*time.Minute))
	seedTriageRequest(t, b, "YYYYYYYYYYYYYYYYYYYYYYYYYY", "Unrelated project", start.Add(2*time.Minute))
	query := url.Values{"lang": {"en"}, "offer": {"needs-offer"}, "q": {needle}}
	first := mustPage(t, b, inbox+"?"+query.Encode())
	next := regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(first)
	if len(next) != 2 || strings.Count(first, `class="operator-inbox-title"`) != triagePageSize ||
		strings.Contains(first, inbox+"/"+oldest) || strings.Contains(first, inbox+"/"+latest) {
		t.Fatal("offer status and search did not filter the complete inbox before paging")
	}
	nextURL := html.UnescapeString(next[1])
	parsed, err := url.Parse(nextURL)
	if err != nil || parsed.Query().Get("q") != needle || parsed.Query().Get("offer") != "needs-offer" ||
		parsed.Query().Get("cursor") == "" {
		t.Fatal("next page lost its position, search or offer filter")
	}
	query.Set("cursor", parsed.Query().Get("cursor"))
	second := mustPage(t, b, nextURL)
	detailURL := regexp.MustCompile(`href="(` + inbox + `/` + latest + `\?[^"]+)"`).FindStringSubmatch(second)
	if strings.Count(second, `class="operator-inbox-title"`) != 2 || len(detailURL) != 2 ||
		strings.Contains(second, "Unrelated project") {
		t.Fatal("matching requests were repeated or lost on the second page")
	}
	detailPath := html.UnescapeString(detailURL[1])
	parsed, err = url.Parse(detailPath)
	if err != nil || parsed.Query().Encode() != query.Encode() {
		t.Fatal("request link lost the page or its filters")
	}
	alternate := regexp.MustCompile(`href="([^"]+)" lang="da">Dansk`).FindStringSubmatch(second)
	if len(alternate) != 2 || !strings.Contains(mustPage(t, b, html.UnescapeString(alternate[1])), inbox+"/"+latest) {
		t.Fatal("language switch lost the filtered page")
	}
	detail := mustPage(t, b, detailPath)
	back := regexp.MustCompile(`class="operator-request-back" href="([^"]+)"`).FindStringSubmatch(detail)
	if len(back) != 2 {
		t.Fatal("request detail has no link back to the filtered results")
	}
	parsed, err = url.Parse(html.UnescapeString(back[1]))
	if err != nil || parsed.Path != inbox || parsed.Query().Encode() != query.Encode() {
		t.Fatal("request detail did not return to the same filtered page")
	}
	for _, invalid := range []string{"offer=expired", "offer=needs-offer&offer=waiting"} {
		if status, _, _ := b.request(http.MethodGet, inbox+"?"+invalid, nil, ""); status != http.StatusBadRequest {
			t.Fatalf("malformed offer filter returned %d", status)
		}
	}
	triageSignIn(t, b, "offer-filter-customer", "private-client-key", "client")
	if status, body, _ := b.request(http.MethodGet, inbox+"?"+query.Encode(), nil, ""); status != http.StatusForbidden ||
		strings.Contains(body, inbox+"/"+latest) {
		t.Fatalf("customer could filter the operator inbox: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, detailPath, nil, ""); status != http.StatusForbidden {
		t.Fatalf("customer opened a request with an operator inbox cursor: %d", status)
	}
}

func TestOperatorInboxFiltersTrackOfferDecisions(t *testing.T) {
	b := sharingFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	const inbox = "/portal/operator/requests"
	operator := b.client
	expect := func(needsOffer, waiting, missingDeliveryWindow bool) {
		t.Helper()
		for _, filter := range []struct {
			value string
			found bool
		}{{"needs-offer", needsOffer}, {"waiting", waiting}, {"missing-delivery-window", missingDeliveryWindow}} {
			page := mustPage(t, b, inbox+"?offer="+filter.value)
			if strings.Count(page, `<option value="`+filter.value+`"`) != 1 ||
				!strings.Contains(page, `<option value="`+filter.value+`" selected>`) {
				t.Fatalf("the inbox did not preserve the selected offer filter %s", filter.value)
			}
			if strings.Contains(page, inbox+"/"+proposalRequestID) != filter.found {
				t.Fatalf("request did not match its offer state for %s", filter.value)
			}
		}
	}
	expect(true, false, false)
	owner := migrationDB(t)
	closed := func() {
		fixtureExec(t, owner, archiveListedProject, proposalRequestID)
		expect(false, false, false)
		if strings.Contains(mustPage(t, b, overviewPath+"en"), progressOperatorPath) {
			t.Error("overview still asks about a closed sale")
		}
		fixtureExec(t, owner, "DELETE FROM portal_project_archives")
	}
	closed()
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	expect(false, true, true)
	closed()
	acceptanceFlags(t, b, true, true, true, true, true, false)
	expect(false, false, false)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	customer := triageSignIn(t, b, "offer-filter-respondent", "private-client-key", "client")
	for _, decision := range []string{"proposal-decline", "proposal-acceptance"} {
		requestURL := "/portal/requests/" + proposalRequestID + "/" + decision
		b.client = customer
		form := acceptanceForm(t, b)
		if status, _, _ := b.request(http.MethodPost, requestURL, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("%s returned %d", decision, status)
		}
		b.client = operator
		if decision == "proposal-decline" {
			expect(true, false, false)
			draft := proposalForm(t, b)
			draft.Set("scope", "Revised scope for the fictional customer")
			saveFixtureProposal(t, b, draft)
			expect(true, false, false)
			saveVisibility(t, b, visibilityForm(t, b, "1", "2", "2", "share"))
			expect(false, true, true)
		} else {
			expect(false, false, true)
		}
	}
	saveVisibility(t, b, visibilityForm(t, b, "2", "2", "2", "withdraw"))
	expect(true, false, false)
}

// cspell:words leveringsfrist
func TestOperatorInboxFindsOffersMissingDeliveryWindows(t *testing.T) {
	const inbox = "/portal/operator/requests"
	const filter = inbox + "?offer=missing-delivery-window"
	for _, trial := range []struct {
		name   string
		kind   proposalServiceKind
		setup  string
		window string
		want   bool
	}{
		{name: "free software", kind: proposalServiceSoftware, setup: "0"},
		{name: "paid consultation", kind: proposalServiceAppointment, setup: "500"},
		{name: "software with delivery window", kind: proposalServiceSoftware, setup: "6000", window: "21"},
		{name: "paid software without delivery window", kind: proposalServiceSoftware, setup: "6000", want: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			b := proposalFixture(t)
			acceptanceFlags(t, b, true, true, true, true, true, true)
			if trial.kind == proposalServiceAppointment {
				setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-paid-appointments"),
					[]any{true, true, true, true, true, true, true, true})
			}
			if trial.window != "" {
				enableRequiredDeliveryWindows(t, b)
			}
			draft := serviceProposalForm(t, b, trial.kind)
			draft.Set("one_time_dkk", trial.setup)
			draft.Set("monthly_dkk", "0")
			dropFixtureProcessingSchedule(draft)
			if trial.window != "" {
				draft.Set("delivery_days", trial.window)
			}
			saveFixtureProposal(t, b, draft)
			saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))

			for _, locale := range []struct{ lang, label string }{
				{"en", "Missing delivery window"},
				{"da", "Mangler leveringsfrist"},
			} {
				body := mustPage(t, b, filter+"&lang="+locale.lang)
				if !strings.Contains(body, locale.label) ||
					strings.Contains(body, inbox+"/"+proposalRequestID) != trial.want {
					t.Fatalf("%s filter did not show the expected offers", locale.lang)
				}
			}
			saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
			if body := mustPage(t, b, filter); strings.Contains(body, inbox+"/"+proposalRequestID) {
				t.Fatal("withdrawn offer still needs a delivery window")
			}
			triageSignIn(t, b, "delivery-filter-customer", "private-client-key", "client")
			if status, body, _ := b.request(http.MethodGet, filter, nil, ""); status != http.StatusForbidden ||
				strings.Contains(body, inbox+"/"+proposalRequestID) {
				t.Fatalf("customer could open the operator delivery filter: %d", status)
			}
		})
	}
	t.Run("accepted offer leaves the filter after ordering", func(t *testing.T) {
		b := billingFixture(t)
		customer := b.client
		operator := triageSignIn(t, b, "delivery-filter-operator", "operator-workspace", "operator")
		if body := mustPage(t, b, filter); !strings.Contains(body, inbox+"/"+proposalRequestID) {
			t.Fatal("an accepted offer still needed a delivery window and an order")
		}
		b.client = customer
		if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", orderForm(t, b, "en"), b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("fictional order returned %d", status)
		}
		b.client = operator
		if body := mustPage(t, b, filter); strings.Contains(body, inbox+"/"+proposalRequestID) {
			t.Fatal("an existing order appeared in the delivery window filter")
		}
	})
}

func TestOperatorInboxMissingDeliveryCheckAvailability(t *testing.T) {
	const inbox = "/portal/operator/requests"
	const filter = inbox + "?offer=missing-delivery-window"
	const title = "Fictional studio booking"
	b, token := agentViewFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	seedTriageRequest(t, b, proposalRequestID, title, time.Now())
	saveFixtureProposal(t, b, proposalForm(t, b))
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))

	check := func(t *testing.T, match, unavailable bool) {
		t.Helper()
		for _, locale := range []struct{ lang, paused, empty string }{
			{"en", "We can’t check for missing delivery windows right now.", "No project requests match these filters."},
			{"da", "Vi kan ikke vise tilbud uden leveringsfrist lige nu.", "Ingen forespørgsler matcher de valgte filtre."},
		} {
			path := filter + "&lang=" + locale.lang
			page := mustPage(t, b, path)
			status, masked, _ := agentRequest(t, b, agentClient(b), http.MethodGet, path, token)
			if status != http.StatusOK || strings.Contains(masked, title) || strings.Contains(page, title) != match ||
				match && !strings.Contains(masked, agentPlaceholders[agentFreeText]) {
				t.Errorf("%s unexpected offer visibility or viewer redaction (status %d)", locale.lang, status)
			}
			for view, body := range map[string]string{"operator": page, "viewer": masked} {
				if strings.Contains(body, `class="operator-inbox-title"`) != match ||
					strings.Contains(body, locale.paused) != unavailable || strings.Contains(body, locale.empty) != (!match && !unavailable) ||
					!strings.Contains(body, `<option value="missing-delivery-window" selected>`) {
					t.Errorf("%s %s: expected match=%t, unavailable=%t, got empty=%t", locale.lang, view, match, unavailable, strings.Contains(body, locale.empty))
				}
			}
		}
	}
	check(t, true, false)
	for _, trial := range []struct {
		name                string
		sharing, acceptance any
	}{
		{"sharing paused", false, true}, {"acceptance paused", true, false},
		{"sharing missing", nil, true}, {"acceptance mistyped", true, "true"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			acceptanceFlags(t, b, true, true, true, true, trial.sharing, trial.acceptance)
			check(t, false, true)
			if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodGet, filter+"&q=studio", token); status != http.StatusForbidden {
				t.Errorf("viewer search returned %d", status)
			}
			acceptanceFlags(t, b, true, true, true, true, true, true)
			check(t, true, false)
		})
	}
	saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
	check(t, false, false)
}

func inboxWithPaymentMismatch(t *testing.T) *browserFixture {
	t.Helper()
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_wrong", "checkout.session.completed", paidSession(100, "dkk"))
	triageSignIn(t, b, "mismatch-operator", "operator-workspace", "operator")
	return b
}

func pauseInboxRead(t *testing.T, b *browserFixture, path, query string, change func()) string {
	t.Helper()
	pause := installCompletedRead(t, b, query)
	resume := onceRelease(pause.release)
	result, _ := startBrowserRequest(t, b, http.MethodGet, path, nil, "", resume)
	select {
	case <-pause.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the inbox did not reach the selected read")
	}
	change()
	resume()
	select {
	case got := <-result:
		if got.status != http.StatusOK {
			t.Fatalf("expected the inbox, got status %d", got.status)
		}
		return got.body
	case <-time.After(5 * time.Second):
		t.Fatal("the inbox did not respond")
		return ""
	}
}

func TestOperatorInboxKeepsPaymentsWhenDeliveryReviewPauses(t *testing.T) {
	b := inboxWithPaymentMismatch(t)
	const path = "/portal/operator/requests?offer=delivery-review&lang="
	for _, locale := range []struct{ lang, paused string }{
		{"en", "Delivery review is currently unavailable."},
		{"da", "Du kan ikke gennemgå en levering lige nu."},
	} {
		page := mustPage(t, b, path+locale.lang)
		if !strings.Contains(page, locale.paused) || !strings.Contains(page, "cs_test_1") {
			t.Errorf("%s: expected both the delivery review warning and the pending payment", locale.lang)
		}
	}
	paused := pauseInboxRead(t, b, path+"en", paymentAttentionRows, func() { billingFlags(t, b, false) })
	for _, page := range []string{paused, mustPage(t, b, path+"en")} {
		if !strings.Contains(page, "Delivery review is currently unavailable.") ||
			strings.Contains(page, "cs_test_1") || strings.Contains(page, "payment-attention") {
			t.Error("expected only the delivery review warning after billing paused")
		}
	}
}

func TestOperatorInboxSkipsPaymentsWhenDeliveryCheckPauses(t *testing.T) {
	const path = "/portal/operator/requests?offer=missing-delivery-window&lang=en"
	for _, trial := range []struct{ phase, query, gate string }{
		{"offers", operatorInboxNeedsSchedule, "sharing"},
		{"offers", operatorInboxNeedsSchedule, "acceptance"},
		{"payments", paymentAttentionRows, "sharing"},
		{"payments", paymentAttentionRows, "acceptance"},
	} {
		t.Run(trial.phase+"/"+trial.gate, func(t *testing.T) {
			b := inboxWithPaymentMismatch(t)
			owner := migrationDB(t)
			for range triagePageSize + 1 {
				seedSharedOffer(t, owner, "private-client-key", time.Now(), time.Hour)
			}
			page := mustPage(t, b, path)
			if !strings.Contains(page, "cs_test_1") || !strings.Contains(page, `rel="next"`) ||
				strings.Count(page, `class="operator-inbox-title"`) != triagePageSize {
				t.Fatal("expected a pending payment and multiple pages of matching offers")
			}

			paused := pauseInboxRead(t, b, path, trial.query, func() {
				setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing"),
					[]any{true, true, true, true, trial.gate != "sharing", trial.gate != "acceptance", true, true})
			})
			if !strings.Contains(paused, "We can’t check for missing delivery windows right now.") {
				t.Error("missing delivery check did not report the pause")
			}
			if strings.Contains(paused, `class="operator-inbox-title"`) || strings.Contains(paused, `rel="next"`) ||
				strings.Contains(paused, "/portal/operator/requests/") {
				t.Error("unavailable inbox included offers or request links")
			}
			if strings.Contains(paused, "payment-attention") || strings.Contains(paused, "cs_test_1") || strings.Contains(paused, proposalRequestID) {
				t.Error("unavailable inbox included payment details")
			}
			cardFlags(t, b, true)
			if page := mustPage(t, b, path); !strings.Contains(page, "cs_test_1") || !strings.Contains(page, `rel="next"`) {
				t.Error("payments or matching offers did not return after recovery")
			}
		})
	}
}

func TestOperatorInboxInvalidPageOffersNativeRecovery(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request("GET", "/portal/operator/requests?cursor=invalid&lang="+lang, nil, "")
		if status != 400 || !strings.Contains(body, `href="/portal/operator/requests?lang=`+lang+`"`) || strings.Contains(body, `class="button" href="/portal/sign-in`) {
			t.Fatalf("invalid %s page sends a signed-in operator to sign in rather than the inbox: %d", lang, status)
		}
	}
}

func TestOperatorInboxDeniesDowngradeAndExpiredSession(t *testing.T) {
	for _, change := range []string{"downgrade", "expiry", "logout"} {
		t.Run(change, func(t *testing.T) {
			b := newBrowserFixture(t)
			triageFlags(t, b, true, true, true)
			triageSignIn(t, b, "operator", "operator-workspace", "operator")
			if status, _, _ := b.request("GET", "/portal/operator/requests", nil, ""); status != 200 {
				t.Fatal("operator baseline unavailable")
			}
			switch change {
			case "downgrade":
				if _, err := b.pool.Exec(b.f.ctx, `UPDATE portal_memberships SET role='client' WHERE subject='operator'`); err != nil {
					t.Fatal(err)
				}
			case "expiry":
				if _, err := b.pool.Exec(b.f.ctx, `UPDATE portal_sessions SET expiry=now()-interval '1 minute'`); err != nil {
					t.Fatal(err)
				}
			case "logout":
				if status, _, _ := b.request("POST", "/portal/logout", url.Values{"csrf_token": {b.csrf("/portal/operator")}}, b.site.URL); status != http.StatusOK {
					t.Fatal("logout failed")
				}
			}
			for _, path := range []string{"/portal/operator/requests", "/portal/operator/requests/AAAAAAAAAAAAAAAAAAAAAAAAAA"} {
				if status, _, _ := b.request("GET", path, nil, ""); status != 403 {
					t.Fatalf("%s retains inbox: %d", change, status)
				}
			}
		})
	}
}

func TestOperatorInboxStorageFailureIsNotEmptySuccess(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	migrator := migrationDB(t)
	if _, err := migrator.Exec(b.f.ctx, `REVOKE SELECT ON portal_requests FROM portal_runtime`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := migrator.Exec(context.Background(), `GRANT SELECT ON portal_requests TO portal_runtime`); err != nil {
			t.Error(err)
		}
	})
	for _, path := range []string{"/portal/operator/requests", "/portal/operator/requests/AAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		status, body, _ := b.request("GET", path, nil, "")
		if status != 503 || strings.Contains(body, "permission denied") || strings.Contains(body, "portal_requests") || strings.Contains(body, "No project requests yet") {
			t.Fatalf("storage failure masked or leaked: %d %s", status, body)
		}
	}
}

func TestOperatorInboxIndexMigrationPreservesRequests(t *testing.T) {
	b := newBrowserFixture(t)
	seedTriageRequest(t, b, "AAAAAAAAAAAAAAAAAAAAAAAAAA", "Durable request", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	migrator := migrationDB(t)
	rewindContactVerificationFixture(t, migrator)
	var indexed bool
	if err := migrator.QueryRow(b.f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE tablename='portal_requests' AND indexname='portal_requests_triage')`).Scan(&indexed); err != nil || !indexed {
		t.Fatal("global oldest-first inbox has no matching index", err)
	}
	var original string
	if err := migrator.QueryRow(b.f.ctx, `SELECT checksum FROM portal_schema_version WHERE version=5`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(b.f.ctx, `DROP TABLE portal_proposal_visibility; DROP TABLE portal_proposals; ALTER TABLE portal_requests DROP CONSTRAINT portal_request_client; DROP INDEX portal_requests_triage; DELETE FROM portal_schema_version WHERE version>=5`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(b.f.ctx, migrator); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := migrator.QueryRow(b.f.ctx, `SELECT EXISTS(SELECT 1 FROM portal_requests WHERE id='AAAAAAAAAAAAAAAAAAAAAAAAAA' AND title='Durable request') AND EXISTS(SELECT 1 FROM portal_schema_version WHERE version=5 AND checksum=$1)`, original).Scan(&kept); err != nil || !kept {
		t.Fatal("index migration altered immutable data/checksum", err)
	}
}

// A real table lock pauses the data read after initial authorization. This
// catches removing the final guard, unlike changing authority before a request.
func TestOperatorInboxRejectsInFlightAuthorityClosure(t *testing.T) {
	for _, change := range []string{"flag", "sharing", "acceptance", "revocation", "downgrade", "expiry"} {
		t.Run(change, func(t *testing.T) {
			b := newBrowserFixture(t)
			acceptanceFlags(t, b, true, true, true, true, true, true)
			p := enroll(t, b.svc, b.f, "operator", "operator-workspace", "operator")
			seedTriageRequest(t, b, "AAAAAAAAAAAAAAAAAAAAAAAAAA", "Private in-flight request", time.Now())
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			migrator := migrationDB(t)
			tx, relation := lockFixtureRead(ctx, t, migrator, "portal_requests")
			if change == "expiry" {
				p.expires = time.Now().Add(time.Second)
			}
			result := make(chan error, 1)
			go func() {
				_, err := b.svc.readTriage(ctx, p, "", triageCursor{}, triageListQuery{})
				result <- err
			}()
			waitForTriageRead(ctx, t, migrator, relation)
			switch change {
			case "flag":
				triageFlags(t, b, true, true, false)
			case "sharing":
				acceptanceFlags(t, b, true, true, true, true, false, true)
			case "acceptance":
				acceptanceFlags(t, b, true, true, true, true, true, false)
			case "revocation":
				revokeFixtureAccess(ctx, t, b, "operator")
			case "downgrade":
				if _, err := b.pool.Exec(ctx, `UPDATE portal_memberships SET role='client' WHERE subject='operator'`); err != nil {
					t.Fatal(err)
				}
			case "expiry":
				waitForFixtureExpiry(ctx, t, p.expires)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if !errors.Is(err, ErrDenied) {
					t.Fatalf("%s during data read was admitted: %v", change, err)
				}
			case <-ctx.Done():
				t.Fatal("fixture data read exceeded bound")
			}
		})
	}
}

// waitForTriageRead observes the blocked read against its exact relation.
func waitForTriageRead(ctx context.Context, t *testing.T, pool *pgxpool.Pool, relation uint32) {
	t.Helper()
	waitForFixtureDatabaseLock(ctx, t, pool, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE relation=$1 AND mode='AccessShareLock' AND NOT granted)`, relation)
}

func triageSignIn(t *testing.T, b *browserFixture, subject, client, role string) *http.Client {
	t.Helper()
	b.finish(beginTriageSignIn(t, b, subject, client, role))
	return b.client
}

// beginTriageSignIn prepares the invitation and browser proof before callback exchange.
func beginTriageSignIn(t *testing.T, b *browserFixture, subject, client, role string) string {
	t.Helper()
	clientCopy := *b.site.Client()
	var err error
	clientCopy.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	b.client = &clientCopy
	b.mu.Lock()
	b.subject = subject
	b.mu.Unlock()
	return b.startInvited(subject, client, role)
}

// A missing operator route, a client-scoped aggregate query or raw brief HTML
// must fail this actual TLS/session/database flow, not a mocked handler.
func TestOperatorInboxReadsBothClientsWithoutApprovingWork(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	for _, client := range []string{"client-a", "client-b"} {
		triageSignIn(t, b, client, client, "client")
		f := requestForm(t, b)
		f.Set("title", "Fictional "+client+" request")
		f.Set("brief", "<script>hostile-brief</script>\nA fictional need.")
		status, _, _ := b.request("POST", "/portal/requests", f, b.site.URL)
		if status != 303 {
			t.Fatalf("client submission=%d want 303", status)
		}
	}
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	status, body, headers := b.request("GET", "/portal/operator/requests", nil, "")
	if status != 200 {
		t.Fatalf("operator inbox=%d want 200", status)
	}
	for _, text := range []string{"Fictional client-a request", "Fictional client-b request", "Request received", "Unnamed workspace"} {
		if !strings.Contains(body, text) {
			t.Errorf("inbox missing %q", text)
		}
	}
	if headers.Get("Cache-Control") != "no-store" || strings.Contains(body, "operator-workspace") || strings.Contains(body, "hostile-brief") {
		t.Fatal("list caches or exposes internal identity/full brief")
	}
	_, shell, _ := b.request("GET", "/portal/operator", nil, "")
	if !strings.Contains(shell, `href="/portal/operator/requests?lang=en"`) {
		t.Fatal("enabled operator workspace has no inbox link")
	}
}
