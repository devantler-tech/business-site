package identity

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// The recorded triage body includes the complete editor. Verify that every
// draft state also exposes exactly one active form with the native destination.
// The frozen cases have no saved catalogue reference. Check both empty price
// descriptions before projecting their inputs back to the recorded form.
func checkTriageOfferEditor(markup string, expected bool) (string, error) {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return "", err
	}
	var editor *html.Node
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode || node.Data != "form" ||
			linkAttribute(node, "action") != "/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ/proposals" {
			continue
		}
		if editor != nil {
			return "", errors.New("triage offer editor is duplicated")
		}
		editor = node
	}
	if (editor != nil) != expected {
		return "", errors.New("triage offer editor does not match the draft state")
	}
	if editor == nil {
		return markup, nil
	}
	if linkAttribute(editor, "method") != "post" ||
		linkAttribute(editor, "aria-labelledby") != "offer-editor-title" || !maintenanceRendered(editor) {
		return "", errors.New("triage offer editor must be active and labelled")
	}
	controls := serviceQuoteControls(editor)
	for _, field := range []string{"one_time_dkk", "monthly_dkk"} {
		inputs := controls[field]
		if len(inputs) != 1 || inputs[0].Data != "input" {
			return "", errors.New("triage offer editor needs one input for each price")
		}
		input := inputs[0]
		description := slices.Index(input.Attr, html.Attribute{Key: "aria-describedby"})
		if description < 0 {
			return "", errors.New("triage offer without a catalogue price must have empty price descriptions")
		}
		input.Attr = slices.Delete(input.Attr, description, description+1)
	}
	var projected strings.Builder
	if err := html.Render(&projected, doc); err != nil {
		return "", err
	}
	return projected.String(), nil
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
			{` aria-describedby="" required`, ` required`},
			{`aria-describedby="" required`, `aria-describedby="unknown-catalogue-price" required`},
		} {
			bad := strings.Replace(page.markup, change[0], change[1], 1)
			if bad == page.markup || checkMaintenanceInventoryPage("triage.html", i, bad, *maintenanceTask) == nil {
				t.Fatalf("triage state %d accepted altered service fields %q", i, change[0])
			}
		}
	}
}
