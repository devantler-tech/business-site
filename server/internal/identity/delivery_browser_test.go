package identity

// cspell:words menuen bekræft færdigt projektet opgaven

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Use the same signed-in buyer, live membership, leased request and mail
// dispatcher as a real page. No browser field names a workspace.
func deliveryPageFixture(t *testing.T) (*queueFixture, *fakeMailer) {
	t.Helper()
	q := deliveryBillingFixture(t, true)
	fixtureExec(t, q.owner, `UPDATE portal_requests SET language='en'`)
	return q, mailFixture(t, q.browserFixture)
}

func postDelivery(t *testing.T, q *queueFixture, path string, form url.Values, want int) {
	t.Helper()
	action := "/progress-answer"
	if path == progressOperatorPath {
		action = "/delivery"
	}
	status, _, headers := q.request(http.MethodPost, path+action, form, q.site.URL)
	if status != want || (want == http.StatusSeeOther && headers.Get("Location") != path+"?lang="+form.Get("lang")+"#work-delivery") {
		t.Fatalf("delivery returned %d, want %d", status, want)
	}
}

func TestProgressDeliveryConfirmationInPortal(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	deliverFixture(t, q, q.claim(t))
	for _, lang := range []struct{ code, summary, button string }{
		{"en", "The menu is online.", "Confirm the project is complete"},
		{"da", "Menuen er online.", "Bekræft, at projektet er færdigt"},
	} {
		page := mustPage(t, q.browserFixture, progressCustomerPath+"?lang="+lang.code)
		if !strings.Contains(page, lang.summary) || !strings.Contains(page, lang.button) || !strings.Contains(page, `href="https://bakery.example.invalid/menu"`) || strings.Contains(page, fixtureRepository) {
			t.Errorf("wrong delivery in %s", lang.code)
		}
	}
	form := workNativeForm(t, mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"), "progress-answer")
	form.Set("outcome", "works")
	for field, value := range map[string]string{"revision": "1", "client": "other", "outcome": "finish", "details": "I have a problem", "delivery_event": "0"} {
		old := form.Get(field)
		form.Set(field, value)
		postDelivery(t, q, progressCustomerPath, form, http.StatusBadRequest)
		if old == "" {
			form.Del(field)
		} else {
			form.Set(field, old)
		}
	}
	flags := deliveryFlags()
	delete(flags, "portal-work-delivery")
	setEligibilityFlags(t, q.browserFixture, flags)
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), "work-delivery") {
		t.Fatal("disabled page showed a delivery")
	}
	postDelivery(t, q, progressCustomerPath, form, http.StatusNotFound)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	customer := q.client
	triageSignIn(t, q.browserFixture, "fixture-other", "other-workspace", "client")
	if status, body, _ := q.request(http.MethodGet, progressCustomerPath, nil, ""); status == http.StatusOK || strings.Contains(body, "work-delivery") {
		t.Fatal("another workspace read the delivery")
	}
	q.client = customer
	postDelivery(t, q, progressCustomerPath, form, http.StatusSeeOther)
	if page := mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en"); strings.Contains(page, `name="delivery_event"`) || !strings.Contains(page, "It works") {
		t.Fatal("a confirmed delivery was not recorded once as feedback")
	}
}

func TestProgressDeliveryProblemReopensSameFix(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	deliverFixture(t, q, q.claims(t, proposalRequestID, task))
	page := mustPage(t, q.browserFixture, progressCustomerPath+"?lang=en")
	if !strings.Contains(page, "Report the problem and reopen") || strings.Contains(page, `value="works"`) {
		t.Fatal("a fix needs a problem report, not project confirmation")
	}
	form := workNativeForm(t, page, "progress-answer")
	form.Set("outcome", "problem")
	postDelivery(t, q, progressCustomerPath, form, http.StatusBadRequest)
	form.Set("details", "Not fixed <b>yet</b>")
	postDelivery(t, q, progressCustomerPath, form, http.StatusSeeOther)
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	page = mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en")
	if !strings.Contains(page, "Not fixed &lt;b&gt;yet&lt;/b&gt;") || strings.Contains(page, "<b>yet</b>") {
		t.Fatal("problem report missing or unescaped")
	}
	for _, decision := range []string{"finish", "reopen"} {
		form = workNativeForm(t, mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en"), "delivery")
		form.Set("outcome", decision)
		postDelivery(t, q, progressOperatorPath, form, http.StatusSeeOther)
	}
	q.claims(t, proposalRequestID, task)
}

func TestProgressDeliveryOnlyOperatorSeesFailure(t *testing.T) {
	q, m := deliveryPageFixture(t)
	q.release(t, q.claim(t), "ready")
	if strings.Contains(mustPage(t, q.browserFixture, progressCustomerPath), "work-delivery") {
		t.Fatal("customer saw an unverified attempt")
	}
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	if page := mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en"); !strings.Contains(page, "No evidence was supplied.") {
		t.Fatal("missing evidence has no explanation")
	}
	if strings.Contains(mustPage(t, q.browserFixture, "/portal/operator/requests"), "#work-delivery") {
		t.Fatal("first attempt escalated")
	}
	q.release(t, q.claim(t), "ready")
	if !strings.Contains(mustPage(t, q.browserFixture, "/portal/operator/requests?lang=en"), "Work stopped after two failed attempts.") {
		t.Fatal("second attempt did not appear in the inbox")
	}
	if len(deliverFixtureMail(t, q.browserFixture, m)) != 0 {
		t.Fatal("unverified work announced")
	}
}
