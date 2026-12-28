package identity

import (
	"strings"
	"testing"
	"time"
)

// A customer who has ordered sees where to send the material the project needs (#1713).
func TestOrderPageSaysWhereToSendMaterial(t *testing.T) {
	now := time.Now()
	const link = `href="mailto:ned@devantler.tech?subject=`
	for _, lang := range []string{"da", "en"} {
		want := map[string]string{"da": "Har projektet brug for logo, tekst eller billeder fra dig?", "en": "Does your project need a logo, text or images from you?"}[lang]
		for _, example := range []struct {
			name    string
			order   projectOrder
			shown   bool
			handoff string
		}{
			{"card", projectOrder{Collection: "card", Placed: now}, true, ""},
			{"invoice", projectOrder{Collection: "invoice", Placed: now}, true, ""},
			{"early start", projectOrder{Collection: "invoice", Placed: now, EarlyStart: &now}, true, ""},
			{"internal", projectOrder{Collection: "internal", Placed: now}, false, ""},
			{"completed", projectOrder{Collection: "card", Placed: now, Completed: &now}, false, ""},
			{"withdrawn", projectOrder{Collection: "card", Placed: now, Withdrawn: &now}, false, ""},
			{"delivered", projectOrder{Collection: "card", Placed: now}, false, "complete"},
			{"partly delivered", projectOrder{Collection: "card", Placed: now}, true, "partial"},
		} {
			t.Run(lang+"/"+example.name, func(t *testing.T) {
				example.order.ID = "ORDER1"
				var progress projectProgressPage
				if example.handoff != "" {
					progress.Handoff = &projectHandoff{Outcome: example.handoff, At: now, Event: 1}
				}
				var body strings.Builder
				if err := browserPage.ExecuteTemplate(&body, "requests.html", requestPageData{
					pageData: pageData{Lang: lang, RequestsEnabled: true}, View: "receipt",
					Request: projectRequest{ID: proposalRequestID, Submitted: now}, Order: &example.order, Progress: progress,
				}); err != nil {
					t.Fatal(err)
				}
				page := body.String()
				if strings.Contains(page, want) != example.shown || strings.Contains(page, link) != example.shown {
					t.Fatalf("where to send material: shown=%t, want %t", strings.Contains(page, want), example.shown)
				}
				if example.shown && !strings.Contains(page, "%20ORDER1\"") {
					t.Fatal("the email link does not carry the order number")
				}
			})
		}
	}
}
