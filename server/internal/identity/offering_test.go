package identity

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestProposalGenerationUsesPublishedPrices proves each published offering
// yields a version the ordinary proposal form accepts unchanged, at the exact
// VAT-inclusive guide prices, and that other requests are never priced.
func TestProposalGenerationUsesPublishedPrices(t *testing.T) {
	want := map[string][2]int64{"website": {600000, 30000}, "app": {1500000, 80000}, "service": {950000, 50000}}
	for product, prices := range want {
		for _, lang := range []string{"en", "da"} {
			d, ok := generatedProposal(product, "  Fictional bakery  ", lang, false)
			if !ok || d.OneTimeMinor != prices[0] || d.MonthlyMinor != prices[1] || d.Currency != "DKK" {
				t.Fatalf("%s/%s generated %+v", product, lang, d)
			}
			if !strings.Contains(d.Scope, ": Fictional bakery\n\n") || !strings.HasPrefix(d.Deliverables, "- ") {
				t.Fatalf("%s/%s scope or deliverables lost the request: %q", product, lang, d.Scope)
			}
			form := url.Values{"submission_key": {"AAAAAAAAAAAAAAAAAAAAAAAAAA"}, "expected_version": {"0"}, "currency": {d.Currency},
				"scope": {d.Scope}, "deliverables": {d.Deliverables}, "one_time_terms": {d.OneTimeTerms}, "monthly_terms": {d.MonthlyTerms},
				"one_time_dkk": {strconv.FormatInt(d.OneTimeDKK(), 10)}, "monthly_dkk": {strconv.FormatInt(d.MonthlyDKK(), 10)}}
			r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			parsed, invalidField := parseProposal(r)
			if invalidField != "" || parsed.Scope != d.Scope || parsed.OneTimeMinor != d.OneTimeMinor || parsed.MonthlyMinor != d.MonthlyMinor || parsed.MonthlyTerms != d.MonthlyTerms {
				t.Fatalf("%s/%s generated version is not a valid proposal form", product, lang)
			}
		}
	}
	if da, _ := generatedProposal("website", "x", "da", false); !strings.Contains(da.OneTimeTerms, "inkl. 25 % moms") {
		t.Fatal("Danish version lacks the Danish VAT note")
	}
	if en, _ := generatedProposal("website", "x", "fr", false); !strings.Contains(en.OneTimeTerms, "25% Danish VAT") {
		t.Fatal("unknown language did not fall back to English")
	}
	if da, _ := generatedProposal("website", "x", "da", false); !strings.Contains(da.OneTimeTerms, "Den første samtale er gratis.") {
		t.Fatal("Danish version lacks the free first consultation")
	}
	if en, _ := generatedProposal("website", "x", "en", false); !strings.Contains(en.OneTimeTerms, "The first consultation is free.") {
		t.Fatal("English version lacks the free first consultation")
	}
	if publishedLaunch.Percent != 25 || publishedLaunch.Limit != 50 || publishedLaunch.AppliesTo != "setup" || !publishedLaunch.RequiresHosting {
		t.Fatalf("launch discount drifted: %+v", publishedLaunch)
	}
	for _, product := range []string{"other", "", "Website"} {
		if _, ok := generatedProposal(product, "x", "en", false); ok {
			t.Fatalf("%q was priced without a published offering", product)
		}
	}
}

func TestGeneratedProposalFollowsTheAdmittedOffer(t *testing.T) {
	b := proposalFixture(t)
	// cspell:words Forslaget valg åbent
	hostingAssumption := map[string]string{
		"en": "The catalogue suggestion includes hosting while the customer’s choice is open.",
		"da": "Forslaget omfatter hosting, mens kundens valg er åbent.",
	}
	monthlyDescription := regexp.MustCompile(`<input id="monthly"[^>]*aria-describedby="monthly-hosting-assumption"`)
	approval := map[string]string{
		"en": "I’ll wait for your approval before starting work on the change or charging the higher price.",
		"da": "Jeg venter på din godkendelse, før jeg går i gang med ændringen",
	}
	for _, pace := range []bool{false, true} {
		if pace {
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
				t.Fatal(err)
			}
		}
		for _, lang := range []string{"en", "da"} {
			status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
			if status != http.StatusOK || strings.Contains(body, html.EscapeString(offerings.PaceHosting[lang])) != pace ||
				strings.Contains(body, html.EscapeString(offerings.Hosting[lang])) == pace ||
				strings.Contains(body, approval[lang]) != pace ||
				!strings.Contains(body, `value="15000"`) || !strings.Contains(body, `value="800"`) {
				t.Fatalf("%s generated proposal does not match the admitted offer (Pace=%t)", lang, pace)
			}
			if !monthlyDescription.MatchString(body) || !strings.Contains(body, hostingAssumption[lang]) {
				t.Fatalf("%s monthly field lacks its explanation of the hosting suggestion", lang)
			}
		}
	}
}

func TestProposalEditorStartsWithEditableCatalogueOrSavedDraft(t *testing.T) {
	b := proposalFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request("GET", path+"?lang="+lang, nil, "")
		want := map[string]string{"en": "15000", "da": "15200"}[lang]
		price := regexp.MustCompile(`<input[^>]*name="one_time_dkk"[^>]*value="` + want + `"[^>]*>`)
		if status != http.StatusOK || strings.Count(body, `action="`+path+`/proposals"`) != 1 || !price.MatchString(body) {
			t.Fatalf("%s detail did not show one editable offer with the expected starting price: %d", lang, status)
		}
		if lang == "da" {
			if !strings.Contains(body, "Adjusted deliverables for the first iteration") {
				t.Fatal("the latest draft's edited deliverables were lost")
			}
			if strings.Contains(body, "monthly-hosting-assumption") {
				t.Fatal("the saved draft presents its price as an initial hosting suggestion")
			}
			break
		}
		field := regexp.MustCompile(`(?s)<textarea[^>]*name="scope"[^>]*>([^<]+)</textarea>`).FindStringSubmatch(body)
		if len(field) != 2 || !strings.Contains(field[1], "Fictional proposal request") {
			t.Fatal("the request title did not prefill the editable scope")
		}
		f := proposalForm(t, b)
		f.Set("scope", html.UnescapeString(field[1]))
		f.Set("deliverables", "Adjusted deliverables for the first iteration")
		f.Set("one_time_dkk", "15200")
		f.Set("monthly_dkk", "800")
		f.Set("service_kind", "software")
		if status, _, _ := b.request("POST", path+"/proposals", f, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the adjusted draft was refused: %d", status)
		}
	}
	if _, err := b.pool.Exec(b.f.ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES('BBBBBBBBBBBBBBBBBBBBBBBBBB','private-client-key','BBBBBBBBBBBBBBBBBBBBBBBBBB','other','Fictional other request','Something else')`); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", "/portal/operator/requests/BBBBBBBBBBBBBBBBBBBBBBBBBB", nil, "")
	price := regexp.MustCompile(`<input[^>]*name="one_time_dkk"[^>]*value=""[^>]*>`)
	if status != http.StatusOK || !price.MatchString(body) {
		t.Fatal("a request outside the published offerings was given a generated price")
	}
}

func TestProposalEditorFollowsExplicitHostingChoice(t *testing.T) {
	b := proposalFixture(t)
	for _, choice := range []struct {
		id, hosting, monthly string
		includesHosting      bool
	}{
		{"BBBBBBBBBBBBBBBBBBBBBBBBBB", "standalone", "0", false},
		{"CCCCCCCCCCCCCCCCCCCCCCCCCC", "include", "800", true},
	} {
		t.Run(choice.hosting, func(t *testing.T) {
			if _, err := b.pool.Exec(t.Context(), `
 INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,request_hosting)
	VALUES($1,'private-client-key',$1,'app','Fictional project','Synthetic brief',$2)`, choice.id, choice.hosting); err != nil {
				t.Fatal(err)
			}
			status, body, _ := b.request("GET", "/portal/operator/requests/"+choice.id+"?lang=en", nil, "")
			monthly := regexp.MustCompile(`<input[^>]*name="monthly_dkk"[^>]*value="` + choice.monthly + `"[^>]*>`)
			if status != http.StatusOK || !monthly.MatchString(body) || strings.Contains(body, html.EscapeString(offerings.Hosting["en"])) != choice.includesHosting {
				t.Fatalf("starting price or terms did not follow the hosting choice: %d", status)
			}
			if strings.Contains(body, "monthly-hosting-assumption") {
				t.Fatal("the offer presents an explicit hosting choice as open")
			}
		})
	}
}

func TestProposalEditorStartsFromTheCurrentRequestRevision(t *testing.T) {
	former := projectProposal{Version: 1, RequestRevision: 0, Scope: "Earlier scope"}
	current := projectProposal{Version: 2, RequestRevision: 1, Scope: "Updated scope"}
	page := triagePageData{
		Requests: []projectRequest{{Revision: 1}}, Proposals: []projectProposal{former},
		GeneratedOK: true, Generated: projectProposal{Scope: "New suggestion"},
	}
	if got := page.DraftProposal(); got == nil || got.Scope != "New suggestion" {
		t.Fatal("an earlier draft displaced the current suggestion")
	}
	page.Reissue = &former
	page.Proposals = []projectProposal{current, former}
	if got := page.DraftProposal(); got == nil || got.Scope != current.Scope {
		t.Fatal("opening an old quote displaced the current draft")
	}
}

func TestProposalEditorUsesTheRevisedBriefInTheSignedInJourney(t *testing.T) {
	b := sharingFixture(t)
	customerPath := "/portal/requests/" + proposalRequestID + "/edit"
	triageSignIn(t, b, "revision-customer", "private-client-key", "client")
	edit := revisionForm(t, b, customerPath)
	if status, _, _ := b.request(http.MethodPost, customerPath, edit, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("customer could not revise the brief: %d", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	path := "/portal/operator/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	form := workNativeForm(t, body, "proposals")
	scope := regexp.MustCompile(`(?s)<textarea[^>]*name="scope"[^>]*>([^<]+)</textarea>`).FindStringSubmatch(body)
	if status != http.StatusOK || len(scope) != 2 || !strings.Contains(scope[1], edit.Get("title")) ||
		form.Get("request_revision") != "1" || form.Get("expected_version") != "1" {
		t.Fatalf("editor does not start from the revised brief and current offer version: %d", status)
	}
	draft := proposalForm(t, b)
	draft.Set("request_revision", form.Get("request_revision"))
	draft.Set("scope", html.UnescapeString(scope[1]))
	if status, _, _ := b.request(http.MethodPost, path+"/proposals", draft, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("operator could not save a new offer based on the revised brief: %d", status)
	}
}

func TestProposalRecordsTheReviewedCataloguePrices(t *testing.T) {
	b := proposalFixture(t)
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_requests
 SET request_hosting='include',request_pace='pace-slow',request_addons=ARRAY['contact-form','news']
 WHERE id=$1`, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	request := "/portal/operator/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, request+"?lang=en", nil, "")
	if status != http.StatusOK {
		t.Fatalf("operator offer editor returned %d", status)
	}
	starting := workNativeForm(t, body, "proposals")
	if !strings.Contains(body, "<dt>Contact form</dt><dd>1,500 DKK once</dd>") ||
		!strings.Contains(body, "<dt>Slow Pace</dt><dd>500 DKK per month</dd>") ||
		!strings.Contains(body, "<dt>One-time total with options</dt><dd>16,500 DKK</dd>") ||
		!strings.Contains(body, "<dt>Monthly total with options</dt><dd>1,300 DKK</dd>") ||
		strings.Contains(body, ">2,500 DKK once</dd>") ||
		!strings.Contains(body, `name="one_time_dkk" type="number" min="0" max="10000000" step="1" value="15000"`) ||
		!strings.Contains(body, `name="monthly_dkk" type="number" min="0" max="10000000" step="1" value="800"`) {
		t.Fatal("the editor did not show only eligible requested option prices beside unchanged starting totals")
	}
	if status, danish, _ := b.request(http.MethodGet, request+"?lang=da", nil, ""); status != http.StatusOK ||
		!strings.Contains(danish, "<dt>Kontaktformular</dt><dd>1.500 DKK i alt</dd>") ||
		!strings.Contains(danish, "500 DKK pr. måned") ||
		!strings.Contains(danish, "<dt>Engangspris med tilvalg</dt><dd>16.500 DKK</dd>") ||
		!strings.Contains(danish, "<dt>Månedspris med tilvalg</dt><dd>1.300 DKK</dd>") {
		t.Fatal("the option prices were not localized in the Danish editor")
	}
	suggestion := starting.Get("catalogue_price_key")
	if len(suggestion) != 64 {
		t.Fatal("the starting price has no reference to the catalogue shown to the operator")
	}
	form := proposalForm(t, b)
	form.Set("catalogue_price_key", strings.Repeat("a", 64))
	if status, _, _ := b.request(http.MethodPost, request+"/proposals", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("an unrecognized starting price was accepted: %d", status)
	}
	form.Set("catalogue_price_key", suggestion)
	form.Set("one_time_dkk", "15200")
	form.Set("monthly_dkk", "850")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, request+"/proposals", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("saving or retrying the adjusted offer returned %d", status)
		}
	}
	form.Del("catalogue_price_key")
	if status, _, _ := b.request(http.MethodPost, request+"/proposals", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("retry could drop an already recorded starting price: %d", status)
	}
	var count int
	var baselineOne, baselineMonthly, savedOne, savedMonthly int64
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*),max(catalogue_one_time_minor),max(catalogue_monthly_minor),max(one_time_minor),max(monthly_minor)
 FROM portal_proposals WHERE request_id=$1`, proposalRequestID).Scan(&count, &baselineOne, &baselineMonthly, &savedOne, &savedMonthly); err != nil {
		t.Fatal(err)
	}
	if count != 1 || baselineOne != 1500000 || baselineMonthly != 80000 || savedOne != 1520000 || savedMonthly != 85000 {
		t.Fatal("the offer ledger lost the catalogue baseline, the operator's adjustments, or retry identity")
	}
	sharingFlags(t, b, true, true, true, true, true)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	assertClientProposal(t, b, "15,200 DKK", suggestion)
	assertClientProposal(t, b, "850 DKK", "15,000 DKK")
	assertClientProposal(t, b, "15,200 DKK", "16,500 DKK")
}

func TestProposalEditsKeepTheOriginalCataloguePrices(t *testing.T) {
	b := proposalFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID
	first := proposalForm(t, b)
	key := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "proposals").Get("catalogue_price_key")
	if key == "" {
		t.Fatal("the generated offer has no catalogue reference")
	}
	first.Set("catalogue_price_key", key)
	first.Set("one_time_dkk", "15200")
	first.Set("monthly_dkk", "850")
	saveFixtureProposal(t, b, first)

	// The admitted offer profile is part of the current catalogue fingerprint.
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "da"} {
		page := mustPage(t, b, path+"?lang="+lang)
		form := workNativeForm(t, page, "proposals")
		if form.Get("catalogue_price_key") != key {
			t.Fatalf("%s editor lost the first version's price reference", lang)
		}
		if !strings.Contains(page, `id="one-time-reference"`) || !strings.Contains(page, `id="monthly-reference"`) ||
			!strings.Contains(page, dkk(lang, 15000)) || !strings.Contains(page, "800 DKK") {
			t.Fatalf("%s editor did not show the original catalogue prices", lang)
		}
	}
	second := proposalForm(t, b)
	second.Set("catalogue_price_key", key)
	second.Set("one_time_dkk", "15800")
	second.Set("monthly_dkk", "900")
	for range 2 {
		saveFixtureProposal(t, b, second)
	}
	var savedKey string
	var oneTime, monthly, editedOneTime, editedMonthly int64
	if err := b.pool.QueryRow(t.Context(), `SELECT catalogue_price_key,catalogue_one_time_minor,
 catalogue_monthly_minor,one_time_minor,monthly_minor FROM portal_proposals WHERE request_id=$1 AND version=2`,
		proposalRequestID).Scan(&savedKey, &oneTime, &monthly, &editedOneTime, &editedMonthly); err != nil {
		t.Fatal(err)
	}
	if savedKey != key || oneTime != 1500000 || monthly != 80000 || editedOneTime != 1580000 || editedMonthly != 90000 {
		t.Fatal("the second version did not preserve the original prices alongside the adjusted prices")
	}

	editPath := "/portal/requests/" + proposalRequestID + "/edit"
	triageSignIn(t, b, "catalogue-revision-client", "private-client-key", "client")
	if status, _, _ := b.request(http.MethodPost, editPath, revisionForm(t, b, editPath), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("customer revision returned %d", status)
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	revised := proposalForm(t, b)
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "proposals")
	newKey := form.Get("catalogue_price_key")
	if newKey == "" || newKey == key || form.Get("request_revision") != "1" {
		t.Fatal("a revised customer request reused the previous revision's starting price reference")
	}
	revised.Set("request_revision", "1")
	revised.Set("catalogue_price_key", key)
	if status, _, _ := b.request(http.MethodPost, path+"/proposals", revised, b.site.URL); status != http.StatusConflict {
		t.Fatalf("obsolete price reference on the new revision returned %d", status)
	}
	revised.Set("catalogue_price_key", newKey)
	saveFixtureProposal(t, b, revised)
}
