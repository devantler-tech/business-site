package identity

// cspell:words tjekket ikke endnu peger sikre forbindelse klar virker

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

type domainAnswers map[string]websitecheck.DomainState

// checkDueDomains runs the job twice, as two replicas would, and counts the names it asked for.
func checkDueDomains(t *testing.T, b *browserFixture, answers domainAnswers) int {
	t.Helper()
	asked := 0
	for range 2 {
		if err := b.svc.checkHostedDomains(t.Context(), func(_ context.Context, name string, ours []netip.Addr) websitecheck.DomainState {
			asked++
			if len(ours) != 1 || ours[0].String() != "192.0.2.7" {
				t.Errorf("checked against %v", ours)
			}
			state, expected := answers[name]
			if !expected {
				t.Errorf("checked %q", name)
			}
			return state
		}); err != nil {
			t.Fatal(err)
		}
	}
	return asked
}

func nextDomainCheck(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosted_domains SET checked_at=clock_timestamp()-interval '5 minutes' WHERE checked_at IS NOT NULL`)
}

func saveHostedDomain(t *testing.T, b *browserFixture, domain string) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "hosted-domain")
	form.Set("domain", domain)
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/hosted-domain", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a domain returned %d", status)
	}
}

func domainStateLine(name, text string) string {
	return "<li><strong>" + name + "</strong> " + text + "</li>"
}

// connectedDomainFixture has a saved domain and our address, and nothing checked yet.
func connectedDomainFixture(t *testing.T) (*browserFixture, *http.Client, *http.Client) {
	t.Helper()
	b, customer, operator := hostedWebsiteFixture(t)
	setHostedDomainFlag(t, b, true)
	if err := b.svc.EnableHostedAddresses("192.0.2.7"); err != nil {
		t.Fatal(err)
	}
	b.client = operator
	saveHostedDomain(t, b, "bakery.example")
	return b, customer, operator
}

func TestHostedDomainShowsTheStateOfEachName(t *testing.T) {
	b, customer, operator := connectedDomainFixture(t)
	shows := func(client *http.Client, path, lang, bare, www string) {
		t.Helper()
		b.client = client
		body := mustPage(t, b, path+"?lang="+lang)
		for _, want := range []string{domainStateLine("bakery.example", bare), domainStateLine("www.bakery.example", www)} {
			if !strings.Contains(body, want) {
				t.Errorf("%s in %s lacks %q", path, lang, want)
			}
		}
	}
	shows(customer, codeCustomerPath, "da", "ikke tjekket", "ikke tjekket")
	for _, step := range []struct {
		bare, www        websitecheck.DomainState
		english, danish  string
		englishW, danskW string
	}{
		{websitecheck.DomainElsewhere, websitecheck.DomainUnchecked, "doesn’t point to us yet", "peger ikke på os endnu", "not checked", "ikke tjekket"},
		{websitecheck.DomainWaiting, websitecheck.DomainElsewhere, "points to us, and we are setting up the secure connection", "peger på os, og vi gør den sikre forbindelse klar", "doesn’t point to us yet", "peger ikke på os endnu"},
		{websitecheck.DomainWorks, websitecheck.DomainWorks, "works", "virker", "works", "virker"},
	} {
		nextDomainCheck(t)
		if asked := checkDueDomains(t, b, domainAnswers{"bakery.example": step.bare, "www.bakery.example": step.www}); asked != 2 {
			t.Fatalf("one interval asked for %d names", asked)
		}
		shows(customer, codeCustomerPath, "en", step.english, step.englishW)
		shows(customer, codeCustomerPath, "da", step.danish, step.danskW)
		shows(operator, progressOperatorPath, "en", step.english, step.englishW)
	}
	saveHostedDomain(t, b, "bakery.example")
	shows(operator, progressOperatorPath, "en", "works", "works")
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosted_domains SET checked_at=clock_timestamp()-interval '11 minutes'`)
	shows(customer, codeCustomerPath, "en", "not checked", "not checked")

	b.client = operator
	checkDueDomains(t, b, domainAnswers{"bakery.example": websitecheck.DomainWorks, "www.bakery.example": websitecheck.DomainWorks})
	saveHostedDomain(t, b, "other.example")
	if body := mustPage(t, b, progressOperatorPath+"?lang=en"); !strings.Contains(body, domainStateLine("other.example", "not checked")) {
		t.Error("another domain took over the old one's state")
	}
	triageSignIn(t, b, "other-state-customer", "other-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, codeCustomerPath+"?lang=en", nil, ""); status == http.StatusOK || strings.Contains(body, "other.example") {
		t.Fatalf("an unrelated customer reached the state: %d", status)
	}
}

func TestHostedDomainCheckNeedsTheFlagOurAddressAndTheSameDomain(t *testing.T) {
	b, _, _ := connectedDomainFixture(t)
	addresses := b.svc.hostedAddresses.Load()
	b.svc.hostedAddresses.Store(nil)
	if asked := checkDueDomains(t, b, nil); asked != 0 {
		t.Error("checked a domain without our address")
	}
	b.svc.hostedAddresses.Store(addresses)
	setHostedDomainFlag(t, b, false)
	if asked := checkDueDomains(t, b, nil); asked != 0 {
		t.Error("checked a domain with the flag off")
	}
	setHostedDomainFlag(t, b, true)
	owner := migrationDB(t)
	if err := b.svc.checkHostedDomains(t.Context(), func(_ context.Context, name string, _ []netip.Addr) websitecheck.DomainState {
		if name == "bakery.example" {
			fixtureExec(t, owner, `UPDATE portal_hosted_domains SET domain='late.example'`)
		}
		return websitecheck.DomainWorks
	}); err != nil {
		t.Fatal(err)
	}
	var untouched bool
	if err := b.pool.QueryRow(t.Context(), `SELECT domain='late.example' AND state='unchecked' AND checked_at IS NULL FROM portal_hosted_domains`).Scan(&untouched); err != nil || !untouched {
		t.Fatal("a late result described the replacement", err)
	}
}

func TestHostedDomainStatesNeedATime(t *testing.T) {
	b, _, _ := connectedDomainFixture(t)
	for _, invalid := range []string{
		`UPDATE portal_hosted_domains SET state='works'`,
		`UPDATE portal_hosted_domains SET checked_at=now(),www_state='ready'`,
	} {
		_, err := b.pool.Exec(t.Context(), invalid)
		refused(t, "23514", invalid, err)
	}
}

func TestHostedDomainEmailsTheCustomerOnceWhenBothNamesWork(t *testing.T) {
	b, _, operator := connectedDomainFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET language='en'`)
	m := mailFixture(t, b)
	works, elsewhere := websitecheck.DomainWorks, websitecheck.DomainElsewhere
	both := func(name string) domainAnswers { return domainAnswers{name: works, "www." + name: works} }
	for _, step := range []struct {
		answers domainAnswers
		want    int
	}{
		{domainAnswers{"bakery.example": works, "www.bakery.example": elsewhere}, 0},
		{both("bakery.example"), 1},
		{both("bakery.example"), 1},
		{domainAnswers{"bakery.example": elsewhere, "www.bakery.example": elsewhere}, 1},
		{both("bakery.example"), 1},
	} {
		nextDomainCheck(t)
		checkDueDomains(t, b, step.answers)
		sent := progressMails(t, b, m)
		if len(sent) != step.want {
			t.Fatalf("after %v: %d emails, want %d", step.answers, len(sent), step.want)
		}
		for _, message := range sent {
			if message.To != "client@example.invalid" || message.Subject != "Your domain works" ||
				!strings.Contains(message.Body, "/requests/"+proposalRequestID+"?lang=en#hosted-website\n") || strings.Contains(message.Body, "bakery") {
				t.Errorf("unexpected email %+v", message)
			}
		}
	}
	b.client = operator
	saveHostedDomain(t, b, "other.example")
	checkDueDomains(t, b, both("other.example"))
	saveHostedDomain(t, b, "third.example")
	if sent := progressMails(t, b, m); len(sent) != 1 {
		t.Fatalf("a replaced domain was announced: %d emails", len(sent))
	}
	checkDueDomains(t, b, both("third.example"))
	if sent := progressMails(t, b, m); len(sent) != 2 {
		t.Fatalf("the new domain gave %d emails in all, want 2", len(sent))
	}
	saveHostedDomain(t, b, "fourth.example")
	checkDueDomains(t, b, both("fourth.example"))
	for _, step := range []struct {
		on   bool
		want int
	}{{false, 2}, {true, 3}} {
		setHostedDomainFlag(t, b, step.on)
		if sent := progressMails(t, b, m); len(sent) != step.want {
			t.Fatalf("with domains on=%t: %d emails, want %d", step.on, len(sent), step.want)
		}
	}
}
