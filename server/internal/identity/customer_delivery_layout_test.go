package identity

// cspell:words tjek projekt ændret hjemmeside

import (
	"net/http"
	"strings"
	"testing"
)

func customerProjectStep(t *testing.T, body string) string {
	t.Helper()
	_, card, found := strings.Cut(body, `class="project-next"`)
	if !found {
		t.Fatal("missing project action")
	}
	if step, _, found := strings.Cut(card, `class="project-tabs"`); found {
		return step
	}
	step, _, _ := strings.Cut(card, "</section>")
	return step
}

func TestProgressDeliveryLeadsHomeAndTheProject(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	deliverFixture(t, q, q.claim(t))
	paths := []string{"/portal/", progressCustomerPath}
	for _, tc := range []struct{ lang, action, summary string }{
		{"en", "Check your project", "What changed"},
		{"da", "Tjek dit projekt", "Det har vi ændret"},
	} {
		for _, path := range paths {
			page := mustPage(t, q.browserFixture, path+"?lang="+tc.lang)
			step := customerProjectStep(t, page)
			target := "#work-delivery"
			if path == "/portal/" {
				target = progressCustomerPath + "?lang=" + tc.lang + target
				if strings.Contains(page, "bakery.example.invalid") || strings.Contains(page, "delivery_event") {
					t.Fatal("Home must link to the request without exposing the receipt")
				}
			} else {
				expectText(t, page, `href="#work-delivery">`+tc.summary, `class="project-pane" id="work-delivery"`,
					`href="#project"`, `href="#project-progress"`, `href="#order-payment"`, `href="#project-details"`)
				if strings.Count(page, `class="project-tabs"`) != 1 || strings.Count(page, `value="works"`) != 1 {
					t.Fatal("delivery needs one tab bar and one confirmation")
				}
			}
			if strings.Count(step, `class="button`) != 1 || !strings.Contains(step, `class="button" href="`+target+`">`+tc.action) {
				t.Fatalf("%s %s: delivery must be the only next step", tc.lang, path)
			}
		}
	}
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"), "progress-answer")
	form.Set("outcome", "problem")
	form.Set("details", "The menu still shows the old text.")
	postDelivery(t, q, progressCustomerPath, form, http.StatusSeeOther)
	for _, path := range paths {
		body := mustPage(t, q.browserFixture, path+"?lang=en")
		if strings.Contains(customerProjectStep(t, body), "#work-delivery") || strings.Contains(body, "delivery_event") {
			t.Fatal("a reopened project still asked for confirmation")
		}
	}
	postDelivery(t, q, progressCustomerPath, form, http.StatusConflict)
	flags := deliveryFlags()
	delete(flags, "portal-work-delivery")
	setEligibilityFlags(t, q.browserFixture, flags)
	for _, path := range paths {
		if strings.Contains(mustPage(t, q.browserFixture, path+"?lang=en"), "work-delivery") {
			t.Fatal("delivery appeared with its switch off")
		}
	}
}

func TestCustomerHomeKeepsLinksBesideDelivery(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		project := homeRequestSummary{ID: proposalRequestID, Title: "Guide", Stage: progressAwaitInput.Label(lang),
			ProjectProgress: true, Ordered: true, CanChange: true, Website: &hostedWebsite{Address: fixtureWebsite}}
		for _, waiting := range []bool{false, true} {
			project.AwaitingDelivery = waiting
			var out strings.Builder
			page := pageData{Lang: lang, RequestsEnabled: true, RecentRequests: []homeRequestSummary{project}}
			if err := browserPage.ExecuteTemplate(&out, "client-home", page); err != nil {
				t.Fatal(err)
			}
			step := customerProjectStep(t, out.String())
			expectText(t, step, `href="`+fixtureWebsite+`"`, "&amp;project="+proposalRequestID, "#order-payment")
			if strings.Contains(step, "#work-delivery") != waiting || strings.Contains(step, "#project-progress") == waiting ||
				strings.Contains(step, `class="button" href="`+fixtureWebsite+`"`) == waiting {
				t.Fatal("Home prioritized the wrong action")
			}
		}
	}
}

func TestProgressDeliveryConfirmationHasAReceipt(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	deliverFixture(t, q, q.claim(t))
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"), "progress-answer")
	form.Set("outcome", "works")
	postDelivery(t, q, progressCustomerPath, form, http.StatusSeeOther)
	for _, lang := range []string{"en", "da"} {
		body := mustPage(t, q.browserFixture, progressCustomerPath+"?lang="+lang)
		expectText(t, body, `id="work-delivery"`, `role="status"><a href="#project-feedback"`, `id="project-feedback"`)
		if strings.Contains(body, `name="delivery_event"`) || strings.Contains(customerProjectStep(t, body), "#work-delivery") {
			t.Fatal("confirmed delivery still asks for a decision")
		}
	}
	flags := deliveryFlags()
	delete(flags, "portal-work-delivery")
	setEligibilityFlags(t, q.browserFixture, flags)
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), "work-delivery") {
		t.Fatal("disabled page showed a confirmation")
	}
}
