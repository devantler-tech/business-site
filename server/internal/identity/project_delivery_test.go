package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDeliveringTheProjectIsOneDecision(t *testing.T) {
	for _, path := range []string{"closeout", "handoff"} {
		t.Run(path, func(t *testing.T) {
			b := projectHandoffFixture(t)
			owner := migrationDB(t)
			if path == "handoff" {
				seedProjectHandoffReady(t, owner)
			}
			const project = progressOperatorPath + "?lang=en"
			page := mustPage(t, b, project)
			_, panel, _ := strings.Cut(page, `id="review-delivery"`)
			panel, _, _ = strings.Cut(panel, ">Mark as delivered</button>")
			if strings.Contains(page, `/order-completion"`) || strings.Count(page, ">Mark as delivered</button>") != 1 ||
				!strings.Contains(page, "Hosting and monthly payments continue.") || !strings.Contains(panel, "Hosting and monthly payments continue.") || !strings.Contains(page, "tab=delivery&amp;part=1#review-delivery") {
				t.Fatal("delivery should have one action and show the continuing service first")
			}
			form := workNativeForm(t, page, path)
			if path == "closeout" {
				form.Set("delivery_evidence", "Delivered the fictional bakery website.")
			}
			if form.Get("outcome") != "complete" || form.Get("final_decision") != "yes" || form.Get("order") != orderID(t, b) {
				t.Fatal("the form does not bind the delivery decision to this order")
			}
			record := func(want int) {
				t.Helper()
				if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/"+path, form, b.site.URL); status != want {
					t.Fatalf("delivery returned %d, want %d", status, want)
				}
			}
			check := func(want int) {
				t.Helper()
				var completions, handoffs, ends int
				err := owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_order_completions),
 (SELECT count(*) FROM portal_project_handoffs), (SELECT count(*) FROM portal_order_ends)`).Scan(&completions, &handoffs, &ends)
				if err != nil || ends != 0 || handoffs != want || completions != want {
					t.Fatalf("completion=%d handoff=%d ends=%d: %v", completions, handoffs, ends, err)
				}
			}
			form.Set("final_decision", "no")
			record(http.StatusBadRequest)
			check(0)
			form.Del("final_decision")
			record(http.StatusConflict)
			check(0)
			form.Set("final_decision", "yes")
			order := form.Get("order")
			form.Set("order", secret())
			record(http.StatusConflict)
			check(0)
			form.Set("order", order)
			setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
				[]any{true, true, true, true, true, true, false, true})
			record(http.StatusForbidden)
			check(0)
			setFixtureHandoffProgress(t, b, true)
			for range 2 {
				record(http.StatusSeeOther)
				check(1)
			}
			done := mustPage(t, b, project)
			if !strings.Contains(done, "Delivered, hosting runs") || !strings.Contains(done, "Hosting and monthly payments continue.") || strings.Contains(done, ">Mark as delivered</button>") {
				t.Fatal("the delivery was still pending or appeared to stop hosting")
			}
		})
	}
}

func TestDeliveryAsksOnlyForTheMissingDecision(t *testing.T) {
	now := time.Now()
	for _, words := range []struct{ lang, details, confirm, hosting string }{
		{"en", "Record what the customer received", "Confirm the work in this order", "Hosting and monthly payments continue."},
		{"da", "Registrer, hvad kunden har modtaget", "Bekræft arbejdet i ordren", "Hosting og den månedlige betaling fortsætter."},
	} {
		p := triagePageData{Requests: []projectRequest{{ID: proposalRequestID}}, Order: &projectOrder{EarlyStart: &now, MonthlyMinor: 10000, Collection: "invoice"}}
		p.Lang = words.lang
		check := func(action, button string, final bool) {
			t.Helper()
			var panel strings.Builder
			if err := browserPage.ExecuteTemplate(&panel, "project-delivery", p); err != nil {
				t.Fatal(err)
			}
			body := panel.String()
			before, _, found := strings.Cut(body, ">"+button+"</button>")
			if !found || !strings.Contains(before, words.hosting) || !strings.Contains(before, "/"+action+`"`) ||
				strings.Contains(before, `name="final_decision" value="yes" required`) != final || strings.Count(body, "<button") != 1 {
				t.Errorf("%s: expected one %s action with hosting and the applicable decision", p.Lang, action)
			}
		}
		p.Order.Completed = &now
		p.Progress.Confirmable = &projectHandoffCandidate{Closeout: true}
		check("closeout", words.details, false)
		p.Progress.Confirmable.Closeout = false
		check("handoff", words.details, false)
		p.Order.Completed = nil
		p.Progress = projectProgressPage{Handoff: &projectHandoff{Outcome: "complete"}}
		check("order-completion", words.confirm, true)
		p.Progress = projectProgressPage{Key: proposalRequestID}
		check("order-completion", words.confirm, true)
	}
}
