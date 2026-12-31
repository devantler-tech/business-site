package identity

// cspell:words færdigt Placering

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// This independent literal specifies the entire ordinary request-form main.
// It never calls the application renderer or edits a rendered document to make
// an expectation. Unchanged states retain their frozen bodies.
const ordinaryRequestFormExpectation = `<main id="main"><div class="intro" data-project-flow>
<nav class="project-breadcrumb" aria-label="@LOCATION@"><a href="/portal/requests?lang=@LANG@">@REQUESTS@</a></nav><h1>@HEADING@</h1>
<p>@INTRO@</p></div>
<section aria-label="@TITLE@">
@ERROR@

<form class="contact-form request-form project-panel project-intake" method="post" data-unsaved="@UNSAVED@" action="/portal/requests">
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
		"@HEADING@", "Request a proposal", "@INTRO@", "Tell us about your project. You can decide when you receive a proposal.",
		"@DETAILS@", "Your project", "@OFFER@", "Hosting and add-ons (optional)", "@LOCATION@", "Location",
		"@HELP@", "Help me decide", "@MANAGED@", "Managed hosting", "@STANDALONE@", "No hosting", "@LATER@", "Decide later",
		"@PACE_HINT@", "Optional capacity for ongoing development with managed hosting. Pace starts, and costs money, only from the 1st of the month after the project is complete.", "@ADDONS@", "Common add-ons",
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
			"@PACE_HINT@", "Valgfri kapacitet til videreudvikling med administreret hosting. Pace begynder og koster først noget fra den 1. i måneden efter, at projektet er færdigt.", "@ADDONS@", "Tilvalg",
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
	alert, open, unsaved := "", "", ""
	if invalid {
		alert = `<p role="alert" class="form-error">` + problem + `</p>`
		open, unsaved = " open", "true"
	}
	words = append(words, "@OPTIONS@", options, "@ERROR@", alert, "@OPEN@", open, "@UNSAVED@", unsaved, "@FEATURES@", requestFeatureReference(lang))
	return strings.NewReplacer(words...).Replace(ordinaryRequestFormExpectation)
}

func requestFeatureReference(lang string) string {
	var markup strings.Builder
	for _, offer := range []struct {
		id, products, en, da string
		price                string
	}{
		{"language", "website app", "Extra language", "Ekstra sprog", "1,500"},
		{"contact-form", "website app", "Contact form", "Kontaktformular", "1,500"},
		{"payments", "website app", "Online payments", "Onlinebetaling", "3,000"},
		{"news", "website", "News section", "Nyhedssektion", "2,500"},
		{"accounts", "app", "User accounts and sign-in", "Brugerkonti og login", "4,000"},
		{"migration", "website", "Content move", "Flytning af indhold", "1,500"},
		{"seo", "website app", "Search engine setup", "Opsætning til søgemaskiner", "1,000"},
	} {
		title, price := offer.en, offer.price
		if lang == "da" {
			title, price = offer.da, strings.Replace(offer.price, ",", ".", 1)
		}
		fmt.Fprintf(&markup, "<label data-request-products=%q><input type=\"checkbox\" name=\"request_addon\" value=%q><span>%s</span><span class=\"request-feature-price\">%s DKK</span></label>\n", offer.products, offer.id, title, price)
	}
	return markup.String()
}

// The ordinary acceptance reference describes the current terms and the
// separate original brief without using the application renderer.
const ordinaryAcceptedReceipt = `<main id="main"><div class="intro"><h1>Fictional request</h1>
</div>
<section aria-label="@TITLE@">


<section class="proposal-summary" aria-label="@RECEIPT@"><h2>@ACCEPTED@ — Version 1</h2>
<p>@NOTICE@</p><p>@RECORDED@ (UTC): <time datetime="2026-10-01T12:00:00Z">2026-10-01 12:00</time></p><dl class="request-receipt">
  <dt>@SCOPE@</dt><dd class="request-brief">Fictional scope</dd>
  <dt>@DELIVERABLES@</dt><dd class="request-brief">Fictional deliverables</dd>
  <dt>@ONCE@</dt><dd>@PRICE@</dd><dd class="request-brief">One iteration</dd><dt>@MONTHLY@</dt><dd>99 DKK</dd><dd class="request-brief">Hosting</dd></dl></section><details class="offer-original-request"><summary>@ORIGINAL@</summary>
<dl class="request-receipt"><dt>@PROJECT@</dt><dd>Fictional request</dd><dt>@OFFERING@</dt><dd>@SERVICE@</dd><dt>@BRIEF@</dt><dd class="request-brief">Synthetic link-validation content</dd><dt>@RECEIVED@ (UTC)</dt><dd><time datetime="2026-10-01T12:00:00Z">2026-10-01 12:00</time></dd></dl>
</details>


</section><a class="back" href="/portal/requests?lang=@LANG@">@REQUESTS@</a><br><a class="back" href="/portal/?lang=@LANG@">@BACK@</a></main>`

func ordinaryAcceptedReceiptExpectation(lang string) string {
	words := []string{
		"@LANG@", "en", "@TITLE@", "Your project requests", "@RECEIPT@", "Recorded acceptance",
		"@ACCEPTED@", "Acceptance recorded", "@NOTICE@", "This is the currently shared proposal. This receipt does not approve work or payment.",
		"@RECORDED@", "Recorded", "@SCOPE@", "Scope", "@DELIVERABLES@", "Deliverables",
		"@ONCE@", "One-time price", "@PRICE@", "2,995 DKK", "@MONTHLY@", "Monthly price", "@ORIGINAL@", "Your original request",
		"@PROJECT@", "Project", "@OFFERING@", "Offering", "@SERVICE@", "Service or integration", "@BRIEF@", "Brief",
		"@RECEIVED@", "Received", "@REQUESTS@", "Your requests", "@BACK@", "Back to your workspace",
	}
	if lang == "da" {
		words = []string{
			"@LANG@", "da", "@TITLE@", "Dine projektforespørgsler", "@RECEIPT@", "Registreret accept",
			"@ACCEPTED@", "Accept registreret", "@NOTICE@", "Dette er det aktuelt delte tilbud. Arbejde og betaling er ikke godkendt af denne kvittering.",
			"@RECORDED@", "Registreret", "@SCOPE@", "Omfang", "@DELIVERABLES@", "Leverancer",
			"@ONCE@", "Engangspris", "@PRICE@", "2.995 DKK", "@MONTHLY@", "Månedspris", "@ORIGINAL@", "Din oprindelige forespørgsel",
			"@PROJECT@", "Projekt", "@OFFERING@", "Type", "@SERVICE@", "Service eller integration", "@BRIEF@", "Forespørgsel",
			"@RECEIVED@", "Modtaget", "@REQUESTS@", "Dine forespørgsler", "@BACK@", "Tilbage til dit arbejdsområde",
		}
	}
	return strings.NewReplacer(words...).Replace(ordinaryAcceptedReceipt)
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
		digest, err := maintenanceMainDigest(ordinaryAcceptedReceiptExpectation(lang), false)
		if err != nil {
			return nil
		}
		result[l*19+17] = digest
	}
	// Shared offers lead with the versioned proposal and its decision controls.
	// The independently compared bodies move the proposal ahead of the brief.
	result[3] = "5e4e04c2af50a258d5ac2ccea201eed26bf4d30a893ee46623e83aaabc0fe3f1"
	result[7] = "70bb9e326afb373e93fe9bb6c51974d6abf2363d17b476095626d72fe0d6ba13"
	result[11] = "84f3f594737777036a8d6f03dbc7ce783374bb37f03e5ae29ebd1b30e52c97fd"
	result[15] = "fccb22a95aa5c9689a0bfdae757b5492a0d22c30a43d656c316c475e64e6f3a6"
	result[22] = "1fd9fe9a876f73e607941b306f12b34513250c640e536043509e33fada4f9965"
	result[26] = "3f3927e2b7bc9f78fcc60f7bcd8d57532526d0b970099aa347d0605123fb24fd"
	result[30] = "9d63764ab004190d803134e85807355fcfc7d4678f5f8b13b048b7e59dec4fb1"
	result[34] = "6933775ea4c9fcd39a405690bd0e17939f8e9030d782181fab52a134fd3b02fc"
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
		want := "maintained page state differs from frozen reference"
		states := maintenanceCases["requests.html"]
		if states[i%len(states)] == "accepted-current" {
			want = "request receipt stage heading differs from its independent reference"
		}
		if err := checkMaintenanceInventoryPage("requests.html", i, markup, true); err == nil || err.Error() != want {
			t.Fatalf("ordinary request %d entered frozen task oracle: %v", i, err)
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
	accepted := slices.Index(maintenanceCases["requests.html"], "accepted-current")
	if accepted < 0 {
		t.Fatal("current acceptance missing from request inventory")
	}
	for _, control := range []struct{ old, changed string }{
		{"Acceptance recorded — Version 1", "Acceptance recorded — Version 2"},
		{"<dd class=\"request-brief\">Fictional scope</dd>", "<dd class=\"request-brief\">Fictional scope</dd><dd>Fictional scope</dd>"},
		{"<details class=\"offer-original-request\">", "<details class=\"offer-original-request\" open>"},
	} {
		markup := pages[accepted].markup
		bad := strings.Replace(markup, control.old, control.changed, 1)
		if bad == markup {
			t.Fatalf("control did not mutate the accepted receipt: %q", control.old)
		}
		if err := checkMaintenanceInventoryPage("requests.html", accepted, bad, false); err == nil || err.Error() != "maintained page state differs from frozen reference" {
			t.Fatalf("receipt reference did not reject %q: %v", control.changed, err)
		}
	}
}
