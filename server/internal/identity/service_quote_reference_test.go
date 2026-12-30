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
// descriptions and the processing schedule before comparing the recorded form.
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
	if err := removeRunningChoice(editor); err != nil {
		return "", err
	}
	var schedule *html.Node
	for _, section := range serviceQuoteElements(editor, "fieldset") {
		if linkAttribute(section, "id") != "processing-schedule" {
			continue
		}
		if schedule != nil || !maintenanceRendered(section) || serviceQuoteHasAttr(section, "disabled") {
			return "", errors.New("triage offer editor needs one active processing schedule")
		}
		schedule = section
	}
	if schedule == nil || linkAttribute(schedule, "aria-describedby") != "processing-schedule-help" ||
		len(serviceQuoteElements(schedule, "legend")) != 1 ||
		!slices.ContainsFunc(serviceQuoteElements(schedule, "p"), func(node *html.Node) bool {
			return linkAttribute(node, "id") == "processing-schedule-help" && strings.TrimSpace(serviceQuoteText(node)) != "" && maintenanceRendered(node)
		}) {
		return "", errors.New("triage processing schedule needs a legend and instructions")
	}
	for _, lang := range []string{"en", "da"} {
		// Native language tags must survive a disabled or blocked script.
		// Check both controls before comparing with the original editor.
		for _, prefix := range []string{"appointment_terms_", "processing_schedule_"} {
			fields := controls[prefix+lang]
			if len(fields) != 1 || linkAttribute(fields[0], "lang") != lang {
				return "", errors.New("wrong language for offer terms")
			}
			fields[0].Attr = slices.DeleteFunc(fields[0].Attr, func(a html.Attribute) bool { return a.Key == "lang" })
		}
		id := "processing-schedule-" + lang
		fields := controls["processing_schedule_"+lang]
		if len(fields) != 1 || fields[0].Data != "textarea" || linkAttribute(fields[0], "id") != id ||
			fields[0].Parent != schedule || !maintenanceRendered(fields[0]) || serviceQuoteHasAttr(fields[0], "disabled") ||
			linkAttribute(fields[0], "maxlength") != "4000" || linkAttribute(fields[0], "data-character-limit") != "2000" ||
			!slices.ContainsFunc(serviceQuoteElements(schedule, "label"), func(node *html.Node) bool {
				return linkAttribute(node, "for") == id && strings.TrimSpace(serviceQuoteText(node)) != "" && maintenanceRendered(node)
			}) {
			return "", errors.New("triage processing schedule needs both labelled and bounded text fields")
		}
	}
	if before := schedule.PrevSibling; before != nil && before.Type == html.TextNode && strings.TrimSpace(before.Data) == "" {
		schedule.Parent.RemoveChild(before)
	}
	schedule.Parent.RemoveChild(schedule)
	var projected strings.Builder
	if err := html.Render(&projected, doc); err != nil {
		return "", err
	}
	return projected.String(), nil
}

// removeRunningChoice takes out the box for an application that already runs, which is
// newer than the recorded form. It has to be there once, unticked, labelled and explained.
func removeRunningChoice(editor *html.Node) error {
	boxes := serviceQuoteControls(editor)["already_runs"]
	if len(boxes) != 1 || linkAttribute(boxes[0], "type") != "checkbox" || serviceQuoteHasAttr(boxes[0], "checked") || !maintenanceRendered(boxes[0]) {
		return errors.New("triage offer editor needs one unticked box for an application that already runs")
	}
	label := boxes[0].Parent
	help := label.NextSibling
	for help != nil && help.Type != html.ElementNode {
		help = help.NextSibling
	}
	if label.Data != "label" || linkAttribute(label, "for") != linkAttribute(boxes[0], "id") || strings.TrimSpace(serviceQuoteText(label)) == "" ||
		help == nil || linkAttribute(help, "id") != linkAttribute(boxes[0], "aria-describedby") || strings.TrimSpace(serviceQuoteText(help)) == "" {
		return errors.New("the box for an application that already runs needs a label and an explanation")
	}
	for _, node := range []*html.Node{label, help} {
		if before := node.PrevSibling; before != nil && before.Type == html.TextNode && strings.TrimSpace(before.Data) == "" {
			node.Parent.RemoveChild(before)
		}
		node.Parent.RemoveChild(node)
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
			{` aria-describedby="" required`, ` required`},
			{`aria-describedby="" required`, `aria-describedby="unknown-catalogue-price" required`},
			{`id="processing-schedule"`, `hidden id="processing-schedule"`},
			{`for="processing-schedule-da"`, `for="unbound-danish-schedule"`},
			{`name="processing_schedule_en"`, `name="unknown_processing_schedule"`},
		} {
			bad := strings.Replace(page.markup, change[0], change[1], 1)
			if bad == page.markup || checkMaintenanceInventoryPage("triage.html", i, bad, *maintenanceTask) == nil {
				t.Fatalf("triage state %d accepted altered service fields %q", i, change[0])
			}
		}
	}
}
