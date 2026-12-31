package identity

// cspell:words mailen skift

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"golang.org/x/net/html"
)

func TestOperatorWorkspaceNavigation(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	b.invite("pending-customer", "client-a", "client")
	for _, page := range []struct {
		path, active, current, heading, detail string
	}{
		{"/", "/operator", "page", "Overview", "Workspaces"},
		{"/operator/customers", "/operator/customers", "page", "Arbejdsområder", "Aktive arbejdsområder"},
		{"/operator/invitations/new", "/operator/customers", "location", "Invite a customer", `aria-describedby="invite-workspace-help"`},
		{"/operator/audit", "/operator/audit", "page", "Revisionslog", "Vis alle hændelser"},
	} {
		lang := "en"
		if page.path == "/operator/customers" || page.path == "/operator/audit" {
			lang = "da"
		}
		status, body, _ := b.request("GET", "/portal"+page.path+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, "<h1>"+page.heading+"</h1>") {
			t.Fatalf("%s did not show its own heading: %d", page.path, status)
		}
		for _, fragment := range []string{
			`class="operator-navigation"`,
			`aria-controls="workspace-menu">Menu</summary>`,
			`id="workspace-menu">`,
			`href="/portal` + page.active + "?lang=" + lang + `" aria-current="` + page.current + `"`,
			`action="/portal/logout?lang=` + lang + `"`,
			page.detail,
		} {
			if !strings.Contains(body, fragment) {
				t.Errorf("%s missing %q", page.path, fragment)
			}
		}
		checkWorkspaceMenu(t, body, lang, true)
		if page.path == "/operator/audit" {
			all := auditPageLink(t, body, "Vis alle hændelser")
			status, activity, _ := b.request("GET", all, nil, "")
			if status != http.StatusOK || !strings.Contains(activity, "<strong>Se arbejdsområder</strong>") {
				t.Fatalf("full audit activity did not display the workspace view: %d", status)
			}
		}
		if strings.Contains(body, `href="/portal/operator/requests?lang=`) {
			t.Errorf("%s showed a closed inbox", page.path)
		}
	}
	for lang, notice := range map[string]string{
		"da": "E-mailen til at oprette en konto er på dansk og engelsk. E-mailen til login er på dansk. Skift siden til engelsk, hvis kunden læser engelsk.",
		"en": "The email to set up an account is in Danish and English. The sign-in email is in English. Switch this page to Danish if the customer reads Danish.",
	} {
		if _, body, _ := b.request("GET", "/portal/operator/invitations/new?lang="+lang, nil, ""); !strings.Contains(body, notice) {
			t.Errorf("the %s invitation page does not say which languages the emails are in", lang)
		}
	}
	triageFlags(t, b, true, true, true)
	status, body, _ := b.request("GET", "/portal/operator/requests?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, `class="operator-navigation"`) ||
		!strings.Contains(body, `href="/portal/operator/requests?lang=en" aria-current="location"`) {
		t.Fatal("the active request inbox has no operator navigation")
	}
	b.signOut()
	b.as("private-client")
	b.finish(b.startInvited("private-client", "client-c", "client"))
	if status, body, _ := b.request("GET", "/portal/", nil, ""); status != http.StatusOK || !strings.Contains(body, "client-c") {
		t.Fatal("client fixture did not sign in to its own workspace")
	}
	for _, path := range []string{"/", "/operator/customers", "/operator/invitations/new", "/operator/audit", "/operator/requests"} {
		_, body, _ := b.request("GET", "/portal"+path, nil, "")
		if strings.Contains(body, `class="operator-navigation"`) {
			t.Errorf("client could see operator navigation on %s", path)
		}
	}
}

func TestOperatorCustomersShowPeopleAndCurrentOperators(t *testing.T) {
	b := newBrowserFixture(t)
	shared := customeridentity.DexSubject("operator-shared", customeridentity.ZitadelConnectorID)
	if err := b.svc.LinkOperators([]string{shared}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES
($1,$2,$3,'operator'),($1,$4,'client-a','client')`, b.f.issuer, operatorSubject, operatorWorkspace, customerSubject); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_workspaces (id) VALUES ('client-a') ON CONFLICT DO NOTHING`)
	pending := customeridentity.DexSubject("pending-account", customeridentity.ZitadelConnectorID)
	b.invite(pending, "client-b", "client")
	var calls atomic.Int32
	if err := b.svc.LinkCustomerDirectory(&managementDirectory{profiles: func(ids []string) map[string]customeridentity.Profile {
		calls.Add(1)
		if !slices.Equal(ids, []string{customeridentity.DexUser(customerSubject, customeridentity.ZitadelConnectorID), "pending-account"}) &&
			!slices.Equal(ids, []string{customeridentity.DexUser(customerSubject, customeridentity.ZitadelConnectorID)}) &&
			!slices.Equal(ids, []string{"pending-account"}) {
			t.Error("profile lookup did not use only the current customer and invite")
		}
		return map[string]customeridentity.Profile{
			customeridentity.DexUser(customerSubject, customeridentity.ZitadelConnectorID): {Name: "Ada <Example>", Email: "ada@example.test"},
			"pending-account": {Email: "pending@example.test"},
		}
	}}); err != nil {
		t.Fatal(err)
	}
	b.as(shared)
	b.finish(b.start())
	for _, lang := range []string{"en", "da"} {
		status, index, _ := b.request("GET", "/portal/operator/customers?lang="+lang+"&q=ada%40example.test", nil, "")
		if status != http.StatusOK || !strings.Contains(index, "client-a") || strings.Contains(index, "client-b") {
			t.Fatalf("search did not select the exact matching workspace: status=%d", status)
		}
		status, body, _ := b.request("GET", "/portal/operator/customers?lang="+lang+"&workspace=client-a", nil, "")
		label := "You"
		if lang == "da" {
			label = "Dig"
		}
		if status != http.StatusOK || strings.Contains(body, operatorSubject) || strings.Contains(body, shared) ||
			strings.Contains(body, "<code>") || strings.Contains(body, "Ada <Example>") {
			t.Fatalf("directory showed an opaque account or unescaped data: status=%d", status)
		}
		accountLink := `href="/portal/operator/customer-accounts?account=` + customerSubject + `&amp;lang=` + lang + `"><strong>Ada &lt;Example&gt;</strong>`
		for _, fragment := range []string{accountLink, "<span>ada@example.test</span>", "view=remove&amp;member=" + customerSubject} {
			if !strings.Contains(body, fragment) {
				t.Errorf("%s directory missing %q", lang, fragment)
			}
		}
		workspacePath := customerWorkspacePath + "?lang=" + lang + "&workspace=client-a"
		fallbackPath := workspacePath + "&view=remove&member=" + url.QueryEscape(customerSubject)
		checkWorkspaceMemberRemoval(t, body, lang, fallbackPath)
		fallback := mustPage(t, b, fallbackPath)
		if !strings.Contains(fallback, "<strong>Ada &lt;Example&gt;</strong>") {
			t.Errorf("%s standalone confirmation did not name the selected customer", lang)
		}
		workspaceMemberRemovalForm(t, parseWorkspaceRemovalPage(t, fallback), lang, customerSubject)
		_, pendingPage, _ := b.request("GET", "/portal/operator/customers?lang="+lang+"&workspace=client-b", nil, "")
		_, operatorPage, _ := b.request("GET", "/portal/operator/customers?lang="+lang+"&workspace="+operatorWorkspace, nil, "")
		if !strings.Contains(pendingPage, "<strong>pending@example.test</strong>") || !strings.Contains(operatorPage, "<strong>"+label+"</strong>") || strings.Contains(operatorPage, operatorSubject) {
			t.Errorf("%s missing an invitation or current operator label", lang)
		}
	}
	b.signOut()
	b.as(operatorSubject)
	b.refused(b.start())
	b.as(customerSubject)
	b.finish(b.start())
	callsBeforeDenied := calls.Load()
	status, body, _ := b.request("GET", "/portal/operator/customers", nil, "")
	if status != http.StatusForbidden || calls.Load() != callsBeforeDenied || strings.Contains(body, "pending@example.test") {
		t.Fatalf("a customer could read profiles from the operator directory: status=%d calls=%d", status, calls.Load())
	}
	const action = operatorAPIRoot + "/members/remove?lang=da&focus=workspace"
	if status, _ := managementNativeRequest(b, action, operatorMembershipForm(b, customerSubject, "client-a")); status != http.StatusForbidden || b.memberships(customerSubject, "client") != 1 {
		t.Fatalf("a customer could remove a membership through the operator form: status=%d", status)
	}
	b.signOut()
	b.as(shared)
	b.finish(b.start())
	const workspacePath = customerWorkspacePath + "?lang=da&workspace=client-a"
	form := checkWorkspaceMemberRemoval(t, mustPage(t, b, workspacePath), "da", workspacePath+"&view=remove&member="+url.QueryEscape(customerSubject))
	form.Set("subject", customerSubject)
	status, headers := managementNativeRequest(b, action, form)
	if status != http.StatusSeeOther || headers.Get("Location") != workspacePath {
		t.Fatalf("removing a member did not return to the same localized workspace: status=%d", status)
	}
	if page := mustPage(t, b, workspacePath); strings.Contains(page, `data-member-removal="`+customerSubject+`"`) || strings.Contains(page, "ada@example.test") || b.memberships(customerSubject, "client") != 0 {
		t.Fatal("the workspace still showed the removed member")
	}
}

func parseWorkspaceRemovalPage(t *testing.T, body string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func checkWorkspaceMemberRemoval(t *testing.T, body, lang, fallback string) url.Values {
	t.Helper()
	var trigger, dialog *html.Node
	for node := range parseWorkspaceRemovalPage(t, body).Descendants() {
		if linkAttribute(node, "data-member-removal") != "" {
			if trigger != nil || node.Data != "a" {
				t.Fatalf("%s workspace has an unexpected member-removal link", lang)
			}
			trigger = node
		}
		if linkAttribute(node, "id") == "remove-member-dialog" {
			if dialog != nil || node.Data != "dialog" {
				t.Fatalf("%s workspace needs exactly one member-removal dialog", lang)
			}
			dialog = node
		}
	}
	if trigger == nil || linkAttribute(trigger, "href") != fallback || linkAttribute(trigger, "data-member-removal") != customerSubject ||
		linkAttribute(trigger, "data-member-name") != "Ada <Example>, ada@example.test" {
		t.Fatalf("%s workspace did not bind the removal link to the member and fallback route", lang)
	}
	if dialog == nil || workspaceRemovalHasAttribute(dialog, "open") || !strings.Contains(maintenanceText(dialog), "client-a") {
		t.Fatalf("%s workspace did not show its name inside an initially closed removal dialog", lang)
	}
	cancel := "Cancel"
	if lang == "da" {
		cancel = "Annuller"
	}
	var targets, cancels int
	for node := range dialog.Descendants() {
		if workspaceRemovalHasAttribute(node, "data-member-removal-target") {
			targets++
		}
		if node.Data == "button" && workspaceRemovalHasAttribute(node, "data-member-removal-cancel") &&
			linkAttribute(node, "type") == "button" && maintenanceText(node) == cancel {
			cancels++
		}
	}
	if targets != 1 || cancels != 1 {
		t.Fatalf("%s removal dialog is missing its target or cancel button", lang)
	}
	return workspaceMemberRemovalForm(t, dialog, lang, "")
}

func workspaceRemovalHasAttribute(node *html.Node, key string) bool {
	return slices.ContainsFunc(node.Attr, func(attribute html.Attribute) bool { return attribute.Key == key })
}

func workspaceMemberRemovalForm(t *testing.T, container *html.Node, lang, subject string) url.Values {
	t.Helper()
	action := operatorAPIRoot + "/members/remove?lang=" + lang + "&focus=workspace"
	var form *html.Node
	for node := range container.Descendants() {
		if node.Data == "form" && linkAttribute(node, "action") == action {
			if form != nil || linkAttribute(node, "method") != "post" {
				t.Fatalf("%s removal confirmation needs a single POST form", lang)
			}
			form = node
		}
	}
	if form == nil {
		t.Fatalf("%s removal form is missing", lang)
	}
	label := "Remove from workspace"
	if lang == "da" {
		label = "Fjern fra arbejdsområdet"
	}
	fields := url.Values{}
	submits := 0
	for node := range form.Descendants() {
		if node.Data == "input" && linkAttribute(node, "type") == "hidden" {
			fields.Add(linkAttribute(node, "name"), linkAttribute(node, "value"))
		}
		if node.Data == "button" && linkAttribute(node, "type") == "submit" {
			if workspaceRemovalHasAttribute(node, "disabled") != (subject == "") ||
				!slices.Contains(strings.Fields(linkAttribute(node, "class")), "operator-danger-button") || maintenanceText(node) != label {
				t.Fatalf("%s removal form has the wrong confirmation button", lang)
			}
			submits++
		}
	}
	if submits != 1 || len(fields["csrf_token"]) != 1 || fields.Get("csrf_token") == "" ||
		!slices.Equal(fields["workspace"], []string{"client-a"}) || !slices.Equal(fields["subject"], []string{subject}) {
		t.Fatalf("%s removal form has the wrong button, CSRF, workspace or member fields", lang)
	}
	return fields
}
