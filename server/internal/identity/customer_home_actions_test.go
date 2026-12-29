package identity

// cspell:words følge

import (
	"strings"
	"testing"
)

func TestCustomerHomeShowsEachTaskOnce(t *testing.T) {
	for lang, guidance := range map[string]string{
		"en": "Tell us about your project. You can follow it under Requests.",
		"da": "Fortæl os om dit projekt. Du kan følge det under Forespørgsler.",
	} {
		page := pageData{Lang: lang, RequestsEnabled: true, ClientTasks: clientTaskNavigation{Area: "home", Requests: true}}
		render := func() string {
			t.Helper()
			var out strings.Builder
			if err := browserPage.ExecuteTemplate(&out, "client-home", page); err != nil {
				t.Fatal(err)
			}
			return out.String()
		}
		newLink := `href="/portal/requests/new?lang=` + lang + `"`
		empty := render()
		if !strings.Contains(empty, guidance) || !strings.Contains(empty, `class="button" `+newLink) {
			t.Errorf("%s first visit lacks a starting point", lang)
		}
		offer := homeRequestSummary{ID: "first", Title: "Studio"}
		page.NextOffer = &homeOfferAction{ID: offer.ID, Title: offer.Title}
		page.RecentRequests = []homeRequestSummary{offer}
		body := render()
		if strings.Count(body, "Studio") != 1 || strings.Contains(body, "home-requests-heading") || strings.Contains(body, guidance) {
			t.Errorf("%s single offer repeated or followed by empty history", lang)
		}
		project := homeRequestSummary{ID: "second", Title: "Workshop", ProjectProgress: true, Stage: progressAwaitInput.Label(lang)}
		page.RecentRequests = []homeRequestSummary{project, offer}
		for _, featured := range []bool{true, false} {
			if !featured {
				page.NextOffer = nil
			}
			body = render()
			progress := strings.Index(body, "?lang="+lang+"#project-progress")
			if strings.Count(body, `href="/portal/requests/first?lang=`+lang+`"`) != 1 ||
				strings.Contains(body, `href="/portal/requests?lang=`+lang+`"`) ||
				progress < 0 || !strings.Contains(body, project.Stage) || strings.Count(body, newLink) != 1 ||
				strings.Index(body, newLink) < progress || strings.Contains(body, `class="button" `+newLink) {
				t.Errorf("%s expected work and status before a single secondary new request link, featured=%t", lang, featured)
			}
		}
		page.RequestsEnabled = false
		page.RecentRequests = nil
		if body := render(); strings.Contains(body, guidance) || strings.Contains(body, newLink) {
			t.Errorf("%s requests closed", lang)
		}
	}
}
