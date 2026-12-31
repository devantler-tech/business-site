package identity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// This test-only option selects ADR 0014's identical source task, not an app flag.
var maintenanceTask = flag.Bool("contact-maintenance-task", false, "check the frozen bilingual source task instead of the unchanged presentation")

// TestContactMaintenanceDeclineReasonReference checks the optional review form
// outside the frozen inventory, whose review does not offer a decline.
func TestContactMaintenanceDeclineReasonReference(t *testing.T) {
	// cspell:words sagde ubesvaret fandt
	for _, trial := range []struct {
		lang, question string
		answers        [6]string
	}{
		{"en", "What made you say no? (optional)", [6]string{"Leave unanswered", "The price is too high", "It isn&#39;t what I need", "It takes too long", "I found another solution", "Something else"}},
		{"da", "Hvorfor sagde du nej? (valgfrit)", [6]string{"Lad stå ubesvaret", "Prisen er for høj", "Det er ikke det, jeg har brug for", "Det tager for lang tid", "Jeg fandt en anden løsning", "Noget andet"}},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			const requestPath = "/portal/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			r := httptest.NewRequest("GET", "https://portal.example.invalid"+requestPath+"?lang="+trial.lang, nil)
			request := projectRequest{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Product: "website", Title: "Fictional request"}
			offer := projectProposal{Version: 1}
			page := (&browser{}).requestPage(r, "review", request, nil, "")
			page.CanDecline = true
			page.DeclineFeedback = true
			page.SharedProposal = &offer
			page.Review = &proposalReview{Key: request.ID, Proposal: offer}
			var markup strings.Builder
			if err := browserPage.ExecuteTemplate(&markup, "requests.html", page); err != nil {
				t.Fatal(err)
			}
			_, decline, found := strings.Cut(markup.String(), `action="`+requestPath+`/proposal-decline">`)
			form, _, closed := strings.Cut(decline, "</form>")
			question := `<label for="proposal-decline-reason">` + trial.question + `</label>`
			expected := question + "\n" + `<select id="proposal-decline-reason" name="reason">` + "\n  "
			for i, code := range []string{"", "price", "fit", "timing", "alternative", "other"} {
				expected += `<option value="` + code + `">` + trial.answers[i] + `</option>`
				if i == 0 {
					expected += "\n  "
				}
			}
			expected += "\n</select>\n" + `<button type="submit" class="operator-secondary" aria-describedby="offer-decline-note">`
			if !found || !closed || strings.Count(form, expected) != 1 || strings.Count(markup.String(), `name="reason"`) != 1 {
				t.Fatal("the decline form differs from its independent optional reason reference")
			}
		})
	}
}

// maintenanceContactViews is the frozen order shared by inventory consumers.
var maintenanceContactViews = [...]string{"", "invalid", "conflict", "verification", "confirm", "confirmed"}

// maintenanceProblem separates confirmation views from error presentation.
func maintenanceProblem(view string) string {
	if view == "confirm" || view == "confirmed" {
		return ""
	}
	return view
}

// maintenanceContactCase keeps the bilingual state index identical in controls.
func maintenanceContactCase(index int) contactPageData {
	lang := "en"
	if index >= len(maintenanceContactViews) {
		lang = "da"
	}
	return maintenancePage(lang, maintenanceContactViews[index%len(maintenanceContactViews)])
}

// maintenanceContactPages requires the actual complete bilingual source output.
func maintenanceContactPages(t *testing.T) []linkPage {
	t.Helper()
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 2*len(maintenanceContactViews) {
		t.Fatal("actual contact inventory unavailable")
	}
	return pages
}

// These mutations retain the actual main body, unlike a partial-document probe.
func TestContactMaintenanceFullFrameRejections(t *testing.T) {
	for name := range maintenanceCases {
		pages, err := renderedMaintenancePages(name)
		if err != nil {
			t.Fatal(err)
		}
		for index, page := range pages {
			for _, target := range []string{"brand", "skip", "language", "stylesheet", "script", "theme-label-hidden", "theme-label-inert", "theme-select-hidden", "theme-select-inert"} {
				t.Run(name+"/"+strconv.Itoa(index)+"/"+target, func(t *testing.T) {
					bad := maintenanceAlter(t, page.markup, func(n *html.Node) bool {
						switch target {
						case "brand", "skip":
							return n.Data == "a" && linkAttribute(n, "class") == target
						case "language":
							return n.Data == "a" && linkAttribute(n, "lang") != ""
						case "stylesheet":
							return n.Data == "link" && linkAttribute(n, "rel") == "stylesheet"
						case "script":
							return n.Data == "script"
						case "theme-label-hidden", "theme-label-inert":
							return n.Data == "label" && n.LastChild != nil && n.LastChild.Data == "select" && linkAttribute(n.LastChild, "id") == "theme"
						default:
							return n.Data == "select" && linkAttribute(n, "id") == "theme"
						}
					}, func(n *html.Node) {
						switch {
						case strings.HasSuffix(target, "-hidden"):
							n.Attr = append(n.Attr, html.Attribute{Key: "hidden"})
						case strings.HasSuffix(target, "-inert"):
							n.Attr = append(n.Attr, html.Attribute{Key: "inert"})
						default:
							n.Parent.RemoveChild(n)
						}
					})
					if checkMaintenanceInventoryPage(name, index, bad, *maintenanceTask) == nil {
						t.Fatal("damaged complete private frame was accepted")
					}
				})
			}
		}
	}
}

// Synthetic task expectations are validator controls, not frozen task samples.
func TestContactMaintenanceExplicitTaskBody(t *testing.T) {
	for index, page := range maintenanceContactPages(t) {
		data := maintenanceContactCase(index)
		markup := page.markup
		if !*maintenanceTask {
			markup = maintenanceHintFixture(t, markup, data.Lang)
		}
		if err := checkMaintenanceState(markup, data, true); err != nil {
			t.Fatalf("literal task fixture: %v", err)
		}
		for label, child := range map[string]string{
			"empty span":      `<span></span>`,
			"class span":      `<span class="unexpected"></span>`,
			"event span":      `<span onclick="unexpected()"></span>`,
			"empty paragraph": `<p></p>`,
		} {
			t.Run(strconv.Itoa(index)+"/"+label, func(t *testing.T) {
				bad := strings.Replace(markup, `<p id="contact-name-help">`, `<p id="contact-name-help">`+child, 1)
				if bad == markup {
					t.Fatal("control failed to alter the hint")
				}
				if checkMaintenanceState(bad, data, true) == nil {
					t.Fatal("extra task hint subtree was accepted")
				}
			})
		}
	}
}

// maintenanceHintFixture applies only the literal registered hint to validator
// input. It never renders or changes either separately frozen task source.
func maintenanceHintFixture(t *testing.T, markup, lang string) string {
	t.Helper()
	return maintenanceAlter(t, markup, func(n *html.Node) bool {
		return n.Data == "input" && linkAttribute(n, "id") == "contact-name"
	}, func(n *html.Node) {
		n.Attr = append(n.Attr, html.Attribute{Key: "aria-describedby", Val: "contact-name-help"})
		hint := "You can update these details later."
		if lang == "da" {
			hint = "Du kan ændre oplysningerne senere."
		}
		paragraph := &html.Node{Type: html.ElementNode, Data: "p", Attr: []html.Attribute{{Key: "id", Val: "contact-name-help"}}}
		paragraph.AppendChild(&html.Node{Type: html.TextNode, Data: hint})
		n.Parent.InsertBefore(paragraph, n.NextSibling)
	})
}

func TestContactMaintenanceCompleteBodyRejections(t *testing.T) {
	for index, page := range maintenanceContactPages(t) {
		data := maintenanceContactCase(index)
		for _, target := range []string{"main", "intro", "heading", "section", "reload", "workspace"} {
			t.Run(strconv.Itoa(index)+"/"+target, func(t *testing.T) {
				bad := maintenanceAlterBody(t, page.markup, data.Lang, target)
				if checkMaintenanceState(bad, data, *maintenanceTask) == nil {
					t.Fatal("incomplete contact body was accepted")
				}
			})
		}
	}
}

// Altered validator inputs are refusal controls, never comparative samples.
func maintenanceAlterBody(t *testing.T, markup, lang, target string) string {
	t.Helper()
	return maintenanceAlter(t, markup, func(n *html.Node) bool {
		switch target {
		case "main", "section":
			return n.Data == target
		case "intro":
			return n.Data == "div" && linkAttribute(n, "class") == "intro"
		case "heading":
			return n.Data == "h1"
		case "reload":
			return n.Data == "a" && linkAttribute(n, "href") == "/portal/contact?lang="+lang
		default:
			return n.Data == "a" && linkAttribute(n, "href") == "/portal/?lang="+lang
		}
	}, func(n *html.Node) {
		if target == "main" || target == "section" {
			for n.FirstChild != nil {
				child := n.FirstChild
				n.RemoveChild(child)
				n.Parent.InsertBefore(child, n)
			}
		}
		n.Parent.RemoveChild(n)
	})
}

func maintenanceAlter(t *testing.T, markup string, match func(*html.Node) bool, alter func(*html.Node)) string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	var matches []*html.Node
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && match(n) {
			matches = append(matches, n)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("mutation requires one actual target, got %d", len(matches))
	}
	alter(matches[0])
	var result strings.Builder
	if err := html.Render(&result, doc); err != nil {
		t.Fatal(err)
	}
	return result.String()
}

// TestContactMaintenanceInventory requires the real frame in every maintained view.
func TestContactMaintenanceInventory(t *testing.T) {
	for name, want := range map[string]int{"portal.html": 24, "contact.html": 12, "requests.html": 38, "triage.html": 24} {
		t.Run(name, func(t *testing.T) {
			pages, err := renderedMaintenancePages(name)
			if err != nil || len(pages) != want {
				t.Fatalf("incomplete maintenance inventory: got=%d want=%d error=%v", len(pages), want, err)
			}
			for i, page := range pages {
				lang := "en"
				if i >= want/2 {
					lang = "da"
				}
				if !strings.HasSuffix(page.uri, "lang="+lang) {
					t.Fatal("inventory lost a language")
				}
				if err := checkMaintenanceInventoryPage(name, i, page.markup, *maintenanceTask); err != nil {
					t.Fatalf("view=%d language=%s: %v", i, lang, err)
				}
			}
			t.Logf("actual Go documents=%d", len(pages))
		})
	}
}

func checkMaintenanceInventoryPage(name string, index int, markup string, task bool) error {
	count := 2 * len(maintenanceCases[name])
	if count == 0 || index < 0 || index >= count {
		return errors.New("unknown maintained page state")
	}
	lang := "en"
	if index >= count/2 {
		lang = "da"
	}
	if name == "triage.html" {
		var err error
		markup, err = checkTriageInboxReference(markup, lang, maintenanceCases[name][index%len(maintenanceCases[name])])
		if err != nil {
			return err
		}
	}
	if name == "portal.html" && maintenanceCases[name][index%len(maintenanceCases[name])] == "no-access" {
		normalized, err := checkSignInRetry(markup, lang)
		if err != nil {
			return err
		}
		markup = normalized
	}
	if name == "portal.html" {
		state := maintenanceCases[name][index%len(maintenanceCases[name])]
		if state == "home" || state == "home-links" {
			withoutLink, err := checkClientHomeTrustpilotLink(markup, lang)
			if err != nil {
				return err
			}
			markup = withoutLink
		}
	}
	if err := checkMaintenanceDocument(markup, lang, name == "contact.html", task); err != nil {
		return err
	}
	frame, err := maintenanceFrameDigest(maintenanceSkipReference(markup), lang, task)
	if err != nil || len(maintenanceFrameReferences[name]) != count || frame != maintenanceFrameReferences[name][index] {
		return errors.New("complete private frame differs from frozen reference")
	}
	if name == "contact.html" {
		view := maintenanceContactViews[index%len(maintenanceContactViews)]
		return checkMaintenanceState(markup, maintenancePage(lang, view), task)
	}
	if name == "triage.html" {
		state := maintenanceCases[name][index%len(maintenanceCases[name])]
		switch state {
		case "empty-inbox", "populated-inbox", "paginated-inbox":
		default:
			markup, err = checkRequestReceivedReference(markup, lang, `2026-10-01T12:00:00.000123Z`)
			if err != nil {
				return err
			}
		}
		if state == "sharing" {
			markup, err = checkTriageSavedDraftAction(markup, lang)
			if err != nil {
				return err
			}
		}
		if state == "empty-drafts" {
			prepare, edit := "Prepare offer", "Edit offer"
			if lang == "da" {
				prepare, edit = "Forbered tilbud", "Rediger tilbud"
			}
			for _, start := range []string{`<a class="button" href="#offer-editor-title">`, `<h2 id="offer-editor-title" tabindex="-1">`} {
				if strings.Count(markup, start+prepare+"<") != 1 {
					return errors.New("the first offer action and editor title must say prepare")
				}
				markup = strings.Replace(markup, start+prepare+"<", start+edit+"<", 1)
			}
		}
		switch state {
		case "history", "full", "hostile", "sharing", "withdrawal":
			markup, err = checkTriageProcessingSchedule(markup, lang, maintenanceDraftKey(name, index))
			if err != nil {
				return err
			}
			markup, err = checkAmountReference(markup, lang)
			if err != nil {
				return err
			}
		}
		markup, err = checkTriageOfferFollowUp(markup, lang, state == "sharing")
		if err != nil {
			return err
		}
		markup, err = checkTriagePreparedReference(markup, lang)
		if err != nil {
			return err
		}
		markup, err = checkTriageOfferHistoryDetails(markup, lang, state)
		if err != nil {
			return err
		}
		markup, err = checkTriageOfferEditor(markup, maintenanceDraftKey(name, index))
		if err != nil {
			return err
		}
	}
	if name == "requests.html" {
		state := maintenanceCases[name][index%len(maintenanceCases[name])]
		switch state {
		case "website-receipt", "website-shared", "app-receipt", "app-shared", "service-receipt", "service-shared",
			"review", "accepted-current", "accepted-historical":
			markup, err = checkRequestReceivedReference(markup, lang, `2026-10-01T12:00:00Z`)
			if err != nil {
				return err
			}
		}
		if state == "accepted-current" || state == "accepted-historical" {
			markup, err = checkRequestAcceptanceReference(markup, lang)
			if err != nil {
				return err
			}
		}
		switch state {
		case "website-shared", "app-shared", "service-shared", "review", "accepted-historical":
			markup, err = checkAmountReference(markup, lang)
			if err != nil {
				return err
			}
		}
		if !task && (state == "empty-list" || state == "populated-list") {
			markup, err = checkRequestHistoryHeading(markup, lang)
			if err != nil {
				return err
			}
		}
		if !task && state == "populated-list" {
			markup, err = checkRequestListStage(markup, lang)
			if err != nil {
				return err
			}
		}
		// The ordinary current acceptance has its own complete receipt reference.
		if task || state != "accepted-current" {
			markup, err = checkRequestReceiptStageHeading(markup, lang, state)
			if err != nil {
				return err
			}
		}
	}
	got, err := maintenanceMainDigest(maintenanceSkipReference(markup), maintenanceDraftKey(name, index))
	if err != nil {
		return err
	}
	want := maintenanceBodyReferences(name, task)
	if len(want) != count {
		return errors.New("incomplete maintained page references")
	}
	if got != want[index] {
		return errors.New("maintained page state differs from frozen reference")
	}
	return nil
}

// Ordinary inbox and tabbed detail pages. The historical task keeps its own reference.
var maintenanceOrdinaryTriageDigests = []string{
	"e859f2062da87b5b940478f9b0db06407a225789a33d62fed8882d199cea07fc",
	"2d1b8627fe046ef58ff17bce67c293fbc898126ae0cce0ffa9a2c2511ae70b09",
	"1d25f6c5de26a0910fb2b49af79f19e94f57140ef14ae12af23a207f154c85f8",
	"a6cbcefc2cd156fa4a0ff524ee82ed781d0916d1dbac5a6edfc2ff4cb78f43ab",
	"533648733c828a6afca1c4d8a27d2e182da01a396c460bfe54d0deec9054b3e0",
	"32778416fc34683d1c24ebf6aca9eb9e4241e3f1e73cc5003d143356de00e2c4",
	"0dc3de3d7c22c551fb24b57758df4dce76090b6df3c76df90810ae68a5901296",
	"e40f48a7056dfd06e3bea7920b09b45e1039c071c8ae2d2c8726a5b71eec8ce5",
	"0bd3ec34e291dba750f6f7a9c21e108bd9e64244d8e488910de17adedb45143b",
	"3b8c5f91aabf95bf96bb93661923a43f3f0aa58c2c62981c864dff85d162917e",
	"c4b497aac26420d19f4ba84779d4ef4a33a2f775d376f443b87d8b35957af9d4",
	"8781dfd9d269c971be6cb10c635f4445d8028fccea531cc99adddb6be2126458",
	"cbde3b77851a4bdb15c30f0076f216b22bb60746f6565b02498bd5297ce5f47b",
	"04a165b1fbc17099d5c3249ec10724f9f41f47cd97c9a2de81f22e76849a4b3a",
	"ef963483f3391366c84125b443b392da54b883be22b7cfacdd411eed656c259c",
	"57a3106c0f513e1f62e0aa36454d8c6694fd6b11f0c4635d79a26782cee4b6a1",
	"7f4bffa16eb53c4d8717ad1d9c400f030e1d32aa0166db916244287983be1c22",
	"e8e291c178138790fb0e9456573ff0637361d3f3d8a2efda02a28922921481b8",
	"fa8f7c6dfaa3d3639de12df006c6eb28aff8ca69bb587bde789478a1db683fd2",
	"a250f62ab0573fa100f222c84c93c851278dedcc3edbfed6ddbb43991848bdfa",
	"73ac21bc2daf2d2c6a1732329d055bbe4ea075492d884567e51933da13fb9455",
	"c31a01847c9987d7ab7daf482dbd2f0a54032fc0a7ae6a90fe58051436b3d8c4",
	"fcd79e55f5689513f07ac036dbdaba446a75e2078052d1432d51e12b61b0b59d",
	"eab8670a3cb6c7d891e05c145419081290048074458744f954c7c040579aa136",
}

const (
	maintenanceRequestDate = `<time datetime="2026-10-01T12:00:00.000123Z">2026-10-01</time>`
	maintenanceRequestTime = `<time datetime="2026-10-01T12:00:00.000123Z">2026-10-01 14:00 CEST</time>`
)

// Match the exact fictional submission and its label before running the frozen body check.
func checkRequestReceivedReference(markup, lang, originalTimestamp string) (string, error) {
	label := "Received"
	if lang == "da" {
		label = "Modtaget"
	}
	current := `<dt>` + label + `</dt>`
	details := regexp.MustCompile(regexp.QuoteMeta(current) + `(\s*<dd>)` + regexp.QuoteMeta(maintenanceRequestTime) + `</dd>`)
	if len(details.FindAllStringIndex(markup, -1)) != 1 {
		return "", errors.New("request receipt or detail must show the exact Copenhagen submission time")
	}
	original := `<dt>` + label + ` (UTC)</dt>${1}<time datetime="` + originalTimestamp + `">2026-10-01 12:00</time></dd>`
	return details.ReplaceAllString(markup, original), nil
}

// Match the exact Danish acceptance time before running the frozen body check.
func checkRequestAcceptanceReference(markup, lang string) (string, error) {
	label, zone := "Recorded", "Danish time"
	if lang == "da" {
		label, zone = "Registreret", "dansk tid"
	}
	const stamp = `<time datetime="2026-10-01T12:00:00Z">2026-10-01 `
	current := "<p>" + label + ": " + stamp + "14:00 (" + zone + ", UTC&#43;02:00)</time></p>"
	if strings.Count(markup, current) != 1 {
		return "", errors.New("acceptance receipt must show the exact Danish acceptance time")
	}
	return strings.Replace(markup, current, "<p>"+label+" (UTC): "+stamp+"12:00</time></p>", 1), nil
}

// Verify the readable price of the fictional offer, then restore the reference,
// which was frozen while amounts had no thousands separator.
func checkAmountReference(markup, lang string) (string, error) {
	current := "<dd>2,995 DKK</dd>"
	if lang == "da" {
		current = "<dd>2.995 DKK</dd>"
	}
	if strings.Count(markup, current) != 1 {
		return "", errors.New("the offer must show its one-time price with a thousands separator")
	}
	return strings.Replace(markup, current, "<dd>2995 DKK</dd>", 1), nil
}

// Check that the only primary action opens the saved draft. Editing lives
// in the offer panel. Both destinations must remain keyboard targets.
func checkTriageSavedDraftAction(markup, lang string) (string, error) {
	review, edit := "Review saved draft", "Edit offer"
	if lang == "da" {
		review, edit = "Gennemgå gemt udkast", "Rediger tilbud"
	}
	const target = `<article><div id="latest-private-offer" tabindex="-1"><h3>Version 1</h3></div>`
	if strings.Count(markup, `<a class="button" href="#latest-private-offer">`+review+"</a>") != 1 ||
		strings.Count(markup, `<a class="operator-secondary" href="#offer-editor-title">`+edit+"</a>") != 1 ||
		strings.Count(markup, target) != 1 {
		return "", errors.New("wrong saved-draft actions or request heading placement")
	}
	return strings.Replace(markup, target, "<article><h3>Version 1</h3>", 1), nil
}

// Verify the schedule of the fictional hosting offer in the offer history and the
// editor, then restore the reference, whose offer predates the schedule.
func checkTriageProcessingSchedule(markup, lang string, editable bool) (string, error) {
	label := "Project processing schedule"
	if lang == "da" {
		label = "Projektets behandlingsbilag"
	}
	schedule := fixtureProcessingSchedule
	history := `
<details class="offer-terms">
  <summary>` + label + `</summary>
  <dl class="request-receipt">
    <dt lang="en">English</dt>
    <dd lang="en" class="request-brief">` + schedule.English + `</dd>
    <dt lang="da">Dansk</dt>
    <dd lang="da" class="request-brief">` + schedule.Danish + `</dd>
  </dl>
</details>`
	inputs := 0
	if editable {
		inputs = 1
	}
	if strings.Count(markup, history) != 1 || strings.Count(markup, ">"+schedule.English+"</textarea>") != inputs ||
		strings.Count(markup, ">"+schedule.Danish+"</textarea>") != inputs {
		return "", errors.New("wrong processing schedule in the offer history or editor")
	}
	markup = strings.Replace(markup, history, "", 1)
	markup = strings.Replace(markup, ">"+schedule.English+"</textarea>", "></textarea>", 1)
	return strings.Replace(markup, ">"+schedule.Danish+"</textarea>", "></textarea>", 1), nil
}

// Match the exact Danish time of every saved version before running the frozen body check.
func checkTriagePreparedReference(markup, lang string) (string, error) {
	zone := "Danish time"
	if lang == "da" {
		zone = "dansk tid"
	}
	const stamp = `<time datetime="2026-10-01T12:00:00.000123Z">2026-10-01 `
	current := stamp + "14:00 (" + zone + ", UTC&#43;02:00)</time>"
	if strings.Count(markup, current) != strings.Count(markup, "<h3>Version ") {
		return "", errors.New("every saved version must show the exact Danish time it was prepared")
	}
	return strings.ReplaceAll(markup, current, stamp+"12:00 UTC</time>"), nil
}

// Verify the visible status and the withdraw button's presentation before the
// unchanged reference checks all offer content and native form fields.
func checkTriageOfferHistoryDetails(markup, lang, state string) (string, error) {
	if state != "sharing" && state != "withdrawal" {
		return markup, nil
	}
	draft, shared := "Latest draft", "Shared with customer"
	if lang == "da" {
		draft, shared = "Seneste udkast", "Delt med kunden"
	}
	status := draft
	if state == "withdrawal" {
		status = shared
		const action = `name="action" value="withdraw">`
		const styled = action + `<button class="operator-secondary" type="submit">`
		if strings.Count(markup, styled) != 1 {
			return "", errors.New("wrong withdraw button presentation")
		}
		markup = strings.Replace(markup, styled, action+`<button type="submit">`, 1)
	}
	const heading = "<article><h3>Version 1</h3>"
	const date = "\n<time "
	label := `<span class="operator-status">` + status + "</span>"
	if strings.Count(markup, heading+label+date) != 1 {
		return "", errors.New("wrong offer history status or placement")
	}
	return strings.Replace(markup, heading+label+date, heading+date, 1), nil
}

func TestContactMaintenanceOfferHistoryControls(t *testing.T) {
	pages, err := renderedMaintenancePages("triage.html")
	if err != nil {
		t.Fatal(err)
	}
	const secondary = `name="action" value="withdraw"><button class="operator-secondary" type="submit">`
	for _, control := range []struct {
		index       int
		label, edit string
	}{
		{10, `<span class="operator-status">Latest draft</span>`, ""},
		{10, `id="latest-private-offer" tabindex="-1"><h3>Version 1`, `id="latest-private-offer" tabindex="-1"><h3>Version 2`},
		{22, `>Gennemgå gemt udkast</a>`, ` hidden>Gennemgå gemt udkast</a>`},
		{11, secondary, `name="action" value="withdraw"><button type="submit">`},
		{22, `<span class="operator-status">Seneste udkast</span>`, ""},
		{23, `<span class="operator-status">Delt med kunden</span>`, `<span hidden>Delt med kunden</span>`},
	} {
		markup := pages[control.index].markup
		edited := strings.Replace(markup, control.label, control.edit, 1)
		if edited == markup || checkMaintenanceInventoryPage("triage.html", control.index, edited, *maintenanceTask) == nil {
			t.Errorf("offer history inventory did not reject changed view %d", control.index)
		}
	}
}

// Verify the new inbox introductions and complete rows, then compare every
// other part of the rendered page with the original inventory.
// cspell:words leveringsfrist
func checkTriageInboxReference(markup, lang, state string) (string, error) {
	var rows int
	switch state {
	case "empty-inbox":
	case "populated-inbox":
		rows = 1
	case "paginated-inbox":
		rows = 20
	default:
		return markup, nil
	}
	intro, previous := "Oldest requests first.", "Review client briefs, oldest first. Reading a request does not approve work."
	workspace, stage, service := "Unnamed workspace", "Request received", "Website"
	boundary, empty := "Not approved for work", "No project requests yet. New requests appear here when an invited client submits one."
	heading, searchLabel, searchButton := "Project request inbox", "Search by request title or workspace", "Apply filters"
	all, needsOffer, waiting, review := "All requests", "Needs an offer", "Waiting for customer", "Delivery ready for review"
	missingDelivery, feedback := "Missing delivery window", "Customer needs an answer"
	if lang == "da" {
		intro, previous = "Ældste forespørgsler først.", "Læs kundernes forespørgsler, ældste først. At læse en forespørgsel godkender ikke arbejde."
		workspace, stage, service = "Arbejdsområde uden navn", "Forespørgsel modtaget", "Service eller integration"
		boundary, empty = "Ikke godkendt til arbejde", "Ingen projektforespørgsler endnu. Nye forespørgsler vises her, når en inviteret kunde sender dem."
		heading, searchLabel, searchButton = "Projektforespørgsler", "Søg efter titel eller arbejdsområde", "Vis resultater"
		all, needsOffer, waiting, review = "Alle forespørgsler", "Kræver et tilbud", "Afventer kunden", "Levering klar til gennemgang"
		missingDelivery, feedback = "Mangler leveringsfrist", "Kunden mangler svar"
	}
	form := `<form class="operator-request-search" role="search" method="get" action="/portal/operator/requests">
  <input type="hidden" name="lang" value="` + lang + `">
  <div class="operator-request-field">
    <label for="request-query">` + searchLabel + `</label>
    <input id="request-query" name="q" type="search" value="" maxlength="120">
  </div>
  <div class="operator-request-field">
    <label for="request-offer">Status</label>
    <select id="request-offer" name="offer">
      <option value="">` + all + `</option>
      <option value="needs-offer">` + needsOffer + `</option>
      <option value="waiting">` + waiting + `</option>
      <option value="missing-delivery-window">` + missingDelivery + `</option>
      <option value="delivery-review">` + review + `</option>
      <option value="feedback">` + feedback + `</option>
    </select>
  </div>
  <div class="operator-actions">
    <button type="submit" class="operator-secondary">` + searchButton + `</button>
  </div>
</form>
`
	if strings.Count(markup, form) != 1 || !strings.Contains(markup, `<section aria-label="`+heading+`">`+"\n\n"+form) {
		return "", errors.New("wrong operator inbox search form or placement")
	}
	markup = strings.Replace(markup, form, "", 1)
	current := [2]string{
		`<meta name="description" content="` + intro + `">`,
		"<p>" + intro + "</p>",
	}
	original := [2]string{
		`<meta name="description" content="` + previous + `">`,
		"<p>" + previous + "</p>",
	}
	for i, fragment := range current {
		if strings.Count(markup, fragment) != 1 {
			return "", errors.New("wrong operator inbox introduction or placement")
		}
		markup = strings.Replace(markup, fragment, original[i], 1)
	}
	boundary = "<p>" + boundary + "</p>\n"
	if rows == 0 {
		empty = "<p>" + empty + "</p>"
		if strings.Count(markup, empty) != 1 {
			return "", errors.New("wrong empty operator inbox")
		}
		return strings.Replace(markup, empty, boundary+empty, 1), nil
	}
	const link = `href="/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ?lang=%s">Fictional request</a>`
	const originalTime = `<time datetime="2026-10-01T12:00:00.000123Z">2026-10-01 12:00 UTC</time>`
	const row = "\n  " + `
  <li>
    <div>
      <a class="operator-inbox-title" %s
      <p class="operator-inbox-workspace">
        %s
        <span>%s</span>
      </p>
    </div>
    <div class="operator-inbox-state">
      <strong>%s</strong>
      %s
    </div>
  </li>`
	rowLink := fmt.Sprintf(link, lang)
	inbox := "\n" + `<ul class="request-list" role="list">` +
		strings.Repeat(fmt.Sprintf(row, rowLink, workspace, service, stage, maintenanceRequestTime), rows) + "\n  \n</ul>\n"
	if strings.Count(markup, inbox) != 1 {
		return "", errors.New("wrong operator inbox workspace, status, rows or placement")
	}
	originalRow := `<li><div><a ` + rowLink + `<p class="field-limit">` + service + "</p></div>" + originalTime + "</li>"
	return strings.Replace(markup, inbox, boundary+`<ul class="request-list">`+strings.Repeat(originalRow, rows)+"</ul>", 1), nil
}

// Validate the native retry action and its adjacent guidance before comparing the rest of the page.
func checkSignInRetry(markup, lang string) (string, error) {
	label := "Sign in with another account"
	guidance := "To sign in with GitHub, choose <strong>Use another account</strong>, then <strong>GitHub</strong>."
	// cspell:words vælge
	if lang == "da" {
		label = "Log ind med en anden konto"
		guidance = "Hvis du bruger GitHub til login, skal du først vælge <strong>Brug en anden konto</strong> og så <strong>GitHub</strong>."
	}
	form := `
<form method="post" action="/portal/sign-in/retry?lang=` + lang + `">
  <input type="hidden" name="csrf_token" value="fictional-csrf">
  <button class="button" type="submit">` + label + `</button>
</form>
`
	retry := form + "\n<p>" + guidance + "</p>\n\n"
	if strings.Count(markup, retry) != 1 {
		return "", errors.New("sign-in retry form or GitHub guidance differs from its reference")
	}
	return strings.Replace(markup, retry, "", 1), nil
}

// Verify the heading action before projecting it to its original location.
func checkRequestHistoryHeading(markup, lang string) (string, error) {
	button, recent := "New request", "Recent requests"
	if lang == "da" {
		button, recent = "Ny forespørgsel", "Seneste forespørgsler"
	}
	action := `<a class="button" href="/portal/requests/new?lang=` + lang + `">` + button + `</a>`
	heading := regexp.MustCompile(`<div class="request-history-heading">(<h1>[^<]+</h1>)\n` + regexp.QuoteMeta(action) + `</div>`)
	section := "\n<h2>" + recent + "</h2>"
	if len(heading.FindAllString(markup, -1)) != 1 || strings.Count(markup, action) != 1 || strings.Count(markup, section) != 1 {
		return "", errors.New("request history heading or its localized action differs from its reference")
	}
	markup = heading.ReplaceAllString(markup, "$1")
	return strings.Replace(markup, section, "\n"+action+"<h2>"+recent+"</h2>", 1), nil
}

// Assert the localized status, date, and full-row target before projecting the
// same request onto the independent frozen body.
func checkRequestListStage(markup, lang string) (string, error) {
	label := "Proposal ready for review"
	if lang == "da" {
		label = "Tilbud klar til gennemgang"
	}
	path := `/portal/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ?lang=` + lang
	link := `<a href="` + path + `">Fictional request</a>`
	const originalDate = `<time datetime="2026-10-01T12:00:00Z">2026-10-01</time>`
	detail := `<a class="request-history-row" href="` + path + `">` + "\n      <span><strong>Fictional request</strong>\n      " +
		`<span class="request-list-status">` + label + "</span></span>\n      " + maintenanceRequestDate + "\n    </a>"
	updated := "\n" + `<ul class="request-list client-request-history" role="list">` + "\n  <li>\n    " + detail + "\n  </li>\n</ul>\n"
	if strings.Count(markup, updated) != 1 || strings.Count(markup, `class="request-list-status"`) != 1 {
		return "", errors.New("request list label or placement differs from its independent reference")
	}
	return strings.Replace(markup, updated, `<ul class="request-list">`+"<li>"+link+originalDate+"</li></ul>", 1), nil
}

// Verify the exact localized heading before restoring its original reference
// text. The complete frozen body still pins its placement and every other node.
func checkRequestReceiptStageHeading(markup, lang, state string) (string, error) {
	const summary = `<section class="proposal-summary" aria-labelledby="shared-proposal">`
	if state == "review" {
		for _, hook := range []struct{ current, frozen string }{
			{`<div class="intro" data-project-flow>`, `<div class="intro project-header">`},
			{`<section aria-label="`, `<section class="project-content" aria-label="`},
			{summary, `<section class="proposal-summary project-panel project-offer" aria-labelledby="shared-proposal">`},
		} {
			if strings.Count(markup, hook.current) != 1 {
				return "", errors.New("review layout differs from its independent reference")
			}
			markup = strings.Replace(markup, hook.current, hook.frozen, 1)
		}
	} else if strings.Contains(markup, `<h2 id="shared-proposal">`) {
		if strings.Count(markup, summary) != 1 {
			return "", errors.New("shared proposal must have one labelled offer summary")
		}
		markup = strings.Replace(markup, summary, `<section aria-labelledby="shared-proposal">`, 1)
	}
	var en, da string
	switch state {
	case "website-shared", "app-shared", "service-shared", "review":
		en, da = "Proposal ready for review", "Tilbud klar til gennemgang"
	case "accepted-current":
		en, da = "Proposal accepted", "Tilbud accepteret"
	default:
		return markup, nil
	}
	want, original := en, "Request received"
	if lang == "da" {
		want, original = da, "Forespørgsel modtaget"
	}
	heading := "<h2>" + want + "</h2>"
	if strings.Count(markup, heading) != 1 {
		return "", errors.New("request receipt stage heading differs from its independent reference")
	}
	markup = strings.Replace(markup, heading, "<h2>"+original+"</h2>", 1)
	if state == "accepted-current" {
		return markup, nil
	}
	const proposal = `<h2 id="shared-proposal">`
	details, originalDetails := "Proposal details", "Proposal shared for review"
	if lang == "da" {
		details, originalDetails = "Tilbud", "Tilbud delt til gennemgang"
	}
	heading = proposal + details + "</h2>"
	if strings.Count(markup, heading) != 1 {
		return "", errors.New("request proposal details heading differs from its independent reference")
	}
	return strings.Replace(markup, heading, proposal+originalDetails+"</h2>", 1), nil
}

// maintenanceBodyReferences returns the frozen body oracle, except for the
// requests template, whose newer ordinary forms have their own reference.
func maintenanceBodyReferences(name string, task bool) []string {
	if name == "triage.html" && !task {
		return maintenanceOrdinaryTriageDigests
	}
	if !task && name == "requests.html" {
		return maintenanceOrdinaryRequestDigests
	}
	if !task && name == "portal.html" {
		return maintenanceOrdinaryPortalDigests
	}
	return maintenanceReferenceDigests[name]
}

// The case order is frozen with portal_links_test.go at a1be787. Repeated URIs
// are different states, not duplicate evidence. Contact has explicit assertions.
var maintenanceCases = map[string][]string{
	"contact.html":  maintenanceContactViews[:],
	"portal.html":   {"no-access", "home", "operator", "error", "unavailable", "triage-invalid", "home-links", "operator-links", "proposal-invalid", "proposal-conflict", "sharing-invalid", "sharing-conflict"},
	"requests.html": {"website-new", "website-invalid", "website-receipt", "website-shared", "app-new", "app-invalid", "app-receipt", "app-shared", "service-new", "service-invalid", "service-receipt", "service-shared", "empty-list", "populated-list", "conflict", "review", "acceptance-conflict", "accepted-current", "accepted-historical"},
	"triage.html":   {"empty-inbox", "populated-inbox", "paginated-inbox", "website-detail", "app-detail", "service-detail", "empty-drafts", "history", "full", "hostile", "sharing", "withdrawal"},
}

// Only the proposal-draft form has a random rand.Text key in these fictional
// fixtures. Its full-history case has no form. Other keys remain exact values.
func maintenanceDraftKey(name string, index int) bool {
	if name != "triage.html" {
		return false
	}
	view := index % len(maintenanceCases[name])
	return view >= 6 && view != 8
}

type maintenanceDOM struct {
	Type      html.NodeType
	Data      string
	Namespace string
	Attr      []html.Attribute
	Children  []maintenanceDOM
}

// The new keyboard targets are checked independently before this projection.
// Preserve the older reference hashes for all other markup and behavior.
func maintenanceSkipReference(markup string) string {
	return strings.NewReplacer(
		`<a class="skip" href="#main" tabindex="0">`, `<a class="skip" href="#main">`,
		`<main id="main" tabindex="-1">`, `<main id="main">`,
		`<main class="operator-page">`, `<main id="main" class="operator-page">`,
		`<div class="operator-content" id="main" tabindex="-1">`, `<div class="operator-content">`,
	).Replace(markup)
}

// Frame projection retains the whole document except the independently checked
// main contents. Only the validated task label is projected to its original text.
func maintenanceFrameDigest(markup, lang string, task bool) (string, error) {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return "", err
	}
	var main, theme *html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "main" {
			if main != nil || !maintenanceRendered(n) {
				return "", errors.New("missing or inactive unique main")
			}
			main = n
		}
		if n.Data == "select" && linkAttribute(n, "id") == "theme" {
			if theme != nil || !maintenanceRendered(n) || n.Parent == nil || n.Parent.Data != "label" {
				return "", errors.New("missing or inactive unique theme control")
			}
			theme = n
		}
	}
	if main == nil || theme == nil {
		return "", errors.New("incomplete private frame")
	}
	original, current := "Appearance", "Colour theme"
	if lang == "da" {
		original, current = "Udseende", "Farvetema"
	}
	if !task {
		current = original
	}
	labels := 0
	var project func(*html.Node) maintenanceDOM
	project = func(n *html.Node) maintenanceDOM {
		d := maintenanceDOM{Type: n.Type, Data: n.Data, Namespace: n.Namespace, Attr: slices.Clone(n.Attr)}
		if n.Type == html.TextNode && n.Parent == theme.Parent && n.Data == current {
			d.Data = original
			labels++
		}
		if n != main {
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				d.Children = append(d.Children, project(child))
			}
		}
		return d
	}
	projection := project(doc)
	if labels != 1 {
		return "", errors.New("theme label projection is incomplete")
	}
	return maintenanceDigest(projection)
}

// The whole contact main is compared with immutable ordinary Go output. Only
// compiler comments, formatting whitespace and attribute order are immaterial.
// Ordinary and task bodies have separate complete expected trees. Neither the
// task hint nor its association is removed from the fingerprint.
func maintenanceContactDigest(markup, lang string, task bool) (string, error) {
	if err := checkMaintenanceContact(markup, lang, task); err != nil {
		return "", err
	}
	rest, err := checkContactBilling(markup, lang)
	if err != nil {
		return "", err
	}
	doc, err := html.Parse(strings.NewReader(rest))
	if err != nil {
		return "", err
	}
	var main *html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "main" {
			if main != nil || !maintenanceRendered(n) || linkAttribute(n, "id") != "main" {
				return "", errors.New("contact main is missing, duplicated or inactive")
			}
			main = n
		}
	}
	if main == nil {
		return "", errors.New("complete contact main is required")
	}
	var project func(*html.Node) (maintenanceDOM, bool)
	project = func(n *html.Node) (maintenanceDOM, bool) {
		if n.Type == html.CommentNode || maintenanceFormattingSpace(n) {
			return maintenanceDOM{}, false
		}
		d := maintenanceDOM{Type: n.Type, Data: n.Data, Namespace: n.Namespace, Attr: slices.Clone(n.Attr)}
		slices.SortFunc(d.Attr, func(a, b html.Attribute) int {
			if order := strings.Compare(a.Namespace, b.Namespace); order != 0 {
				return order
			}
			if order := strings.Compare(a.Key, b.Key); order != 0 {
				return order
			}
			return strings.Compare(a.Val, b.Val)
		})
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if value, keep := project(child); keep {
				if value.Type == html.TextNode && len(d.Children) > 0 && d.Children[len(d.Children)-1].Type == html.TextNode {
					d.Children[len(d.Children)-1].Data += value.Data
				} else {
					d.Children = append(d.Children, value)
				}
			}
		}
		return d, true
	}
	projection, _ := project(main)
	return maintenanceDigest(projection)
}

// Discard indentation only between block-level structure. Text in labels,
// links, headings, buttons and prose remains exact, including boundary spaces.
func maintenanceFormattingSpace(n *html.Node) bool {
	if n.Type != html.TextNode || n.Parent == nil || !slices.Contains([]string{"main", "div", "section", "form"}, n.Parent.Data) {
		return false
	}
	return strings.Trim(n.Data, " \t\n\r\f") == ""
}

func maintenanceDigest(projection maintenanceDOM) (string, error) {
	encoded, err := json.Marshal(projection)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// The ordinary frame is recorded separately from the contact task. See
// CONTACT-MAINTENANCE.md for the shared layout and recorded expectations.
var maintenanceFrameReferences = map[string][]string{
	"contact.html": {
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"c0f2be96522c582705e09056873264032f6ae1f40fc73ed4873fd3072c8b64e9",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
		"eebd3d4ec61fb467ff7ab31d09bd3e4fd8385ade8346221129cc1d462d7f3431",
	},
	"portal.html": {
		"6776e9550ea18f3f8e38299f10ca41986475deade43e4d2024051bbf40925b6b",
		"7a85ebb2c441bd58ac2d892587f3a48273cc0e193295b53dfe65c454e05ac213",
		"069af48d9ab86490c81a5cfa125ca1c5f7ebc10d75db7d760cd58c2e69c80c8a",
		"6776e9550ea18f3f8e38299f10ca41986475deade43e4d2024051bbf40925b6b",
		"6776e9550ea18f3f8e38299f10ca41986475deade43e4d2024051bbf40925b6b",
		"5ef7274254b0cfcb324aac029ff6bab773dde748eec553ab204a22e1d39636f4",
		"7a85ebb2c441bd58ac2d892587f3a48273cc0e193295b53dfe65c454e05ac213",
		"069af48d9ab86490c81a5cfa125ca1c5f7ebc10d75db7d760cd58c2e69c80c8a",
		"5ef7274254b0cfcb324aac029ff6bab773dde748eec553ab204a22e1d39636f4",
		"5ef7274254b0cfcb324aac029ff6bab773dde748eec553ab204a22e1d39636f4",
		"5ef7274254b0cfcb324aac029ff6bab773dde748eec553ab204a22e1d39636f4",
		"5ef7274254b0cfcb324aac029ff6bab773dde748eec553ab204a22e1d39636f4",
		"676863e27e09bbbc5cf3896b8b6e9035a2894ce66d16defd18fe51c2f664e158",
		"6ccf0b41ece232c0f11486a6ed22cabc7095fedce75d1444196fd4126dc9e220",
		"eef6edd1fd3d8f664760d4bd80ad3e7774659d338979b3a150d6c179c26ddc6d",
		"676863e27e09bbbc5cf3896b8b6e9035a2894ce66d16defd18fe51c2f664e158",
		"676863e27e09bbbc5cf3896b8b6e9035a2894ce66d16defd18fe51c2f664e158",
		"bf0c00678ae7ac92a2fbe725e39747cb9ab8e9565b3ec228a1b72dd0aec80210",
		"6ccf0b41ece232c0f11486a6ed22cabc7095fedce75d1444196fd4126dc9e220",
		"eef6edd1fd3d8f664760d4bd80ad3e7774659d338979b3a150d6c179c26ddc6d",
		"bf0c00678ae7ac92a2fbe725e39747cb9ab8e9565b3ec228a1b72dd0aec80210",
		"bf0c00678ae7ac92a2fbe725e39747cb9ab8e9565b3ec228a1b72dd0aec80210",
		"bf0c00678ae7ac92a2fbe725e39747cb9ab8e9565b3ec228a1b72dd0aec80210",
		"bf0c00678ae7ac92a2fbe725e39747cb9ab8e9565b3ec228a1b72dd0aec80210",
	},
	"requests.html": {
		"96ab9ad58c18a72e538ec9ddfd26d4b3300647fa6fc0290a2ae7d372353b5dff",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"96ab9ad58c18a72e538ec9ddfd26d4b3300647fa6fc0290a2ae7d372353b5dff",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"96ab9ad58c18a72e538ec9ddfd26d4b3300647fa6fc0290a2ae7d372353b5dff",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"68c16decfe1bdd2aa3dbe0e66243f47c7dd95f701cebe0c32beed43fb47da740",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"5741f6303368467645003fdcb5000603974442ea2ba70314606c64088fe516bb",
		"620757be7cdb38350f4a36dc99fec8ddbca9dd1dc426bb00b3a5ddb422c0b25d",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"620757be7cdb38350f4a36dc99fec8ddbca9dd1dc426bb00b3a5ddb422c0b25d",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"620757be7cdb38350f4a36dc99fec8ddbca9dd1dc426bb00b3a5ddb422c0b25d",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"4e049e894dc63764f1aec296e63d42943fa694c3ee1a9361a4f7f1f8b2d95e73",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
		"a388ee012b0d9564d199807b1d5018325e107a7aef2370379b3046fc5305d60c",
	},
	"triage.html": {
		"484591f8717980aab4004a841fa82a74624dc133d6e3a5b14c10fb4bd2155ff8",
		"484591f8717980aab4004a841fa82a74624dc133d6e3a5b14c10fb4bd2155ff8",
		"484591f8717980aab4004a841fa82a74624dc133d6e3a5b14c10fb4bd2155ff8",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"a0afda191bb377b2d3d0fee55807acceab8b91929e88ee37af739dc6f1026fb1",
		"2df8ffe5dedb8b60fdf741b80832be274e91aad87cb751a9c9e1563c4950ad4f",
		"2df8ffe5dedb8b60fdf741b80832be274e91aad87cb751a9c9e1563c4950ad4f",
		"2df8ffe5dedb8b60fdf741b80832be274e91aad87cb751a9c9e1563c4950ad4f",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
		"73969300d0b53ff2743b510aa4f3099f43e132f5063ba6b6ea2eba9a4106e208",
	},
}
var maintenanceContactReferences = []string{
	"f8d6306c79871812f4b11d9277bdbe0c6d0505d44e89793f0a6eef586f4352f1",
	"1fa2b9ddc9c05daaf9ef030818ff07e3f61d78690fec672b885e8198329414eb",
	"a3f96b85467de66d4a7118068781661bd70557c31d32be115dcc65ba54886367",
	"40d887eb0511b4ad17dce08f98b9f11234137b3575aa918a4da9f074ba147c4c",
	"1ea661668f25a7e1ebb5d92b9e8babe5f0da6edcf12f649e8da26df73536a1af",
	"63d4ce9c1b0432e99ee852fdb98cb44b1af1ea1a2d0e069ab9e39725926c66c3",
	"247acdb93c5175d0d4790c4a8ab630a2d642beb174e51cd1b96259b2598fc127",
	"61c412a85c7c88d645f4d40e3d5ffdf66f18c83b34bbf15cc178062f138200fb",
	"56e14e455f7955179181cc33e94afb9389dde4a9c6db5750c7054672bb856e00",
	"60fb257b249912911cb7bb1735e6e0b8ff462dc68065c406e4b1af224ad43496",
	"37607be5da132ea95d5ccea26ba5fd3f10242cc872174cb97848aa089c384381",
	"5acac781124124a87c6723a49b50d31e080b20642c22ddd0c72b1c550c2b2582",
}

// Literal task expectations come from the ordinary immutable source plus only
// the registered name association and text-only paragraph, not a task renderer.
var maintenanceTaskContactReferences = []string{
	"7c6559469054c5c109b171800f4ae4fb6a54f19291b77801fa2e291b5af66832",
	"548853e3558f2b83a7beefca519da79f4f2af7645ec776f6fadc806272fd501b",
	"b8993ab4a48ebadf5b385c1f122d0dd59a7b152bea21ac97e7e2293355ba5731",
	"b811a0468ca4a989b5508282cf3dacfe9df2eb618e03cc2006cfbb16833736a8",
	"023a649fbe0d99e94bebe1fe710e15acb0868b64098a09d85918300705b1d994",
	"c236137ae30e6ba75f2e20d9ec3f237e24876f1a8dc274f27e3d88246ecdf946",
	"4787093281cc27e5013312c1ce28603f1e97204e8329d6e5dfaf08c4c9369016",
	"eb4e86e2f4528b10c1a51ec67e4b7e6caa5d259e11bb1cb085a6310a27264e89",
	"6aae3d9906f34cffe4fd66d72b13c24a6aa7ced66611780667897f9688900b51",
	"2f0010fbcb3bd59b16d2814cc2eacf0b367ed7db1b78043feedd05458f0fa58f",
	"6edc76e88121dd3b5f71bd615dd1c82b0cd37c4d79bc6bbe67076287cd4b651d",
	"2d3aeddf0f3b61ec643a7c4e69fd7aa441c7b4b4b7f1e7bae767bbcf651fc777",
}

// maintenanceMainDigest fingerprints the complete parsed main tree, including
// text, option labels, namespaces, all attributes and child order. The raw HTML
// and parsed tree are never rewritten. Only a strictly located, validated draft
// key is projected to a marker in this separate oracle representation.
func maintenanceMainDigest(markup string, draftKey bool) (string, error) {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return "", err
	}
	var main *html.Node
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "main" {
			if main != nil || !maintenanceRendered(n) {
				return "", errors.New("reference main is duplicated, hidden or inert")
			}
			main = n
		}
	}
	if main == nil {
		return "", errors.New("reference main is missing")
	}
	keys := 0
	var project func(*html.Node) (maintenanceDOM, error)
	project = func(n *html.Node) (maintenanceDOM, error) {
		d := maintenanceDOM{Type: n.Type, Data: n.Data, Namespace: n.Namespace, Attr: slices.Clone(n.Attr)}
		if draftKey && n.Type == html.ElementNode && n.Namespace == "" && n.Data == "input" && linkAttribute(n, "name") == "submission_key" && n.Parent != nil && n.Parent.Data == "form" && n.Parent.Namespace == "" && linkAttribute(n.Parent, "method") == "post" && linkAttribute(n.Parent, "action") == "/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ/proposals" {
			key := linkAttribute(n, "value")
			if linkAttribute(n, "type") != "hidden" || len(key) != 26 || strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
				return d, errors.New("fictional draft key has an unexpected shape")
			}
			values := 0
			for i := range d.Attr {
				if d.Attr[i].Key == "value" && d.Attr[i].Namespace == "" {
					values++
					d.Attr[i].Val = "validated-fictional-draft-key"
				}
			}
			if values != 1 {
				return d, errors.New("fictional draft key value is missing or duplicated")
			}
			keys++
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			c, err := project(child)
			if err != nil {
				return d, err
			}
			d.Children = append(d.Children, c)
		}
		return d, nil
	}
	projection, err := project(main)
	if err != nil {
		return "", err
	}
	if (draftKey && keys != 1) || (!draftKey && keys != 0) {
		return "", errors.New("fictional draft key coverage changed")
	}
	encoded, err := json.Marshal(projection)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// Generated only from the ordinary immutable a1be787 source, never from the
// maintenance task under test. See CONTACT-MAINTENANCE.md for its provenance.
var maintenanceReferenceDigests = map[string][]string{
	"portal.html": {
		"dbff2e643aa16b9d87f0bd49f17922e778b143af094d6495c48b26aebc313eae",
		"37bee4a39a255dec1eae234ecb6dd440a06c29825c104fb10da6f7687e972019",
		"bde9bd2fa3a4e423da17b5c659f43be08d9b69146e3e2cd2ec79a5f4201416ba",
		"2f161d4da9df4f25e45f0367fe5914a94cfde60eb2b49158cd74491e06bc13d3",
		"13b1534f3c319166aca7dd1c17f19206c97023129160d3d75ca5261e0f892d87",
		"866cc312594810a95f015b98576659cea17c9570b85a9350b4638c5e9a42d46a",
		"8ef29bc10d8443a8aa754175c04f4c3869ecbbffaccbca56c274615107b79621",
		"2735cb6308d663b19b2073840b0263f93998db51b1581dd12d7b26e7c7072d42",
		"b18386f821608e1d92891131d5ddbe0e972f1d89aeaf8eb4c7badb54773b50ee",
		"5d19e77d7c5399566bf5afad843ef5fe357cdfa1bec32a4f7e1c51dc799973ca",
		"3163a4456c9995b01518313d80843cc3609e1ade45b637196e898caa7136ad1b",
		"3163a4456c9995b01518313d80843cc3609e1ade45b637196e898caa7136ad1b",
		"e775168d7b37bfa0030f84f8f68efc275836c16af1101f85930b26b9ae9928f6",
		"572ebe06b04ee2c4fe8ffc31e7f1ea7954bf14f19f6d830dc4ae823bc77f1726",
		"139e132995d20f8f2912dd8c2332620154d349c74f806ecba7ca873ad93ed498",
		"5d1d200fccb826c87f98b78fa9f89f0bbbf350acb41dc1a27b4f14c4c41f54ce",
		"dec9d85b87a6cafd9fd09064bc31d751c3061bffe1a1c1263bf69b527f11b8e6",
		"8eb46c399ecdceef47cafd7e24ce615525d3f1d63e802c4c97e50e8c8e6daf55",
		"22a7a0fc842c41fbe27f60fdfc9ae2ab4ce8100029f18898c205f7598185838a",
		"d4f333dbeea4f6eb893e847d19d7bdf3f45892629a8b60bb4322dbfd091efaf9",
		"2e4eeacbcbe63510bc2d98a8a371956c57faa2bc713033bb50fbc2cf669df542",
		"2b6fc7c66987ff75f6b4519cd7eb7f6cc59ddb85591f8b042359baff9bb25be9",
		"9d682955817e04fe9f1c2613ac163f2ee443de9475551fd8c96c1adcbc732a58",
		"9d682955817e04fe9f1c2613ac163f2ee443de9475551fd8c96c1adcbc732a58",
	},
	"requests.html": {
		"2c6c8d8098ea574e7df5748556e250fc4b5fe9e5cce2cdb5898b96907a1bb245",
		"b55cb20b8404da1a9e56cd596579345e0f65398ac388fdaee4045b4793409135",
		"07e61d5b9220f6d92e19b40b98ec7d8bb5b2a8d087ce09fb87765442d8351013",
		"cfd468b013a861bfa77042fec75dd08f353af7a30777b13c11aecbda6c4a3c23",
		"fb85f03d6b1902c049779df1667d60b6413c857cb772547a14a9e6c1ab86c4d6",
		"57ddfc64f6c8c14ec456c7d3b658c3b9e8cb2ee497b7063be6fb6474e7579236",
		"a5a22c0149dea17765cde619ef7d3cfd5f168dec767338f20fb4823f2a2ee9c6",
		"6cec17fe690b73f2f2ea9ab7a28360dd7ff9611f6313a5c66e5826c06e00e652",
		"24c8dbf7b97e0cae3fecebcbfdfaa5bd9ad21f45ae637ae6f45cc8baa145440e",
		"6b03e9dead29606199772c98ef12b8214d165e767ea0abb243166a66c49a3545",
		"a3a0091b4ac5ab614a9f94b32cb9c4cc6c4f411a434e06fae8d58cb8a36cc6c1",
		"a952dd2a8ec2000e4cd775a2b51fc7f608756cb533d738820e15449aec7da2bf",
		"71af1b24f1ba97d4d0d4490e1e8a8b38a5ba4ea02cf79ca0339ab2def2fb4852",
		"0d30851182186ad325f71e5e6d40afca3e47e98c4e74f8c368a49e528fc51d78",
		"6916eeae6164262f7d4a3afcafbe2b19942377c7db39d58af5f053457b9a3b74",
		"69aa37c6716487c0b473544263a695d6325bd59e2716f2b041692ee6999f2236",
		"e9c5d465df4fd8b9d8af9883a1dd78e594d176d05c1c02ce9496d4276b4c8683",
		"d6764b0b637474f5756cf6532e18ee82d508bcd33d4214f2e6c50761b8d450d5",
		"fcf881baac490553d9acd7fccfa5c9e3ce312f375f377fe42d4e7edbe0a3c16b",
		"613903e021b6db4002cc8c2f2f231e60c0ef98d810d309879e3e7dbc41984e9c",
		"6d7f2d5816670f8c776e8fb4803d17ec8399530be032ae260f34c8f0bd4447b3",
		"e530fca557a6d039a51fde4614dfd8785593bbcce31d16430eed96d4448d00e1",
		"3dce67dfe3ef40d4fd8d62f03c9a6e2a55f94e18c5821e3a6e1171ed64a71821",
		"c34970671bec16971cb6488b0eaeede1610319747e7c309d3dfcb5324431d75f",
		"af15e0740ae2466a79328f1b54afea09ea1d538fdec9fc60541bfb77c98433d0",
		"022c60700547842dc5dd1ea8522ab89cc97a38d5e14b9109e961af7abd9d2324",
		"3b63d25611eac5d2676acd24c4240e6f8aba7228b0be81dd7180c1ea943640da",
		"8358faa9c6b159300327d18b7edec820509ce9b312348c282c2cebd82b6b8433",
		"04d45d2fdf3adfdd7960f3aa5a58ba64f4159999947d2cca6fc31abbad676421",
		"802cb16f64ddc85931bcf3cdcde156fe922117338873d5fe5efa3056daa3ebfe",
		"150e268b97c7c9e078bbd4e713053ac96a613f17b66a814fd84fa6c27124f541",
		"4d9001432acb39a0c5f7ecadd5d273a40b3fb7d7195730bfe365e4ae408febe0",
		"1fdd39cc23233dadfabd42591e62e60e73f6e2cf55d614d6ff452bb4787dab56",
		"0766a418166b08aa1a9315069645f6ec4391514e011095b8276c9b3bfd1b2328",
		"3ae42beb4b2c6e2833bbbd6952ee6f74a5ebda12e4b5962833f9994674ed7d36",
		"265bb8fbfaa1b85c30be3ee9a5450ba77983ba35cfee1541266e13aaa934cd50",
		"43bf5374c9ad13393e29f58d017649835045d0f23eb202e39aeffff0dd25191e",
		"38db284e92e6ac91cd9831103f28f0621449ac77b02dad3e9d5e12eb3c2899a2",
	},
	"triage.html": {
		"4b0355aecaed7ff6fb923974ec32edf95bcc0184bea5a7e47f2d9d56e793e2a5",
		"bc36b8fb2756ca96fa1d29d8b06b0dad667222af844b23b187103031ec907d81",
		"b2b5385cfe2ea28fa1bde842e3165e3dbd936199d1af72db0f3517d837ebcc7d",
		"daa0b73145a3b34006b7a180d5fb15882f54d1fe772df9362dc00e872f7b6055",
		"d8a168414a587b0778ac87ac6c34f34e3d7ce5695fb954bae674b5637aa8398b",
		"cd5f6168566af77120de2c2ec1f8061219bd6292e4e79665b27bac02580fec79",
		"9089dd9ff457674b88efe5dec082ddc0275008bbc6bc52b99914a1f177ce932d",
		"f28ab0c38138271ce24c9605a05b0a3f7600dd625d05b4bbe86ce0b07a42f6d3",
		"ad7bd7835689e7202443686bbc43d4e6271f9950173d5c9a7ffbe108a77d260c",
		"3b241c1acbf09c53e2ac3eec84d24486df3b18a0d4369e31948253c3aadaf140",
		"5f99138da1d2c4539abb39113120ddf00d79b4501c9bc9aeca8a431dd77cb025",
		"19e87c329427180f3e7b67a1e6eaf8478ff45a919a2bbbc5fa5694b91cd2c9c5",
		"88d6dabfb87705cefbedea53d7e01893ed2d34a523bb8a79d196b2320f56366c",
		"83ec881c82884157fe75918fc7efdfbc3aa13d6f18e4c0beb84f9a092994441e",
		"09f17cd997650374ffba070eb098b2a8954ecda2e2db636f95173383c09c4145",
		"c07988faae22f2197a9512d367bc4bc66f5afd1a4f4f8cba12b8cec88f1a4f57",
		"49a756670311bcf14e273345db04eedd86bad0d8df0cbb59c121fc8715bd5092",
		"cae5d09c598263b1d0f9501af6b900de89ac31cee5d0e852a557037d62620c67",
		"deb3f812da55f552ca354f57544d7fb6125b7a82536aafeb49a3e5df46c43b43",
		"69a769122d9e70be92408383ba6546b7069b58862ade30f27c5adf6b1e6f3bba",
		"7cba3b2ff4258dd36a1f1dd6964a1e2df0fdcbfa45dde103e2ba284355dcb117",
		"52603112354392d99ed9c6e0873caa8b11b4a69900ecf60d3b9e45e1cc5d15e3",
		"5ecf560370ba2519c3da620d8ec41e144620c43f931b583e18abbb47688652ff",
		"95359ea860e0e056eb339fbd8356a6520774e71141bfc68a5f6e7740d5e67b4d",
	},
}

// TestContactMaintenanceAncestorRejections preserves active forms and their
// messages even when an existing HTML ancestor retains its allowed tag name.
func TestContactMaintenanceAncestorRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for i, page := range pages {
		for _, tag := range []string{"html", "body", "main", "section"} {
			for _, attr := range []string{"hidden", "inert"} {
				t.Run(strconv.Itoa(i)+"/"+tag+"/"+attr, func(t *testing.T) {
					bad := strings.Replace(page.markup, "<"+tag, "<"+tag+" "+attr, 1)
					if bad == page.markup {
						t.Fatal("refusal control did not alter its fixture")
					}
					if checkMaintenanceInventoryPage("contact.html", i, bad, *maintenanceTask) == nil {
						t.Fatal("hidden or inert contact interface was accepted")
					}
				})
			}
		}
	}
}

// TestContactMaintenanceNonContactRejections preserves each case's main content,
// not merely the number of documents or the shared frame around an empty main.
func TestContactMaintenanceNonContactRejections(t *testing.T) {
	for _, name := range []string{"portal.html", "requests.html", "triage.html"} {
		pages, err := renderedMaintenancePages(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, page := range pages {
			start, end := maintenanceMainRange(t, page.markup)
			variants := map[string]string{
				"removed":         "",
				"changed heading": strings.Replace(page.markup[start:end], "<h1>", "<h1>Changed ", 1),
			}
			// Preserve this frame/language, replacing only the state with a
			// genuinely different frozen main. Identical reference aliases
			// are not claimed to be distinguishable states.
			refs := maintenanceBodyReferences(name, *maintenanceTask)
			if len(refs) != len(pages) {
				t.Fatal("complete selected body references required")
			}
			for j, other := range pages {
				if i/len(maintenanceCases[name]) == j/len(maintenanceCases[name]) && maintenanceDraftKey(name, i) == maintenanceDraftKey(name, j) && refs[i] != refs[j] {
					a, b := maintenanceMainRange(t, other.markup)
					variants["collapsed"] = other.markup[a:b]
					break
				}
			}
			if len(variants) != 3 {
				t.Fatal("different-state refusal fixture unavailable")
			}
			for variant, content := range variants {
				t.Run(name+"/"+strconv.Itoa(i)+"/"+variant, func(t *testing.T) {
					bad := page.markup[:start] + content + page.markup[end:]
					if bad == page.markup {
						t.Fatal("refusal control did not alter its fixture")
					}
					if checkMaintenanceInventoryPage(name, i, bad, *maintenanceTask) == nil {
						t.Fatal("missing or collapsed maintained state content was accepted")
					}
				})
			}
		}
	}
}

func maintenanceMainRange(t *testing.T, markup string) (int, int) {
	t.Helper()
	start := strings.Index(markup, `<main `)
	end := strings.Index(markup, `</main>`)
	if start < 0 || end <= start {
		t.Fatal("actual main content unavailable")
	}
	tagEnd := strings.IndexByte(markup[start:end], '>')
	if tagEnd < 0 {
		t.Fatal("actual main opening tag is incomplete")
	}
	return start + tagEnd + 1, end
}

// TestContactMaintenanceReferenceKeys bounds the oracle's only varying field.
// No missing or malformed input may disappear behind key canonicalization.
func TestContactMaintenanceReferenceKeys(t *testing.T) {
	pages, err := renderedMaintenancePages("triage.html")
	if err != nil || len(pages) != 24 {
		t.Fatal("actual triage inventory unavailable")
	}
	for i, page := range pages {
		if !maintenanceDraftKey("triage.html", i) {
			continue
		}
		doc, err := html.Parse(strings.NewReader(page.markup))
		if err != nil {
			t.Fatal(err)
		}
		key := ""
		for n := range doc.Descendants() {
			if n.Data == "input" && linkAttribute(n, "name") == "submission_key" && n.Parent != nil && strings.HasSuffix(linkAttribute(n.Parent, "action"), "/proposals") {
				key = linkAttribute(n, "value")
			}
		}
		if key == "" {
			t.Fatal("actual fictional draft key unavailable")
		}
		variants := map[string]string{}
		for variant, input := range map[string]string{
			"empty":    `value=""`,
			"short":    `value="` + strings.Repeat("A", 25) + `"`,
			"long":     `value="` + strings.Repeat("A", 27) + `"`,
			"alphabet": `value="` + strings.Repeat("a", 26) + `"`,
			"missing":  "",
		} {
			variants[variant] = strings.Replace(page.markup, `value="`+key+`"`, input, 1)
		}
		input := `<input type="hidden" name="submission_key" value="` + key + `">`
		variants["duplicate input"] = strings.Replace(page.markup, input, input+input, 1)
		for variant, bad := range variants {
			t.Run(strconv.Itoa(i)+"/"+variant, func(t *testing.T) {
				if bad == page.markup {
					t.Fatal("refusal control did not alter its fixture")
				}
				if checkMaintenanceInventoryPage("triage.html", i, bad, *maintenanceTask) == nil {
					t.Fatal("missing or malformed draft key was accepted")
				}
			})
		}
	}
	// Independently rendered random keys must not make the reference unstable.
	other, err := renderedMaintenancePages("triage.html")
	if err != nil || len(other) != len(pages) {
		t.Fatal("second actual inventory unavailable")
	}
	for i, page := range other {
		if err := checkMaintenanceInventoryPage("triage.html", i, page.markup, *maintenanceTask); err != nil {
			t.Fatalf("second actual inventory view=%d: %v", i, err)
		}
	}
}

// maintenancePage derives fictional state expectations from the unchanged builder.
func maintenancePage(lang, view string) contactPageData {
	r := httptest.NewRequest("GET", "https://portal.example.invalid/portal/contact?lang="+lang, nil)
	d := contactData{Name: "Fictional client", Email: "fixture@example.invalid", Company: "Fictional company", Revision: 1, EmailVerified: view == "confirmed"}
	page := (&browser{}).contactPage(r, d, maintenanceProblem(view), view == "confirm")
	// This presentation fixture has no middleware or request authority. Both
	// real renderers receive the same nonempty, explicitly fictional nonce.
	page.CSRF = "fictional-form-nonce"
	return page
}

// renderedMaintenancePages keeps the complete real frame inventory while
// rendering contact source with the same nonempty values used by the worker.
func renderedMaintenancePages(name string) ([]linkPage, error) {
	if name != "contact.html" {
		return renderedLinkPages(name)
	}
	var pages []linkPage
	for _, lang := range []string{"en", "da"} {
		for _, view := range maintenanceContactViews {
			var markup bytes.Buffer
			if err := browserPage.ExecuteTemplate(&markup, name, maintenancePage(lang, view)); err != nil {
				return nil, err
			}
			pages = append(pages, linkPage{"/portal/contact?lang=" + lang, markup.String()})
		}
	}
	return pages, nil
}

// TestContactMaintenanceStateRejections prevents normal output masking other states.
func TestContactMaintenanceStateRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for _, view := range maintenanceContactViews[1:] {
		t.Run(view, func(t *testing.T) {
			if checkMaintenanceState(pages[0].markup, maintenancePage("en", view), *maintenanceTask) == nil {
				t.Fatal("normal body passed as a different state")
			}
		})
	}
	for name, bad := range map[string]string{
		"missing nonce":        strings.Replace(pages[0].markup, `name="csrf_token"`, `name="missing"`, 1),
		"missing revision":     strings.Replace(pages[0].markup, `name="revision"`, `name="missing"`, 1),
		"wrong language input": strings.Replace(pages[0].markup, `name="lang" value="en"`, `name="lang" value="da"`, 1),
		"missing submitter":    strings.Replace(pages[0].markup, `<button type="submit">`, `<button type="button">`, 1),
		"submit override":      strings.Replace(pages[0].markup, `<button type="submit">`, `<button type="submit" formaction="/portal/elsewhere">`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if checkMaintenanceState(bad, maintenancePage("en", ""), *maintenanceTask) == nil {
				t.Fatal("incomplete native form was accepted")
			}
		})
	}
}

// TestContactMaintenanceFixtureCoverage requires meaningful saved-value and
// anti-forgery presentation inputs in both languages and every contact state.
func TestContactMaintenanceFixtureCoverage(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		for _, view := range maintenanceContactViews {
			page := maintenancePage(lang, view)
			t.Run(lang+"/"+view+"/company", func(t *testing.T) {
				if page.Contact.Company == "" {
					t.Fatal("empty saved-company fixture")
				}
			})
			t.Run(lang+"/"+view+"/nonce", func(t *testing.T) {
				if page.CSRF == "" {
					t.Fatal("empty form-nonce fixture")
				}
			})
		}
	}
}

// TestContactMaintenanceFrozenViews keeps an independent characterization of
// the frozen order and problem mapping while inventory consumers share a list.
func TestContactMaintenanceFrozenViews(t *testing.T) {
	want := [...]struct {
		view, problem     string
		confirm, verified bool
	}{
		{"", "", false, false},
		{"invalid", "invalid", false, false},
		{"conflict", "conflict", false, false},
		{"verification", "verification", false, false},
		{"confirm", "", true, false},
		{"confirmed", "", false, true},
	}
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for language, lang := range []string{"en", "da"} {
		for index, view := range want {
			t.Run(lang+"/"+view.view, func(t *testing.T) {
				if maintenanceProblem(view.view) != view.problem {
					t.Fatal("frozen contact problem mapping changed")
				}
				page := maintenancePage(lang, view.view)
				r := httptest.NewRequest("GET", "https://portal.example.invalid/portal/contact?lang="+lang, nil)
				original := (&browser{}).contactPage(r, contactData{Revision: 1, EmailVerified: view.verified}, view.problem, view.confirm)
				if page.FormError != original.FormError || page.VerificationEnabled != view.confirm || page.Contact.EmailVerified != view.verified {
					t.Fatal("frozen contact state mapping changed")
				}
				if err := checkMaintenanceState(pages[language*len(want)+index].markup, page, *maintenanceTask); err != nil {
					t.Fatalf("frozen contact order changed: %v", err)
				}
			})
		}
	}
}

// TestContactMaintenanceLabelRejections preserves a unique, named native label
// for each visible field, rather than treating an input ID as an association.
func TestContactMaintenanceLabelRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for _, field := range []string{"name", "email", "company"} {
		markup := pages[0].markup
		start := strings.Index(markup, `<label for="contact-`+field+`">`)
		if start < 0 {
			t.Fatal("actual contact label missing")
		}
		end := strings.Index(markup[start:], `</label>`)
		if end < 0 {
			t.Fatal("actual contact label incomplete")
		}
		label := markup[start : start+end+len(`</label>`)]
		for name, replacement := range map[string]string{
			"missing":      "",
			"disconnected": strings.Replace(label, `for="contact-`+field+`"`, `for="absent"`, 1),
			"unnamed":      `<label for="contact-` + field + `"></label>`,
			"duplicate":    label + label,
			"wrong text":   `<label for="contact-` + field + `">Different field</label>`,
			"hidden":       strings.Replace(label, `<label `, `<label hidden `, 1),
			"inert":        `<template>` + label + `</template>`,
			"foreign":      `<svg>` + label + `</svg>`,
		} {
			t.Run(field+"/"+name, func(t *testing.T) {
				if replacement == label {
					t.Fatal("refusal control did not alter its fixture")
				}
				if checkMaintenanceContact(strings.Replace(markup, label, replacement, 1), "en", false) == nil {
					t.Fatal("missing or ambiguous contact label was accepted")
				}
			})
		}
	}
}

// TestContactMaintenanceSavedValueRejections requires every actual Go view to
// retain its nonempty company and nonce, including the confirmation operation.
func TestContactMaintenanceSavedValueRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for i, page := range pages {
		lang := "en"
		if i >= len(maintenanceContactViews) {
			lang = "da"
		}
		view := maintenanceContactViews[i%len(maintenanceContactViews)]
		expected := maintenancePage(lang, view)
		for name, bad := range map[string]string{
			"empty company":         strings.ReplaceAll(page.markup, `value="`+expected.Contact.Company+`"`, `value=""`),
			"wrong company":         strings.ReplaceAll(page.markup, `value="`+expected.Contact.Company+`"`, `value="Another company"`),
			"missing company value": strings.ReplaceAll(page.markup, `value="`+expected.Contact.Company+`"`, ""),
			"empty nonce":           strings.ReplaceAll(page.markup, `value="`+expected.CSRF+`"`, `value=""`),
			"wrong nonce":           strings.ReplaceAll(page.markup, `value="`+expected.CSRF+`"`, `value="wrong-fixture-nonce"`),
			"missing nonce value":   strings.ReplaceAll(page.markup, `value="`+expected.CSRF+`"`, ""),
		} {
			t.Run(strconv.Itoa(i)+"/"+name, func(t *testing.T) {
				if bad == page.markup {
					t.Fatal("refusal control did not alter its fixture")
				}
				if checkMaintenanceState(bad, expected, *maintenanceTask) == nil {
					t.Fatal("lost saved value or form nonce was accepted")
				}
			})
		}
	}
}

// TestContactMaintenanceConfirmationRejections preserves the second native operation.
func TestContactMaintenanceConfirmationRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	markup := pages[4].markup
	start := strings.Index(markup, `<form method="post" action="/portal/contact/verify">`)
	if start < 0 {
		t.Fatal("actual confirmation form missing")
	}
	end := strings.Index(markup[start:], `</form>`)
	if end < 0 {
		t.Fatal("actual confirmation form incomplete")
	}
	form := markup[start : start+end+len(`</form>`)]
	for name, replacement := range map[string]string{
		"empty form":          `<form action="/portal/contact/verify"></form>`,
		"wrong method":        strings.Replace(form, `method="post"`, `method="get"`, 1),
		"missing nonce":       strings.Replace(form, `name="csrf_token"`, `name="missing"`, 1),
		"missing nonce value": strings.Replace(form, `value="fictional-form-nonce"`, "", 1),
		"empty nonce value":   strings.Replace(form, `value="fictional-form-nonce"`, `value=""`, 1),
		"wrong nonce value":   strings.Replace(form, `value="fictional-form-nonce"`, `value="wrong-fixture-nonce"`, 1),
		"wrong revision":      strings.Replace(form, `name="revision" value="1"`, `name="revision" value="2"`, 1),
		"missing help":        strings.Replace(form, `id="contact-verification-help"`, `id="absent"`, 1),
		"disconnected help":   strings.Replace(form, `aria-describedby="contact-verification-help"`, `aria-describedby="absent"`, 1),
		"missing submitter":   strings.Replace(form, `type="submit"`, `type="button"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if checkMaintenanceState(strings.Replace(markup, form, replacement, 1), maintenancePage("en", "confirm"), *maintenanceTask) == nil {
				t.Fatal("incomplete confirmation form was accepted")
			}
		})
	}
}

// TestContactMaintenanceFormEnvelopeRejections challenges both forms' submission boundary.
func TestContactMaintenanceFormEnvelopeRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	for _, view := range []struct {
		index          int
		problem, start string
	}{
		{0, "", `<form class="contact-form"`},
		{4, "confirm", `<form method="post" action="/portal/contact/verify"`},
	} {
		markup := pages[view.index].markup
		start := strings.Index(markup, view.start)
		if start < 0 {
			t.Fatal("actual native form missing")
		}
		end := strings.Index(markup[start:], `</form>`)
		if end < 0 {
			t.Fatal("actual native form incomplete")
		}
		form := markup[start : start+end+len(`</form>`)]
		inputStart := strings.Index(form, `<input `)
		if inputStart < 0 {
			t.Fatal("actual native input missing")
		}
		inputEnd := strings.Index(form[inputStart:], `>`)
		if inputEnd < 0 {
			t.Fatal("actual native input incomplete")
		}
		input := form[inputStart : inputStart+inputEnd+1]
		for name, replacement := range map[string]string{
			"textarea":            strings.Replace(form, `</form>`, `<textarea name="extra"></textarea></form>`, 1),
			"select":              strings.Replace(form, `</form>`, `<select name="extra"><option>extra</option></select></form>`, 1),
			"output":              strings.Replace(form, `</form>`, `<output name="extra"></output></form>`, 1),
			"object":              strings.Replace(form, `</form>`, `<object name="extra"></object></form>`, 1),
			"disabled fieldset":   strings.Replace(strings.Replace(form, `>`, `><fieldset disabled>`, 1), `</form>`, `</fieldset></form>`, 1),
			"disabled ancestor":   `<fieldset disabled>` + form + `</fieldset>`,
			"fieldset owner":      strings.Replace(form, `</form>`, `<fieldset form="foreign"></fieldset></form>`, 1),
			"submit encoding":     strings.Replace(form, `<button `, `<button formenctype="text/plain" `, 1),
			"submit target":       strings.Replace(form, `<button `, `<button formtarget="_blank" `, 1),
			"submit validation":   strings.Replace(form, `<button `, `<button formnovalidate `, 1),
			"form encoding":       strings.Replace(form, `<form `, `<form enctype="text/plain" `, 1),
			"form target":         strings.Replace(form, `<form `, `<form target="_blank" `, 1),
			"form validation":     strings.Replace(form, `<form `, `<form novalidate `, 1),
			"outside association": strings.Replace(form, `<form `, `<form id="fixture-owner" `, 1) + `<input form="fixture-owner" name="revision" value="0">`,
			"named submitter":     strings.Replace(form, `<button `, `<button name="revision" value="0" `, 1),
			"unknown submitter":   strings.Replace(form, `<button `, `<button name="extra" value="0" `, 1),
			"form event":          strings.Replace(form, `<form `, `<form onsubmit="return false" `, 1),
			"input direction":     strings.Replace(form, `<input `, `<input dirname="extra" `, 1),
			"foreign input":       strings.Replace(form, input, `<svg>`+input+`</input></svg>`, 1),
			"foreign submitter":   strings.Replace(strings.Replace(form, `<button `, `<svg><button `, 1), `</button>`, `</button></svg>`, 1),
			"template input":      strings.Replace(form, input, `<template>`+input+`</template>`, 1),
			"datalist input":      strings.Replace(form, input, `<datalist>`+input+`</datalist>`, 1),
			"template form":       `<template>` + form + `</template>`,
			"datalist form":       `<datalist>` + form + `</datalist>`,
		} {
			t.Run(strconv.Itoa(view.index)+"/"+name, func(t *testing.T) {
				if replacement == form {
					t.Fatal("refusal control did not alter its fixture")
				}
				if checkMaintenanceState(strings.Replace(markup, form, replacement, 1), maintenancePage("en", view.problem), *maintenanceTask) == nil {
					t.Fatal("changed native form envelope was accepted")
				}
			})
		}
	}
	for name, replacement := range map[string]string{
		"name pattern":    `name="name" pattern="never-match"`,
		"name minimum":    `name="name" minlength="120"`,
		"name event":      `name="name" oninvalid="return false"`,
		"name visibility": `name="name" hidden`,
	} {
		t.Run(name, func(t *testing.T) {
			markup := pages[0].markup
			bad := strings.Replace(markup, `name="name"`, replacement, 1)
			if bad == markup {
				t.Fatal("refusal control did not alter its fixture")
			}
			if checkMaintenanceState(bad, maintenancePage("en", ""), *maintenanceTask) == nil {
				t.Fatal("changed visible input behavior was accepted")
			}
		})
	}
}

// checkMaintenanceState compares actual output with the expected native operations.
func checkMaintenanceState(markup string, page contactPageData, task bool) error {
	rest, err := checkContactBilling(markup, page.Lang)
	if err != nil {
		return err
	}
	doc, err := html.Parse(strings.NewReader(rest))
	if err != nil {
		return errors.New("cannot parse contact state")
	}
	if err := checkPortalSkipFocus(doc); err != nil {
		return err
	}
	alerts, confirmations, pending := 0, 0, 0
	var form, confirmation *html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if linkAttribute(n, "role") == "alert" {
			alerts++
			if !maintenanceRendered(n) || page.FormError == "" || maintenanceText(n) != page.FormError {
				return errors.New("contact error state changed")
			}
		}
		if n.Data == "form" && linkAttribute(n, "action") == "/portal/contact/verify" {
			confirmations++
			confirmation = n
		}
		if linkAttribute(n, "id") == "contact-pending" {
			pending++
			if !maintenanceRendered(n) || maintenanceText(n) != page.Pending {
				return errors.New("contact verification display changed")
			}
		}
		if n.Data == "form" && linkAttribute(n, "class") == "contact-form" {
			if form != nil {
				return errors.New("duplicate native contact form")
			}
			form = n
		}
	}
	wantAlerts, wantConfirmations := 0, 0
	if page.FormError != "" {
		wantAlerts = 1
	}
	if page.VerificationEnabled {
		wantConfirmations = 1
	}
	if alerts != wantAlerts || confirmations != wantConfirmations || pending != 1 || form == nil {
		return errors.New("contact state is incomplete or collapsed")
	}
	inputs := map[string]string{"csrf_token": page.CSRF, "lang": page.Lang, "revision": strconv.FormatInt(page.Contact.Revision, 10), "name": page.Contact.Name, "email": page.Contact.Email, "company": page.Contact.Company}
	if err := checkMaintenanceForm(form, "/portal/contact", inputs, page.Save, ""); err != nil {
		return err
	}
	if confirmation != nil {
		inputs = map[string]string{"csrf_token": page.CSRF, "lang": page.Lang, "revision": strconv.FormatInt(page.Contact.Revision, 10)}
		if err := checkMaintenanceForm(confirmation, "/portal/contact/verify", inputs, page.Verify, "contact-verification-help"); err != nil {
			return err
		}
		help := 0
		for n := range doc.Descendants() {
			if n.Type == html.ElementNode && linkAttribute(n, "id") == "contact-verification-help" {
				help++
				if !maintenanceRendered(n) || maintenanceText(n) != page.VerificationHelp {
					return errors.New("confirmation help changed")
				}
			}
		}
		if help != 1 {
			return errors.New("confirmation help missing or duplicated")
		}
	}
	index := -1
	for i, view := range maintenanceContactViews {
		expected := maintenancePage(page.Lang, view)
		if page.FormError == expected.FormError && page.VerificationEnabled == expected.VerificationEnabled && page.Contact.EmailVerified == expected.Contact.EmailVerified {
			index = i
			break
		}
	}
	if page.Lang == "da" && index >= 0 {
		index += len(maintenanceContactViews)
	}
	expected := maintenanceContactReferences
	if task {
		expected = maintenanceTaskContactReferences
	}
	if index < 0 || len(expected) != 12 {
		return errors.New("unknown frozen contact state")
	}
	got, err := maintenanceContactDigest(maintenanceSkipReference(markup), page.Lang, task)
	if err != nil || got != expected[index] {
		return errors.New("complete contact body differs from frozen reference")
	}
	return nil
}

// Both native forms use the same closed input/submit contract; counting a form's
// action alone cannot establish that it still supports the requested operation.
func checkMaintenanceForm(form *html.Node, action string, wantInputs map[string]string, label, help string) error {
	if !maintenanceRendered(form) || linkAttribute(form, "method") != "post" || linkAttribute(form, "action") != action {
		return errors.New("native form operation changed")
	}
	// Neither frozen form has an ID, event handler or submission override.
	// An ID would admit outside controls that never appear below this node.
	if err := maintenanceAttributes(form, "class", "method", "action"); err != nil {
		return err
	}
	for parent := form.Parent; parent != nil; parent = parent.Parent {
		if parent.Type != html.ElementNode {
			continue
		}
		if parent.Namespace != "" || !slices.Contains([]string{"html", "body", "main", "section"}, parent.Data) {
			return errors.New("native form placement changed")
		}
	}
	counts := map[string]int{}
	submitters := 0
	for n := range form.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if !maintenanceRendered(n) {
			return errors.New("native form content is hidden or inert")
		}
		if n.Namespace != "" {
			return errors.New("native form gained foreign content")
		}
		// This frozen layout uses only active HTML controls and their labels
		// and prose. Inert/excluded containers must never supply counted fields.
		if !slices.Contains([]string{"input", "label", "span", "p", "button"}, n.Data) {
			return errors.New("native form content changed")
		}
		if n.Data == "input" {
			if err := maintenanceAttributes(n, "type", "id", "name", "value", "autocomplete", "maxlength", "aria-describedby", "required"); err != nil {
				return err
			}
			name := linkAttribute(n, "name")
			value, known := wantInputs[name]
			if !known || linkAttribute(n, "value") != value {
				return errors.New("native contact input value changed")
			}
			if (name == "csrf_token" || name == "lang" || name == "revision") && linkAttribute(n, "type") != "hidden" {
				return errors.New("native hidden control changed")
			}
			counts[name]++
		}
		if n.Data == "button" {
			// In particular, a named submitter would add an unexpected POST field.
			if err := maintenanceAttributes(n, "type", "aria-describedby"); err != nil {
				return err
			}
			if (linkAttribute(n, "type") != "" && linkAttribute(n, "type") != "submit") || maintenanceText(n) != label || linkAttribute(n, "aria-describedby") != help {
				return errors.New("native submit behavior, label or help changed")
			}
			submitters++
		}
	}
	for name := range wantInputs {
		if counts[name] != 1 {
			return errors.New("native input missing or duplicated")
		}
	}
	if submitters != 1 {
		return errors.New("native submitter missing or duplicated")
	}
	return nil
}

// maintenanceAttributes closes the frozen native-control boundary, including
// additional constraint validation and successful named submitter fields.
func maintenanceAttributes(n *html.Node, allowed ...string) error {
	if n.Namespace != "" {
		return errors.New("native control namespace changed")
	}
	for _, attr := range n.Attr {
		if !slices.Contains(allowed, attr.Key) {
			return errors.New("native control attributes changed")
		}
	}
	return nil
}

// TestContactMaintenanceHelpPlacementRejections moves real help outside both
// forms into inert or foreign content; those descendants are not native targets.
func TestContactMaintenanceHelpPlacementRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	markup := pages[4].markup
	if !*maintenanceTask {
		// A validator control only, never rendered task evidence.
		markup = strings.Replace(markup, `maxlength="120"`, `maxlength="120" aria-describedby="contact-name-help"`, 1)
		markup = strings.Replace(markup, `<label for="contact-email">`, `<p id="contact-name-help">You can update these details later.</p><label for="contact-email">`, 1)
	}
	page := maintenancePage("en", "confirm")
	if checkMaintenanceContact(markup, "en", true) != nil || checkMaintenanceState(markup, page, true) != nil {
		t.Fatal("complete help-placement control was rejected")
	}
	for _, id := range []string{"contact-name-help", "contact-pending", "contact-verification-help"} {
		start := strings.Index(markup, `<p id="`+id+`">`)
		if start < 0 {
			t.Fatal("actual help element missing")
		}
		end := strings.Index(markup[start:], `</p>`)
		if end < 0 {
			t.Fatal("actual help element incomplete")
		}
		help := markup[start : start+end+len(`</p>`)]
		for name, replacement := range map[string]string{
			"template": `<template>` + help + `</template>`,
			"svg":      `<svg>` + strings.Replace(strings.Replace(help, `<p `, `<text `, 1), `</p>`, `</text>`, 1) + `</svg>`,
			"math":     `<math>` + strings.Replace(strings.Replace(help, `<p `, `<mtext `, 1), `</p>`, `</mtext>`, 1) + `</math>`,
		} {
			t.Run(id+"/"+name, func(t *testing.T) {
				bad := strings.Replace(strings.Replace(markup, help, "", 1), `</main>`, replacement+`</main>`, 1)
				if bad == markup {
					t.Fatal("refusal control did not alter its fixture")
				}
				if checkMaintenanceContact(bad, "en", true) == nil && checkMaintenanceState(bad, page, true) == nil {
					t.Fatal("inert or foreign help target was accepted")
				}
			})
		}
	}
}

// TestContactMaintenanceRejections tests the validator, never comparative samples.
func TestContactMaintenanceRejections(t *testing.T) {
	pages, err := renderedMaintenancePages("contact.html")
	if err != nil || len(pages) != 12 {
		t.Fatal("actual contact inventory unavailable")
	}
	// A reviewed task fixture for the validator, not comparative evidence. The
	// real trial must edit source, compile it and render it separately.
	markup := pages[0].markup
	if !*maintenanceTask {
		markup = strings.Replace(markup, "Appearance", "Colour theme", 1)
		markup = strings.Replace(markup, `maxlength="120"`, `maxlength="120" aria-describedby="contact-name-help"`, 1)
		markup = strings.Replace(markup, `<label for="contact-email">`, `<p id="contact-name-help">You can update these details later.</p><label for="contact-email">`, 1)
	}
	if err := checkMaintenanceDocument(markup, "en", true, true); err != nil {
		t.Fatal("complete validator fixture was rejected", err)
	}
	nameStart := strings.Index(markup, `<input id="contact-name"`)
	if nameStart < 0 {
		t.Fatal("actual native name input missing")
	}
	nameEnd := strings.Index(markup[nameStart:], `>`)
	if nameEnd < 0 {
		t.Fatal("actual native name input incomplete")
	}
	nameInput := markup[nameStart : nameStart+nameEnd+1]
	for name, bad := range map[string]string{
		"old theme":           strings.Replace(markup, "Colour theme", "Appearance", 1),
		"missing hint":        strings.Replace(markup, `<p id="contact-name-help">You can update these details later.</p>`, "", 1),
		"duplicate hint":      strings.Replace(markup, `</main>`, `<p id="contact-name-help">You can update these details later.</p></main>`, 1),
		"disconnected hint":   strings.Replace(markup, `aria-describedby="contact-name-help"`, `aria-describedby="absent"`, 1),
		"wrong hint":          strings.Replace(markup, "You can update these details later.", "Different hint", 1),
		"lost name limit":     strings.Replace(markup, `maxlength="120"`, `maxlength="121"`, 1),
		"lost email help":     strings.Replace(markup, `aria-describedby="contact-pending"`, "", 1),
		"lost required":       strings.Replace(markup, ` required`, "", 1),
		"wrong native action": strings.Replace(markup, `action="/portal/contact"`, `action="/portal/elsewhere"`, 1),
		"missing document":    "<p>Partial output</p>",
		"wrong language":      strings.Replace(markup, `lang="en"`, `lang="da"`, 1),
		"duplicate field":     strings.Replace(markup, `</main>`, `<input id="contact-name"></main>`, 1),
		"lost email limit":    strings.Replace(markup, `maxlength="254"`, `maxlength="255"`, 1),
		"lost company limit":  strings.Replace(markup, `maxlength="160"`, `maxlength="161"`, 1),
		"hidden name":         strings.Replace(markup, `name="name"`, `name="name" type="hidden"`, 1),
		"checkbox name":       strings.Replace(markup, `name="name"`, `name="name" type="checkbox"`, 1),
		"required company":    strings.Replace(markup, `name="company"`, `name="company" required`, 1),
		"checkbox company":    strings.Replace(markup, `name="company"`, `name="company" type="checkbox"`, 1),
		"foreign name":        strings.Replace(markup, nameInput, `<svg>`+nameInput+`</input></svg>`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if bad == markup {
				t.Fatal("refusal control did not alter its fixture")
			}
			if err := checkMaintenanceDocument(bad, "en", true, true); err == nil {
				t.Fatal("incomplete or altered maintenance output was accepted")
			}
		})
	}
}

// checkMaintenanceDocument checks the real private frame separately from its body.
func checkMaintenanceDocument(markup, lang string, contact, task bool) error {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return errors.New("cannot parse presentation")
	}
	if err := checkPortalSkipFocus(doc); err != nil {
		return err
	}
	counts := map[string]int{}
	theme := "Appearance"
	if task {
		theme = "Colour theme"
	}
	if lang == "da" {
		theme = "Udseende"
		if task {
			theme = "Farvetema"
		}
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "html" && linkAttribute(n, "lang") == lang {
			counts["language"]++
		}
		if n.Data == "main" {
			counts["main"]++
		}
		if n.Data == "footer" && strings.HasPrefix(maintenanceText(n), "Devantler Tech") {
			counts["footer"]++
		}
		if n.Data == "meta" && linkAttribute(n, "name") == "robots" && linkAttribute(n, "content") == "noindex,nofollow" {
			counts["private"]++
		}
		if n.Data == "select" && linkAttribute(n, "id") == "theme" {
			if !maintenanceRendered(n) || n.Parent == nil || n.Parent.Data != "label" || maintenanceText(n.Parent) != theme {
				return errors.New("appearance label is not associated with its control")
			}
			counts["theme"]++
		}
	}
	for _, key := range []string{"language", "main", "footer", "private", "theme"} {
		if counts[key] != 1 {
			return errors.New("incomplete or duplicated private frame")
		}
	}
	if contact {
		return checkMaintenanceContact(markup, lang, task)
	}
	return nil
}

// Select options have their own labels, not part of the wrapping label's name.
func maintenanceText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var text strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode || child.Data != "select" {
			text.WriteString(maintenanceText(child))
		}
	}
	return strings.TrimSpace(text.String())
}

// checkMaintenanceContact preserves field semantics and the task's accessible hint.
func checkMaintenanceContact(markup, lang string, task bool) error {
	rest, err := checkContactBilling(markup, lang)
	if err != nil {
		return err
	}
	doc, err := html.Parse(strings.NewReader(rest))
	if err != nil {
		return errors.New("cannot parse contact body")
	}
	ids := map[string][]*html.Node{}
	labels := map[string][]*html.Node{}
	var forms []*html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if id := linkAttribute(n, "id"); id != "" {
			ids[id] = append(ids[id], n)
		}
		if n.Data == "label" {
			labels[linkAttribute(n, "for")] = append(labels[linkAttribute(n, "for")], n)
		}
		if n.Data == "form" && linkAttribute(n, "class") == "contact-form" {
			forms = append(forms, n)
		}
	}
	if len(forms) != 1 || forms[0].Namespace != "" || linkAttribute(forms[0], "method") != "post" || linkAttribute(forms[0], "action") != "/portal/contact" {
		return errors.New("native contact form changed")
	}
	page := maintenancePage(lang, "")
	for _, field := range []struct{ id, name, limit, autocomplete, label string }{
		{"contact-name", "name", "120", "name", page.NameLabel},
		{"contact-email", "email", "254", "email", page.EmailLabel},
		{"contact-company", "company", "160", "organization", page.CompanyLabel},
	} {
		if len(ids[field.id]) != 1 {
			return errors.New("missing or duplicate contact field")
		}
		n := ids[field.id][0]
		limit := "(up to " + field.limit + " characters)"
		if lang == "da" {
			limit = "(højst " + field.limit + " tegn)"
		}
		if len(labels[field.id]) != 1 || labels[field.id][0].Namespace != "" || maintenanceText(labels[field.id][0]) != field.label+" "+limit {
			return errors.New("contact label is missing, unnamed or ambiguous")
		}
		if err := maintenanceAttributes(labels[field.id][0], "for"); err != nil {
			return err
		}
		for child := range labels[field.id][0].Descendants() {
			if child.Type != html.ElementNode {
				continue
			}
			if child.Data != "span" || linkAttribute(child, "class") != "field-limit" {
				return errors.New("contact label content changed")
			}
			if err := maintenanceAttributes(child, "class"); err != nil {
				return err
			}
		}
		labelParent := labels[field.id][0].Parent
		for labelParent != nil && labelParent != forms[0] {
			if labelParent.Namespace != "" || (labelParent.Type == html.ElementNode && !slices.Contains([]string{"label", "span", "p"}, labelParent.Data)) {
				return errors.New("contact label placement changed")
			}
			labelParent = labelParent.Parent
		}
		if labelParent == nil {
			return errors.New("contact label is outside its native form")
		}
		if n.Namespace != "" || n.Data != "input" || linkAttribute(n, "name") != field.name || linkAttribute(n, "maxlength") != field.limit || linkAttribute(n, "autocomplete") != field.autocomplete {
			return errors.New("contact input contract changed")
		}
		kind := linkAttribute(n, "type")
		if (field.name == "email" && kind != "email") || (field.name != "email" && kind != "" && kind != "text") {
			return errors.New("contact field type changed")
		}
		parent := n.Parent
		for parent != nil && parent != forms[0] {
			parent = parent.Parent
		}
		if parent == nil {
			return errors.New("contact input is outside its native form")
		}
		required := false
		for _, attr := range n.Attr {
			required = required || attr.Key == "required"
		}
		if required != (field.name != "company") {
			return errors.New("contact field requirement changed")
		}
	}
	if linkAttribute(ids["contact-email"][0], "type") != "email" || linkAttribute(ids["contact-email"][0], "aria-describedby") != "contact-pending" || len(ids["contact-pending"]) != 1 || !maintenanceRendered(ids["contact-pending"][0]) || maintenanceText(ids["contact-pending"][0]) == "" {
		return errors.New("email help or semantics changed")
	}
	if task {
		hint := "You can update these details later."
		if lang == "da" {
			hint = "Du kan ændre oplysningerne senere."
		}
		if linkAttribute(ids["contact-name"][0], "aria-describedby") != "contact-name-help" || len(ids["contact-name-help"]) != 1 || !maintenanceRendered(ids["contact-name-help"][0]) || maintenanceText(ids["contact-name-help"][0]) != hint {
			return errors.New("name help is missing, ambiguous or disconnected")
		}
	}
	return nil
}

// maintenanceRendered excludes template fragments, foreign namespaces and
// hidden/inert nodes or ancestors. This is not a CSS or browser visibility test.
func maintenanceRendered(n *html.Node) bool {
	if n == nil {
		return false
	}
	for p := n; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && (p.Namespace != "" || p.Data == "template") {
			return false
		}
		for _, attr := range p.Attr {
			if attr.Key == "hidden" || attr.Key == "inert" {
				return false
			}
		}
	}
	return true
}
