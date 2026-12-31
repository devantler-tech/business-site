package identity

// cspell:words blåbærgård blbrgrd fxadh Knyt gammel

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestHostedDomainInput(t *testing.T) {
	for input, want := range map[string]string{
		"  EXAMPLE.ORG.  ":                       "example.org",
		"blåbærgård.example":                     "xn--blbrgrd-fxadh.example",
		"xn--blbrgrd-fxadh.example":              "xn--blbrgrd-fxadh.example",
		"":                                       "",
		"localhost":                              "",
		"www.example.org":                        "",
		"127.1":                                  "",
		"127.0.0.1":                              "",
		"::1":                                    "",
		"https://example.org":                    "",
		"user@example.org":                       "",
		"example.org:443":                        "",
		"example.org/path":                       "",
		"example.org..":                          "",
		"one..example.org":                       "",
		"bad_label.example.org":                  "",
		strings.Repeat("a", 64) + ".example.org": "",
	} {
		t.Run(input, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"domain": {input}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if domain, ok := parseHostedDomain(r); ok != (want != "") || domain != want {
				t.Errorf("parsed domain %q, valid %t, want %q", domain, ok, want)
			}
		})
	}
}

// setHostedDomainFlag turns on what the domain needs, and gives its own flag the value.
func setHostedDomainFlag(t *testing.T, b *browserFixture, value any) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-hosted-website-check", "portal-hosted-domain"),
		[]any{true, true, true, true, true, true, true, true, true, value})
}

func TestHostedDomainOperatorSavesWithoutStartingWebsiteCheck(t *testing.T) {
	const action = progressOperatorPath + "/hosted-domain"
	const page = progressOperatorPath + "?lang=en"
	b, customer, operator := hostedWebsiteFixture(t)
	b.client = operator
	if strings.Contains(mustPage(t, b, page), "hosted-domain-name") {
		t.Fatal("domain form appeared with the flag missing")
	}
	setHostedDomainFlag(t, b, true)
	var queuedBefore, queuedAfter int
	const queuedMail = `SELECT count(*) FROM portal_operator_mails`
	if err := b.pool.QueryRow(t.Context(), queuedMail).Scan(&queuedBefore); err != nil {
		t.Fatal(err)
	}
	body := mustPage(t, b, page)
	before, after, found := strings.Cut(body, `<h3 id="hosted-domain" tabindex="-1">`)
	domain, _, closed := strings.Cut(after, "</div>")
	if !found || !strings.Contains(before, `href="#hosted-domain"`) ||
		!strings.HasSuffix(strings.TrimSpace(before), "</div>\n<div class=\"project-pane\">") ||
		!closed || strings.Count(domain, "<form ") != 1 || !strings.Contains(domain, action) {
		t.Fatal("the website must link to the domain form in a separate panel")
	}
	form := workNativeForm(t, body, "hosted-domain")
	form.Set("domain", "https://example.org")
	if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("saving a URL returned %d", status)
	}
	form.Set("domain", "EXAMPLE.ORG.")
	if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a domain returned %d", status)
	}
	if read := workNativeForm(t, mustPage(t, b, page), "hosted-domain"); read.Get("domain") != "example.org" {
		t.Fatal("the operator did not see the saved canonical domain")
	}
	noWebsiteCheck(t, b)
	if err := b.pool.QueryRow(t.Context(), queuedMail).Scan(&queuedAfter); err != nil || queuedAfter != queuedBefore {
		t.Fatalf("saving the domain changed the operator mail queue: %d to %d, %v", queuedBefore, queuedAfter, err)
	}

	b.client = customer
	if body := mustPage(t, b, codeCustomerPath+"?lang=en"); strings.Contains(body, "example.org") || strings.Contains(body, "hosted-domain-name") {
		t.Fatal("the operator's domain form or value reached the customer view")
	}
	form.Set("csrf_token", b.csrf(codeTokenPath))
	form.Set("domain", "other.example.org")
	if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status < 400 {
		t.Fatalf("a customer saved a domain: %d", status)
	}
	triageSignIn(t, b, "other-domain-customer", "other-workspace", "client")
	for _, path := range []string{codeCustomerPath, progressOperatorPath} {
		status, body, _ := b.request(http.MethodGet, path, nil, "")
		if status == http.StatusOK || strings.Contains(body, "example.org") {
			t.Fatalf("an unrelated customer reached %s", path)
		}
	}
	b.client = operator
	form = workNativeForm(t, mustPage(t, b, page), "hosted-domain")
	if form.Get("domain") != "example.org" {
		t.Fatal("the denied customer request changed the domain")
	}
	for _, value := range []any{false, "true"} {
		setHostedDomainFlag(t, b, value)
		if strings.Contains(mustPage(t, b, page), "hosted-domain-name") {
			t.Fatal("domain form appeared without a valid true flag")
		}
		if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status != http.StatusNotFound {
			t.Fatalf("disabled domain save returned %d", status)
		}
	}
}

func TestHostedDomainCustomerSeesTheRecords(t *testing.T) {
	const records = codeCustomerPath + "?lang=en"
	b, customer, operator := hostedWebsiteFixture(t)
	setHostedDomainFlag(t, b, true)
	hidden := func(why string) {
		t.Helper()
		b.client = customer
		if body := mustPage(t, b, records); strings.Contains(body, "connect-domain") || strings.Contains(body, "192.0.2.7") {
			t.Fatalf("the customer saw the records %s", why)
		}
	}
	if err := b.svc.EnableHostedAddresses("192.0.2.7"); err != nil {
		t.Fatal(err)
	}
	hidden("before the operator saved a domain")
	b.client = operator
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "hosted-domain")
	form.Set("domain", "blåbærgård.example")
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/hosted-domain", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a domain returned %d", status)
	}
	b.client = customer
	for lang, wants := range map[string][]string{
		"da": {"Knyt blåbærgård.example til din hjemmeside", "Fjern en gammel AAAA-post", "Lad mail og alt andet være."},
		"en": {"Connect blåbærgård.example to your website", "Remove an old AAAA record", "Leave mail and everything else alone."},
	} {
		body := mustPage(t, b, codeCustomerPath+"?lang="+lang)
		for _, want := range append(wants, `id="domain-a" value="192.0.2.7"`, `id="domain-www" value="xn--blbrgrd-fxadh.example"`, `data-copy="domain-www"`) {
			if !strings.Contains(body, want) {
				t.Errorf("the %s page lacks %q", lang, want)
			}
		}
		if strings.Contains(body, "domain-aaaa") {
			t.Errorf("the %s page has an IPv6 record without an address for it", lang)
		}
	}
	if err := b.svc.EnableHostedAddresses("192.0.2.7,2001:db8::7"); err != nil {
		t.Fatal(err)
	}
	if body := mustPage(t, b, records); !strings.Contains(body, `id="domain-aaaa" value="2001:db8::7"`) || strings.Contains(body, "Remove an old AAAA record") {
		t.Error("the page doesn't replace an old AAAA record")
	}
	triageSignIn(t, b, "other-records-customer", "other-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, records, nil, ""); status == http.StatusOK || strings.Contains(body, "192.0.2.7") {
		t.Fatalf("an unrelated customer reached the records: %d", status)
	}
	for _, value := range []any{false, "true"} {
		setHostedDomainFlag(t, b, value)
		hidden("without a valid true flag")
	}
	setHostedDomainFlag(t, b, true)
	b.svc.hostedAddresses.Store(nil)
	hidden("without our address")
}

// A name below the customer's registered domain must never send them to change that domain's own website.
func TestHostedDomainNamesWhatToEnter(t *testing.T) {
	addresses := []netip.Addr{netip.MustParseAddr("192.0.2.7")}
	for domain, want := range map[string][2]string{
		"bakery.dk":           {"@", "www"},
		"bakery.co.uk":        {"@", "www"},
		"bakery.example":      {"@", "www"},
		"shop.bakery.dk":      {"shop", "www.shop"},
		"new.shop.bakery.dk":  {"new.shop", "www.new.shop"},
		"shop.bakery.example": {"shop", "www.shop"},
	} {
		if c := connectDomain(domain, addresses); c.Host != want[0] || c.WWW != want[1] {
			t.Errorf("%s is entered as %q and %q, want %q", domain, c.Host, c.WWW, want)
		}
	}
}
