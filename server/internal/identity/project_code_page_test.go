package identity

// cspell:words hente koden overdraget udeladt

import (
	"html"
	"strings"
	"testing"
	"time"
)

func TestStoppedProjectCodeWithoutDelivery(t *testing.T) {
	stopped := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	until := stopped.AddDate(0, 0, 30)
	for _, lang := range []string{"en", "da"} {
		page := requestPageData{
			pageData: pageData{Lang: lang, RequestsEnabled: true}, View: "receipt",
			Request:     projectRequest{ID: proposalRequestID, Ordered: true},
			Order:       &projectOrder{Withdrawn: &stopped},
			CodeOffered: true,
		}
		render := func() string {
			t.Helper()
			var out strings.Builder
			if err := browserPage.ExecuteTemplate(&out, "requests.html", page); err != nil {
				t.Fatal(err)
			}
			return html.UnescapeString(out.String())
		}
		page.Progress.CodeHandoff = &projectCodeHandoff{State: "omitted", IncludeWork: true, Until: &until}
		body := render()
		if strings.Count(body, codeOffer) != 1 || strings.Contains(body, `id="project-feedback"`) {
			t.Errorf("%s: a stopped project should offer its code without asking for delivery feedback", lang)
		}
		if !strings.Contains(body, "<code>unfinished</code>") || !strings.Contains(body, danishTime(until, lang)) ||
			strings.Contains(body, "omitted") || strings.Contains(body, "project-code-handoff") {
			t.Errorf("%s: show the folders and collection date without the operator's status", lang)
		}
		page.CodeOffered = false
		if body = render(); strings.Contains(body, codeOffer) || strings.Contains(body, danishTime(until, lang)) {
			t.Errorf("%s: handover status alone must never offer a download", lang)
		}
		page.CodeOffered, page.Progress.CodeHandoff = true, nil
		page.Progress.Handoff = &projectHandoff{Outcome: "complete", At: stopped}
		if body = render(); !strings.Contains(body, codeOffer) || strings.Contains(body, "<code>unfinished</code>") {
			t.Errorf("%s: the original download changed with handover switched off", lang)
		}
	}
}

func TestOperatorCodeHandoff(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		page := triagePageData{pageData: pageData{Lang: lang}, Detail: true, Requests: []projectRequest{{ID: proposalRequestID, Ordered: true}}}
		for _, tc := range []struct{ state, en, da string }{
			{"missing-repository", "Record the repository", "Gem projektets repository"},
			{"pending", "Check the payment", "Kontrollér betalingen"},
			{"unavailable", "Check access", "Kontrollér adgangen"},
			{"ready", "ready to download", "klar til at hente"},
			{"omitted", "left out", "udeladt"},
			{"collected", "Code handed over", "Koden er overdraget"},
			{"", "", ""},
		} {
			page.Progress.CodeHandoff = nil
			if tc.state != "" {
				page.Progress.CodeHandoff = &projectCodeHandoff{State: tc.state}
			}
			var out strings.Builder
			if err := browserPage.ExecuteTemplate(&out, "triage.html", page); err != nil {
				t.Fatal(err)
			}
			want := tc.en
			if lang == "da" {
				want = tc.da
			}
			body := out.String()
			if strings.Contains(body, `id="project-code-handoff"`) != (tc.state != "") || !strings.Contains(body, want) ||
				strings.Contains(body, `id="project-repository"`) != (tc.state == "missing-repository") ||
				strings.Contains(body, codeOffer) || strings.Contains(body, `id="project-news"`) {
				t.Errorf("%s/%s: expected one operator handover status and no customer download", lang, tc.state)
			}
		}
	}
}
