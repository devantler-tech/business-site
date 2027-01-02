package identity

// cspell:words bageri hvem

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const newRequestPage = "/portal/requests/new"

func customerIntroductionFlags(t *testing.T, b *browserFixture, setting any) {
	t.Helper()
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-customer-introduction"},
		[]any{true, true, true, true, true, setting})
}

func rewindCustomerIntroductionsFixture(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rewindProposalDeclineReasonsFixture(t, owner)
	fixtureExec(t, owner, `DROP TABLE public.portal_repository_connections,public.portal_repository_messages;
 DELETE FROM portal_schema_version WHERE version=176;`)
	const addMailKindCheck = "ADD CONSTRAINT portal_progress_mails_kind_check"
	_, check, ok := strings.Cut(hostedDomainEmailsSchema, addMailKindCheck)
	if !ok {
		t.Fatal("could not find the v163 progress mail constraint")
	}
	fixtureExec(t, owner, `ALTER TABLE public.portal_progress_mails DROP CONSTRAINT portal_progress_mails_kind_check, `+addMailKindCheck+check+`
 DELETE FROM portal_schema_version WHERE version=175;
 DROP TABLE public.portal_customer_introductions;
 DELETE FROM portal_schema_version WHERE version=174;`)
}

func introductionFixture(t *testing.T, setting any) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	customerIntroductionFlags(t, b, setting)
	b.finish(b.startInvited("client-a", "client-a", "client"))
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
	if page := mustPage(t, b, receipt+"?lang=en"); !strings.Contains(page, "We look at your project first") {
		t.Error("the receipt does not say what happens next")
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
	customer, err := b.svc.readRequestCustomer(t.Context(), operator, projectRequest{ID: strings.TrimPrefix(receipt, "/portal/requests/"), Title: "T", Brief: "B"}, "en")
	if err != nil || customer.Missing("en") != "email address" {
		t.Fatalf("the operator reads %+v: %v", customer, err)
	}
	if want := "Name: Ada <b>Example</b>\nCompany: Et bageri\nCVR: 12345678\nWebsite: bageri.example\nAbout: We bake bread for schools.\nRequest: T\n\nB"; customer.Summary != want {
		t.Errorf("the summary is %q", customer.Summary)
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
	t.Run("answered before", func(t *testing.T) {
		b := introductionFixture(t, true)
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('client-a') ON CONFLICT DO NOTHING`)
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_customer_introductions(client_id,kind,name,company,cvr,website,about) VALUES('client-a','private','Ada','','','','I bake')`)
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", requestForm(t, b), b.site.URL); status != http.StatusSeeOther {
			t.Errorf("a request after the answers returned %d", status)
		}
	})
	t.Run("unreadable setting", func(t *testing.T) {
		b := introductionFixture(t, true)
		f := answeredRequest(t, b)
		customerIntroductionFlags(t, b, "wrong")
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL); status != http.StatusServiceUnavailable {
			t.Errorf("an unreadable setting returned %d", status)
		}
	})
}

func TestALongFirstRequestFits(t *testing.T) {
	b := introductionFixture(t, true)
	f := answeredRequest(t, b)
	for field, length := range map[string]int{"title": 120, "brief": 1200, "introduction_name": 120, "introduction_company": 160, "introduction_website": 200, "introduction_about": 300} {
		f.Set(field, strings.Repeat("𠀋", length))
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", f, b.site.URL); status != http.StatusSeeOther {
		t.Errorf("a request within every limit returned %d", status)
	}
}

func TestCustomersWeKnowAreNotAsked(t *testing.T) {
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, operatorWorkspace)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, operatorWorkspace)
	for workspace, asked := range map[string]bool{"private-client-key": false, previewWorkspace: false, operatorWorkspace: false, "somebody-new": true} {
		var got bool
		if err := b.pool.QueryRow(t.Context(), customerUnknown, workspace, previewWorkspace).Scan(&got); err != nil || got != asked {
			t.Errorf("%s is asked = %t, want %t: %v", workspace, got, asked, err)
		}
	}
}

func TestAnswersWithoutAnOrderAreDeletedAfterSixMonths(t *testing.T) {
	owner := migrationDB(t)
	asked := time.Date(2026, time.March, 2, 12, 0, 0, 0, time.UTC)
	answer := func(t *testing.T, client string) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, client)
		fixtureExec(t, owner, `INSERT INTO portal_customer_introductions(client_id,kind,name,company,cvr,website,about,answered_at)
 VALUES($1,'private','Ada','','','','I bake.',$2)`, client, asked.AddDate(0, -1, 0))
		fixtureExec(t, owner, `UPDATE portal_requests SET submitted_at=$2 WHERE client_id=$1`, client, asked)
	}
	left := func(t *testing.T, at time.Time) int {
		t.Helper()
		if _, err := PurgeExpiredClients(t.Context(), owner, at); err != nil {
			t.Fatal(err)
		}
		return fixtureCount(t, "portal_customer_introductions")
	}
	deadline := asked.AddDate(0, introductionMonths, 0)
	t.Run("never ordered", func(t *testing.T) {
		b := introductionFixture(t, false)
		if status, _, _ := b.request(http.MethodPost, "/portal/requests", requestForm(t, b), b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the request returned %d", status)
		}
		answer(t, "client-a")
		if left(t, deadline.Add(-time.Second)) != 1 {
			t.Error("the answers went before six months had passed since the latest request")
		}
		if left(t, deadline) != 0 || fixtureCount(t, "portal_requests") != 1 {
			t.Error("the answers stayed after six months, or the request went with them")
		}
	})
	t.Run("ordered", func(t *testing.T) {
		b, _ := cardOrderFixture(t, 375000, 0)
		placeCardOrder(t, b)
		answer(t, "private-client-key")
		if left(t, deadline.AddDate(1, 0, 0)) != 1 {
			t.Error("the answers of a customer who ordered were deleted")
		}
	})
}

func TestTheQuestionReplacesTheContactStep(t *testing.T) {
	b := newBrowserFixture(t)
	flags := []string{"portal-identity", "portal-requests", "portal-hosting-intake", "portal-agent-activity", "portal-work-queue", "portal-customer-introduction"}
	b.finish(b.startInvited("client-a", "client-a", "client"))
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, false})
	if page := mustPage(t, b, newRequestPage+"?lang=en"); !strings.Contains(page, "Add contact details") {
		t.Fatal("the contact step is gone while the question is off")
	}
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true})
	page := mustPage(t, b, newRequestPage+"?lang=en")
	if strings.Contains(page, "Add contact details") || strings.Count(page, "Who are you?") != 1 || strings.Contains(page, existingProjectPath) {
		t.Fatal("a new customer is asked twice, or is led past the question")
	}

	// The form for an existing project does not ask, so it continues on the page that does.
	existing := workNativeForm(t, mustPage(t, b, existingProjectPath+"?lang=en"), `existing\?lang=en`)
	for name, value := range map[string]string{"product": "app", "title": "Fictional booking", "current": "booking.example", "keep": "The contact form"} {
		existing.Set(name, value)
	}
	status, page, _ := b.request(http.MethodPost, existingProjectPath+"?lang=en", existing, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(page, `href="#introduction-name"`) || !strings.Contains(page, "Fictional booking") || !strings.Contains(page, "The contact form") {
		t.Fatalf("the form for an existing project returned %d without the question or the text", status)
	}
	if fixtureCount(t, "portal_requests") != 0 {
		t.Fatal("a request was saved without the answers")
	}

	if status, _, _ := b.request(http.MethodPost, "/portal/requests", answeredRequest(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a request with the answers returned %d", status)
	}
	if !strings.Contains(mustPage(t, b, newRequestPage+"?lang=en"), existingProjectPath) {
		t.Error("the form for an existing project is not offered after the question")
	}
}
