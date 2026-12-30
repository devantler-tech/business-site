package identity

// cspell:words lovgivning opgaver offentliggjorte grænsen nået

import (
	"strings"
	"testing"
)

func TestProgressQuestionPortalOneWorkList(t *testing.T) {
	for lang, labels := range map[string][]string{
		"en": {"Work that needs your attention", "Law or personal data", "The live page could not be verified.", "The agent has reached the limit of three questions."},
		"da": {"Opgaver, du skal se på", "Lovgivning eller personoplysninger", "Den offentliggjorte side kunne ikke bekræftes.", "Grænsen på tre spørgsmål er nået."},
	} {
		page := triagePageData{
			pageData:   pageData{Lang: lang},
			InboxStops: []inboxStop{{Request: proposalRequestID, Title: "<b>Bakery</b>", Reason: "legal"}},
			Deliveries: []deliveryView{{Request: proposalRequestID, Title: "Menu", State: "stopped", Reason: "website"}},
			Questions: questionHistory{Operator: true, Rows: []questionView{
				{Request: proposalRequestID, Title: "Photo", State: "limit"},
				{Request: proposalRequestID, Title: "Answered", State: "answered", Answer: "Private answer"},
			}},
		}
		var out strings.Builder
		if err := browserPage.ExecuteTemplate(&out, "triage.html", page); err != nil {
			t.Fatal(err)
		}
		_, section, found := strings.Cut(out.String(), `id="work-attention"`)
		section, _, _ = strings.Cut(section, "</section>")
		if !found || strings.Count(section, "<ul>") != 1 || strings.Count(section, "<h2") != 1 || strings.Count(section, "</li>") != 3 {
			t.Fatalf("expected one %s work list with three items", lang)
		}
		for _, label := range append(labels, "&lt;b&gt;Bakery&lt;/b&gt;", "#work-delivery", "#work-questions") {
			if !strings.Contains(section, label) {
				t.Errorf("missing %q", label)
			}
		}
		if strings.Contains(section, "Private answer") || strings.Contains(section, "<b>Bakery</b>") {
			t.Fatal("the work list exposed a private answer or raw title")
		}
	}
}

func TestWorkReviewInboxShowsOnlyCurrentStops(t *testing.T) {
	r := newReport(t, false)
	request := r.review(t, "Review the bakery records.", "feature", "legal")
	inbox := func() bool {
		body := mustPage(t, r.browserFixture, "/portal/operator/requests?lang=en")
		if strings.Contains(body, "Only the agreed website.") {
			t.Fatal("private note in the inbox")
		}
		return strings.Contains(body, request+"?lang=en#work-attention") && strings.Contains(body, "Law or personal data")
	}
	if !inbox() {
		t.Fatal("maintainer stop missing from the inbox")
	}
	setEligibilityFlags(t, r.browserFixture, without(paceQueueFlags(), "portal-pace-unattended"))
	if inbox() {
		t.Fatal("stop visible while its switch is off")
	}
	setEligibilityFlags(t, r.browserFixture, paceQueueFlags())
	r.answer(t, request, r.latest(t, request, nil), nil, "recorded")
	if inbox() {
		t.Fatal("answered stop still needs attention")
	}
}
