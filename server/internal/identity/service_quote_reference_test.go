package identity

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const proposalServiceFieldsReference = `<fieldset aria-describedby="proposal-service-help">
<legend>@TYPE@</legend>
<label for="proposal-service-kind">@CHOOSE@</label><select id="proposal-service-kind" name="service_kind" required><option value="" selected>@PLACEHOLDER@</option><option value="software">@SOFTWARE@</option><option value="appointment">@APPOINTMENT@</option></select>
<p id="proposal-service-help" class="field-limit">@HELP@</p>
<label for="proposal-delivery-days">@DELIVERY@</label><input id="proposal-delivery-days" name="delivery_days" type="number" min="1" max="32767" step="1">
<label for="proposal-appointment-minutes">@DURATION@</label><input id="proposal-appointment-minutes" name="appointment_minutes" type="number" min="1" max="1440" step="1" aria-describedby="proposal-service-help">
<label for="proposal-appointment-terms-en">@EN_TERMS@</label><textarea id="proposal-appointment-terms-en" name="appointment_terms_en" rows="4" maxlength="4000" data-character-limit="2000" aria-describedby="proposal-service-help"></textarea>
<label for="proposal-appointment-terms-da">@DA_TERMS@</label><textarea id="proposal-appointment-terms-da" name="appointment_terms_da" rows="4" maxlength="4000" data-character-limit="2000" aria-describedby="proposal-service-help"></textarea>
<p class="field-limit">@LIMIT@</p>
</fieldset>`

// Validate the new fields and their placement before comparing the rest of the
// triage document with the existing frozen reference.
func checkTriageProposalServiceFields(markup, lang string, expected bool) (string, error) {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return "", err
	}
	var fields *html.Node
	for node := range doc.Descendants() {
		if node.Type == html.ElementNode && node.Data == "fieldset" && linkAttribute(node, "aria-describedby") == "proposal-service-help" {
			if fields != nil {
				return "", errors.New("triage proposal service fields are duplicated")
			}
			fields = node
		}
	}
	if !expected && fields == nil {
		return markup, nil
	}
	if !expected || fields == nil || !maintenanceRendered(fields) {
		return "", errors.New("triage proposal service fields do not match the draft form state")
	}
	form, previous, next := fields.Parent, fields.PrevSibling, fields.NextSibling
	if previous != nil && maintenanceFormattingSpace(previous) {
		previous = previous.PrevSibling
	}
	if form == nil || form.Data != "form" || linkAttribute(form, "method") != "post" ||
		linkAttribute(form, "action") != "/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ/proposals" ||
		previous == nil || previous.Data != "input" || linkAttribute(previous, "name") != "currency" ||
		next == nil || next.Data != "label" || linkAttribute(next, "for") != "scope" {
		return "", errors.New("triage service fields must follow currency and precede scope in the proposal form")
	}
	language := []string{
		"@TYPE@", "Service type", "@CHOOSE@", "Choose the service type", "@PLACEHOLDER@", "Choose a type",
		"@SOFTWARE@", "Software work", "@APPOINTMENT@", "Appointment",
		"@HELP@", "For an appointment, enter its duration and terms in both languages. Leave these fields empty for software work.",
		"@DELIVERY@", "Software delivery (calendar days)",
		"@DURATION@", "Appointment duration (whole minutes)", "@EN_TERMS@", "Appointment terms (English)", "@DA_TERMS@", "Appointment terms (Danish)",
		"@LIMIT@", "Up to 2,000 characters in each appointment terms field.",
	}
	if lang == "da" {
		language = []string{
			"@TYPE@", "Ydelsestype", "@CHOOSE@", "Vælg ydelsestype", "@PLACEHOLDER@", "Vælg en type",
			"@SOFTWARE@", "Softwarearbejde", "@APPOINTMENT@", "Ydelse med aftalt varighed",
			"@HELP@", "Ved en ydelse med aftalt varighed skal du angive varigheden og vilkårene på både engelsk og dansk. Lad disse felter stå tomme ved softwarearbejde.",
			"@DELIVERY@", "Levering af software (kalenderdage)",
			"@DURATION@", "Aftalt varighed (hele minutter)", "@EN_TERMS@", "Vilkår for ydelsen (engelsk)", "@DA_TERMS@", "Vilkår for ydelsen (dansk)",
			"@LIMIT@", "Højst 2.000 tegn i hvert felt med vilkår for ydelsen.",
		}
	}
	matches, err := matchesMaintenanceFragment(fields, strings.NewReplacer(language...).Replace(proposalServiceFieldsReference))
	if err != nil {
		return "", err
	}
	if !matches {
		return "", errors.New("triage proposal service fields differ from their independent reference")
	}
	if err := checkTriageMonthlyTerms(form, lang); err != nil {
		return "", err
	}
	form.RemoveChild(fields)
	var remainder strings.Builder
	if err := html.Render(&remainder, doc); err != nil {
		return "", err
	}
	return remainder.String(), nil
}

// Check the monthly terms instruction independently before restoring the old
// required attribute for comparison with the frozen form.
func checkTriageMonthlyTerms(form *html.Node, lang string) error {
	var terms, help *html.Node
	for node := range form.Descendants() {
		switch linkAttribute(node, "id") {
		case "monthly-terms":
			if terms != nil {
				return errors.New("triage monthly terms field is duplicated")
			}
			terms = node
		case "monthly-terms-help":
			if help != nil {
				return errors.New("triage monthly terms instruction is duplicated")
			}
			help = node
		}
	}
	if terms == nil || terms.Data != "textarea" || terms.Parent != form || help == nil || help.Parent != form || !maintenanceRendered(help) {
		return errors.New("triage monthly terms instruction is missing from the proposal form")
	}
	next := terms.NextSibling
	if next != nil && maintenanceFormattingSpace(next) {
		next = next.NextSibling
	}
	if next != help || linkAttribute(terms, "aria-describedby") != "monthly-terms-help" {
		return errors.New("triage monthly terms instruction is not associated with its field")
	}
	text := "Required if the monthly price is above 0 DKK."
	if lang == "da" {
		text = "Udfyld feltet ved en månedspris over 0 DKK."
	}
	matches, err := matchesMaintenanceFragment(help, `<p id="monthly-terms-help" class="request-brief">`+text+`</p>`)
	if err != nil || !matches {
		return errors.New("triage monthly terms instruction differs from its independent reference")
	}
	for i, attr := range terms.Attr {
		if attr.Key == "aria-describedby" {
			terms.Attr[i] = html.Attribute{Key: "required"}
			break
		}
	}
	// Keep the line break that follows the original textarea.
	if after := help.NextSibling; after != nil && maintenanceFormattingSpace(after) {
		form.RemoveChild(after)
	}
	form.RemoveChild(help)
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
			{`aria-describedby="proposal-service-help"`, `aria-describedby="unbound-service-help"`},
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
