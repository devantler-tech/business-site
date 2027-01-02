package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const materialsCompletePath = websiteMaterialsPath + "/complete"

func TestWebsiteMaterialsCompletionQueuesOneOperatorEmail(t *testing.T) {
	b := websiteMaterialsFixture(t)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	sender := mailFixture(t, b)
	text := "Private fictional materials"
	form := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	form.Set("business", text)
	saveFixtureWebsiteMaterials(t, b, form)
	count := func(want int) {
		t.Helper()
		var actual int
		err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails WHERE kind='website-materials'`).Scan(&actual)
		if err != nil || actual != want {
			t.Fatalf("queued materials notices = %d, want %d: %v", actual, want, err)
		}
	}
	count(0)
	complete := workNativeForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"), "complete")

	owner := b.client
	triageSignIn(t, b, "materials-confirmation-stranger", "unrelated-materials-workspace", "client")
	foreign := url.Values{"csrf_token": {b.csrf(codeTokenPath)}, "lang": {"en"}}
	missing := "/portal/requests/" + strings.Repeat("Z", 26) + "/materials/complete"
	foreignStatus, foreignBody, _ := b.request(http.MethodPost, materialsCompletePath, foreign, b.site.URL)
	missingStatus, missingBody, _ := b.request(http.MethodPost, missing, foreign, b.site.URL)
	if foreignStatus != http.StatusNotFound || foreignStatus != missingStatus || foreignBody != missingBody {
		t.Fatalf("foreign order = %d, missing order = %d", foreignStatus, missingStatus)
	}
	b.client = owner
	count(0)

	setWebsiteMaterialsFlags(t, b, false)
	if status, _, _ := b.request(http.MethodPost, materialsCompletePath, complete, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("disabled confirmation returned %d", status)
	}
	count(0)
	setWebsiteMaterialsFlags(t, b, true)

	for range 2 {
		status, _, header := b.request(http.MethodPost, materialsCompletePath, complete, b.site.URL)
		if status != http.StatusSeeOther || header.Get("Location") != websiteMaterialsPath+"?lang=en" {
			t.Fatalf("confirmation returned %d and %q", status, header.Get("Location"))
		}
	}
	count(1)
	reopened := mustPage(t, b, websiteMaterialsPath+"?lang=en")
	if strings.Contains(reopened, `action="`+materialsCompletePath+`"`) {
		t.Fatal("completed page still offers to confirm")
	}
	correction := websiteMaterialsForm(t, reopened)
	correction.Set("other", "A later correction")
	saveFixtureWebsiteMaterials(t, b, correction)
	count(1)

	var sent int
	for range 2 {
		deliverFixtureMail(t, b, sender)
	}
	for _, message := range sender.messages() {
		if !strings.HasPrefix(message.ID, "operator-website-materials-") {
			continue
		}
		sent++
		if message.To != operatorFixtureAddress || !strings.Contains(message.Body, "/operator/requests/"+proposalRequestID+"?lang=da") ||
			strings.Contains(message.Body, text) || strings.Contains(message.Body, "A later correction") {
			t.Fatalf("unexpected operator notice: %+v", message)
		}
	}
	if sent != 1 {
		t.Fatalf("sent %d materials notices, want one", sent)
	}
}
