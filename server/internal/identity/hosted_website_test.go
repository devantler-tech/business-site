package identity

// cspell:words hjemmeside hjemmesiden svarer igen besked svaret fået

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

const (
	fixtureWebsite     = "https://bakery.example.org/shop"
	websiteSetup       = progressOperatorPath + "?lang=en&website=edit"
	websiteAction      = progressOperatorPath + "/website"
	websiteInbox       = "/portal/operator/requests?lang=en"
	websiteDownSubject = "En hjemmeside svarer ikke"
	websiteUpSubject   = "En hjemmeside svarer igen"
)

func websiteFlags(t *testing.T, b *browserFixture, on any) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-hosted-website-check"),
		[]any{true, true, true, true, true, true, true, true, on})
}

// Start with the customer's actual monthly order. The operator records the
// address on the project. The job receives no address from the test.
func hostedWebsiteFixture(t *testing.T) (*browserFixture, *http.Client, *http.Client) {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	customer := b.client
	operator := triageSignIn(t, b, "website-operator", "operator-workspace", "operator")
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	deliverFixtureMail(t, b, mailFixture(t, b))
	websiteFlags(t, b, true)
	return b, customer, operator
}

func saveWebsite(t *testing.T, b *browserFixture, address string, want int) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, websiteSetup), "website")
	form.Set("address", address)
	if status, _, _ := b.request(http.MethodPost, websiteAction, form, b.site.URL); status != want {
		t.Fatalf("saving a website returned %d, want %d", status, want)
	}
}

// Advance one check without sleeping. A run by a second replica in the same
// interval must not make a second request or count as a second failure.
func websiteInterval(t *testing.T, b *browserFixture, result websitecheck.Result) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosted_websites SET checked_at=clock_timestamp()-interval '5 minutes' WHERE checked_at IS NOT NULL`)
	runDueWebsite(t, b, result)
}

func runDueWebsite(t *testing.T, b *browserFixture, result websitecheck.Result) {
	t.Helper()
	calls := 0
	for range 2 {
		err := b.svc.checkHostedWebsites(t.Context(), func(ctx context.Context, address string) websitecheck.Result {
			if address == ownWebsite && result == websitecheck.Failed {
				return websitecheck.Answered
			}
			if address != fixtureWebsite {
				t.Error("wrong website checked")
			}
			calls++
			if result == websitecheck.Unchecked {
				return websitecheck.WithTransport(ctx, address, nil)
			}
			return websitecheck.WithTransport(ctx, address, stripeFixtureTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.String() != fixtureWebsite {
					t.Fatal("expected a GET to the recorded address")
				}
				status := http.StatusOK
				if result == websitecheck.Failed {
					status = http.StatusServiceUnavailable
				}
				return &http.Response{StatusCode: status, Body: http.NoBody}, nil
			}))
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("got %d requests in one interval", calls)
	}
}

func noWebsiteCheck(t *testing.T, b *browserFixture) {
	t.Helper()
	if err := b.svc.checkHostedWebsites(t.Context(), func(context.Context, string) websitecheck.Result {
		t.Error("checked a website without authority")
		return websitecheck.Answered
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHostedWebsiteFailuresAndRecovery(t *testing.T) {
	b, customer, operator := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	m := mailFixture(t, b)
	b.client = customer
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "Not checked") || !strings.Contains(page, fixtureWebsite) {
		t.Fatal("the customer does not see their unchecked website")
	}
	websiteInterval(t, b, websitecheck.Answered)
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "The website answers") || !strings.Contains(page, "Last checked") {
		t.Error("the customer cannot see the result and time")
	}
	websiteInterval(t, b, websitecheck.Failed)
	var first time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT checked_at FROM portal_hosted_websites WHERE NOT down AND result='failed'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); strings.Contains(page, "has not answered") || strings.Contains(page, "The website answers") {
		t.Error("one failed request gave a verdict")
	}
	b.client = operator
	if strings.Contains(mustPage(t, b, websiteInbox), fixtureWebsite) {
		t.Error("one failure reached the inbox")
	}
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)

	// Hosting runs to the end of its last month, also when the project is closed before that.
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	websiteInterval(t, b, websitecheck.Failed)
	var since time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT failed_since FROM portal_hosted_websites WHERE down`).Scan(&since); err != nil || !since.Equal(first) {
		t.Fatal("the second failure did not confirm the first failure time")
	}
	websiteInterval(t, b, websitecheck.Failed)
	for range 2 {
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, websiteDownSubject)
	for _, path := range []string{websiteInbox, progressOperatorPath + "?lang=en"} {
		if page := mustPage(t, b, path); !strings.Contains(page, fixtureWebsite) || !strings.Contains(page, "has not answered since") {
			t.Errorf("outage absent on %s", path)
		}
	}
	b.client = customer
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "has not answered since") || !strings.Contains(page, first.UTC().Format("2006-01-02T15:04:05Z")) || !strings.Contains(page, "We’ve been told") {
		t.Error("outage does not give the first failure time and notification")
	}
	if page := mustPage(t, b, codeCustomerPath+"?lang=da"); !strings.Contains(page, "Hjemmesiden har ikke svaret siden") || !strings.Contains(page, "Vi har fået besked") {
		t.Error("Danish outage missing")
	}
	websiteInterval(t, b, websitecheck.Unchecked)
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "Not checked") {
		t.Error("missed check during outage was hidden")
	}
	websiteInterval(t, b, websitecheck.Answered)
	websiteInterval(t, b, websitecheck.Answered)
	for range 2 {
		deliverFixtureMail(t, b, m)
	}
	assertOperatorSubjects(t, m, websiteDownSubject, websiteUpSubject)
	if page := mustPage(t, b, codeCustomerPath+"?lang=da"); !strings.Contains(page, "Hjemmesiden svarer") || strings.Contains(page, "har ikke svaret") {
		t.Error("customer cannot see recovery")
	}
	b.client = operator
	if strings.Contains(mustPage(t, b, websiteInbox), fixtureWebsite) {
		t.Error("recovered website is still in the inbox")
	}
	for _, msg := range m.messages() {
		if msg.To != operatorFixtureAddress || strings.Contains(msg.Body, fixtureWebsite) || !strings.Contains(msg.Body, "/operator/requests/"+proposalRequestID) {
			t.Error("alert must link to the project privately")
		}
	}
}

func TestHostedWebsiteMissedChecksAndRedirect(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	b.client = customer
	websiteInterval(t, b, websitecheck.Answered)
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosted_websites SET checked_at=clock_timestamp()-interval '12 minutes'`)
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "Not checked") || strings.Contains(page, "The website answers") {
		t.Error("stale success shown as current")
	}
	calls := 0
	err := b.svc.checkHostedWebsites(t.Context(), func(ctx context.Context, address string) websitecheck.Result {
		if address == ownWebsite {
			return websitecheck.Answered
		}
		return websitecheck.WithTransport(ctx, address, stripeFixtureTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.URL.String() != fixtureWebsite {
				t.Fatal("followed a redirect to another host")
			}
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://elsewhere.example.org/"}}, Body: http.NoBody}, nil
		}))
	})
	if err != nil || calls != 1 {
		t.Fatalf("redirect: %d calls, %v", calls, err)
	}
	var result string
	if err = b.pool.QueryRow(t.Context(), `SELECT result FROM portal_hosted_websites`).Scan(&result); err != nil || result != "failed" {
		t.Fatalf("redirect gave %q: %v", result, err)
	}
	websiteInterval(t, b, websitecheck.Unchecked)
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "Not checked") || strings.Contains(page, "The website answers") {
		t.Error("a missed check was not shown")
	}
	websiteInterval(t, b, websitecheck.Failed)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
}

func TestHostedWebsiteSkippedIntervalInterruptsFailures(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	websiteInterval(t, b, websitecheck.Failed)
	// The first run finished just before the missed interval began. It can
	// still be less than ten minutes old when the worker starts again.
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosted_websites SET
 checked_at=date_bin(interval '5 minutes',statement_timestamp(),timestamptz 'epoch')-interval '5 minutes 1 second'`)
	runDueWebsite(t, b, websitecheck.Failed)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	b.client = customer
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "We’ll check again shortly") {
		t.Error("two failures separated by a missed interval gave a verdict")
	}
}

func TestHostedWebsiteBelongsOnlyToItsCustomer(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	websiteInterval(t, b, websitecheck.Answered)
	b.client = customer
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), fixtureWebsite) {
		t.Fatal("positive customer control failed")
	}
	triageSignIn(t, b, "another-website-client", "other-workspace", "client")
	for _, path := range []string{codeCustomerPath + "?lang=en", websiteSetup, websiteInbox} {
		status, page, _ := b.request(http.MethodGet, path, nil, "")
		if status == http.StatusOK || strings.Contains(page, fixtureWebsite) || strings.Contains(page, "The website answers") {
			t.Fatalf("another customer reached %s", path)
		}
	}
}

func TestHostedWebsiteRequiresAnOperatorAnAddressAndTheFlag(t *testing.T) {
	b, customer, operator := hostedWebsiteFixture(t)
	hidden := func() {
		t.Helper()
		for path, client := range map[string]*http.Client{codeCustomerPath + "?lang=en": customer, progressOperatorPath + "?lang=en": operator, websiteInbox: operator} {
			b.client = client
			if page := mustPage(t, b, path); strings.Contains(page, "hosted-website") || strings.Contains(page, fixtureWebsite) {
				t.Errorf("website appeared on %s", path)
			}
		}
		b.client = operator
		noWebsiteCheck(t, b)
	}
	hidden()
	for _, address := range []string{"http://example.org", "https://127.0.0.1/", "https://user@example.org/"} {
		saveWebsite(t, b, address, http.StatusBadRequest)
	}
	form := workNativeForm(t, mustPage(t, b, websiteSetup), "website")
	form.Set("address", fixtureWebsite)
	b.client = customer
	form.Set("csrf_token", b.csrf(codeTokenPath))
	if status, _, _ := b.request(http.MethodPost, websiteAction, form, b.site.URL); status < 400 {
		t.Fatalf("customer recorded a website: %d", status)
	}
	hidden()
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	form = workNativeForm(t, mustPage(t, b, websiteSetup), "website")
	for _, flag := range []any{nil, false, "true"} {
		websiteFlags(t, b, flag)
		hidden()
		if status, _, _ := b.request(http.MethodPost, websiteAction, form, b.site.URL); status != http.StatusNotFound {
			t.Fatalf("disabled save returned %d", status)
		}
	}
	websiteFlags(t, b, true)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,client_issuer,client_subject FROM portal_orders`)
	hidden()
}

func TestHostedWebsiteCorrectionDiscardsInFlightResult(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	const replacement = "https://new.example.org/"
	if err := b.svc.checkHostedWebsites(t.Context(), func(context.Context, string) websitecheck.Result {
		saveWebsite(t, b, replacement, http.StatusSeeOther)
		return websitecheck.Answered
	}); err != nil {
		t.Fatal(err)
	}
	b.client = customer
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, replacement) || !strings.Contains(page, "Not checked") || strings.Contains(page, "The website answers") {
		t.Error("old result carried over to a corrected address")
	}
}

func TestHostedWebsiteAlertWaitsWhileChecksAreOff(t *testing.T) {
	b, customer, operator := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	websiteInterval(t, b, websitecheck.Failed)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	websiteInterval(t, b, websitecheck.Failed)
	websiteFlags(t, b, false)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	if strings.Contains(mustPage(t, b, websiteInbox), fixtureWebsite) {
		t.Error("disabled alert reached the inbox")
	}
	b.client = customer
	if strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), fixtureWebsite) {
		t.Error("disabled alert reached the customer")
	}
	b.client = operator
	websiteFlags(t, b, true)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, websiteDownSubject)
	websiteInterval(t, b, websitecheck.Answered)
	websiteInterval(t, b, websitecheck.Failed)
	websiteInterval(t, b, websitecheck.Failed)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, websiteDownSubject, websiteUpSubject, websiteDownSubject)
}

// When neither the website nor our own answers, the fault may be our connection. Then the website
// does not count as down, and an outage that is already known stays open.
func TestHostedWebsiteFaultOfOurOwnConnection(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	m, owner := mailFixture(t, b), migrationDB(t)
	run := func(own websitecheck.Result) error {
		t.Helper()
		fixtureExec(t, owner, `UPDATE portal_hosted_websites SET checked_at=clock_timestamp()-interval '5 minutes' WHERE checked_at IS NOT NULL`)
		return b.svc.checkHostedWebsites(t.Context(), func(_ context.Context, address string) websitecheck.Result {
			if address == ownWebsite {
				return own
			}
			return websitecheck.Failed
		})
	}
	state := func() (result string, down bool) {
		t.Helper()
		if err := b.pool.QueryRow(t.Context(), `SELECT result,down FROM portal_hosted_websites`).Scan(&result, &down); err != nil {
			t.Fatal(err)
		}
		return result, down
	}
	for _, own := range []websitecheck.Result{websitecheck.Failed, websitecheck.Unchecked, websitecheck.Failed} {
		if err := run(own); err == nil {
			t.Error("the log does not say that our own website is silent")
		}
		if result, down := state(); result != "unchecked" || down {
			t.Fatalf("our own fault counted against the website: %s, down %v", result, down)
		}
	}
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m)
	b.client = customer
	if page := mustPage(t, b, codeCustomerPath+"?lang=en"); !strings.Contains(page, "Not checked") || strings.Contains(page, "has not answered") {
		t.Error("the customer is told that their website is down")
	}
	// With an answer from our own website, two failures in a row count as before.
	for range 2 {
		if err := run(websitecheck.Answered); err != nil {
			t.Fatal(err)
		}
	}
	if result, down := state(); result != "failed" || !down {
		t.Fatalf("a real outage gave %s, down %v", result, down)
	}
	if err := run(websitecheck.Failed); err == nil {
		t.Error("the log does not say that our own website is silent")
	}
	if result, down := state(); result != "unchecked" || !down {
		t.Fatalf("our own fault closed a known outage: %s, down %v", result, down)
	}
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, websiteDownSubject)
}

// A run that ends before every website has been checked says so.
func TestHostedWebsiteRunThatStopsEarlyIsReported(t *testing.T) {
	b, _, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	run, stop := context.WithCancel(t.Context())
	defer stop()
	if err := b.svc.checkHostedWebsites(run, func(context.Context, string) websitecheck.Result {
		stop()
		return websitecheck.Unchecked
	}); err == nil {
		t.Error("an unfinished run looks like a finished one")
	}
}

// A run that ends at a slow website keeps the failures it has already seen. The next run then
// goes on with the websites that it did not reach.
func TestHostedWebsiteFailureIsKeptWhenTheRunEnds(t *testing.T) {
	b, _, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	const second = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	q := &queueFixture{browserFixture: b, owner: migrationDB(t), operator: authenticateExistingMember(t, b, "website-operator")}
	q.project(t, second, "private-client-key", time.Now())
	fixtureExec(t, q.owner, `INSERT INTO portal_hosted_websites(request_id,client_id,address)
 SELECT id,client_id,'https://store.example.org/' FROM portal_requests WHERE id=$1`, second)
	run, stop := context.WithCancel(t.Context())
	defer stop()
	asked := 0
	if err := b.svc.checkHostedWebsites(run, func(_ context.Context, address string) websitecheck.Result {
		if address == ownWebsite {
			return websitecheck.Answered
		}
		if asked++; asked == 2 {
			stop()
		}
		return websitecheck.Failed
	}); err == nil || asked != 2 {
		t.Fatalf("the run did not end at the second website: %v after %d", err, asked)
	}
	var kept int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_hosted_websites WHERE result='failed' AND checked_at IS NOT NULL`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatalf("the run kept %d failures, want the one it saw before it ended", kept)
	}
}

func TestHostedWebsiteNeedsMonthlyHosting(t *testing.T) {
	b, _, _ := hostedWebsiteFixture(t)
	form := workNativeForm(t, mustPage(t, b, websiteSetup), "website")
	form.Set("address", fixtureWebsite)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_minor=0`)
	if strings.Contains(mustPage(t, b, websiteSetup), websiteAction) {
		t.Error("website setup was offered without hosting")
	}
	if status, _, _ := b.request(http.MethodPost, websiteAction, form, b.site.URL); status != http.StatusConflict {
		t.Errorf("saving without hosting returned %d", status)
	}
	noWebsiteCheck(t, b)
}

// A lock of its own for each job that runs alone. The same key twice doesn't compile.
var _ = map[int64]string{
	1869820517:                  "migrations",
	mailLock:                    "email",
	invoiceBillingLock:          "invoices",
	launchLock:                  "launch",
	euPrivateLock:               "sales to other EU countries",
	internalRegistrationLock:    "internal registration",
	websiteRunLock:              "website checks",
	introductionCalendarRunLock: "calendar",
	appointmentCalendarLock:     "appointments",
}
