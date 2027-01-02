package identity

import (
	"html"
	"net/http"
	"strings"
	"testing"
	"time"
)

// cspell:words Opsiger tidligste februar varslet standardteksten sidste måned Tilbuddet mangler teksten hvordan hostingen ophører

// TestNoticeSentTodayEndsHostingAfterNextMonth counts in Copenhagen's calendar.
func TestNoticeSentTodayEndsHostingAfterNextMonth(t *testing.T) {
	for sent, want := range map[string][2]string{
		"2027-01-20T12:00:00Z": {"February 2027", "februar 2027"},
		"2027-01-31T12:00:00Z": {"February 2027", "februar 2027"}, // February has no 31st
		"2027-01-31T23:30:00Z": {"March 2027", "marts 2027"},      // already 1 February in Copenhagen
		"2027-12-31T12:00:00Z": {"January 2028", "januar 2028"},
	} {
		at, err := time.Parse(time.RFC3339, sent)
		if err != nil {
			t.Fatal(err)
		}
		if en, da := noticeEndLabel(at, "en"), noticeEndLabel(at, "da"); en != want[0] || da != want[1] {
			t.Errorf("notice sent %s ends %q and %q, want %q", sent, en, da, want)
		}
	}
}

// TestEndFormRemindsOfTheNoticePeriod covers the operator's form. The current month
// stays possible, because the customer may have asked for the end.
func TestEndFormRemindsOfTheNoticePeriod(t *testing.T) {
	b, _, _ := danishOrderFixture(t)
	operatorEndForm(t, b, "notice-operator")
	path := "/portal/operator/requests/" + proposalRequestID
	for lang, want := range map[string]string{
		"en": "With notice sent today, the earliest last month is ",
		"da": "Sendes varslet i dag, er den tidligste sidste måned ",
	} {
		before := time.Now()
		page := html.UnescapeString(mustPage(t, b, path+"?lang="+lang+"&end=hosting"))
		if !strings.Contains(page, want+noticeEndLabel(before, lang)+".") && !strings.Contains(page, want+noticeEndLabel(time.Now(), lang)+".") {
			t.Errorf("the %s form does not say which month the notice allows", lang)
		}
		if !strings.Contains(page, `value="`+monthPeriod(firstOfNextMonth(before))+`"`) &&
			!strings.Contains(page, `value="`+monthPeriod(firstOfNextMonth(time.Now()))+`"`) {
			t.Errorf("the %s form should suggest the notice month", lang)
		}
		if current := monthPeriod(currentMonth(before)); !strings.Contains(page, `min="`+current+`"`) && !strings.Contains(page, `min="`+monthPeriod(currentMonth(time.Now()))+`"`) {
			t.Errorf("the %s form no longer accepts the current month", lang)
		}
	}
}

// TestOperatorSeesWhenAnOfferLacksTheNotice covers offers written by hand.
func TestOperatorSeesWhenAnOfferLacksTheNotice(t *testing.T) {
	b := sharingFixture(t)
	path := "/portal/operator/requests/" + proposalRequestID
	missing := map[string]string{
		"en": "This offer lacks the standard text on how hosting ends.",
		"da": "Tilbuddet mangler standardteksten om, hvordan hostingen ophører.",
	}
	for lang, notice := range missing {
		page := html.UnescapeString(mustPage(t, b, path+"?lang="+lang))
		if !strings.Contains(page, notice) || !strings.Contains(page, offerings.HostingEnd[lang]) || !strings.Contains(page, "reissue=1#deliverables") {
			t.Errorf("the %s page does not say what the offer lacks", lang)
		}
	}
	form := proposalForm(t, b)
	form.Set("scope", "A fictional second iteration")
	form.Set("deliverables", "A fictional website\n- "+offerings.HostingEnd["da"])
	saveFixtureProposal(t, b, form)
	status, page, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Count(html.UnescapeString(page), missing["en"]) != 1 {
		t.Error("the new version still lacks the text, or the first one no longer does")
	}
	// The link under version 1 opens version 1, not the newest one.
	if draft := mustPage(t, b, path+"?lang=en&reissue=1"); !strings.Contains(draft, ">A fictional first iteration</textarea>") {
		t.Error("the link opens another version")
	}
	// A reminder, not a hold. It is gone once that version has been shared.
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "1", "share"))
	if shared := html.UnescapeString(mustPage(t, b, path+"?lang=en")); strings.Contains(shared, missing["en"]) {
		t.Error("a shared version is still described as not shared")
	}
}

func TestOnlyOffersWithHostingNeedTheNotice(t *testing.T) {
	hosted := projectProposal{MonthlyMinor: 9900, Deliverables: "A fictional website"}
	if !hosted.MissingHostingEnd() {
		t.Error("an offer with hosting and no notice passes")
	}
	wrapped := hosted
	wrapped.MonthlyTerms = strings.ReplaceAll(offerings.HostingEnd["en"], ". ", ".\r\n")
	setup, once, meeting := hosted, hosted, hosted
	setup.OneTimeTerms = offerings.HostingEnd["da"]
	once.MonthlyMinor = 0
	meeting.Service.Kind = proposalServiceAppointment
	for name, offer := range map[string]projectProposal{"wrapped text": wrapped, "text in the one-time terms": setup, "one-time price": once, "consultation": meeting} {
		if offer.MissingHostingEnd() {
			t.Errorf("%s: reminded without need", name)
		}
	}
}

// TestAgentViewKeepsTheHostingEndResult: the read-only view replaces the offer's text,
// so a check made afterwards would describe every offer as incomplete.
func TestAgentViewKeepsTheHostingEndResult(t *testing.T) {
	complete := projectProposal{Version: 1, MonthlyMinor: 9900, Deliverables: offerings.HostingEnd["en"]}
	lacking := projectProposal{Version: 2, MonthlyMinor: 9900, Deliverables: "A fictional website"}
	page := triagePageData{Requests: []projectRequest{{}}, Proposals: []projectProposal{lacking, complete}}
	page.HostingEndMissing = page.offersWithoutHostingEnd()
	model, err := redactAgentModel(page)
	if err != nil {
		t.Fatal(err)
	}
	redacted, ok := model.(triagePageData)
	if !ok {
		t.Fatalf("unexpected model %T", model)
	}
	if redacted.Proposals[1].Deliverables == complete.Deliverables {
		t.Fatal("the offer's text was not replaced, so this proves nothing")
	}
	if redacted.HostingEndMissing[1] || !redacted.HostingEndMissing[2] {
		t.Errorf("the read-only view reports %v", redacted.HostingEndMissing)
	}
}
