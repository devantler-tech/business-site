package identity

// cspell:words sikkert fundet bestillingen leveringsfrist afklare opdateringer måneden færdigt viste startdato ændring

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

var refusalText = map[string]map[string]string{
	orderRefused:     {"en": "Nothing was ordered this time", "da": "Der blev ikke bestilt noget denne gang"},
	orderUnconfirmed: {"en": "It is not certain whether your order was placed", "da": "Det er ikke sikkert, om din bestilling blev afgivet"},
	formRefused:      {"en": "The form could not be processed", "da": "Formularen kunne ikke behandles"},
	pageRefused:      {"en": "The page could not be opened", "da": "Siden kunne ikke åbnes"},
	pageMissing:      {"en": "Page not found", "da": "Siden blev ikke fundet"},
}

// expectRefusal checks that a page names exactly one outcome and a way back.
func expectRefusal(t *testing.T, name, page, kind, lang, back string) {
	t.Helper()
	for other, texts := range refusalText {
		if strings.Contains(page, texts[lang]) != (other == kind) {
			t.Fatalf("%s (%s): wrong outcome for %s: %s", name, lang, other, page)
		}
	}
	if !strings.Contains(page, `<html lang="`+lang+`"`) || !strings.Contains(page, `href="`+back+`?lang=`+lang+`"`) {
		t.Fatalf("%s (%s): no way back to %s in the customer's language", name, lang, back)
	}
	for _, signIn := range []string{"Sign-in could not be completed", "Login kunne ikke gennemføres", "portal is unavailable", "Portalen er ikke tilgængelig"} {
		if strings.Contains(page, signIn) {
			t.Fatalf("%s (%s): shows %q", name, lang, signIn)
		}
	}
}

// orderableFixture signs a client in to a request whose offer can be ordered.
func orderableFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	return acceptedServiceQuoteFixture(t, proposalServiceSoftware), "/portal/requests/" + proposalRequestID
}

func noOrders(t *testing.T, b *browserFixture) {
	t.Helper()
	var orders int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 0 {
		t.Fatalf("a refused order was saved: %d, %v", orders, err)
	}
}

func TestRefusedOrderSaysNothingWasOrdered(t *testing.T) {
	b, path := orderableFixture(t)
	for _, lang := range []string{"en", "da"} {
		valid := func() url.Values {
			return url.Values{"csrf_token": {b.csrf(path)}, "lang": {lang}, "acceptance": {strings.Repeat("Z", 26)}, "collection": {"invoice"}, "terms_accepted": {"yes"}, "early_start": {"yes"}}
		}
		staleToken := valid()
		staleToken.Set("csrf_token", "expired")
		incomplete := valid()
		incomplete.Del("acceptance")
		closedPath := valid()
		closedPath.Set("collection", "unknown")
		for _, tc := range []struct {
			name, origin string
			status       int
			form         url.Values
		}{
			{"expired form", b.site.URL, http.StatusForbidden, staleToken},
			{"incomplete form", b.site.URL, http.StatusBadRequest, incomplete},
			{"offer that is no longer current", b.site.URL, http.StatusConflict, valid()},
			{"unavailable payment", b.site.URL, http.StatusForbidden, closedPath},
			{"other origin", "https://attacker.example.invalid", http.StatusForbidden, valid()},
		} {
			status, page, _ := b.request(http.MethodPost, path+"/orders", tc.form, tc.origin)
			if status != tc.status {
				t.Fatalf("%s: status %d, want %d", tc.name, status, tc.status)
			}
			expectRefusal(t, tc.name, page, orderRefused, lang, path)
		}
	}
	noOrders(t, b)
}

// The browser drops both cookies after 30 minutes, so a page left open longer
// sends its form without them.
func TestOrderPageLeftOpenTooLong(t *testing.T) {
	b, path := orderableFixture(t)
	jar := b.client.Jar
	for _, lang := range []string{"en", "da"} {
		b.client.Jar = jar
		form := url.Values{"csrf_token": {b.csrf(path)}, "lang": {lang}, "acceptance": {strings.Repeat("Z", 26)}, "collection": {"invoice"}}
		b.client.Jar = nil
		status, page, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL)
		if status != http.StatusForbidden {
			t.Fatal("expired page", status)
		}
		expectRefusal(t, "expired page", page, orderRefused, lang, path)
	}
	noOrders(t, b)
	// The server-side session can end while the browser still holds both cookies.
	b.client.Jar = jar
	form := url.Values{"csrf_token": {b.csrf(path)}, "lang": {"da"}, "acceptance": {strings.Repeat("Z", 26)}, "collection": {"invoice"}}
	if _, err := b.pool.Exec(b.f.ctx, `UPDATE portal_sessions SET expiry=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	status, page, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL)
	if status != http.StatusForbidden {
		t.Fatal("ended session", status)
	}
	expectRefusal(t, "ended session", page, orderRefused, "da", path)
	noOrders(t, b)
}

func TestOrderRoutesThatAreClosedOrUnknown(t *testing.T) {
	b, path := orderableFixture(t)
	form := url.Values{"csrf_token": {b.csrf(path)}, "lang": {"da"}, "acceptance": {strings.Repeat("Z", 26)}, "collection": {"invoice"}}
	billingFlags(t, b, false)
	status, page := b.html(t, http.MethodPost, path+"/orders", form, "")
	if status != http.StatusNotFound {
		t.Fatal("closed ordering", status)
	}
	expectRefusal(t, "closed ordering", page, orderRefused, "da", path)
	noOrders(t, b)
}

// An outage page may follow a saved order, so it must not claim either outcome.
func TestOrderOutcomeThatIsNotKnown(t *testing.T) {
	b := &browser{foundation: &Foundation{}}
	path := "/portal/requests/" + proposalRequestID
	for _, lang := range []string{"en", "da"} {
		for _, tc := range []struct {
			name string
			err  error
			kind string
		}{
			{"failed save", errTriageStorage, orderUnconfirmed},
			{"unexpected failure", io.ErrUnexpectedEOF, orderUnconfirmed},
			{"paused ordering", errOrderIntakePaused, orderRefused},
			{"missing confirmation", errOrderConfirmation, orderRefused},
			{"changed offer", errProposalConflict, orderRefused},
		} {
			r := httptest.NewRequest(http.MethodPost, path+"/orders?lang="+lang, nil)
			r.SetPathValue("id", proposalRequestID)
			w := httptest.NewRecorder()
			b.orderResult(w, r, tc.err)
			expectRefusal(t, tc.name, w.Body.String(), tc.kind, lang, path)
		}
	}
}

func TestOrderRefusalExplainsHowToContinue(t *testing.T) {
	cases := []struct {
		err            error
		en, da, anchor string
	}{
		{errTermsNotAccepted, "Accept the agreement terms", "Accepter aftalebetingelserne", "#terms-accepted"},
		{errProjectStartRequired, "Confirm that you want work to begin", "Bekræft, at du ønsker arbejdet", "#early-start"},
		{errDeliveryWindowRequired, "with a delivery window", "med en leveringsfrist", ""},
		{errUpdateTermsRequired, "confirm the update coverage", "afklare vilkårene for opdateringer", ""},
		{errUpdateTermsAck, "Acknowledge the update coverage", "Bekræft vilkårene for opdateringer", "#update-acknowledged"},
	}
	b := &browser{foundation: &Foundation{}}
	path := "/portal/requests/" + proposalRequestID
	for _, tc := range cases {
		for _, lang := range []string{"en", "da"} {
			r := httptest.NewRequest(http.MethodPost, path+"/orders", nil)
			r.SetPathValue("id", proposalRequestID)
			r.PostForm = url.Values{"lang": {lang}}
			w := httptest.NewRecorder()
			b.orderResult(w, r, tc.err)
			page := w.Body.String()
			reason, link := tc.en, "Open request"
			if lang == "da" {
				reason, link = tc.da, "Åbn forespørgsel"
			}
			wantLink := `href="` + path + "?lang=" + lang + tc.anchor + `">` + link + "</a>"
			if w.Code != http.StatusConflict || !strings.Contains(page, "<h1>"+refusalText[orderRefused][lang]+"</h1>") ||
				!strings.Contains(page, reason) || !strings.Contains(page, wantLink) {
				t.Errorf("%s: wrong outcome, reason or request link for %v", lang, tc.err)
			}
		}
	}
}

func TestCheckoutPaceRefusalRestoresTheReview(t *testing.T) {
	b := billingFixture(t)
	for lang, reason := range map[string]string{"en": "Pace starts on the first day of the month after", "da": "Pace begynder den 1. i måneden efter"} {
		path := invoicePacePath + "?lang=" + lang + "&pace=pace-medium&addon=statistics"
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		form := checkoutFormFields(t, status, body, lang)
		form.Set("collection", "invoice")
		form["addon"] = []string{"pace-medium:1:1500", "statistics:1:75"}
		form.Del("pace_early_start")
		status, body, _ = b.request(http.MethodPost, invoicePacePath+"/orders", form, b.site.URL)
		if status != http.StatusConflict || !strings.Contains(body, reason) || !strings.Contains(body, refusalText[orderRefused][lang]) {
			t.Errorf("%s: wrong checkout Pace refusal (%d)", lang, status)
		}
		link := checkoutContactLink(t, body, map[string]string{"en": "Open request", "da": "Åbn forespørgsel"}[lang])
		target, err := url.Parse(link)
		if err != nil || target.Path != invoicePacePath || target.Fragment != "checkout-pace-early-start" || target.Query().Get("lang") != lang {
			t.Errorf("%s: wrong checkout recovery target", lang)
			continue
		}
		review := mustPage(t, b, target.RequestURI())
		for _, field := range []string{`id="checkout-pace-early-start"`, `value="pace-medium:1:1500"`, `value="statistics:1:75"`} {
			if !strings.Contains(review, field) {
				t.Errorf("%s: restored checkout missing %s", lang, field)
			}
		}
	}
	noOrders(t, b)
}

func TestExistingOrderPaceRefusalReturnsToTheMissingConsent(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	for lang, heading := range map[string]string{"en": "Your Pace change was not saved", "da": "Din ændring af Pace blev ikke gemt"} {
		path := invoicePacePath + "?lang=" + lang + "&pace=pace-medium"
		for field, anchor := range map[string]string{"terms_accepted": "pace-terms-accepted", "early_start": "pace-early-start"} {
			review := mustPage(t, b, path)
			_, fragment, _ := strings.Cut(review, `action="`+invoicePacePath+`/pace-change"`)
			form := url.Values{"lang": {lang}, "confirmation": {"yes"}, "terms_accepted": {"yes"}, "early_start": {"yes"}}
			for _, name := range []string{"csrf_token", "order", "pace", "pace_review"} {
				form.Set(name, hostingFormField(t, fragment, name))
			}
			form.Del(field)
			status, body, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", form, b.site.URL)
			if status != http.StatusConflict || !strings.Contains(body, "<h1>"+heading+"</h1>") || strings.Contains(body, refusalText[orderRefused][lang]) {
				t.Errorf("%s %s: wrong Pace change outcome (%d)", lang, field, status)
			}
			reason := map[string]string{"en": "start date shown", "da": "viste startdato"}[lang]
			if field == "terms_accepted" {
				reason = map[string]string{"en": "Accept the agreement terms", "da": "Accepter aftalebetingelserne"}[lang]
			}
			if !strings.Contains(body, reason) {
				t.Errorf("%s: missing guidance for %s", lang, field)
			}
			link := checkoutContactLink(t, body, map[string]string{"en": "Open request", "da": "Åbn forespørgsel"}[lang])
			if link != path+"#"+anchor || !strings.Contains(mustPage(t, b, path), `id="`+anchor+`"`) {
				t.Errorf("%s %s: wrong recovery link", lang, field)
			}
		}
	}
	if count, _, _, _ := paceAgreements(t, b); count != 0 {
		t.Fatal("a refused change created a Pace agreement")
	}
}

func TestPaceStorageFailureDoesNotClaimRefusal(t *testing.T) {
	for lang, refused := range map[string]string{"en": "Your Pace change was not saved", "da": "Din ændring af Pace blev ikke gemt"} {
		b := &browser{foundation: &Foundation{}}
		r := httptest.NewRequest(http.MethodPost, invoicePacePath+"/pace-change?lang="+lang, nil)
		w := httptest.NewRecorder()
		b.paceMutationResult(w, r, "pace-medium", errTriageStorage)
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), refused) || strings.Contains(w.Body.String(), refusalText[orderRefused][lang]) {
			t.Errorf("%s: uncertain Pace outcome treated as a refusal", lang)
		}
	}
}

func TestOfferReviewIsNotAnOrderAttempt(t *testing.T) {
	b := &browser{foundation: &Foundation{}}
	for _, lang := range []string{"en", "da"} {
		for _, err := range []error{errDeliveryWindowRequired, errUpdateTermsRequired, errProcessingScheduleRequired} {
			r := httptest.NewRequest(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-review?lang="+lang, nil)
			r.SetPathValue("id", proposalRequestID)
			w := httptest.NewRecorder()
			b.acceptanceResult(w, r, err)
			if w.Code != http.StatusConflict || strings.Contains(w.Body.String(), refusalText[orderRefused][lang]) {
				t.Errorf("%s: review was treated as an order for %v", lang, err)
			}
		}
	}
}

func TestMissingFormUsesTheSubmittedLanguage(t *testing.T) {
	b, path := orderableFixture(t)
	missing := "/portal/requests/" + strings.Repeat("Z", 26)
	for lang, browserLang := range map[string]string{"en": "da-DK", "da": "en-GB"} {
		for action, form := range map[string]url.Values{
			"cancellation":    {"notice": {strings.Repeat("a", 64)}, "confirm": {"yes"}},
			"feedback":        {"handoff_event": {"1"}, "outcome": {"problem"}, "details": {"Fictional feedback"}},
			"withdrawal":      {"order": {proposalRequestID}},
			"order-end":       {"order": {proposalRequestID}, "confirmation": {"yes"}, "billing_review": {strings.Repeat("a", 64)}},
			"proposal-review": {},
		} {
			form.Set("lang", lang)
			form.Set("csrf_token", b.csrf(path))
			status, page := b.html(t, http.MethodPost, missing+"/"+action, form, browserLang)
			if status != http.StatusNotFound || !strings.Contains(page, `<html lang="`+lang+`"`) ||
				!strings.Contains(page, refusalText[formRefused][lang]) ||
				!strings.Contains(page, `href="`+missing+`?lang=`+lang+`"`) {
				t.Errorf("%s (%s): expected a localized missing-form page, got status %d", action, lang, status)
			}
		}
	}
	noOrders(t, b)
}

func TestOtherExpiredFormsAskToOpenThePageAgain(t *testing.T) {
	b, path := orderableFixture(t)
	for _, lang := range []string{"en", "da"} {
		for target, back := range map[string]string{path + "/cancellation": path, "/portal/contact": "/portal/"} {
			status, page, _ := b.request(http.MethodPost, target, url.Values{"csrf_token": {"expired"}, "lang": {lang}}, b.site.URL)
			if status != http.StatusForbidden {
				t.Fatal(target, status)
			}
			expectRefusal(t, target, page, formRefused, lang, back)
		}
	}
	// The public report needs no invitation, so it leads back to its own page.
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-issue-reports"}, []any{true, true})
	for _, lang := range []string{"en", "da"} {
		status, page, _ := b.request(http.MethodPost, issueReportPath, url.Values{"csrf_token": {"expired"}, "lang": {lang}}, b.site.URL)
		if status != http.StatusForbidden {
			t.Fatal("report", status)
		}
		expectRefusal(t, "report", page, formRefused, lang, issueReportPath)
	}
}

// html sends a request as a browser navigation does.
func (b *browserFixture) html(t *testing.T, method, path string, form url.Values, languages string) (int, string) {
	t.Helper()
	status, body, _ := b.navigate(t, method, path, form, languages)
	return status, body
}

func (b *browserFixture) navigate(t testing.TB, method, path string, form url.Values, languages string) (int, string, http.Header) {
	t.Helper()
	r, err := http.NewRequestWithContext(b.f.ctx, method, b.site.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	r.Header.Set("Accept-Language", languages)
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", b.site.URL)
	}
	res, err := b.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body), res.Header
}

func TestMissingPageHasAWayBack(t *testing.T) {
	b, _ := orderableFixture(t)
	missingRequest := "/portal/requests/" + strings.Repeat("Z", 26)
	for _, tc := range []struct{ path, languages, lang string }{
		{"/portal/no-such-page", "", "en"},
		{"/portal/no-such-page?lang=da", "", "da"},
		{"/portal/no-such-page", "da-DK,da;q=0.9,en;q=0.8", "da"},
		{"/portal/no-such-page?lang=en", "da-DK", "en"},
		{missingRequest + "?lang=da", "", "da"},
	} {
		status, page := b.html(t, http.MethodGet, tc.path, nil, tc.languages)
		if status != http.StatusNotFound || strings.Contains(page, "404 page not found") || strings.Contains(page, "no-such-page") {
			t.Fatal(tc.path, status, page)
		}
		expectRefusal(t, tc.path, page, pageMissing, tc.lang, "/portal/")
	}
	// Machine clients, files and a wrong method keep their plain answers.
	if status, page, _ := b.request(http.MethodGet, "/portal/no-such-page", nil, ""); status != http.StatusNotFound || page != "404 page not found\n" {
		t.Fatal("plain client", status, page)
	}
	if status, page := b.html(t, http.MethodGet, "/portal/logout", nil, ""); status != http.StatusMethodNotAllowed || strings.Contains(page, "<html") {
		t.Fatal("wrong method", status, page)
	}
}

func TestMissingPageAtThePortalRoot(t *testing.T) {
	b := newBrowserFixture(t)
	b.atRoot()
	address := &url.URL{Path: "/no-such-page", RawQuery: "lang=da&ref=example"}
	for _, tc := range []struct{ lang, label, other string }{
		{"da", "English", "en"},
		{"en", "Dansk", "da"},
	} {
		status, page := b.html(t, http.MethodGet, address.RequestURI(), nil, tc.other)
		if status != http.StatusNotFound {
			t.Fatalf("missing page in %s returned %d", tc.lang, status)
		}
		expectRefusal(t, "root", page, pageMissing, tc.lang, "/")
		if strings.Contains(page, `"/portal/`) {
			t.Fatal("a root page links to an internal address")
		}
		// Changing language must not take a signed-out visitor to sign-in.
		next, err := address.Parse(checkoutContactLink(t, page, tc.label))
		if err != nil || next.String() != "/no-such-page?lang="+tc.other {
			t.Fatalf("%s did not keep the visitor on the missing page", tc.label)
		}
		address = next
	}
}

// The order form also retries a saved order, so a refusal must not deny that one.
func TestRefusalAfterASavedOrderLeadsToIt(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "da")
	path := "/portal/requests/" + proposalRequestID
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("order", status)
	}
	changed, expired := maps.Clone(form), maps.Clone(form)
	changed.Set("addon", "another-choice")
	expired.Set("csrf_token", "expired")
	for name, retry := range map[string]url.Values{"changed retry": changed, "expired retry": expired} {
		_, page, _ := b.request(http.MethodPost, path+"/orders", retry, b.site.URL)
		expectRefusal(t, name, page, orderRefused, "da", path)
		if !strings.Contains(page, "Har du allerede bestilt, kan du se bestillingen der") || strings.Contains(page, "blev ikke afgivet") {
			t.Fatalf("%s: denies or hides the saved order: %s", name, page)
		}
	}
	var orders int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 1 {
		t.Fatalf("orders: %d, %v", orders, err)
	}
}

func TestFailedOrderStorageIsNotCertain(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "da")
	withoutPrivilege(t, b, "INSERT", "portal_orders")
	path := "/portal/requests/" + proposalRequestID
	status, page, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL)
	if status != http.StatusServiceUnavailable {
		t.Fatal("failed storage", status)
	}
	expectRefusal(t, "failed storage", page, orderUnconfirmed, "da", path)
}

func TestSignedInCustomerWithoutAccessIsNotToldSignInFailed(t *testing.T) {
	b, _ := orderableFixture(t)
	status, page, _ := b.request(http.MethodGet, "/portal/operator?lang=da", nil, "")
	if status != http.StatusForbidden {
		t.Fatal(status)
	}
	expectRefusal(t, "operator page", page, pageRefused, "da", "/portal/")

	// A failed read must not claim that the customer's request does not exist.
	path := "/portal/requests/" + proposalRequestID
	withoutPrivilege(t, b, "SELECT", "portal_requests")
	status, page, _ = b.request(http.MethodGet, path+"?lang=da", nil, "")
	if status != http.StatusForbidden {
		t.Fatal("failed read", status)
	}
	expectRefusal(t, "failed read", page, pageRefused, "da", "/portal/")
}

func TestRevokedCustomerIsNotToldSignInFailed(t *testing.T) {
	b, _ := orderableFixture(t)
	fixtureExec(t, migrationDB(t), "UPDATE portal_memberships SET revoked=true")
	for _, path := range []string{"/portal/requests", "/portal/contact"} {
		status, page, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
		if status != http.StatusForbidden && status != http.StatusUnauthorized {
			t.Fatal(path, status)
		}
		expectRefusal(t, path, page, pageRefused, "en", "/portal/")
	}
}

// withoutPrivilege makes one kind of storage access fail until the test ends.
func withoutPrivilege(t *testing.T, b *browserFixture, privilege, table string) {
	t.Helper()
	admin := migrationDB(t)
	fixtureExec(t, admin, "REVOKE "+privilege+" ON "+table+" FROM portal_runtime")
	t.Cleanup(func() {
		if _, err := admin.Exec(context.WithoutCancel(b.f.ctx), "GRANT "+privilege+" ON "+table+" TO portal_runtime"); err != nil {
			t.Error(err)
		}
	})
}

// A customer can be signed in before choosing a workspace.
func TestCustomerWithoutAWorkspaceIsNotToldSignInFailed(t *testing.T) {
	b := newBrowserFixture(t)
	b.as(customeridentity.DexSubject("customer-without-workspace", customeridentity.ZitadelConnectorID))
	b.finish(b.start())
	if status, _, _ := b.request(http.MethodGet, "/portal/workspaces?lang=da", nil, ""); status != http.StatusOK {
		t.Fatal("the customer is not signed in", status)
	}
	status, page, _ := b.request(http.MethodGet, "/portal/contact?lang=da", nil, "")
	if status != http.StatusForbidden && status != http.StatusUnauthorized {
		t.Fatal(status)
	}
	expectRefusal(t, "no workspace", page, pageRefused, "da", "/portal/")
}
