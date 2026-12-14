package identity

// cspell:words Placering

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// This independent literal specifies the entire ordinary request-form main.
// It never calls the application renderer or edits a rendered document to make
// an expectation. Unchanged states retain their frozen bodies.
const ordinaryRequestFormExpectation = `<main id="main"><div class="intro project-header">
<nav class="project-breadcrumb" aria-label="@LOCATION@"><a href="/portal/requests?lang=@LANG@">@REQUESTS@</a></nav><h1>@HEADING@</h1>
<p>@INTRO@</p></div>
<section class="project-content" aria-label="@TITLE@">
@ERROR@

<form class="contact-form request-form project-panel project-intake" method="post" action="/portal/requests">
<input type="hidden" name="csrf_token" value=""><input type="hidden" name="submission_key" value="fictional-submission"><input type="hidden" name="lang" value="@LANG@">
<div class="request-composer">
<div class="request-composer-brief">
<h2>@DETAILS@</h2>
<div class="request-composer-fields"><div>
<label for="request-product">@QUESTION@</label>
<select id="request-product" name="product" required aria-describedby="request-assessment">@OPTIONS@</select>
<p id="request-assessment">@ASSESSMENT@</p>
</div><div>
<label for="request-title">@PROJECT@</label><input id="request-title" name="title" value="Fictional request" maxlength="240" data-character-limit="120" required aria-describedby="title-limit"><p id="title-limit" class="field-limit">@TITLE_LIMIT@</p>
</div></div>
<label for="request-brief">@GOAL@</label><textarea id="request-brief" name="brief" rows="5" maxlength="2400" data-character-limit="1200" required aria-describedby="brief-limit request-privacy">Synthetic link-validation content</textarea><p id="brief-limit" class="field-limit">@BRIEF_LIMIT@</p>
<p id="request-privacy">@PRIVACY@</p>
</div>
<details class="request-composer-options" data-request-options@OPEN@>
<summary>@OFFER@</summary>
<label for="request-hosting">Hosting</label>
<select id="request-hosting" name="request_hosting">
<option value="">@HELP@</option>
<option value="include">@MANAGED@</option>
<option value="standalone">@STANDALONE@</option>
</select>
<div class="request-pace">
<label for="request-pace">Pace</label>
<select id="request-pace" name="request_pace" aria-describedby="request-pace-hint">
<option value="">@LATER@</option>
<option value="pace-slow">Slow Pace</option><option value="pace-medium">Medium Pace</option><option value="pace-fast">Fast Pace</option>
</select>
<p id="request-pace-hint">@PACE_HINT@</p>
</div>
<fieldset class="request-features">
<legend>@ADDONS@</legend>
<p>@PRICE@</p>
@FEATURES@</fieldset>
</details>
</div>
<div class="request-composer-submit">
<button type="submit">@SEND@</button>
<p>@FREE@</p>
</div>
</form>

</section><br><a class="back" href="/portal/?lang=@LANG@">@BACK@</a></main>`

func ordinaryRequestExpectation(lang, selected string, invalid bool) string {
	words := []string{
		"@LANG@", "en", "@TITLE@", "Your project requests",
		"@HEADING@", "Request an offer", "@INTRO@", "Tell us about your project. You can decide when you receive an offer.",
		"@DETAILS@", "Your project", "@OFFER@", "Hosting and add-ons (optional)", "@LOCATION@", "Location",
		"@HELP@", "Help me decide", "@MANAGED@", "Managed hosting", "@STANDALONE@", "No hosting", "@LATER@", "Decide later",
		"@PACE_HINT@", "Optional capacity for ongoing development with managed hosting.", "@ADDONS@", "Common add-ons",
		"@PRICE@", "One-time prices include VAT.", "@FREE@", "Sending a request is free.",
		"@QUESTION@", "What would you like to build?", "@ASSESSMENT@", "For other requests, we first assess whether we can help. Any work, price and timeline need a separate agreement.",
		"@PROJECT@", "Project title", "@TITLE_LIMIT@", "A short title (up to 120 characters).", "@GOAL@", "What should the project help with?", "@BRIEF_LIMIT@", "Describe the goal and needs briefly (up to 1,200 characters).",
		"@PRIVACY@", "Do not include passwords, payment details or sensitive personal information.", "@SEND@", "Send request", "@REQUESTS@", "Your requests", "@BACK@", "Back to your workspace",
	}
	labels := []string{"Website", "Web app", "Service or integration", "Other requests"}
	problem := "The request was not saved. Complete all fields within the shown limits and try again."
	if lang == "da" {
		words = []string{
			"@LANG@", "da", "@TITLE@", "Dine projektforespørgsler",
			"@HEADING@", "Bed om et tilbud", "@INTRO@", "Fortæl os om dit projekt. Du tager stilling, når du har modtaget et tilbud.",
			"@DETAILS@", "Dit projekt", "@OFFER@", "Hosting og tilvalg (valgfrit)", "@LOCATION@", "Placering",
			"@HELP@", "Hjælp mig med at vælge", "@MANAGED@", "Administreret hosting", "@STANDALONE@", "Uden hosting", "@LATER@", "Vælg senere",
			"@PACE_HINT@", "Valgfri kapacitet til videreudvikling med administreret hosting.", "@ADDONS@", "Tilvalg",
			"@PRICE@", "Engangspriser inkl. moms.", "@FREE@", "Det er gratis at sende en forespørgsel.",
			"@QUESTION@", "Hvad vil du bygge?", "@ASSESSMENT@", "Ved andre opgaver vurderer vi først, om vi kan hjælpe. Arbejde, pris og tidsplan kræver en særskilt aftale.",
			"@PROJECT@", "Projektets navn", "@TITLE_LIMIT@", "En kort titel (højst 120 tegn).", "@GOAL@", "Hvad skal projektet hjælpe med?", "@BRIEF_LIMIT@", "Beskriv mål og behov kort (højst 1.200 tegn).",
			"@PRIVACY@", "Medtag ikke adgangskoder, betalingsoplysninger eller følsomme personoplysninger.", "@SEND@", "Send forespørgsel", "@REQUESTS@", "Dine forespørgsler", "@BACK@", "Tilbage til dit arbejdsområde",
		}
		labels = []string{"Hjemmeside", "Webapp", "Service eller integration", "Andre opgaver"}
		problem = "Forespørgslen blev ikke gemt. Udfyld alle felter inden for de viste grænser, og prøv igen."
	}
	options := ""
	for i, kind := range []string{"website", "app", "service", "other"} {
		selection := ""
		if kind == selected {
			selection = "selected"
		}
		options += `<option value="` + kind + `" ` + selection + `>` + labels[i] + `</option>`
	}
	alert, open := "", ""
	if invalid {
		alert = `<p role="alert" class="form-error">` + problem + `</p>`
		open = " open"
	}
	words = append(words, "@OPTIONS@", options, "@ERROR@", alert, "@OPEN@", open, "@FEATURES@", requestFeatureReference(lang))
	return strings.NewReplacer(words...).Replace(ordinaryRequestFormExpectation)
}

func requestFeatureReference(lang string) string {
	var markup strings.Builder
	for _, offer := range []struct {
		id, products, en, da string
		price                int
	}{
		{"language", "website app", "Extra language", "Ekstra sprog", 1500},
		{"contact-form", "website app", "Contact form", "Kontaktformular", 1500},
		{"payments", "website app", "Online payments", "Onlinebetaling", 3000},
		{"news", "website", "News section", "Nyhedssektion", 2500},
		{"accounts", "app", "User accounts and sign-in", "Brugerkonti og login", 4000},
		{"migration", "website", "Content move", "Flytning af indhold", 1500},
		{"seo", "website app", "Search engine setup", "Opsætning til søgemaskiner", 1000},
	} {
		title := offer.en
		if lang == "da" {
			title = offer.da
		}
		fmt.Fprintf(&markup, "<label data-request-products=%q><input type=\"checkbox\" name=\"request_addon\" value=%q><span>%s</span><span class=\"request-feature-price\">%d DKK</span></label>\n", offer.products, offer.id, title, offer.price)
	}
	return markup.String()
}

var maintenanceOrdinaryRequestDigests = ordinaryRequestReferences()

func ordinaryRequestReferences() []string {
	// Preserve the unchanged states from the original table. Every inventory
	// consumer requires the complete ordinary table.
	original := maintenanceReferenceDigests["requests.html"]
	if len(original) != 38 {
		return nil
	}
	result := slices.Clone(original)
	for l, lang := range []string{"en", "da"} {
		for p, product := range []string{"website", "app", "service"} {
			for v := range 2 {
				digest, err := maintenanceMainDigest(ordinaryRequestExpectation(lang, product, v == 1), false)
				if err != nil {
					return nil
				}
				result[l*19+p*4+v] = digest
			}
		}
	}
	// The ordinary accepted receipt leads with the agreement. Task mode keeps
	// its historical layout through maintenanceReferenceDigests.
	result[17] = "75f10082787d25afc2bbe9dd22deb54c4fbf673935f5137dad991d329d2a4dd6"
	result[36] = "552ad87c2c635ae62198192ff1ed4cfead5fd238b7b7be12e901a22b1b59ff0d"
	// Shared offers present prices before the scope. The review adds a labelled
	// decision panel around the same versioned offer. Indices follow maintenanceCases.
	result[3] = "38563420110e6bd8484a111970fcf66fdafeda57ea9c9059e15b5ae4f5149f08"
	result[7] = "d694e8047a2820be3bd07c0730fff6ad6c37de8019a50eb16c200c0c87bb05e2"
	result[11] = "6d02c7068258a992d77c46f3115c712aa48889b36da49e9b4796e7dc92bfd1b8"
	result[15] = "9d0602b44ca906cea5e503e1273a5f2d78305828fdfcde0fd11dd08dfe1d60eb"
	result[22] = "f01bf314ea0e7a57a3b275185b15561a2f20acc14179ce83abe487e7a579b5ef"
	result[26] = "d0641e7ee640d916a64c4d229dba842b3e07001dd8e0a654b6604cc68657e42f"
	result[30] = "8f4d44149e24042478e699b276f5dbba8a580966ea25fd33a3e6bded7ae1df78"
	result[34] = "8c6835540bbdbce071afaea07ac78ce711986529bee695fb250fee7b283bd36a"
	return result
}

func TestContactMaintenanceRequestReferenceBoundary(t *testing.T) {
	original := maintenanceOrdinaryRequestDigests
	if len(original) != 38 || slices.Equal(original, maintenanceReferenceDigests["requests.html"]) {
		t.Fatal("independent complete ordinary request references required")
	}
	pages, err := renderedMaintenancePages("requests.html")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { maintenanceOrdinaryRequestDigests = original }()
	for _, invalid := range [][]string{nil, original[:37], slices.Repeat([]string{"malformed"}, 38)} {
		maintenanceOrdinaryRequestDigests = invalid
		if !slices.Equal(maintenanceBodyReferences("requests.html", true), maintenanceReferenceDigests["requests.html"]) {
			t.Fatal("ordinary override changed frozen task oracle")
		}
		if !*maintenanceTask && checkMaintenanceInventoryPage("requests.html", 0, pages[0].markup, false) == nil {
			t.Fatal("incomplete ordinary oracle accepted")
		}
	}
	maintenanceOrdinaryRequestDigests = original
	if *maintenanceTask {
		return
	}
	for i, page := range pages {
		if err := checkMaintenanceInventoryPage("requests.html", i, page.markup, false); err != nil {
			t.Fatalf("ordinary request %d: %v", i, err)
		}
		if original[i] == maintenanceReferenceDigests["requests.html"][i] {
			continue
		}
		markup := strings.Replace(page.markup, "Appearance", "Colour theme", 1)
		markup = strings.Replace(markup, "Udseende", "Farvetema", 1)
		if err := checkMaintenanceInventoryPage("requests.html", i, markup, true); err == nil || err.Error() != "maintained page state differs from frozen reference" {
			t.Fatalf("ordinary form entered frozen task oracle: %v", err)
		}
	}
	for name, mutate := range map[string]func(string) string{
		"missing other": func(s string) string {
			return strings.Replace(s, `<option value="other" >Other requests</option>`, "", 1)
		},
		"wrong other":     func(s string) string { return strings.Replace(s, `value="other"`, `value="misc"`, 1) },
		"wrong selection": func(s string) string { return strings.Replace(s, `value="website" selected`, `value="website"`, 1) },
		"missing assessment": func(s string) string {
			return strings.Replace(s, `<p id="request-assessment">`, `<p id="request-assessment" hidden>`, 1)
		},
		"wrong assessment": func(s string) string {
			return strings.Replace(s, "Any work, price and timeline need a separate agreement.", "Work starts immediately.", 1)
		},
		"broken association": func(s string) string {
			return strings.Replace(s, `aria-describedby="request-assessment"`, `aria-describedby="missing"`, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := mutate(pages[0].markup)
			if bad == pages[0].markup {
				t.Fatal("control did not mutate actual form")
			}
			if checkMaintenanceInventoryPage("requests.html", 0, bad, false) == nil {
				t.Fatal("damaged request form accepted")
			}
		})
	}
}
