package identity

// cspell:words hvem

import (
	"strings"
	"testing"
)

func TestOperatorOverviewFindsUnansweredFeedback(t *testing.T) {
	for lang, action := range map[string]string{"en": "Check who needs an answer", "da": "Se hvem der mangler svar"} {
		for _, enabled := range []bool{false, true} {
			var page strings.Builder
			data := pageData{Lang: lang, TriageEnabled: enabled}
			if err := browserPage.ExecuteTemplate(&page, "operator-overview", data); err != nil {
				t.Fatal(err)
			}
			html := page.String()
			inbox := "/portal/operator/requests?lang=" + lang
			if !enabled {
				if strings.Contains(html, "/operator/requests") || !strings.Contains(html, "/operator/customers?lang="+lang) {
					t.Errorf("%s closed inbox should keep workspace actions only", lang)
				}
				continue
			}
			answer := `method="get" action="/portal/operator/requests"`
			if !strings.Contains(html, answer) || !strings.Contains(html, action) ||
				!strings.Contains(html, `name="lang" value="`+lang+`"`) || !strings.Contains(html, `name="offer" value="feedback"`) ||
				!strings.Contains(html, `href="`+inbox+`"`) || strings.Count(html, `<a `) != 1 {
				t.Errorf("%s overview should offer unanswered feedback and all requests", lang)
			}
		}
	}
}
