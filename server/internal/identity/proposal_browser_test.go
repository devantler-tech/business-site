package identity

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const proposalRequestID = "AAAAAAAAAAAAAAAAAAAAAAAAAA"

func proposalFlags(t *testing.T, b *browserFixture, values ...any) {
	t.Helper()
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals"}, values)
}

func proposalFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	proposalFlags(t, b, true, true, true, true)
	seedTriageRequest(t, b, proposalRequestID, "Fictional proposal request", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	triageSignIn(t, b, "proposal-operator", "operator-workspace", "operator")
	return b
}

func proposalForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	return proposalFormFor(t, b, proposalRequestID)
}

func proposalFormFor(t *testing.T, b *browserFixture, id string) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/operator/requests/"+id, nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	key := regexp.MustCompile(`name="submission_key" value="([^"]+)"`).FindStringSubmatch(body)
	version := regexp.MustCompile(`name="expected_version" value="([^"]+)"`).FindStringSubmatch(body)
	if status != 200 || len(csrf) != 2 || len(key) != 2 || len(version) != 2 {
		t.Fatal("operator detail has no native proposal preparation form")
	}
	form := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "submission_key": {key[1]}, "expected_version": {version[1]}, "scope": {"A fictional first iteration"}, "deliverables": {"A website and accessible contact page"}, "currency": {"DKK"}, "one_time_dkk": {"2995"}, "monthly_dkk": {"99"}, "one_time_terms": {"One agreed iteration"}, "monthly_terms": {"Hosting and routine maintenance"}, "lang": {"en"}}
	addFixtureProcessingSchedule(form)
	return form
}

// Older portal versions allowed saving another private draft after an order.
func insertLegacyOfferDraft(t *testing.T, pool *pgxpool.Pool, version int, scope string) {
	t.Helper()
	fixtureExec(t, pool, `INSERT INTO portal_proposals(
 request_id,client_id,version,expected_version,submission_key,operator_issuer,operator_subject,
 scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,request_revision)
 SELECT request_id,client_id,version+1,version,$3,operator_issuer,operator_subject,
 $4,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,request_revision
 FROM portal_proposals WHERE request_id=$1 AND version=$2`, proposalRequestID, version, secret(), scope)
}

func TestOrderedRequestKeepsItsOffersReadOnly(t *testing.T) {
	b := sharingFixture(t)
	operator := b.client
	path := "/portal/operator/requests/" + proposalRequestID
	approvalCopy := []struct{ lang, note string }{
		{"en", "Not approved for work"},
		{"da", "Ikke godkendt til arbejde"},
	}
	savedDraft := proposalForm(t, b)
	addFixtureProcessingSchedule(savedDraft)
	saveFixtureProposal(t, b, savedDraft)
	savedShare := visibilityForm(t, b, "0", "2", "2", "share")
	saveVisibility(t, b, savedShare)
	pending := []struct {
		path string
		form url.Values
	}{
		{"/proposal-visibility", visibilityForm(t, b, "1", "2", "1", "share")},
		{"/proposal-visibility", visibilityForm(t, b, "1", "2", "2", "withdraw")},
		{"/proposals", proposalForm(t, b)},
	}
	for _, copy := range approvalCopy {
		if !strings.Contains(mustPage(t, b, path+"?lang="+copy.lang), copy.note) {
			t.Errorf("%s request did not explain the work boundary before ordering", copy.lang)
		}
	}
	acceptanceFlags(t, b, true, true, true, true, true, true)
	triageSignIn(t, b, "order-history-client", "private-client-key", "client")
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != 303 {
		t.Fatalf("the customer could not accept the second offer: %d", status)
	}
	billingFlags(t, b, true)
	prepareServiceOrderConfirmation(t, b)
	placeInvoiceOrder(t, b)

	b.client = operator
	for _, action := range pending {
		if status, body, _ := b.request("POST", path+action.path, action.form, b.site.URL); status != 409 ||
			!strings.Contains(body, "<h1>The offer is read-only</h1>") || !strings.Contains(body, "The customer has placed an order") {
			t.Errorf("a new %s action after ordering did not show a read-only offer conflict: %d", action.path, status)
		}
	}
	for _, replay := range []struct {
		path string
		form url.Values
	}{{"/proposals", savedDraft}, {"/proposal-visibility", savedShare}} {
		if status, _, _ := b.request("POST", path+replay.path, replay.form, b.site.URL); status != 303 {
			t.Errorf("an unchanged %s retry after ordering returned %d", replay.path, status)
		}
	}
	var versions, shares int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_proposals WHERE request_id=$1),
 (SELECT count(*) FROM portal_proposal_visibility WHERE request_id=$1)`, proposalRequestID).Scan(&versions, &shares); err != nil || versions != 2 || shares != 1 {
		t.Fatalf("the order's proposal history changed: versions=%d visibility decisions=%d, %v", versions, shares, err)
	}
	insertLegacyOfferDraft(t, b.pool, 2, "A draft saved after order")
	for _, enabled := range []bool{true, false} {
		billingFlags(t, b, enabled)
		for _, copy := range approvalCopy {
			if strings.Contains(mustPage(t, b, path+"?lang="+copy.lang), copy.note) {
				t.Errorf("%s ordered request still showed the pre-order work notice with billing enabled=%t", copy.lang, enabled)
			}
		}
		body := mustPage(t, b, path+"?lang=en")
		if !strings.Contains(body, "A draft saved after order") || !strings.Contains(body, "Offer history is read-only") {
			t.Error("the ordered request did not explain why its offer history is read-only")
		}
		if strings.Contains(body, `id="offer-follow-up"`) {
			t.Errorf("the ordered request still recommends an offer action when billing is enabled=%t", enabled)
		}
		for _, action := range []string{`id="offer-editor-title"`, `/proposal-visibility"`, "Prepare new version", "History is full"} {
			if strings.Contains(body, action) {
				t.Errorf("the ordered request showed an inapplicable offer action: %s", action)
			}
		}
	}
}

// concurrentPortalPosts starts two genuine requests and returns both unordered outcomes.
func concurrentPortalPosts(b *browserFixture, path string, first, second url.Values) (int, int) {
	statuses := make(chan int, 2)
	for _, form := range []url.Values{first, second} {
		go func() { status, _, _ := b.request("POST", path, form, b.site.URL); statuses <- status }()
	}
	return <-statuses, <-statuses
}

func TestProposalImmutableRevisionsAndDurableRetries(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	f.Set("scope", "<script>fictional-private-scope</script>\r\nSecond line")
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	for range 2 {
		status, _, headers := b.request("POST", path, f, b.site.URL)
		if status != 303 || headers.Get("Location") != "/portal/operator/requests/"+proposalRequestID+"?lang=en&review_version=1#review-offer-version" {
			t.Fatalf("save/retry did not open the first version: %d %q", status, headers.Get("Location"))
		}
	}
	second := proposalForm(t, b)
	second.Set("scope", "A separately priced next iteration")
	second.Set("one_time_dkk", "7995")
	second.Set("lang", "da")
	if status, _, h := b.request("POST", path, second, b.site.URL); status != 303 ||
		h.Get("Location") != "/portal/operator/requests/"+proposalRequestID+"?lang=da&review_version=2#review-offer-version" {
		t.Fatalf("revision did not open its Danish version: %d %q", status, h.Get("Location"))
	}
	b.reconnect(context.Background())
	if status, _, h := b.request("POST", path, f, b.site.URL); status != 303 ||
		h.Get("Location") != "/portal/operator/requests/"+proposalRequestID+"?lang=en&review_version=1#review-offer-version" {
		t.Fatal("reconnected old identical retry did not retain original version")
	}
	f.Set("monthly_dkk", "100")
	if status, _, _ := b.request("POST", path, f, b.site.URL); status != 409 {
		t.Fatal("content-changing retry overwrote history")
	}
	status, body, h := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=da&review_version=1", nil, "")
	for _, want := range []string{"&lt;script&gt;fictional-private-scope&lt;/script&gt;", "A separately priced next iteration", "2.995 DKK", "7.995 DKK", "99 DKK", "godkender ikke arbejde", `<h3>Version 2</h3>`} {
		if status != 200 || !strings.Contains(body, want) {
			t.Fatalf("durable Danish proposal history missing %q", want)
		}
	}
	assertOfferReviewHeading(t, body, "Tilbud, version 1")
	if strings.Contains(body, "<script>fictional") || strings.Contains(body, "private-client-key") || h.Get("Cache-Control") != "no-store" {
		t.Fatal("proposal leaked identity, active text or cache authority")
	}
	var count int
	var submitted time.Time
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&count); err != nil || count != 2 {
		t.Fatal("retry created duplicate versions", err)
	}
	if err := b.pool.QueryRow(b.f.ctx, `SELECT submitted_at FROM portal_requests WHERE id=$1`, proposalRequestID).Scan(&submitted); err != nil || !submitted.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatal("proposal changed intake age", err)
	}
}

func assertOfferReviewHeading(t *testing.T, body, title string) {
	t.Helper()
	_, heading, found := strings.Cut(body, `<h3 id="review-offer-version" `)
	_, text, complete := strings.Cut(heading, ">")
	if !found || !complete || !strings.HasPrefix(text, title+"</h3>") {
		t.Fatalf("the review heading does not select %q", title)
	}
}

func TestProposalOneTimeSoftwareDoesNotRequireMonthlyTerms(t *testing.T) {
	b := proposalFixture(t)
	detail := "/portal/operator/requests/" + proposalRequestID
	path := detail + "/proposals"

	monthly := proposalForm(t, b)
	saveFixtureProposal(t, b, monthly)
	draft := proposalForm(t, b)
	draft.Set("monthly_terms", "")
	if status, _, _ := b.request("POST", path, draft, b.site.URL); status != 400 {
		t.Fatalf("positive monthly price without terms returned %d, want 400", status)
	}

	draft.Set("service_kind", "software")
	draft.Set("monthly_dkk", "0")
	dropFixtureProcessingSchedule(draft)
	for range 2 {
		if status, _, _ := b.request("POST", path, draft, b.site.URL); status != 303 {
			t.Fatalf("one-time quote without monthly terms returned %d, want 303", status)
		}
	}
	var terms string
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*), max(monthly_terms) FILTER (WHERE version=2)
 FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&count, &terms); err != nil || count != 2 || terms != "" {
		t.Fatalf("one-time quote was not retained once with empty monthly terms: count=%d, err=%v", count, err)
	}
	if err := b.pool.QueryRow(t.Context(), `SELECT monthly_terms FROM portal_proposals WHERE request_id=$1 AND version=1`, proposalRequestID).Scan(&terms); err != nil || terms != monthly.Get("monthly_terms") {
		t.Fatalf("the existing draft's monthly terms changed: %v", err)
	}
	// The storage constraint independently retains the paid-quote requirement.
	_, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_proposals
 SET monthly_terms='' WHERE request_id=$1 AND version=1`, proposalRequestID)
	var check *pgconn.PgError
	if !errors.As(err, &check) || check.Code != "23514" || check.ConstraintName != "portal_proposals_monthly_terms_check" {
		t.Fatalf("the database did not enforce paid monthly terms: %v", err)
	}
	field := regexp.MustCompile(`<textarea[^>]*name="monthly_terms"[^>]*>`)
	for _, lang := range []string{"en", "da"} {
		body := mustPage(t, b, detail+"?lang="+lang)
		if input := field.FindString(body); input == "" || strings.Contains(input, " required") {
			t.Errorf("%s editor still requires monthly terms for one-time quotes: %q", lang, input)
		}
	}
}

func TestProposalRejectsInvalidAndForgedForms(t *testing.T) {
	b := proposalFixture(t)
	for _, tc := range []struct{ name, field, value string }{
		{"empty scope", "scope", " "}, {"scope bound", "scope", strings.Repeat("x", 1201)},
		{"deliverables bound", "deliverables", strings.Repeat("x", 1201)}, {"terms bound", "monthly_terms", strings.Repeat("x", 601)},
		{"currency", "currency", "EUR"}, {"fraction", "one_time_dkk", "1.99"}, {"negative", "monthly_dkk", "-1"},
		{"overflow", "one_time_dkk", "999999999999999999999"}, {"above price bound", "one_time_dkk", "10000001"}, {"version", "expected_version", "-1"},
		{"owner", "client_id", "different-client"}, {"role", "role", "operator"}, {"accepted", "accepted", "true"},
		{"duplicate", "scope", "duplicate"}, {"control", "scope", "\x00unsafe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := proposalForm(t, b)
			if tc.name == "duplicate" {
				f.Add(tc.field, tc.value)
			} else {
				f.Set(tc.field, tc.value)
			}
			if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", f, b.site.URL); status != 400 {
				t.Fatalf("invalid form admitted: %d", status)
			}
		})
	}
	var count int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_proposals`).Scan(&count); err != nil || count != 0 {
		t.Fatal("invalid proposal persisted", err)
	}
}

// cspell:words månedsprisen
func TestProposalCorrectionKeepsUnsavedEdits(t *testing.T) {
	b := proposalFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	for i, tc := range []struct{ lang, message string }{
		{"en", "Add terms for the monthly price."},
		{"da", "Tilføj vilkår for månedsprisen."},
	} {
		form := proposalForm(t, b)
		form.Set("lang", tc.lang)
		form.Set("scope", "Review <this> scope & retain it")
		form.Set("one_time_dkk", "4200")
		form.Set("monthly_terms", "")
		form.Set("inbox_search", "Fictional proposal")
		status, body, headers := b.request("POST", path, form, b.site.URL)
		if status != 400 || headers.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s invalid draft returned %d", tc.lang, status)
		}
		for _, want := range []string{tc.message, `action="` + path + `"`, `href="#monthly-terms"`, `Review &lt;this&gt; scope &amp; retain it`,
			`value="4200"`, `name="expected_version" value="` + form.Get("expected_version") + `"`,
			`name="submission_key" value="` + form.Get("submission_key") + `"`, `name="inbox_search" value="Fictional proposal"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s correction form is missing %q", tc.lang, want)
			}
		}
		var count int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&count); err != nil || count != i {
			t.Fatalf("invalid draft changed the saved history: count=%d, %v", count, err)
		}
		form.Set("monthly_terms", "Hosting and routine maintenance")
		saveFixtureProposal(t, b, form)
	}
}

func TestProposalCorrectionCannotReplaceANewerDraft(t *testing.T) {
	b := proposalFixture(t)
	stale := proposalForm(t, b)
	stale.Set("monthly_terms", "")
	current := proposalForm(t, b)
	current.Set("scope", "Newer saved scope")
	saveFixtureProposal(t, b, current)

	status, body, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", stale, b.site.URL)
	if status != 409 || strings.Contains(body, `name="submission_key"`) {
		t.Fatalf("stale draft gained a correction form: %d", status)
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposals WHERE request_id=$1 AND scope=$2`, proposalRequestID, current.Get("scope")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("newer saved draft lost: count=%d, %v", count, err)
	}
}

func TestProposalGatesAndCurrentOperatorAuthority(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	saveFixtureProposal(t, b, f)
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	for gate := range 4 {
		for _, closed := range []any{nil, false, "true"} {
			values := []any{true, true, true, true}
			values[gate] = closed
			proposalFlags(t, b, values...)
			status, _, h := b.request("POST", path, f, b.site.URL)
			if status != 404 || h.Get("Cache-Control") != "no-store" {
				t.Fatalf("closed gate=%d status=%d", gate, status)
			}
			_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID, nil, "")
			if strings.Contains(body, `name="submission_key"`) {
				t.Fatal("closed gate left preparation form")
			}
		}
	}
	proposalFlags(t, b, true, true, true, true)
	for _, subject := range []string{"proposal-client-a", "proposal-client-b"} {
		triageSignIn(t, b, subject, subject, "client")
		status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID, nil, "")
		if status != 403 || strings.Contains(body, "Fictional proposal request") || strings.Contains(body, "A fictional first iteration") {
			t.Fatal("client reads proposal workspace")
		}
		// Use that session's genuine CSRF token; a client role must still deny.
		_, shell, _ := b.request("GET", "/portal/", nil, "")
		f.Set("csrf_token", html.UnescapeString(csrfInput.FindStringSubmatch(shell)[1]))
		if status, _, _ = b.request("POST", path, f, b.site.URL); status != 403 {
			t.Fatal("client writes operator proposal")
		}
	}
}

func TestProposalConcurrentVersionsAndRetries(t *testing.T) {
	b := proposalFixture(t)
	first, second := proposalForm(t, b), proposalForm(t, b)
	second.Set("scope", "Concurrent alternative")
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	a, c := concurrentPortalPosts(b, path, first, second)
	if (a != 303 || c != 409) && (a != 409 || c != 303) {
		t.Fatalf("concurrent expected version did not arbitrate: %d/%d", a, c)
	}
	retry := proposalForm(t, b)
	if a, c = concurrentPortalPosts(b, path, retry, retry); a != 303 || c != 303 {
		t.Fatalf("concurrent identical retry: %d/%d", a, c)
	}
	var versions int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&versions); err != nil || versions != 2 {
		t.Fatal("duplicate or overwritten concurrent versions", err)
	}
}

func TestProposalCrossOperatorRetryCollisionIsConflict(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	saveFixtureProposal(t, b, f)
	triageSignIn(t, b, "second-operator", "other-operator-workspace", "operator")
	collision := proposalForm(t, b)
	collision.Set("submission_key", f.Get("submission_key"))
	if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", collision, b.site.URL); status != 409 {
		t.Fatalf("request-scoped key collision became %d, want conflict", status)
	}
}

func saveFixtureProposal(t *testing.T, b *browserFixture, form url.Values) {
	t.Helper()
	if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", form, b.site.URL); status != 303 {
		t.Fatal("fixture proposal save failed")
	}
}

func TestOfferActionsKeepTheInboxPageAndFilters(t *testing.T) {
	b := proposalFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	const inbox = "/portal/operator/requests"
	detail := inbox + "/" + proposalRequestID
	query := url.Values{"lang": {"da"}, "offer": {"needs-offer"}, "q": {"Fictional proposal"}}
	for i := range triagePageSize {
		id := strings.Repeat("B", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, "Fictional proposal earlier request", time.Date(2026, 1, 1, 12, 0, 0, i, time.UTC))
	}
	first := mustPage(t, b, inbox+"?"+query.Encode())
	next := regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(first)
	if len(next) != 2 {
		t.Fatal("the filtered inbox did not offer a second page")
	}
	nextURL, err := url.Parse(html.UnescapeString(next[1]))
	if err != nil || nextURL.Query().Get("cursor") == "" {
		t.Fatalf("the second page did not have a cursor: %q, %v", next[1], err)
	}
	query.Set("cursor", nextURL.Query().Get("cursor"))
	second := mustPage(t, b, nextURL.String())
	row := regexp.MustCompile(`class="operator-inbox-title" href="(` + regexp.QuoteMeta(detail) + `[^"]+)"`).FindStringSubmatch(second)
	if len(row) != 2 {
		t.Fatal("the second page did not show the expected request")
	}
	rowURL, err := url.Parse(html.UnescapeString(row[1]))
	if err != nil || rowURL.Query().Encode() != query.Encode() {
		t.Fatalf("opening a request lost the page or its filters: %q, %v", row[1], err)
	}
	page := mustPage(t, b, rowURL.String())
	translated := rowURL.Query()
	translated.Set("lang", "en")
	if !strings.Contains(html.UnescapeString(page), detail+"?"+translated.Encode()) {
		t.Fatal("switching languages lost the inbox page")
	}
	form := proposalForm(t, b)
	for name, values := range workNativeForm(t, page, "proposals") {
		form[name] = values
	}
	if form.Get("inbox_offer") != query.Get("offer") || form.Get("inbox_search") != query.Get("q") ||
		form.Get("inbox_cursor") != query.Get("cursor") {
		t.Fatal("offer editor did not carry the selected inbox page and filters")
	}
	form.Set("inbox_offer", "unknown")
	if status, _, _ := b.request("POST", detail+"/proposals", form, b.site.URL); status != 400 {
		t.Fatalf("save accepted an invalid return filter: %d", status)
	}
	form.Set("inbox_offer", query.Get("offer"))
	form.Set("inbox_cursor", "invalid")
	if status, _, _ := b.request("POST", detail+"/proposals", form, b.site.URL); status != 400 {
		t.Fatalf("save accepted an invalid return cursor: %d", status)
	}
	form.Set("inbox_cursor", query.Get("cursor"))
	status, _, headers := b.request("POST", detail+"/proposals", form, b.site.URL)
	location := detail + "?" + query.Encode() + "&review_version=1#review-offer-version"
	if status != 303 || headers.Get("Location") != location {
		t.Fatalf("save lost its filtered destination or saved version: %d %q", status, headers.Get("Location"))
	}
	back := regexp.MustCompile(`class="operator-request-back" href="([^"]+)"`).FindStringSubmatch(mustPage(t, b, location))
	if len(back) != 2 {
		t.Fatal("the saved offer did not link back to the inbox")
	}
	target, err := url.Parse(html.UnescapeString(back[1]))
	if err != nil || target.Path != inbox || target.Query().Encode() != query.Encode() {
		t.Fatalf("the saved offer did not preserve the inbox page and filters: %q, %v", back[1], err)
	}
	returned := mustPage(t, b, target.String())
	if !strings.Contains(returned, "Fictional proposal request") || strings.Contains(returned, "Fictional proposal earlier request") {
		t.Fatal("the inbox return link opened a different page of results")
	}
	form.Set("submission_key", secret())
	assertOfferInboxConflict(t, b, detail+"/proposals", form, inbox, query)

	share := workNativeForm(t, mustPage(t, b, location), "proposal-visibility")
	share.Set("expected_event", "5")
	assertOfferInboxConflict(t, b, detail+"/proposal-visibility", share, inbox, query)

	for _, action := range []string{"share", "withdraw"} {
		visibility := workNativeForm(t, mustPage(t, b, location), "proposal-visibility")
		if visibility.Get("action") != action {
			t.Fatalf("expected the %s action after opening the offer", action)
		}
		status, _, headers := b.request("POST", detail+"/proposal-visibility", visibility, b.site.URL)
		location = detail + "?" + query.Encode()
		if status != 303 || headers.Get("Location") != location {
			t.Fatalf("%s lost the filtered destination: %d %q", action, status, headers.Get("Location"))
		}
	}
}

func assertOfferInboxConflict(t *testing.T, b *browserFixture, path string, form url.Values, inbox string, query url.Values) {
	t.Helper()
	status, body, _ := b.request("POST", path, form, b.site.URL)
	if status != http.StatusConflict || !strings.Contains(html.UnescapeString(body), "href=\""+inbox+"?"+query.Encode()+"\"") {
		t.Fatalf("the conflict response lost the inbox page or filters: HTTP %d", status)
	}
}

func TestProposalDetailCanReopenTheLatestPrivateDraft(t *testing.T) {
	b := sharingFixture(t)
	detail := "/portal/operator/requests/" + proposalRequestID
	query := "&offer=waiting&q=Fictional+proposal"
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	shared := mustPage(t, b, detail+"?lang=en"+query)
	if strings.Contains(shared, "Review saved draft") {
		t.Fatal("an already shared offer was presented as a private draft")
	}
	draft := proposalForm(t, b)
	draft.Set("scope", "Private revision of the fictional proposal")
	saveFixtureProposal(t, b, draft)
	page := mustPage(t, b, detail+"?lang=da"+query)
	if !strings.Contains(page, `href="#latest-private-offer">Gennemgå gemt udkast</a>`) {
		t.Fatal("the latest private draft could not be opened from the request header")
	}
	_, article, found := strings.Cut(page, `<article><div id="latest-private-offer" tabindex="-1"><h3>Version 2</h3></div>`)
	draftBody, _, closed := strings.Cut(article, "</article>")
	if !found || !closed || !strings.Contains(draftBody, "Private revision of the fictional proposal") ||
		!strings.Contains(draftBody, "Del version 2 til gennemgang") {
		t.Fatal("the review did not show the private version and its explicit share action")
	}
	assertFixtureVisibilityCount(t.Context(), t, b, 1)
}

func TestProposalMutationRejectsInFlightAuthorityClosure(t *testing.T) {
	for _, change := range []string{"flag", "revocation", "downgrade", "expiry", "storage"} {
		t.Run(change, func(t *testing.T) {
			b := proposalFixture(t)
			p := enroll(t, b.svc, b.f, "blocking-operator", "operator-workspace", "operator")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			migrator := migrationDB(t)
			tx := blockFixtureProposalWrite(ctx, t, migrator)
			d := projectProposal{Key: "BBBBBBBBBBBBBBBBBBBBBBBBBB", Scope: "Blocked draft", Deliverables: "Fictional deliverables", Currency: "DKK", OneTimeMinor: 299500, MonthlyMinor: 9900, OneTimeTerms: "One iteration", MonthlyTerms: "Hosting"}
			if change == "expiry" {
				p.expires = time.Now().Add(time.Second)
			}
			result := make(chan error, 1)
			go func() { result <- b.svc.persistProposal(ctx, p, proposalRequestID, d) }()
			waitForFixtureProposalWrite(ctx, t, migrator, proposalRequestID)
			switch change {
			case "flag":
				proposalFlags(t, b, true, true, true, false)
			case "revocation":
				revokeFixtureAccess(ctx, t, b, "blocking-operator")
			case "downgrade":
				if _, err := b.pool.Exec(ctx, `UPDATE portal_memberships SET role='client' WHERE subject='blocking-operator'`); err != nil {
					t.Fatal(err)
				}
			case "storage":
				if _, err := migrator.Exec(ctx, `REVOKE SELECT ON portal_memberships FROM portal_runtime`); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if _, err := migrator.Exec(context.Background(), `GRANT SELECT ON portal_memberships TO portal_runtime`); err != nil {
						t.Error("fixture membership privilege cleanup failed")
					}
				}()
			case "expiry":
				waitForFixtureExpiry(ctx, t, p.expires)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			want := ErrDenied
			if change == "storage" {
				want = errTriageStorage
			}
			if err := <-result; !errors.Is(err, want) {
				t.Fatalf("in-flight %s admitted: %v", change, err)
			}
			var count int
			if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM portal_proposals`).Scan(&count); err != nil || count != 0 {
				t.Fatal("denied write left history", err)
			}
		})
	}
}

func TestProposalReadStorageFailureIsNotEmptyHistory(t *testing.T) {
	b := proposalFixture(t)
	migrator := migrationDB(t)
	if _, err := migrator.Exec(b.f.ctx, `REVOKE SELECT ON portal_proposals FROM portal_runtime`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := migrator.Exec(b.f.ctx, `GRANT SELECT ON portal_proposals TO portal_runtime`); err != nil {
			t.Error("fixture read privilege cleanup failed")
		}
	}()
	status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID, nil, "")
	if status != 503 || strings.Contains(body, "No saved drafts") || strings.Contains(body, "permission denied") || strings.Contains(body, "portal_proposals") {
		t.Fatal("proposal storage error masked or leaked")
	}
}

func TestProposalHistoryRejectsInFlightClosure(t *testing.T) {
	for _, change := range []string{"flag", "revocation", "expiry"} {
		t.Run(change, func(t *testing.T) {
			b := proposalFixture(t)
			p := enroll(t, b.svc, b.f, "history-operator", "operator-workspace", "operator")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			migrator := migrationDB(t)
			tx, relation := lockFixtureRead(ctx, t, migrator, "portal_proposals")
			if change == "expiry" {
				p.expires = time.Now().Add(time.Second)
			}
			result := make(chan error, 1)
			go func() { _, err := b.svc.readProposals(ctx, p, proposalRequestID); result <- err }()
			waitForTriageRead(ctx, t, migrator, relation)
			switch change {
			case "flag":
				proposalFlags(t, b, true, true, true, false)
			case "revocation":
				revokeFixtureAccess(ctx, t, b, "history-operator")
			case "expiry":
				waitForFixtureExpiry(ctx, t, p.expires)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-result; !errors.Is(err, ErrDenied) {
				t.Fatalf("history released after %s: %v", change, err)
			}
		})
	}
}

func TestProposalWriteStorageFailureAndMissingRequest(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	for _, id := range []string{"not-an-id", "BBBBBBBBBBBBBBBBBBBBBBBBBB"} {
		if status, _, _ := b.request("POST", "/portal/operator/requests/"+id+"/proposals", f, b.site.URL); status != 404 {
			t.Fatalf("missing request status=%d", status)
		}
	}
	migrator := migrationDB(t)
	if _, err := migrator.Exec(b.f.ctx, `REVOKE INSERT ON portal_proposals FROM portal_runtime`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := migrator.Exec(b.f.ctx, `GRANT INSERT ON portal_proposals TO portal_runtime`); err != nil {
			t.Error("fixture write privilege cleanup failed")
		}
	}()
	status, body, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", f, b.site.URL)
	if status != 503 || strings.Contains(body, "permission denied") || strings.Contains(body, "portal_proposals") {
		t.Fatal("failed write masked or leaked")
	}
}

func TestProposalBoundedCompleteHistory(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	for i := range 50 {
		key := strings.Repeat("B", 24) + string(alphabet[i/32]) + string(alphabet[i%32])
		if _, err := b.pool.Exec(b.f.ctx, `INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms) VALUES($1,'private-client-key',$2,$3,$4,$5,'proposal-operator','Fictional saved scope','Fictional saved deliverables','DKK',0,1000000000,'No initial charge','Draft maintenance terms')`, proposalRequestID, i+1, i, key, b.f.issuer); err != nil {
			t.Fatal(err)
		}
	}
	status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID, nil, "")
	if status != 200 || strings.Count(body, "<article>") != 50 || strings.Contains(body, `name="submission_key"`) || !strings.Contains(body, "History is full") || !strings.Contains(body, "10,000,000 DKK") {
		t.Fatal("history truncated or preparation left open")
	}
	f.Set("expected_version", "49")
	if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/proposals", f, b.site.URL); status != 409 {
		t.Fatal("history limit admitted another version")
	}
}

func TestProposalSameRetryKeyRemainsRequestClientScoped(t *testing.T) {
	b := proposalFixture(t)
	f := proposalForm(t, b)
	other := "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	if _, err := b.pool.Exec(b.f.ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,'other-private-client',$1,'app','Fictional other request','Fictional other brief')`, other); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{proposalRequestID, other} {
		if status, _, _ := b.request("POST", "/portal/operator/requests/"+id+"/proposals", f, b.site.URL); status != 303 {
			t.Fatal("retry key leaked across requests")
		}
	}
	var scoped bool
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*)=2 AND bool_and(p.client_id=q.client_id AND p.operator_issuer=$1 AND p.operator_subject='proposal-operator' AND p.currency='DKK' AND p.one_time_minor=299500 AND p.monthly_minor=9900 AND p.prepared_at>=q.submitted_at) FROM portal_proposals p JOIN portal_requests q ON p.request_id=q.id`, b.f.issuer).Scan(&scoped); err != nil || !scoped {
		t.Fatal("server request/client/operator/price/time binding failed", err)
	}
}

func TestProposalMigrationPreservesPriorLedgerAndIntake(t *testing.T) {
	b := proposalFixture(t)
	migrator := migrationDB(t)
	rewindContactVerificationFixture(t, migrator)
	var before, after string
	if err := migrator.QueryRow(b.f.ctx, `SELECT string_agg(version::text||':'||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=5`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(b.f.ctx, `DROP TABLE portal_proposal_visibility; DROP TABLE portal_proposals; ALTER TABLE portal_requests DROP CONSTRAINT portal_request_client; DELETE FROM portal_schema_version WHERE version>=6`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Migrate(b.f.ctx, migrator); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrator.QueryRow(b.f.ctx, `SELECT string_agg(version::text||':'||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=5`).Scan(&after); err != nil || before != after {
		t.Fatal("proposal migration changed prior ledger", err)
	}
	var count int
	if err := migrator.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_requests WHERE id=$1 AND title='Fictional proposal request'`, proposalRequestID).Scan(&count); err != nil || count != 1 {
		t.Fatal("proposal migration changed intake", err)
	}
	var checksum string
	if err := migrator.QueryRow(b.f.ctx, `SELECT checksum FROM portal_schema_version WHERE version=6`).Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(b.f.ctx, `UPDATE portal_schema_version SET checksum='changed' WHERE version=6`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(b.f.ctx, migrator); err == nil {
		t.Fatal("changed proposal schema admitted")
	}
	if _, err := migrator.Exec(b.f.ctx, `UPDATE portal_schema_version SET checksum=$1 WHERE version=6`, checksum); err != nil {
		t.Fatal(err)
	}
}
