package identity

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestWorkspaceEndAccessRendersDialogAndFallback(t *testing.T) {
	for _, locale := range []struct{ lang, title string }{
		{"en", "End all access"},
		{"da", "Fjern al adgang"},
	} {
		t.Run(locale.lang, func(t *testing.T) {
			const workspace = "Example workshop"
			page := managementPage{
				pageData: pageData{Lang: locale.lang, CSRF: "fixture-token"},
				Detail:   &workspaceView{ID: "fixture-workspace", Name: workspace, Manageable: true},
				View:     "workspace",
			}
			path := customerWorkspacePath + "?lang=" + locale.lang + "&workspace=fixture-workspace"
			detail := renderWorkspaceAccessPage(t, "operator-workspace-detail", page)
			dialog := checkWorkspaceAccessDialog(t, detail, path+"&view=close", workspace, locale.title)
			checkWorkspaceAccessForm(t, dialog, locale.lang, workspace, true)

			page.View = "close"
			fallback := renderWorkspaceAccessPage(t, "operator-workspace-close", page)
			checkWorkspaceAccessForm(t, fallback, locale.lang, workspace, false)
			for node := range fallback.Descendants() {
				if node.Data == "a" && linkAttribute(node, "href") == path {
					return
				}
			}
			t.Fatal("the standalone confirmation has no link back to its workspace")
		})
	}
}

func TestWorkspaceEndAccessHidesConfirmationWhileBillingIsActive(t *testing.T) {
	page := managementPage{
		pageData:      pageData{Lang: "en"},
		Detail:        &workspaceView{ID: "fixture-workspace", Name: "Example workshop", Manageable: true},
		View:          "workspace",
		BillingActive: true,
	}
	detail := renderWorkspaceAccessPage(t, "operator-workspace-detail", page)
	for node := range detail.Descendants() {
		if linkAttribute(node, "id") == "close-workspace-dialog" || workspaceRemovalHasAttribute(node, "data-workspace-close") {
			t.Fatal("workspace with hosting still active shows an end-access dialog or link")
		}
	}
	page.View = "close"
	for node := range renderWorkspaceAccessPage(t, "operator-workspace-close", page).Descendants() {
		if node.Data == "form" {
			t.Fatal("standalone confirmation shows a form with hosting still active")
		}
	}
}

func renderWorkspaceAccessPage(t *testing.T, name string, page managementPage) *html.Node {
	t.Helper()
	var markup strings.Builder
	if err := browserPage.ExecuteTemplate(&markup, name, page); err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(markup.String()))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func checkWorkspaceAccessDialog(t *testing.T, detail *html.Node, fallback, workspace, title string) *html.Node {
	t.Helper()
	var trigger, dialog *html.Node
	for node := range detail.Descendants() {
		if workspaceRemovalHasAttribute(node, "data-workspace-close") {
			trigger = node
		}
		if linkAttribute(node, "id") == "close-workspace-dialog" {
			dialog = node
		}
	}
	if trigger == nil || trigger.Data != "a" || linkAttribute(trigger, "href") != fallback {
		t.Fatal("workspace detail is missing the dialog trigger and standalone route")
	}
	if dialog == nil || dialog.Data != "dialog" || workspaceRemovalHasAttribute(dialog, "open") ||
		!strings.Contains(maintenanceText(dialog), workspace) {
		t.Fatal("workspace detail is missing a closed dialog naming the workspace")
	}
	label := linkAttribute(dialog, "aria-labelledby")
	for node := range dialog.Descendants() {
		if label != "" && linkAttribute(node, "id") == label && maintenanceText(node) == title {
			return dialog
		}
	}
	t.Fatal("workspace confirmation dialog is missing its localized accessible name")
	return nil
}

func checkWorkspaceAccessForm(t *testing.T, container *html.Node, lang, workspace string, modal bool) {
	t.Helper()
	wantAction := operatorAPIRoot + "/workspaces/delete?lang=" + lang + "&focus=workspace"
	var matched int
	for form := range container.Descendants() {
		if form.Data != "form" || linkAttribute(form, "action") != wantAction {
			continue
		}
		checkWorkspaceAccessFields(t, form, workspace, modal)
		matched++
	}
	if matched != 1 {
		t.Fatalf("expected one localized end-access form, found %d", matched)
	}
}

func checkWorkspaceAccessFields(t *testing.T, form *html.Node, workspace string, modal bool) {
	t.Helper()
	fields := map[string]string{}
	var confirmation, submit, cancel *html.Node
	for node := range form.Descendants() {
		switch {
		case node.Data == "input" && linkAttribute(node, "type") == "hidden":
			fields[linkAttribute(node, "name")] = linkAttribute(node, "value")
		case node.Data == "input" && linkAttribute(node, "name") == "confirm":
			confirmation = node
		case node.Data == "button" && linkAttribute(node, "type") == "submit":
			submit = node
		case node.Data == "button" && linkAttribute(node, "type") == "button" && workspaceRemovalHasAttribute(node, "data-workspace-cancel"):
			cancel = node
		}
	}
	if linkAttribute(form, "method") != "post" || fields["csrf_token"] != "fixture-token" || fields["workspace"] != "fixture-workspace" {
		t.Fatal("end-access form lost its POST or existing request fields")
	}
	if confirmation == nil || !workspaceRemovalHasAttribute(confirmation, "required") || linkAttribute(confirmation, "data-match") != workspace {
		t.Fatal("end-access form lost its typed workspace-name requirement")
	}
	if submit == nil || workspaceRemovalHasAttribute(submit, "disabled") != modal || (cancel != nil) != modal {
		t.Fatal("end-access form changed the initial submit or cancel behavior")
	}
}
