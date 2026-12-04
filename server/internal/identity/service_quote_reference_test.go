package identity

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// The recorded triage body includes the complete editor. Verify that every
// draft state also exposes exactly one active form with the native destination.
func checkTriageOfferEditor(markup string, expected bool) error {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return err
	}
	var editor *html.Node
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode || node.Data != "form" ||
			linkAttribute(node, "action") != "/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ/proposals" {
			continue
		}
		if editor != nil {
			return errors.New("triage offer editor is duplicated")
		}
		editor = node
	}
	if (editor != nil) != expected {
		return errors.New("triage offer editor does not match the draft state")
	}
	if editor != nil && (linkAttribute(editor, "method") != "post" ||
		linkAttribute(editor, "aria-labelledby") != "offer-editor-title" || !maintenanceRendered(editor)) {
		return errors.New("triage offer editor must be active and labelled")
	}
	return nil
}

func TestContactMaintenanceTriageServiceFieldsReference(t *testing.T) {
	pages, err := renderedMaintenancePages("triage.html")
	if err != nil || len(pages) != 24 {
		t.Fatal("actual triage inventory unavailable", err)
	}
	for i, page := range pages {
		if !maintenanceDraftKey("triage.html", i) {
			continue
		}
		for _, change := range [][2]string{
			{`name="service_kind" required`, `name="service_kind"`},
			{`name="delivery_days" type="number" min="1"`, `name="delivery_days" type="number" min="0"`},
			{`for="proposal-delivery-days"`, `for="unknown-delivery-field"`},
			{`max="1440"`, `max="1441"`},
			{`aria-labelledby="offer-editor-title"`, `aria-labelledby="unbound-editor-title"`},
			{`aria-describedby="monthly-terms-help"`, `aria-describedby="unbound-monthly-terms-help"`},
			{`<p id="monthly-terms-help"`, `<p hidden id="monthly-terms-help"`},
		} {
			bad := strings.Replace(page.markup, change[0], change[1], 1)
			if bad == page.markup || checkMaintenanceInventoryPage("triage.html", i, bad, *maintenanceTask) == nil {
				t.Fatalf("triage state %d accepted altered service fields %q", i, change[0])
			}
		}
	}
}
