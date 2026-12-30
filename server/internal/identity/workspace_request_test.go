package identity

import (
	"html"
	"net/http"
	"strings"
	"testing"
)

// A customer can enter another workspace's name. Only the operator's name
// for this workspace identifies the scope of a pause or a search.
func TestMaintainerWorkspaceNameComesFirst(t *testing.T) {
	r := newReport(t, false)
	b := r.browserFixture
	setEligibilityFlags(t, b, agentHistoryFlags())
	fixtureExec(t, r.owner, `INSERT INTO portal_workspaces(id) VALUES ('private-client-key'),('other-shop') ON CONFLICT DO NOTHING`)
	fixtureExec(t, r.owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES ('private-client-key','Oak Store'),('other-shop','River Bakery')
 ON CONFLICT(workspace_id) DO UPDATE SET display_name=excluded.display_name`)
	fixtureExec(t, r.owner, `INSERT INTO portal_contacts(client_id,name,email,company,revision)
 VALUES ('private-client-key','River Bakery','private@example.invalid','Cakes & Co',1)
 ON CONFLICT(client_id) DO UPDATE SET name=excluded.name,company=excluded.company`)
	for _, tc := range []struct{ lang, label, pause string }{
		{"en", "Customer’s own words", "All projects for this customer"},
		{"da", "Kundens egne ord", "Alle projekter for denne kunde"},
	} {
		list := "/portal/operator/requests?lang=" + tc.lang
		project := mustPage(t, b, progressOperatorPath+"?lang="+tc.lang)
		for _, page := range []string{mustPage(t, b, list), project} {
			expectText(t, page, "Oak Store", tc.label+" · River Bakery · Cakes &amp; Co")
			if strings.Index(page, "Oak Store") > strings.Index(page, "River Bakery") || strings.Contains(page, "private@example.invalid") {
				t.Fatal("self-reported profile displaced the workspace")
			}
		}
		expectText(t, project, tc.pause+" · Oak Store")
		if strings.Contains(project, tc.pause+" · River Bakery") {
			t.Fatal("another workspace named in pause control")
		}
		expectText(t, mustPage(t, b, list+"&q=Oak"), proposalRequestID)
		if strings.Contains(mustPage(t, b, list+"&q=River"), proposalRequestID) {
			t.Fatal("contact name matched a different workspace")
		}
	}
}

func TestFirstRequestKeepsTextAtContactStep(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			b, form := clientRequestForm(t)
			setEligibilityFlags(t, b, agentHistoryFlags())
			form.Set("lang", lang)
			form.Set("title", "Bread & cakes")
			form.Set("brief", "Please keep both lines.\n<Shop> opening hours")
			form.Set("product", "app")
			code, page, headers := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
			if code != 409 || headers.Get("Cache-Control") != "no-store" {
				t.Fatal("missing private contact step", code)
			}
			path := "/portal/contact?lang=" + lang + "&draft=1"
			expectText(t, page, `href="`+html.EscapeString(path)+`" target="_blank"`, `name="submission_key" value="`+form.Get("submission_key")+`"`,
				`value="Bread &amp; cakes"`, `value="app" selected`, html.EscapeString(form.Get("brief"))+"</textarea>")
			if strings.Contains(page, "<Shop>") {
				t.Fatal("unescaped brief")
			}
			token := csrfInput.FindStringSubmatch(page)
			contact := contactForm(b.csrf(path), "0", "Pat Example", "pat@example.invalid", "")
			contact.Set("lang", lang)
			expectText(t, mustPage(t, b, path), `action="/portal/contact?draft=1"`)
			code, _, saved := b.request(http.MethodPost, "/portal/contact?draft=1", contact, b.site.URL)
			if code != 303 {
				t.Fatal("contact save", code)
			}
			expectText(t, mustPage(t, b, saved.Get("Location")), auditLabel(lang, "Return to the first tab", "Gå tilbage til den første fane"))
			form.Set("csrf_token", html.UnescapeString(token[1]))
			code, _, receipt := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
			if code != 303 {
				t.Fatal("original request cannot be sent", code)
			}
			expectText(t, mustPage(t, b, receipt.Get("Location")), "Bread &amp; cakes", html.EscapeString(form.Get("brief")))
			setEligibilityFlags(t, b, without(agentHistoryFlags(), "portal-agent-activity"))
			if strings.Contains(mustPage(t, b, saved.Get("Location")), "draft=1") {
				t.Fatal("draft link shown while activity disabled")
			}
			contact.Set("revision", "1")
			contact.Set("csrf_token", b.csrf(path))
			if code, _, next := b.request(http.MethodPost, "/portal/contact?draft=1", contact, b.site.URL); code != 303 || strings.Contains(next.Get("Location"), "draft=1") {
				t.Fatal("contact save with activity disabled", code)
			}
		})
	}
}
