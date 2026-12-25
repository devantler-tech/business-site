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
		page := html.UnescapeString(mustPage(t, b, path+"?lang="+lang))
		if !strings.Contains(page, want+noticeEndLabel(before, lang)+".") && !strings.Contains(page, want+noticeEndLabel(time.Now(), lang)+".") {
			t.Errorf("the %s form does not say which month the notice allows", lang)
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
	form.Set("deliverables", "A fictional website\n- "+offerings.HostingEnd["da"])
	saveFixtureProposal(t, b, form)
	status, page, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Count(html.UnescapeString(page), missing["en"]) != 1 {
		t.Error("the new version still lacks the text, or the first one no longer does")
	}
	// A reminder, not a hold.
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))
}

func TestOnlyOffersWithHostingNeedTheNotice(t *testing.T) {
	hosted := projectProposal{MonthlyMinor: 9900, Deliverables: "A fictional website"}
	if !hosted.MissingHostingEnd() {
		t.Error("an offer with hosting and no notice passes")
	}
	wrapped := hosted
	wrapped.MonthlyTerms = strings.ReplaceAll(offerings.HostingEnd["en"], ". ", ".\r\n")
	once, meeting := hosted, hosted
	once.MonthlyMinor = 0
	meeting.Service.Kind = proposalServiceAppointment
	for name, offer := range map[string]projectProposal{"wrapped text": wrapped, "one-time price": once, "consultation": meeting} {
		if offer.MissingHostingEnd() {
			t.Errorf("%s: reminded without need", name)
		}
	}
}
