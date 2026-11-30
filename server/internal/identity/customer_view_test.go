package identity

import (
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// onInProduction are the switches that are on for customers today.
var onInProduction = []string{"portal-identity", "portal-support", "portal-requests", "portal-triage", "portal-proposals",
	"portal-proposal-sharing", "portal-proposal-acceptance", "portal-request-cancellation"}

// TestOperatorCustomerViewIsTheCustomersPortal shows every customer page to a customer
// and in the operator's customer view, with the same data, and compares them. The pages
// and the switches come from the code, so a new one is compared without a change here.
func TestOperatorCustomerViewIsTheCustomersPortal(t *testing.T) {
	withLaunch(t, 50)
	v := newCustomerViews(t)
	// With quotes to answer, with answered ones, and with everything that follows.
	v.compareUnderEverySwitch()
	v.begin()
	v.compareUnderEverySwitch()
	v.launchEnds()
	v.finish()
	v.compareUnderEverySwitch()
	v.verifyContact()
	for pattern := range v.todo {
		t.Errorf("%s: the walk never got through it in both views", pattern)
	}
}

// customerViews holds a customer's browser and an operator's in the customer view.
type customerViews struct {
	t        *testing.T
	b        *browserFixture
	demo     *pgxpool.Pool
	customer http.CookieJar
	operator http.CookieJar
	flags    []string
	gets     []string
	posts    []string
	todo     map[string]bool // the customer's actions that were not completed yet
	requests map[string]string
	page     [2]string // the last page of each, as it was served
}

func newCustomerViews(t *testing.T) *customerViews {
	t.Helper()
	b := newBrowserFixture(t)
	demo, _ := unifiedPreviewFixture(t, b.pool)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	cardBillingFixture(t, b)
	if err := b.svc.LinkClientPreview(demo, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Both are linked after the view, like in the portal's own start.
	confirmationFixture(t, b)
	b.atRoot()
	v := &customerViews{t: t, b: b, demo: demo, flags: codeFlags(t), todo: map[string]bool{}, requests: map[string]string{}}
	v.set(v.flags)
	table, err := (&browser{foundation: b.svc}).routes()
	if err != nil {
		t.Fatal(err)
	}
	for pattern, audience := range table.audiences {
		if audience != customerAudience {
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
		return seedPreviewFixtures(t.Context(), tx, "fixture-customer")
	}); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range previewFixtures {
		var id string
		if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_requests WHERE product=$1`, fixture.product).Scan(&id); err != nil {
			t.Fatal(err)
		}
		v.requests[fixture.product] = id
	}
	begin, policy := appointmentHoldFixture(t)
	for workspace, pool := range map[string]*pgxpool.Pool{"fixture-customer": b.pool, previewWorkspace: demo} {
		seedAppointmentWorkspaces(t, pool, workspace)
		addHistoryIntroduction(t, &browserFixture{pool: pool}, policy, workspace, begin, false)
	}
	return v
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

func (v *customerViews) set(on []string) {
	v.t.Helper()
	values := make([]any, len(on))
	for i := range on {
		values[i] = true
	}
	setFixturePortalFlags(v.t, v.b, on, values)
}

var (
	viewFrame   = regexp.MustCompile(`(?s)\n<div class="preview-mode">.*?</div>\n`)
	viewToken   = regexp.MustCompile(`(name="csrf_token" value=")[^"]+`)
	viewOutside = regexp.MustCompile(`(class="checkout-link" href=")[^"]+`)
	viewID      = regexp.MustCompile(`[A-Z2-7]{26}`)
	viewHash    = regexp.MustCompile(`[0-9a-f]{64}`)
	viewTime    = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2}(\.\d+)?Z| \d{2}:\d{2})`)
	viewNames   = strings.NewReplacer("fixture-customer", "WORKSPACE", previewWorkspace, "WORKSPACE", "Demo workspace", "WORKSPACE", "Arbejdsområde til test", "WORKSPACE")
)

// same drops what differs between any two customers: tokens, identifiers, the moment
// something was recorded and the workspace's name. The frame around the view goes too.
func same(page string) string {
	page = viewFrame.ReplaceAllString(page, "")
	page = viewToken.ReplaceAllString(page, "${1}TOKEN")
	page = viewOutside.ReplaceAllString(page, "${1}OUTSIDE")
	seen := map[string]string{}
	page = viewID.ReplaceAllStringFunc(page, func(id string) string {
		if seen[id] == "" {
			seen[id] = fmt.Sprintf("ID%d", len(seen)+1)
		}
		return seen[id]
	})
	return viewNames.Replace(viewTime.ReplaceAllString(viewHash.ReplaceAllString(page, "HASH"), "TIME"))
}

// both sends the request a customer makes as each of the two, with the form that the
// given function reads from the page it was last served.
func (v *customerViews) both(method, path string, form func(page string) url.Values) int {
	v.t.Helper()
	var status [2]int
	var target [2]string
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		var fields url.Values
		if form != nil {
			fields = form(v.page[i])
		}
		var header http.Header
		status[i], v.page[i], header = v.b.request(method, path, fields, v.b.site.URL)
		target[i] = header.Get("Location")
		if framed := strings.Contains(v.page[i], `class="preview-mode"`); framed != (i == 1) && strings.Contains(v.page[i], "<header>") {
			v.t.Errorf("%s %s: the frame that tells the two apart is shown=%t", method, path, framed)
		}
	}
	if status[0] != status[1] || same(target[0]) != same(target[1]) {
		v.t.Errorf("%s %s answers a customer %d %s, and the customer view %d %s", method, path, status[0], target[0], status[1], target[1])
		return 0
	}
	if want, got := same(v.page[0]), same(v.page[1]); want != got {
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
	if status == http.StatusSeeOther && id != "" {
		v.open("/requests/" + id + "?lang=en")
	}
}

// begin and finish do everything a customer can do, as a customer and in the view.
func (v *customerViews) begin() {
	v.t.Helper()
	website, app := v.requests["website"], v.requests["app"]
	v.open("/?lang=en")
	v.open("/workspaces?lang=en")
	// The form that names the workspace is the one difference in what is sent.
	v.submit("/workspaces/open", "", nil)
	v.open("/contact?lang=en")
	v.submit("/contact", "", func(form url.Values) {
		form.Set("name", "Fictional Client")
		form.Set("email", "client@example.invalid")
		form.Set("company", "")
	})
	v.open("/contact?lang=da")
	v.open("/requests/new?lang=en")
	v.submit("/requests", "", func(form url.Values) {
		form.Set("product", "other")
		form.Set("title", "Another request")
		form.Set("brief", "What a customer writes.")
	})
	v.open("/requests?lang=da")

	for _, id := range []string{website, app} {
		v.open("/requests/" + id + "?lang=en")
		v.accept(id)
	}
}

// launchEnds takes every launch place in the portal. They are gone in the view, too.
func (v *customerViews) launchEnds() {
	v.t.Helper()
	path := "/requests/" + v.requests["website"] + "?lang=en"
	v.open(path)
	offered := strings.Contains(v.page[0], "Launch discount")
	fillLaunchPlaces(v.t, 1, 50)
	v.open(path)
	if !offered || strings.Contains(v.page[0], "Launch discount") {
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
	v.open("/requests/" + website + "?lang=en")
	addon := regexp.MustCompile(`name="addon" value="([a-z-]+)"`).FindStringSubmatch(v.page[0])
	if len(addon) != 2 {
		v.t.Fatal("the quote offers no add-on")
	}
	v.open("/requests/" + website + "?lang=en&addon=" + addon[1])
	v.submit("/requests/{id}/orders", website, func(form url.Values) { form.Set("collection", "invoice") })
	v.open("/requests/" + website + "?lang=da")
	v.open("/requests/" + website + "?lang=en")
	v.submit("/requests/{id}/addon-end", website, nil)
	v.submit("/requests/{id}/order-end", website, nil)

	// One that is ordered by card and withdrawn from.
	v.open("/requests/" + app + "?lang=en")
	v.submit("/requests/{id}/orders", app, func(form url.Values) {
		form.Set("collection", "card")
		form.Del("early_start")
	})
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

// compareUnderEverySwitch compares every page, and every action without its form, with
// the switches as they are in production, with all on, and with each one changed alone.
func (v *customerViews) compareUnderEverySwitch() {
	v.t.Helper()
	without := func(flags []string, flag string) []string {
		return slices.DeleteFunc(slices.Clone(flags), func(f string) bool { return f == flag })
	}
	sets := map[string][]string{"none": {}, "production": onInProduction, "all": v.flags}
	for _, flag := range v.flags {
		sets["all but "+flag] = without(v.flags, flag)
		if slices.Contains(onInProduction, flag) {
			sets["production without "+flag] = without(onInProduction, flag)
		} else {
			sets["production with "+flag] = append(slices.Clone(onInProduction), flag)
		}
	}
	v.set(v.flags)
	tokens := [2]string{}
	for i, jar := range []http.CookieJar{v.customer, v.operator} {
		v.b.client.Jar = jar
		tokens[i] = v.b.csrf("/contact")
	}
	ids := append([]string{"AAAAAAAAAAAAAAAAAAAAAAAAAA"}, v.requests["website"], v.requests["app"], v.requests["service"])
	for name, flags := range sets {
		v.set(flags)
		before := v.t.Failed()
		for _, lang := range []string{"en", "da"} {
			for _, path := range append(slices.Clone(v.gets), "/nowhere") {
				for _, id := range ids {
					v.both(http.MethodGet, strings.ReplaceAll(path, "{id}", id)+"?lang="+lang, nil)
					if !strings.Contains(path, "{id}") {
						break
					}
				}
			}
			for _, path := range v.posts {
				i := -1
				v.both(http.MethodPost, strings.ReplaceAll(path, "{id}", ids[1]), func(string) url.Values {
					i++
					return url.Values{"csrf_token": {tokens[i]}, "lang": {lang}}
				})
			}
			// A switch changed alone is compared in one language: the texts don't depend on it.
			if name != "none" && name != "production" && name != "all" {
				break
			}
		}
		if v.t.Failed() && !before {
			v.t.Fatalf("the views differ with switches: %s", name)
		}
	}
	v.set(v.flags)
}
