package identity

// cspell:words bageri hvem

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const newRequestPage = "/portal/requests/new"

func introductionFixture(t *testing.T, approval any) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	customerApprovalFlags(t, b, approval)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('client-a') ON CONFLICT DO NOTHING`)
	return b
}

func answeredRequest(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	f := requestForm(t, b)
	for name, value := range map[string]string{
		"kind": "company", "name": " Ada <b>Example</b> ", "company": "Et bageri", "cvr": "12 34 56 78",
		"website": "bageri.example", "about": "We bake bread for schools.",
	} {
		f.Set("introduction_"+name, value)
	}
	return f
}

func fixtureCount(t *testing.T, table string) int {
	t.Helper()
	var rows int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestANewCustomerSaysWhoTheyAreOnce(t *testing.T) {
	b := introductionFixture(t, true)
	if page := mustPage(t, b, newRequestPage+"?lang=en"); !strings.Contains(page, "Who are you?") || strings.Contains(page, `aria-invalid="true"`) {
		t.Fatal("the first request does not ask, or shows a mistake nobody made")
	}
	if !strings.Contains(mustPage(t, b, newRequestPage+"?lang=da"), "Hvem er du?") {
		t.Error("the Danish page does not ask")
	}

	status, _, header := b.request(http.MethodPost, "/portal/requests", answeredRequest(t, b), b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("a complete first request returned %d", status)
	}
	receipt, _, _ := strings.Cut(header.Get("Location"), "?")
	if page := mustPage(t, b, receipt+"?lang=en"); !strings.Contains(page, "so we approve you first") {
		t.Error("the receipt does not say that a new customer is approved first")
	}
	if strings.Contains(mustPage(t, b, newRequestPage+"?lang=en"), "Who are you?") {
		t.Error("the question came back")
	}
	contact := mustPage(t, b, "/portal/contact?lang=en")
	for _, filled := range []string{`value="Ada &lt;b&gt;Example&lt;/b&gt;"`, `value="Et bageri"`, `value="12345678"`, `<option value="DK" selected>`} {
		if !strings.Contains(contact, filled) {
			t.Errorf("the contact details are not filled in with %s", filled)
		}
	}
	if fixtureCount(t, "portal_contacts") != 0 {
		t.Error("the answers were saved as contact details nobody confirmed")
	}

	operator := enroll(t, b.svc, b.f, "introduction-operator", operatorWorkspace, "operator")
	waiting, err := b.svc.readWaitingCustomers(t.Context(), operator)
	if err != nil || len(waiting) != 1 || waiting[0].Name != "Et bageri" {
		t.Fatalf("the operator's list shows %v: %v", waiting, err)
	}
	approval, err := b.svc.readCustomerApproval(t.Context(), operator, projectRequest{ID: waiting[0].Request, Title: "T", Brief: "B"}, "en")
	if err != nil || approval == nil {
		t.Fatalf("the operator is not asked: %v", err)
	}
	if want := "Name: Ada <b>Example</b>\nCompany: Et bageri\nCVR: 12345678\nWebsite: bageri.example\nAbout: We bake bread for schools.\nRequest: T\n\nB"; approval.Summary != want {
		t.Errorf("the summary is %q", approval.Summary)
	}

	fixtureExec(t, migrationDB(t), `INSERT INTO portal_customer_approvals(client_id,operator_issuer,operator_subject) SELECT client_id,'i','s' FROM portal_requests`)
	if strings.Contains(mustPage(t, b, receipt+"?lang=en"), "customer-approval-pending") {
		t.Error("the receipt still waits after the approval")
	}
}

func TestAFirstRequestWaitsForTheAnswers(t *testing.T) {
	b := introductionFixture(t, true)
	for name, test := range map[string]struct {
		set   map[string]string
		wrong []string
	}{
		"nothing answered": {map[string]string{"kind": "", "name": "", "company": "", "cvr": "", "website": "", "about": ""},
			[]string{"introduction-kind", "introduction-name", "introduction-about"}},
		"no company name": {map[string]string{"company": " "}, []string{"introduction-company"}},
		"wrong CVR":       {map[string]string{"cvr": "1234"}, []string{"introduction-cvr"}},
		"unknown kind":    {map[string]string{"kind": "robot"}, []string{"introduction-kind"}},
		"long answers":    {map[string]string{"website": strings.Repeat("w", 201), "about": strings.Repeat("a", 301)}, []string{"introduction-website", "introduction-about"}},
		"control text":    {map[string]string{"name": "Ada\x00"}, []string{"introduction-name"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := answeredRequest(t, b)
			for field, value := range test.set {
				f.Set("introduction_"+field, value)
			}
			status, page, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL)
			if status != http.StatusBadRequest || strings.Count(page, `aria-invalid="true"`) != len(test.wrong) {
				t.Fatalf("returned %d with %d marked fields, want %v", status, strings.Count(page, `aria-invalid="true"`), test.wrong)
			}
			for _, field := range test.wrong {
				if !strings.Contains(page, `href="#`+field+`"`) || !strings.Contains(page, `id="`+field+`-error"`) {
					t.Errorf("%s has no correction beside it and in the list", field)
				}
			}
			if !strings.Contains(page, f.Get("brief")) {
				t.Error("the page lost what the customer wrote about the project")
			}
		})
	}
	// A form without the questions, such as one opened before they were turned on.
	f := requestForm(t, b)
	for _, field := range introductionFields {
		f.Del(field)
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL); status != http.StatusBadRequest {
		t.Errorf("a request without answers returned %d", status)
	}
	if fixtureCount(t, "portal_requests") != 0 || fixtureCount(t, "portal_customer_introductions") != 0 {
		t.Error("something was saved without the answers")
	}
}

func TestAPrivatePersonHasNoCompany(t *testing.T) {
	b := introductionFixture(t, true)
	f := answeredRequest(t, b)
	f.Set("introduction_kind", "private")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a private person's request returned %d", status)
	}
	var company, cvr string
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT company,cvr FROM portal_customer_introductions WHERE kind='private'`).Scan(&company, &cvr); err != nil || company != "" || cvr != "" {
		t.Errorf("a private person was saved with company %q and CVR %q: %v", company, cvr, err)
	}
}

func TestOnlyNewCustomersAreAskedWhoTheyAre(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		b := introductionFixture(t, false)
		if strings.Contains(mustPage(t, b, newRequestPage+"?lang=en"), "Who are you?") {
			t.Error("the page asks while the setting is off")
		}
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", requestForm(t, b), b.site.URL); status != http.StatusSeeOther {
			t.Errorf("a request returned %d while the setting is off", status)
		}
	})
	t.Run("approved", func(t *testing.T) {
		b := introductionFixture(t, true)
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_customer_approvals(client_id,operator_issuer,operator_subject) VALUES('client-a','i','s')`)
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", requestForm(t, b), b.site.URL); status != http.StatusSeeOther {
			t.Errorf("an approved customer's request returned %d", status)
		}
	})
	t.Run("unreadable setting", func(t *testing.T) {
		b := introductionFixture(t, true)
		f := answeredRequest(t, b)
		customerApprovalFlags(t, b, "wrong")
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL); status != http.StatusServiceUnavailable {
			t.Errorf("an unreadable setting returned %d", status)
		}
	})
	if fixtureCount(t, "portal_customer_introductions") != 0 {
		t.Error("answers were saved for a customer nobody asked")
	}
}
