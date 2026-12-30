package identity

// cspell:words mandag tirsdag torvet

import (
	"context"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"golang.org/x/net/html"
)

// onInProduction are the switches that are on for customers today.
var onInProduction = []string{"portal-identity", "portal-support", "portal-requests", "portal-triage", "portal-proposals",
	"portal-proposal-sharing", "portal-proposal-acceptance", "portal-request-cancellation"}

func TestOperatorCustomerViewIsTheCustomersPortal(t *testing.T) {
	compareCustomerViews(t, 0)
}

func TestOperatorCustomerViewWithRemainingSwitches(t *testing.T) {
	compareCustomerViews(t, 1)
}

// compareCustomerViews shows every customer page to a customer
// and in the operator's customer view, with the same data, and compares them. The pages
// and the switches come from the code, so a new one is compared without a change here. A
// new action needs a step in the walk, which both must get through.
func compareCustomerViews(t *testing.T, half int) {
	t.Helper()
	withLaunch(t, 50)
	v := newCustomerViews(t)
	v.begin()
	v.launchEnds()
	v.finish()
	v.compareUnderEverySwitch(v.everyKind(), half)
	v.verifyContact()
	for pattern := range v.todo {
		t.Errorf("%s: the walk never got through it in both views", pattern)
	}
}

// customerViews holds a customer's browser and an operator's in the customer view.
type customerViews struct {
	t         *testing.T
	b         *browserFixture
	demo      *pgxpool.Pool
	demoOwner *pgxpool.Pool
	customer  http.CookieJar
	operator  http.CookieJar
	flags     []string
	gets      []string
	posts     []string
	todo      map[string]bool // the customer's actions that were not completed yet
	requests  map[string]string
	asked     *askedProvider
	routes    *http.ServeMux
	page      [2]string // the last page of each, as it was served
	target    [2]string // where that page led each
	shared    map[string]bool
	seen      [2]map[string]string
}

func newCustomerViews(t *testing.T) *customerViews {
	t.Helper()
	b := newBrowserFixture(t)
	demo, demoOwner := unifiedPreviewFixture(t, b.pool)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	cardBillingFixture(t, b)
	linkFixtureBillingContact(t, b, "fixture-customer")
	if err := b.svc.LinkProjectCode(outsideProjectCode{}); err != nil {
		t.Fatal(err)
	}
	// Startup gives both views the same public origin before the preview is linked.
	b.linkPublicSite()
	begin, policy := appointmentHoldFixture(t)
	policy.calendarBinding = strings.Repeat("a", 64)
	var realCalendarReads atomic.Int32
	available := policy.provider
	policy.provider = appointmentBusyFunc(func(ctx context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
		realCalendarReads.Add(1)
		return available.Busy(ctx, coverage)
	})
	b.svc.introBooking = &policy
	if err := b.svc.LinkClientPreview(demo, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	demoPolicy := b.svc.clientPreview.introBooking
	if demoPolicy == nil || demoPolicy.calendarBinding == policy.calendarBinding || b.svc.clientPreview.introCalendar != nil {
		t.Fatal("customer preview needs its own calendar binding and fictional availability")
	}
	sample, err := demoPolicy.provider.Busy(t.Context(), booking.Interval{Start: begin, End: begin.Add(introductionDuration)})
	if err != nil || !sample.Complete || realCalendarReads.Load() != 0 {
		t.Fatal("customer preview did not use independent availability")
	}
	// Serving attaches the confirmation worker after linking the preview.
	confirmationFixture(t, b)
	b.atRoot()
	v := &customerViews{t: t, b: b, demo: demo, demoOwner: demoOwner, flags: codeFlags(t), todo: map[string]bool{}, requests: map[string]string{},
		shared: map[string]bool{proposalRequestID: true}, seen: [2]map[string]string{{}, {}}}
	v.set(v.flags)
	table, err := (&browser{foundation: b.svc}).routes()
	if err != nil {
		t.Fatal(err)
	}
	v.routes = table.ServeMux
	for pattern, audience := range table.audiences {
		if !audience.availableInCustomerView() {
			continue
		}
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.TrimSuffix(rootPath(path), "{$}")
		if method == http.MethodGet {
			v.gets = append(v.gets, path)
		} else {
			v.posts = append(v.posts, path)
			v.todo[path] = true
		}
	}
	slices.Sort(v.gets)
	slices.Sort(v.posts)
	signIn := func(subject string) http.CookieJar {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		b.client.Jar = jar
		b.as(subject)
		callback := b.startAt("/sign-in?lang=en")
		if status, _, _ := b.request(http.MethodGet, callback, nil, ""); status != http.StatusSeeOther {
			t.Fatalf("sign-in failed: %d", status)
		}
		return jar
	}
	b.invite(customerSubject, "fixture-customer", "client")
	v.customer = signIn(customerSubject)
	v.operator = signIn(sharedOperator)
	start := url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, "/preview", start, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not open the customer view: %d", status)
	}
	// The customer gets what the view's own fictional customer was given.
	if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error {
		return seedPreviewFixtures(t.Context(), tx, "fixture-customer", false, false)
	}); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range previewFixtures {
		var id string
		if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_requests WHERE product=$1`, fixture.product).Scan(&id); err != nil {
			t.Fatal(err)
		}
		v.requests[fixture.product] = id
		v.shared[id] = true
	}
	for workspace, pool := range map[string]*pgxpool.Pool{"fixture-customer": b.pool, previewWorkspace: demo} {
		seedAppointmentWorkspaces(t, pool, workspace)
		bookingPolicy := &policy
		if pool == demo {
			bookingPolicy = demoPolicy
		}
		addHistoryIntroduction(t, &browserFixture{pool: pool}, *bookingPolicy, workspace, begin, false)
	}
	v.reconcileFixtureCalendar()
	return v
}

// Compare the two views after each booking reaches the same provider state.
// The customer fixture uses the real worker with a local stand-in for CalDAV.
func (v *customerViews) reconcileFixtureCalendar() {
	v.t.Helper()
	if v.b.svc.introCalendar == nil {
		v.b.svc.introCalendar = newInMemoryIntroductionCalendar()
	}
	if _, err := v.b.svc.syncIntroductionCalendar(v.t.Context(), ""); err != nil {
		v.t.Fatal("customer calendar did not reach provider confirmation", err)
	}
}

// codeFlags are the switches the code asks about.
func codeFlags(t *testing.T) []string {
	t.Helper()
	asked := regexp.MustCompile(`BooleanValue\(ctx, "(portal-[a-z-]+)"`)
	var flags []string
	for name, source := range packageSources(t) {
		found := asked.FindAllStringSubmatch(source, -1)
		if len(found) != strings.Count(source, "BooleanValue(") {
			t.Fatalf("%s asks about a switch in a way this test can't read", name)
		}
		for _, match := range found {
			flags = append(flags, match[1])
		}
	}
	slices.Sort(flags)
	return slices.Compact(flags)
}

// packageSources are the package's own files without its tests.
func packageSources(t *testing.T) map[string]string {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil || len(names) == 0 {
		t.Fatal("no sources", err)
	}
	sources := map[string]string{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(data)
	}
	return sources
}

// set switches these on, except for the ones that are switched off. A switch that is
// neither isn't there at all. From here on it notes which ones are asked about.
func (v *customerViews) set(on []string, off ...string) {
	v.t.Helper()
	flags := map[string]memprovider.InMemoryFlag{}
	for _, name := range on {
		flags[name] = memprovider.InMemoryFlag{Key: name, State: memprovider.Enabled, DefaultVariant: "set",
			Variants: map[string]any{"set": !slices.Contains(off, name)}}
	}
	v.asked = &askedProvider{FeatureProvider: memprovider.NewInMemoryProvider(flags), names: map[string]bool{}}
	if err := v.b.flags.SetProviderAndWait(v.t.Context(), v.asked); err != nil {
		v.t.Fatal(err)
	}
}

// askedProvider remembers the switches that the code asked about.
type askedProvider struct {
	openfeature.FeatureProvider
	mu    sync.Mutex
	names map[string]bool
}

func (p *askedProvider) BooleanEvaluation(ctx context.Context, flag string, fallback bool, evaluation openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	p.mu.Lock()
	p.names[flag] = true
	p.mu.Unlock()
	return p.FeatureProvider.BooleanEvaluation(ctx, flag, fallback, evaluation)
}

// take assigns evaluations from both browsers to the request just compared.
func (p *askedProvider) take() map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked := p.names
	p.names = map[string]bool{}
	return asked
}

var (
	viewFrame     = regexp.MustCompile(`(?s)\n<div class="preview-mode">.*?</div>\n`)
	viewToken     = regexp.MustCompile(`(name="csrf_token" value=")[^"]+`)
	viewOutside   = regexp.MustCompile(`(class="checkout-link" href=")[^"]+`)
	viewID        = regexp.MustCompile(`[A-Z2-7]{26}`)
	viewHash      = regexp.MustCompile(`[0-9a-f]{64}`)
	viewTime      = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2}(\.\d+)?Z| \d{2}:\d{2})`)
	viewTimestamp = regexp.MustCompile("^" + viewTime.String())
)

// replaceViewRuns matches non-overlapping runs of exactly width ASCII bytes,
// just like [A-Z2-7]{26} and [0-9a-f]{64}. An invalid byte rules out every
// candidate that includes it, so most markup can be passed over in one step.
func replaceViewRuns(text string, width int, valid func(byte) bool, replace func(string) string) string {
	var result strings.Builder
	copied := 0
	for end := width; end <= len(text); {
		start := end - width
		i := end - 1
		for i >= start && valid(text[i]) {
			i--
		}
		if i >= start {
			end = i + 1 + width
			continue
		}
		result.WriteString(text[copied:start])
		result.WriteString(replace(text[start:end]))
		copied = end
		end += width
	}
	if copied == 0 {
		return text
	}
	result.WriteString(text[copied:])
	return result.String()
}

func viewIDByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= '2' && b <= '7'
}

func viewHashByte(b byte) bool {
	return b >= 'a' && b <= 'f' || b >= '0' && b <= '9'
}

// Every timestamp matched by viewTime has its first colon at byte 13.
// Still check the original expression at every possible starting point.
func replaceViewTimes(text string) string {
	var result strings.Builder
	copied := 0
	for scan := 13; scan < len(text); {
		at := strings.IndexByte(text[scan:], ':')
		if at < 0 {
			break
		}
		start := scan + at - 13
		scan += at + 1
		if text[start+4] != '-' || text[start+7] != '-' {
			continue
		}
		match := viewTimestamp.FindString(text[start:])
		if match == "" {
			continue
		}
		result.WriteString(text[copied:start])
		result.WriteString("TIME")
		copied = start + len(match)
		scan = copied + 13
	}
	if copied == 0 {
		return text
	}
	result.WriteString(text[copied:])
	return result.String()
}

// same drops what differs between any two customers: tokens, the moment something was
// recorded and the workspace's name. The frame around the view goes too. An identifier
// that one of the two was given becomes the number it was first seen as, so it must come
// back in the same places. One that both have stays as it is.
func (v *customerViews) same(viewer int, page string) string {
	page = viewFrame.ReplaceAllString(page, "")
	page = viewToken.ReplaceAllString(page, "${1}TOKEN")
	page = viewOutside.ReplaceAllString(page, "${1}OUTSIDE")
	page = replaceViewRuns(page, 26, viewIDByte, func(id string) string {
		if v.shared[id] {
			return id
		}
		if v.seen[viewer][id] == "" {
			v.seen[viewer][id] = fmt.Sprintf("ID%d", len(v.seen[viewer])+1)
		}
		return v.seen[viewer][id]
	})
	page = replaceViewRuns(page, 64, viewHashByte, func(string) string { return "HASH" })
	page = replaceViewTimes(page)
	for _, name := range []string{"fixture-customer", previewWorkspace, "Demo workspace", "Arbejdsområde til test"} {
		page = strings.ReplaceAll(page, name, "WORKSPACE")
	}
	return page
}

// both sends the request a customer makes as each of the two, with the form that the
// given function reads from the page it was last served.
func (v *customerViews) both(method, path string, form func(page string) url.Values) int {
	v.t.Helper()
	return v.each(method, [2]string{path, path}, form)
}

// each lets them go where each of them was led.
func (v *customerViews) each(method string, paths [2]string, form func(page string) url.Values) int {
	v.t.Helper()
	path := paths[0]
	var status [2]int
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		var fields url.Values
		if form != nil {
			fields = form(v.page[i])
		}
		var header http.Header
		status[i], v.page[i], header = v.b.request(method, paths[i], fields, v.b.site.URL)
		v.target[i] = header.Get("Location")
		if framed := strings.Contains(v.page[i], `class="preview-mode"`); framed != (i == 1) && strings.Contains(v.page[i], "<header>") {
			v.t.Errorf("%s %s: the frame that tells the two apart is shown=%t", method, path, framed)
		}
	}
	if status[0] != status[1] || v.same(0, v.target[0]) != v.same(1, v.target[1]) {
		v.t.Errorf("%s %s answers a customer %d %s, and the customer view %d %s", method, path, status[0], v.target[0], status[1], v.target[1])
		return 0
	}
	if want, got := v.same(0, v.page[0]), v.same(1, v.page[1]); want != got {
		i := 0
		for i < min(len(want), len(got)) && want[i] == got[i] {
			i++
		}
		from := max(0, i-120)
		v.t.Errorf("%s %s shows a customer\n…%s\nand in the customer view\n…%s", method, path, want[from:min(len(want), i+200)], got[from:min(len(got), i+200)])
		return 0
	}
	return status[0]
}

func (v *customerViews) open(path string) {
	v.t.Helper()
	if status := v.both(http.MethodGet, path, nil); status != http.StatusOK {
		v.t.Fatalf("GET %s: %d", path, status)
	}
}

// submit sends the form that the last page has for pattern, and follows to the page it
// leads to.
func (v *customerViews) submit(pattern, id string, change func(url.Values)) {
	v.t.Helper()
	path := strings.ReplaceAll(pattern, "{id}", id)
	if !slices.Contains(v.posts, pattern) {
		v.t.Fatalf("%s is not a customer's action", pattern)
	}
	status := v.both(http.MethodPost, path, func(page string) url.Values {
		form := workNativeForm(v.t, page, strings.TrimPrefix(path, "/")+`(?:\?[^"]*)?`)
		if change != nil {
			change(form)
		}
		return form
	})
	if status != http.StatusOK && status != http.StatusSeeOther {
		v.t.Fatalf("%s: %d", path, status)
	}
	delete(v.todo, pattern)
	if status == http.StatusSeeOther {
		if path == "/appointments/new" {
			v.reconcileFixtureCalendar()
		}
		if status := v.each(http.MethodGet, v.target, nil); status != http.StatusOK {
			v.t.Fatalf("%s leads to %s: %d", path, v.target[0], status)
		}
	}
}

func (v *customerViews) returnToCurrentWorkspace() {
	v.t.Helper()
	const picker = "/workspaces?lang=en"
	const home = "/?lang=en"
	v.open(picker)
	for _, page := range v.page {
		if !strings.Contains(page, `href="`+home+`">Return to workspace`) {
			v.t.Fatal("the current workspace has no direct return link")
		}
	}
	v.open(home)

	// Each fixture exposes a single current workspace. Submit the legacy form
	// directly so the switch endpoint remains covered as well as the new link.
	v.open(picker)
	const action = "/workspaces/open"
	if !slices.Contains(v.posts, action) {
		v.t.Fatal("workspace switching is missing from the customer routes")
	}
	choices := []string{"fixture-customer", previewWorkspace}
	if status := v.both(http.MethodPost, action, func(page string) url.Values {
		logout := workNativeForm(v.t, page, `logout(?:\?[^"]*)?`)
		choice := choices[0]
		choices = choices[1:]
		return url.Values{"workspace": {choice}, "csrf_token": {logout.Get("csrf_token")}}
	}); status != http.StatusSeeOther {
		v.t.Fatalf("the workspace switch returned %d", status)
	}
	delete(v.todo, action)
	if status := v.each(http.MethodGet, v.target, nil); status != http.StatusOK {
		v.t.Fatalf("the workspace switch did not return to the selected workspace: %d", status)
	}
}

// setFictionalContact fills in what a customer needs to save before ordering.
func setFictionalContact(form url.Values) {
	for field, value := range map[string]string{"name": "Fictional Client", "email": "client@example.invalid", "country": "DK", "street": "Fixture 1", "zip": "8000", "city": "Aarhus"} {
		form.Set(field, value)
	}
}

// begin and finish do everything a customer can do, as a customer and in the view.
func (v *customerViews) begin() {
	v.t.Helper()
	website, app, service := v.requests["website"], v.requests["app"], v.requests["service"]
	v.open("/?lang=en")
	v.returnToCurrentWorkspace()
	v.open("/contact?lang=en")
	v.submit("/contact", "", func(form url.Values) {
		setFictionalContact(form)
		form.Set("company", "")
	})
	v.open("/contact?lang=da")
	v.optOutOfReviewEmails()
	v.open("/requests/new?lang=en")
	v.submit("/requests", "", func(form url.Values) {
		form.Set("product", "website")
		form.Set("title", "Another request")
		form.Set("brief", "What a customer writes.")
		form.Set("request_hosting", "include")
		form.Set("request_pace", "pace-slow")
		form.Set("request_addon", "contact-form")
	})
	v.open("/requests?lang=da")

	for _, id := range []string{website, app} {
		v.open("/requests/" + id + "?lang=en")
		v.accept(id)
	}
	v.open("/requests/" + service + "?lang=en")
	v.submit("/requests/{id}/proposal-review", service, nil)
	v.submit("/requests/{id}/proposal-decline", service, nil)
	v.open("/requests/" + service + "/edit?lang=en")
	const revisedTitle = "Updated service request"
	v.submit("/requests/{id}/edit", service, func(form url.Values) {
		form.Set("product", "service")
		form.Set("title", revisedTitle)
		form.Set("brief", "The customer clarified the original request.")
		form.Del("request_addon")
	})
	v.open("/requests/" + service + "?lang=da")
	for _, page := range v.page {
		if !strings.Contains(page, revisedTitle) || !strings.Contains(page, "Forespørgsel ændret") {
			v.t.Fatal("the customer request did not reflect the saved revision")
		}
	}
}

func (v *customerViews) optOutOfReviewEmails() {
	v.t.Helper()
	const path = "/email-preferences"
	if !strings.Contains(v.page[0], path+"?lang=da") {
		v.t.Fatal("contact details did not link to email preferences")
	}
	v.open(path + "?lang=da")
	v.submit(path, "", nil)
	if !strings.Contains(v.page[0], `role="status"`) || strings.Contains(v.page[0], `action="`+path+`"`) {
		v.t.Fatal("the customer did not see a confirmed preference")
	}
	for subject, store := range map[string]*pgxpool.Pool{customerSubject: v.b.pool, previewSubject: v.demo} {
		var count, matching int
		err := store.QueryRow(v.t.Context(), `SELECT count(*), count(*) FILTER(WHERE issuer=$1 AND subject=$2)
FROM portal_review_invitation_opt_outs`, v.b.f.issuer, subject).Scan(&count, &matching)
		if err != nil || count != 1 || matching != 1 {
			v.t.Fatalf("the preference was not confined to the active account and its own store: %d/%d, %v", matching, count, err)
		}
	}
}

// launchEnds takes every launch place in the portal. They are gone in the view, too.
func (v *customerViews) launchEnds() {
	v.t.Helper()
	path := "/requests/" + v.requests["website"] + "?lang=en"
	v.open(path)
	offered := strings.Contains(v.page[0], "Introductory discount")
	fillLaunchPlaces(v.t, 1, 50)
	v.open(path)
	if !offered || strings.Contains(v.page[0], "Introductory discount") {
		v.t.Error("the launch offer did not end when its places were gone")
	}
	if _, err := migrationDB(v.t).Exec(v.t.Context(), `DELETE FROM portal_launch_places`); err != nil {
		v.t.Fatal(err)
	}
}

func (v *customerViews) finish() {
	v.t.Helper()
	website, app, service := v.requests["website"], v.requests["app"], v.requests["service"]

	// A quote that is ordered by invoice, with hosting and an add-on that end again.
	v.open("/requests/" + website + "?lang=en&edit-addons=1")
	addon := regexp.MustCompile(`name="addon" value="([a-z-]+)"`).FindStringSubmatch(v.page[0])
	if len(addon) != 2 {
		v.t.Fatal("the quote offers no add-on")
	}
	v.open("/requests/" + website + "?lang=en&addon=" + addon[1])
	v.submit("/requests/{id}/orders", website, func(form url.Values) { form.Set("collection", "invoice") })
	v.open("/requests/" + website + "/materials?lang=en")
	v.submit("/requests/{id}/materials", website, func(form url.Values) {
		form.Set("business", "A fictional bakery")
		form.Set("services", "")
		form.Set("contact", "")
		form.Set("other", "")
	})
	v.open("/requests/" + website + "/materials?lang=da")
	if !strings.Contains(v.page[0], "A fictional bakery") {
		v.t.Fatal("the customer could not read their saved website text")
	}
	v.uploadWebsiteLogo(website)
	v.manageWebsitePhotos(website)
	v.submit("/requests/{id}/materials/complete", website, nil)
	if !strings.Contains(v.page[0], `id="materials-completion-status"`) {
		v.t.Fatal("the customer could not read their materials confirmation")
	}
	v.withdrawPaceChange(website)
	v.answerQuestion(website)
	v.deliver(website)
	v.open("/requests/" + website + "?lang=da")
	v.open("/requests/" + website + "?lang=en")
	v.submit("/requests/{id}/code", website, nil)
	v.writeNews(website)
	v.editOpeningHours(website)
	v.open("/requests/" + website + "?lang=en")
	v.submit("/requests/{id}/feedback", website, func(form url.Values) {
		form.Set("outcome", "problem")
		form.Set("details", "Fictional feedback for this delivery.")
	})
	if !strings.Contains(v.page[0], "Fictional feedback for this delivery.") {
		v.t.Fatal("the customer could not read their recorded feedback")
	}
	v.open("/requests/" + website + "?lang=en&end=" + addon[1])
	v.submit("/requests/{id}/addon-end", website, nil)
	v.open("/requests/" + website + "?lang=en&end=hosting")
	v.submit("/requests/{id}/order-end", website, nil)

	// One that is ordered with Pace by card and withdrawn from.
	v.open("/requests/" + app + "?lang=en&pace=pace-slow")
	if !strings.Contains(v.page[1], `name="pace_early_start"`) {
		v.t.Fatal("the customer view did not offer Pace at checkout")
	}
	v.submit("/requests/{id}/orders", app, func(form url.Values) { form.Set("collection", "card") })
	if !strings.Contains(v.page[1], `class="checkout-link" href="`+v.b.site.URL+rootPath(outsidePath)+`?lang=en"`) {
		v.t.Error("the payment link in the customer view doesn't stay in the view")
	}
	v.submit("/requests/{id}/withdrawal", app, nil)
	v.open("/requests/" + app + "?lang=da")

	// One that is cancelled before it is ordered.
	cancellation := "/requests/" + service + "/cancellation"
	v.open(cancellation + "?lang=da")
	v.open(cancellation + "?lang=en")
	if status := v.both(http.MethodPost, cancellation, func(page string) url.Values {
		form := workNativeForm(v.t, page, strings.TrimPrefix(cancellation, "/"))
		form.Del("confirm")
		return form
	}); status != http.StatusBadRequest {
		v.t.Fatalf("a cancellation without its box: %d", status)
	}
	v.submit("/requests/{id}/cancellation", service, nil)
	v.open("/requests/" + service + "?lang=da")
	v.open("/requests?lang=en")

	v.open("/appointments?lang=da")
	v.open("/appointments?lang=en")
	v.submit("/appointments/cancel", "", nil)
	v.open("/appointments?lang=en")
	start, _ := appointmentHoldFixture(v.t)
	v.open("/appointments/new?lang=en&date=" + start.Format("2006-01-02"))
	v.submit("/appointments/new", "", func(form url.Values) {
		form.Set("start", start.Add(30*time.Minute).UTC().Format(time.RFC3339))
	})
	v.open("/appointments?lang=da")

	// Nothing that was done in the view reached the portal's own records.
	var mixed, orders int
	if err := v.b.pool.QueryRow(v.t.Context(), `SELECT (SELECT count(*) FROM portal_requests WHERE client_id=$1) +
 (SELECT count(*) FROM portal_memberships WHERE client_id=$1) + (SELECT count(*) FROM portal_orders WHERE client_id=$1) +
 (SELECT count(*) FROM portal_launch_places WHERE client_id=$1)`, previewWorkspace).Scan(&mixed); err != nil || mixed != 0 {
		v.t.Errorf("the portal's own store has %d rows of the customer view: %v", mixed, err)
	}
	if err := v.demo.QueryRow(v.t.Context(), `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 2 {
		v.t.Errorf("the customer view holds %d orders: %v", orders, err)
	}
}

func (v *customerViews) uploadWebsiteLogo(id string) {
	v.t.Helper()
	const pattern = "/requests/{id}/materials/logo"
	if !slices.Contains(v.posts, pattern) {
		v.t.Fatalf("%s is not a customer's action", pattern)
	}
	materials := "/requests/" + id + "/materials"
	logoPath := materials + "/logo"
	location := materials + "?lang=da&logo=saved"
	jars := []http.CookieJar{v.customer, v.operator}
	logo := newsPhoto(v.t, color.Black)
	for i, jar := range jars {
		v.b.client.Jar = jar
		form := workNativeForm(v.t, v.page[i], strings.TrimPrefix(logoPath, "/")+`\?lang=da`)
		status, _, header := postWebsiteLogoFixture(v.t, v.b, logoPath+"?lang=da", form, "logo.png", logo)
		if status != http.StatusSeeOther || header.Get("Location") != location {
			v.t.Fatalf("view %d: uploading the logo returned %d and Location %q", i, status, header.Get("Location"))
		}
	}

	v.open(location)
	var previews [2]string
	for i, jar := range jars {
		if !strings.Contains(v.page[i], `src="`+logoPath+`"`) || !strings.Contains(v.page[i], "Dit logo er gemt.") {
			v.t.Fatalf("view %d: the materials page does not show the saved logo", i)
		}
		v.b.client.Jar = jar
		status, body, header := v.b.request(http.MethodGet, logoPath, nil, "")
		if status != http.StatusOK || header.Get("Content-Type") != "image/png" || header.Get("Cache-Control") != "no-store" {
			v.t.Fatalf("view %d: logo preview returned %d, Content-Type %q, Cache-Control %q", i, status, header.Get("Content-Type"), header.Get("Cache-Control"))
		}
		previews[i] = body
	}
	if previews[0] != previews[1] {
		v.t.Fatal("the customer and operator preview received different logos")
	}
	if _, err := png.Decode(strings.NewReader(previews[0])); err != nil {
		v.t.Fatal("the saved logo is not a readable PNG", err)
	}
	delete(v.todo, pattern)
}

// manageWebsitePhotos adds, describes and removes a photo as the customer and in the preview.
func (v *customerViews) manageWebsitePhotos(id string) {
	v.t.Helper()
	const pattern = "/requests/{id}/materials/photos"
	materials := "/requests/" + id + "/materials"
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		form := workNativeForm(v.t, v.page[i], strings.TrimPrefix(materials, "/")+`/photos\?lang=da`)
		form.Set("description", "Torvet en mandag")
		status, _, header := postWebsiteFileFixture(v.t, v.b, materials+"/photos?lang=da", "photo", form, "square.png", newsPhoto(v.t, color.Black))
		if location := materials + "?lang=da&photo=saved#materials-photos"; status != http.StatusSeeOther || header.Get("Location") != location {
			v.t.Fatalf("view %d: adding a photo returned %d and Location %q", i, status, header.Get("Location"))
		}
	}
	v.open(materials + "?lang=da")
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		photo := materials + "/photos/" + onlyWebsitePhoto(v.t, v.page[i])
		if status, _, _ := v.b.request(http.MethodGet, photo, nil, ""); status != http.StatusOK {
			v.t.Fatalf("view %d: the saved photo returned %d", i, status)
		}
		form := workNativeForm(v.t, v.page[i], strings.TrimPrefix(photo, "/")+`\?lang=da`)
		form.Set("description", "Torvet en tirsdag")
		if status, _, _ := postWebsiteFileFixture(v.t, v.b, photo+"?lang=da", "photo", form, "", nil); status != http.StatusSeeOther {
			v.t.Fatalf("view %d: describing the photo again returned %d", i, status)
		}
		remove := workNativeForm(v.t, v.page[i], strings.TrimPrefix(photo, "/")+"/remove")
		if status, _, _ := v.b.request(http.MethodPost, photo+"/remove", remove, v.b.site.URL); status != http.StatusSeeOther {
			v.t.Fatalf("view %d: removing the photo returned %d", i, status)
		}
	}
	for _, done := range []string{pattern, pattern + "/{photo}", pattern + "/{photo}/remove"} {
		if !slices.Contains(v.posts, done) {
			v.t.Fatalf("%s is not a customer's action", done)
		}
		delete(v.todo, done)
	}
	v.open(materials + "?lang=da")
}

func (v *customerViews) withdrawPaceChange(website string) {
	v.t.Helper()
	current := currentMonth(time.Now())
	for _, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		fixtureExec(v.t, owner, `UPDATE portal_orders SET monthly_from=$1 WHERE request_id=$2`, current, website)
		fixtureExec(v.t, owner, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'https://fixture.invalid','completing-operator' FROM portal_orders WHERE request_id=$1`, website)
	}
	if err := v.b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		v.t.Fatal(err)
	}
	v.open("/requests/" + website + "?lang=en&pace=pace-medium")
	v.submit("/requests/{id}/pace-change", website, nil)
	v.acknowledgePaceChange(website)
	v.submit("/requests/{id}/pace-change/withdrawal", website, nil)
	if !strings.Contains(v.page[0], "Your latest Pace change was withdrawn.") {
		v.t.Fatal("the customer could not read their Pace withdrawal")
	}
	// The later steps withdraw from the same order, as before its completion.
	for _, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		fixtureExec(v.t, owner, `DELETE FROM portal_order_completions`)
	}
	if err := v.b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, false)); err != nil {
		v.t.Fatal(err)
	}
}

func (v *customerViews) acknowledgePaceChange(website string) {
	v.t.Helper()
	const pattern = "/requests/{id}/pace-change/{change}/receipt"
	if !slices.Contains(v.posts, pattern) {
		v.t.Fatal("the customer has no Pace receipt action")
	}
	requestPath := "/requests/" + website
	var paths [2]string
	// Record the fictional mail submission in each isolated store. The native
	// confirmation must use that store's change and the current buyer's form.
	for i, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		var change string
		if err := owner.QueryRow(v.t.Context(), `INSERT INTO portal_pace_mail_deliveries(change_id,kind)
 SELECT p.id,'confirmation' FROM portal_pace_agreements p JOIN portal_orders o ON o.id=p.order_id
 WHERE o.request_id=$1 RETURNING change_id`, website).Scan(&change); err != nil {
			v.t.Fatalf("record the fictional Pace email: %v", err)
		}
		paths[i] = requestPath + "/pace-change/" + change + "/receipt"
	}
	v.open(requestPath + "?lang=en")
	if status := v.each(http.MethodPost, paths, func(page string) url.Values {
		return workNativeForm(v.t, page, strings.TrimPrefix(requestPath, "/")+"/pace-change/[A-Z2-7]{26}/receipt")
	}); status != http.StatusSeeOther {
		v.t.Fatalf("confirm Pace email receipt: %d", status)
	}
	delete(v.todo, pattern)
	if status := v.each(http.MethodGet, v.target, nil); status != http.StatusOK {
		v.t.Fatalf("read the confirmed Pace change: %d", status)
	}
}

// answerQuestion answers what the project waits for.
func (v *customerViews) answerQuestion(id string) {
	v.t.Helper()
	for _, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		fixtureExec(v.t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,1,$2,'awaiting-input','fixture','operator','2026-01-05T13:15:00Z' FROM portal_requests WHERE id=$1`, id, secret())
	}
	v.open("/requests/" + id + "?lang=da")
	v.open("/requests/" + id + "?lang=en")
	v.submit("/requests/{id}/progress-answer", id, func(form url.Values) { form.Set("details", "Fictional opening hours.") })
	if !strings.Contains(v.page[0], "Fictional opening hours.") {
		v.t.Fatal("the customer could not read their answer")
	}
}

// writeNews opens the news of the website as the operator would, and writes and removes a post.
func (v *customerViews) writeNews(id string) {
	v.t.Helper()
	address := secret()
	for _, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		fixtureExec(v.t, owner, `INSERT INTO portal_news_sites(request_id,client_id,address,languages)
 SELECT id,client_id,$2,'da,en' FROM portal_requests WHERE id=$1`, id, address)
	}
	v.open("/requests/" + id + "/news?lang=da")
	v.open("/requests/" + id + "/news?lang=en")
	v.submit("/requests/{id}/news", id, func(form url.Values) {
		for _, language := range []string{"da", "en"} {
			form.Set("title-"+language, "Fictional news")
			form.Set("text-"+language, "Fictional text of the news.")
		}
	})
	if !strings.Contains(v.page[0], "?post=fictional-news") {
		v.t.Fatal("the customer could not read their post")
	}
	v.open("/requests/" + id + "/news?lang=en&post=fictional-news")
	v.submit("/requests/{id}/news/removal", id, nil)
}

func (v *customerViews) editOpeningHours(id string) {
	v.t.Helper()
	path := "/requests/" + id + "/hours"
	v.open(path + "?lang=en")
	v.submit("/requests/{id}/hours", id, func(form url.Values) {
		form.Set("start-0-0", "09:00")
		form.Set("end-0-0", "17:00")
	})
	v.open(path + "?lang=da")
	if !strings.Contains(v.page[0], `name="start-0-0" value="09:00"`) {
		v.t.Fatal("the customer could not read their saved opening hours")
	}

	const reason = "Pause"
	date := newsToday().AddDate(0, 0, 10).Format(time.DateOnly)
	v.submit("/requests/{id}/hours/days", id, func(form url.Values) {
		form.Set("date", date)
		form.Set("start-0", "10:00")
		form.Set("end-0", "12:00")
		form.Set("reason-da", reason)
		form.Set("reason-en", "Fictional holiday")
	})
	day := `<time datetime="` + date + `">` + date + `</time>`
	for _, page := range v.page {
		if !strings.Contains(page, day+": "+reason+"</h3>") || !strings.Contains(page, "10:00–12:00") {
			v.t.Fatal("the saved day and its hours must appear in both views")
		}
	}
	v.submit("/requests/{id}/hours/days/removal", id, nil)
	for _, page := range v.page {
		if strings.Contains(page, day) {
			v.t.Fatal("the removed day is still visible")
		}
	}
}

// Neither actor in the walk is acting as a business operator. Seed the same
// already verified delivery in each owned, disposable database.
func (v *customerViews) deliver(id string) {
	v.t.Helper()
	for _, owner := range []*pgxpool.Pool{migrationDB(v.t), v.demoOwner} {
		fixtureExec(v.t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT id,client_id,'devantler-tech/fictional-project','fixture','operator' FROM portal_requests WHERE id=$1`, id)
		seedVerifiedDelivery(v.t, owner, id)
	}
}

func seedVerifiedDelivery(t *testing.T, owner *pgxpool.Pool, id string) {
	t.Helper()
	tag, err := owner.Exec(t.Context(), `WITH delivered AS (
 INSERT INTO portal_work_events(seq,request_id,client_id,submission_key,kind,operator_issuer,operator_subject)
 OVERRIDING SYSTEM VALUE
 SELECT e.seq,q.id,q.client_id,e.submission,e.kind,'fixture','operator'
 FROM portal_requests q CROSS JOIN (VALUES
   (1001,'AAAAAAAAAAAAAAAAAAAAAAAAAA','ready'), (1002,'BBBBBBBBBBBBBBBBBBBBBBBBBB','finished')
 ) e(seq,submission,kind)
 WHERE q.id=$1 RETURNING request_id,client_id,seq
)
INSERT INTO portal_project_handoffs(request_id,client_id,ready_event,finished_event,outcome,verified_at)
SELECT request_id,client_id,min(seq),max(seq),'complete','2026-01-05T13:15:00Z'::timestamptz
FROM delivered GROUP BY request_id,client_id`, id)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not seed a verified delivery", err)
	}
}

func (v *customerViews) accept(id string) {
	v.t.Helper()
	v.submit("/requests/{id}/proposal-review", id, nil)
	v.submit("/requests/{id}/proposal-acceptance", id, nil)
}

// verifyContact is the last step: a customer leaves the portal there, and the view
// leads to its own page instead.
func (v *customerViews) verifyContact() {
	v.t.Helper()
	v.set(v.flags)
	v.open("/contact?lang=en")
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		status, _, header := v.b.request(http.MethodPost, "/contact/verify", workNativeForm(v.t, v.page[i], "contact/verify"), v.b.site.URL)
		outside := status == http.StatusSeeOther && header.Get("Location") == rootPath(outsidePath)+"?lang=en"
		if outside != (i == 1) || status >= http.StatusBadRequest {
			v.t.Errorf("confirming an address led a customer=%t to %d %s", i == 0, status, header.Get("Location"))
			return
		}
	}
	status, page, _ := v.b.request(http.MethodGet, rootPath(outsidePath)+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Here the customer leaves the portal") {
		v.t.Errorf("the page that ends a step outside: %d", status)
	}
	delete(v.todo, "/contact/verify")
}

// everyKind gives both a request of every kind at once: one without a quote, and quotes
// that are shared, accepted, ordered, withdrawn from and cancelled, the ordered one with
// a hosting period and an included task.
func (v *customerViews) everyKind() []string {
	v.t.Helper()
	ids := []string{"AAAAAAAAAAAAAAAAAAAAAAAAAA", proposalRequestID, v.requests["website"], v.requests["app"], v.requests["service"]}
	fresh := make([]string, len(previewFixtures))
	for i := range fresh {
		fresh[i] = secret()
	}
	actor := workMember{Issuer: previewQuoteIssuer, Subject: previewQuoteSubject}
	for client, pool := range map[string]*pgxpool.Pool{"fixture-customer": v.b.pool, previewWorkspace: v.demo} {
		if err := pgx.BeginFunc(v.t.Context(), pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(v.t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,$2,$1,'website','Not quoted yet','Fictional request.')`, proposalRequestID, client); err != nil {
				return err
			}
			for i, fixture := range previewFixtures {
				quote, offered := generatedProposal(fixture.product, fixture.title, "en", false)
				if !offered {
					return ErrDenied
				}
				if quote.MonthlyMinor > 0 {
					quote.Processing = fixtureProcessingSchedule
				}
				if err := seedPreviewFixture(v.t.Context(), tx, client, fresh[i], fixture, quote, actor); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			v.t.Fatal(err)
		}
		v.host(pool, v.requests["website"], client)
	}
	v.open("/requests/" + v.requests["website"] + "?lang=en")
	if !strings.Contains(v.page[0], "Fictional hosting") || !strings.Contains(v.page[0], "A fictional fix") {
		v.t.Error("the customer is not shown their hosting")
	}
	for _, id := range fresh {
		v.shared[id] = true
	}
	v.open("/requests/" + fresh[0] + "?lang=en")
	v.accept(fresh[0])
	return append(ids, fresh[0], fresh[1])
}

// host gives an order what only the operator can record: a hosting period and a task.
func (v *customerViews) host(pool *pgxpool.Pool, request, client string) {
	v.t.Helper()
	cfg := pool.Config()
	cfg.ConnConfig.User = "portal_fixture_owner"
	owner, err := pgxpool.NewWithConfig(v.t.Context(), cfg)
	if err != nil {
		v.t.Fatal(err)
	}
	defer owner.Close()
	if err := pgx.BeginFunc(v.t.Context(), owner, func(tx pgx.Tx) error {
		// The records' own writers need an operator, which the view has none of.
		_, err := tx.Exec(v.t.Context(), `SET LOCAL session_replication_role=replica`)
		if err != nil {
			return err
		}
		for _, record := range []string{
			`INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation)
 SELECT a.request_id,a.client_id,repeat('A',26),1,a.id,1,repeat('a',64),date_trunc('month',now()),date_trunc('month',now())+interval '2 months','Fictional hosting',gen_random_uuid()
 FROM portal_proposal_acceptances a WHERE a.request_id=$1 AND a.client_id=$2`,
			`INSERT INTO portal_hosting_period_heads(request_id,client_id,period_id,revision) VALUES($1,$2,repeat('A',26),1)`,
			`INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 VALUES($1,$2,repeat('B',26),repeat('A',26),1,'bug-fix','A fictional fix',gen_random_uuid())`,
		} {
			if _, err := tx.Exec(v.t.Context(), record, request, client); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		v.t.Fatal(err)
	}
}

// A page for one request can ask about different switches than the same page
// for another request. A POST and a GET at the same path are separate checks.
type viewCheck struct{ method, path string }

func (v *customerViews) viewChecks(ids []string) []viewCheck {
	var checks []viewCheck
	for _, path := range append(slices.Clone(v.gets), "/nowhere") {
		for _, id := range ids {
			checks = append(checks, viewCheck{http.MethodGet, strings.ReplaceAll(path, "{id}", id)})
			if !strings.Contains(path, "{id}") {
				break
			}
		}
	}
	for _, path := range v.posts {
		checks = append(checks, viewCheck{http.MethodPost, strings.ReplaceAll(path, "{id}", v.requests["website"])})
	}
	return checks
}

// compareUnderEverySwitch keeps the three complete walks. Each single switch
// gets the pages and actions that asked about it in either language or browser,
// plus the destinations offered by those responses with the switch off.
func (v *customerViews) compareUnderEverySwitch(ids []string, half int) {
	v.t.Helper()
	v.set(v.flags)
	tokens := [2]string{}
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		tokens[i] = v.b.csrf("/contact")
	}
	all := v.viewChecks(ids)
	asked := map[string]map[viewCheck]bool{}
	record := func(check viewCheck) {
		for flag := range v.asked.take() {
			if asked[flag] == nil {
				asked[flag] = map[viewCheck]bool{}
			}
			asked[flag][check] = true
		}
	}
	record(viewCheck{http.MethodGet, "/contact"})
	v.compare("all on", all, tokens, record, "en", "da")
	v.set(onInProduction)
	v.compare("as in production", all, tokens, nil, "en", "da")
	v.set(nil)
	v.compare("none on", all, tokens, nil, "en")
	if len(asked) < 10 || asked["portal-request-cancellation"] == nil {
		v.t.Fatalf("the customer's pages asked about %d switches only", len(asked))
	}
	// Both fixtures discover dependencies. Alternate by position in the same
	// sorted source list, never by map order. Even a switch outside that list
	// belongs to exactly one half by its insertion position.
	tested := 0
	for flag, checks := range asked {
		position, _ := slices.BinarySearch(v.flags, flag)
		if position%2 != half {
			continue
		}
		tested++
		v.set(v.flags, flag)
		var next []viewCheck
		for _, check := range all {
			if checks[check] {
				next = append(next, check)
			}
		}
		start := len(next)
		v.compare(flag+" off", next, tokens, func(check viewCheck) {
			v.destinations(check, func(target viewCheck) {
				if !checks[target] && slices.Contains(all, target) {
					checks[target] = true
					next = append(next, target)
				}
			})
		}, "en")
		v.compare(flag+" off", next[start:], tokens, nil, "en")
	}
	if tested == 0 {
		v.t.Fatal("no switches checked in this half of the customer view")
	}
	v.set(v.flags)
}

func (v *customerViews) compare(name string, checks []viewCheck, tokens [2]string, after func(viewCheck), langs ...string) {
	v.t.Helper()
	before := v.t.Failed()
	for _, lang := range langs {
		for _, check := range checks {
			if check.method == http.MethodGet {
				v.both(check.method, check.path+"?lang="+lang, nil)
			} else {
				i := -1
				v.both(check.method, check.path, func(string) url.Values {
					i++
					return url.Values{"csrf_token": {tokens[i]}, "lang": {lang}}
				})
			}
			if after != nil {
				after(check)
			}
		}
	}
	if v.t.Failed() && !before {
		v.t.Fatalf("the views differ with the switches: %s", name)
	}
}

// Use the registered routes and the same form-free POST as the complete walk.
// Only select existing checks. Never send requests to a URL from the markup.
func (v *customerViews) destinations(check viewCheck, add func(viewCheck)) {
	base := &url.URL{Path: check.path}
	visit := func(method, raw string) {
		ref, err := url.Parse(raw)
		if err != nil || ref.IsAbs() || ref.Host != "" || ref.Path == "" {
			return
		}
		path := base.ResolveReference(ref).Path
		if method == http.MethodPost {
			_, pattern := v.routes.Handler(&http.Request{Method: method, URL: &url.URL{Path: internalRoot + path}})
			_, route, _ := strings.Cut(pattern, " ")
			path = strings.ReplaceAll(rootPath(route), "{id}", v.requests["website"])
		}
		add(viewCheck{method, path})
	}
	visit(http.MethodGet, v.target[0])
	z := html.NewTokenizer(strings.NewReader(v.page[0]))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			_, more := z.TagName()
			for more {
				var key, value []byte
				key, value, more = z.TagAttr()
				switch string(key) {
				case "href", "src":
					visit(http.MethodGet, string(value))
				case "action", "formaction":
					visit(http.MethodPost, string(value))
				}
			}
		}
	}
}

// The scanner must preserve identifier order and every byte outside a match,
// including adjacent IDs and runs longer than a hash.
func TestOperatorCustomerViewNormalizesTheSameValues(t *testing.T) {
	for _, sample := range []struct {
		pattern *regexp.Regexp
		width   int
		accept  func(byte) bool
		run     string
	}{
		{viewID, 26, viewIDByte, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"},
		{viewHash, 64, viewHashByte, "0123456789abcdef"},
	} {
		replace := func(match string) string { return "[" + match + "]" }
		run := strings.Repeat(sample.run, 15)
		for count := 0; count <= 2*sample.width+1; count++ {
			text := "ø/" + run[:count] + "!" + run[count:] + "/ø"
			if replaceViewRuns(text, sample.width, sample.accept, replace) != sample.pattern.ReplaceAllStringFunc(text, replace) {
				t.Fatalf("changed matching of %v at offset %d", sample.pattern, count)
			}
		}
	}

	for _, stamp := range []string{"2026-02-01 09:00", "2026-02-01T10:01:02Z", "2026-02-01T10:01:02.345Z"} {
		for i := range len(stamp) + 1 {
			text := stamp[:i] + ":" + stamp[i:] + stamp + stamp
			if replaceViewTimes(text) != viewTime.ReplaceAllString(text, "TIME") {
				t.Fatalf("changed timestamp matching at offset %d", i)
			}
		}
	}
}
