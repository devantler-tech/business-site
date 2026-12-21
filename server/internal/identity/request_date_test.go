package identity

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestProjectRequestDatesUseCopenhagenTime(t *testing.T) {
	for _, season := range []struct {
		name                 string
		submitted            time.Time
		localDate, localTime string
	}{
		{"winter", time.Date(2026, 12, 3, 23, 45, 0, 123456000, time.UTC), "2026-12-04", "00:45 CET"},
		{"summer", time.Date(2026, 7, 3, 22, 45, 0, 0, time.UTC), "2026-07-04", "00:45 CEST"},
	} {
		for _, lang := range []string{"en", "da"} {
			t.Run(season.name+"/"+lang, func(t *testing.T) {
				page := pageData{Lang: lang, RequestsEnabled: true}
				active := projectRequest{ID: proposalRequestID, Submitted: season.submitted}
				cancelled := active
				cancelled.ByCustomer, cancelled.Closed = true, &season.submitted
				for _, view := range []struct {
					name, template, text string
					data                 any
					count                int
				}{
					{"customer list", "requests.html", season.localDate, requestPageData{pageData: page, View: "list", Requests: []projectRequest{active, cancelled}}, 2},
					{"customer receipt", "requests.html", season.localDate + " " + season.localTime, requestPageData{pageData: page, View: "receipt", Request: active}, 1},
					{"operator inbox", "triage.html", season.localDate + " " + season.localTime, triagePageData{pageData: page, Requests: []projectRequest{active}}, 1},
					{"operator detail", "triage.html", season.localDate + " " + season.localTime, triagePageData{pageData: page, Detail: true, Requests: []projectRequest{active}}, 1},
					{"operator support", "operator-support", season.localDate + " " + season.localTime, supportPage{pageData: page, Requests: []supportRequest{{Submitted: season.submitted}}}, 1},
				} {
					var body strings.Builder
					if err := browserPage.ExecuteTemplate(&body, view.template, view.data); err != nil {
						t.Fatalf("%s: %v", view.name, err)
					}
					want := fmt.Sprintf(`<time datetime="%s">%s</time>`, season.submitted.Format(time.RFC3339Nano), view.text)
					if got := strings.Count(body.String(), want); got != view.count {
						t.Errorf("%s: found %d instances of %s, want %d", view.name, got, want, view.count)
					}
				}
			})
		}
	}
}
