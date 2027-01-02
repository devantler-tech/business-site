package identity

// cspell:words leveret materialet tekster tjeklisten

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/devantler-tech/business-site/server/internal/webapp"
	"golang.org/x/net/html"
)

const (
	websiteMaterialsReceipt = "/portal/requests/" + proposalRequestID
	websiteMaterialsPath    = websiteMaterialsReceipt + "/materials"
)

func setWebsiteMaterialsFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-website-materials"),
		[]any{true, true, true, true, true, true, true, true, on})
}

func websiteMaterialsFixture(t *testing.T) *browserFixture {
	t.Helper()
	b, _ := cardOrderFixture(t, 375000, 0)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET product='website' WHERE id=$1`, proposalRequestID)
	placeCardOrder(t, b)
	setWebsiteMaterialsFlags(t, b, true)
	return b
}

func websiteMaterialsForm(t *testing.T, page string) url.Values {
	t.Helper()
	form := workNativeForm(t, page, "materials")
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	for node := range doc.Descendants() {
		if node.Data != "form" || linkAttribute(node, "action") != websiteMaterialsPath {
			continue
		}
		for field := range node.Descendants() {
			if field.Data != "textarea" {
				continue
			}
			name := linkAttribute(field, "name")
			if linkAttribute(field, "maxlength") != "1000" || slices.ContainsFunc(field.Attr, func(attribute html.Attribute) bool {
				return attribute.Key == "required"
			}) {
				t.Fatalf("%s must be optional and have a 1,000-character limit", name)
			}
			if id := linkAttribute(field, "id"); id == "" || !strings.Contains(page, `<label for="`+id+`">`) {
				t.Fatalf("%s has no associated label", name)
			}
			form.Add(name, maintenanceText(field))
		}
	}
	for _, name := range []string{"business", "services", "contact", "other"} {
		if len(form[name]) != 1 {
			t.Fatalf("the form must have one %s field", name)
		}
	}
	return form
}

func saveFixtureWebsiteMaterials(t *testing.T, b *browserFixture, form url.Values) string {
	t.Helper()
	status, _, header := b.request(http.MethodPost, websiteMaterialsPath, form, b.site.URL)
	location := header.Get("Location")
	if status != http.StatusSeeOther || location != websiteMaterialsPath+"?lang="+form.Get("lang")+"&saved=1" {
		t.Fatalf("save returned %d and Location %q", status, location)
	}
	return location
}

func TestWebsiteMaterialsTemplate(t *testing.T) {
	templates := pages(internalRoot, "", webapp.ReleaseVersion{})
	const text = "A <b>fictional</b> bakery."
	for _, trial := range []struct{ lang, action string }{{"en", "Save text"}, {"da", "Gem tekster"}} {
		page := websiteMaterialsPage{
			pageData:         pageData{Lang: trial.lang, Title: "Fictional page", CSRF: "fixture-token"},
			websiteMaterials: websiteMaterials{Business: text},
			Path:             websiteMaterialsPath,
			Back:             websiteMaterialsReceipt,
			Saved:            true,
		}
		var document bytes.Buffer
		if err := templates.ExecuteTemplate(&document, "website-materials.html", page); err != nil {
			t.Fatal(err)
		}
		markup := document.String()
		form := websiteMaterialsForm(t, markup)
		if form.Get("csrf_token") != "fixture-token" || form.Get("business") != text ||
			strings.Contains(markup, text) || !strings.Contains(markup, ">"+trial.action+"</button>") {
			t.Fatalf("the %s template lost its saved text, CSRF token or localized action", trial.lang)
		}
		for problem, unsaved := range map[string]bool{"": false, "changed": false, "invalid": true} {
			page.Problem = problem
			document.Reset()
			if err := templates.ExecuteTemplate(&document, "website-materials.html", page); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(document.String(), `data-unsaved="true"`) != unsaved {
				t.Errorf("after %q, the %s form must say whether its text is unsaved", problem, trial.lang)
			}
		}
	}
}

func TestWebsiteMaterialsPhotoRemovalTemplate(t *testing.T) {
	templates := pages(internalRoot, "", webapp.ReleaseVersion{})
	photo := websitePhoto{ID: strings.Repeat("A", 26), Description: "The <b>shop</b>"}
	photos := []websitePhoto{photo}
	for _, selected := range []string{"", strings.Repeat("B", 26), photo.ID} {
		request := httptest.NewRequest(http.MethodGet, websiteMaterialsPath+"?remove-photo="+selected, nil)
		page := websiteMaterialsPage{
			pageData: pageData{Lang: "en", Title: "Fictional page", CSRF: "fixture-token"},
			Path:     websiteMaterialsPath,
			Photos:   websitePhotosForPage(request, websiteMaterialsPath, "", photos),
		}
		var document bytes.Buffer
		if err := templates.ExecuteTemplate(&document, "website-materials.html", page); err != nil {
			t.Fatal(err)
		}
		markup := document.String()
		if strings.Contains(markup, `action="`+page.Photos.Path+`/`+photo.ID+`/remove"`) != (selected == photo.ID) {
			t.Fatal("the removal form must appear only for the selected saved photo")
		}
		if strings.Contains(markup, photo.Description) {
			t.Fatal("the photo description appeared as markup")
		}
	}
}

func TestWebsiteMaterialsCompletionTemplate(t *testing.T) {
	templates := pages(internalRoot, "", webapp.ReleaseVersion{})
	const token, text = "fixture-token", "A fictional bakery."
	const completionAction = `action="` + websiteMaterialsPath + `/complete"`
	for _, trial := range []struct{ lang, action, confirmation, retry string }{
		{"en", "That's everything", "You’ve confirmed your website materials are ready. You can still save changes.", "We couldn’t save your confirmation. Try again."},
		{"da", "Det var det hele", "Du har bekræftet, at materialet til din hjemmeside er klart. Du kan stadig gemme ændringer.", "Vi kunne ikke gemme din bekræftelse. Prøv igen."},
	} {
		for _, state := range []struct {
			name, problem string
			completed     bool
		}{{name: "ready"}, {name: "retry", problem: "retry"}, {name: "completed", completed: true}} {
			t.Run(trial.lang+"/"+state.name, func(t *testing.T) {
				page := websiteMaterialsPage{
					pageData:          pageData{Lang: trial.lang, Title: "Fictional page", CSRF: token},
					websiteMaterials:  websiteMaterials{Business: text},
					Path:              websiteMaterialsPath,
					Back:              websiteMaterialsReceipt,
					Completed:         state.completed,
					CompletionProblem: state.problem,
				}
				var document bytes.Buffer
				if err := templates.ExecuteTemplate(&document, "website-materials.html", page); err != nil {
					t.Fatal(err)
				}
				markup := document.String()
				save := websiteMaterialsForm(t, markup)
				if save.Get("csrf_token") != token || save.Get("lang") != trial.lang || save.Get("business") != text {
					t.Fatal("ordinary edits lost their own form")
				}
				confirmation := `id="materials-completion-status" role="status" class="form-saved">` + trial.confirmation + `</p>`
				if strings.Contains(markup, confirmation) != state.completed || strings.Contains(markup, completionAction) == state.completed {
					t.Fatal("the completion action and live status do not match the page state")
				}
				alert := `id="materials-completion-error" role="alert" class="form-error">` + trial.retry + `</p>`
				if strings.Contains(markup, alert) != (state.problem != "") {
					t.Fatal("the page did not announce the localized retry error at the right time")
				}
				if state.completed {
					return
				}
				describedBy := "materials-completion-help"
				if state.problem != "" {
					describedBy += " materials-completion-error"
				}
				button := `<button type="submit" aria-describedby="` + describedBy + `">` + trial.action + `</button>`
				if !strings.Contains(markup, `method="post" `+completionAction) || !strings.Contains(markup, button) {
					t.Fatal("the distinct POST action has no localized native submit button with instructions")
				}
				complete := workNativeForm(t, markup, "materials/complete")
				if len(complete) != 2 || len(complete["csrf_token"]) != 1 || len(complete["lang"]) != 1 ||
					complete.Get("csrf_token") != token || complete.Get("lang") != trial.lang {
					t.Fatal("the completion form must submit only the same CSRF token and language")
				}
			})
		}
	}
}

func TestWebsiteMaterialsBuyerGuide(t *testing.T) {
	const slug = "what-to-have-ready-before-you-order-a-website"
	const scheduled = "2027-01-19T07:00:00+01:00"
	article, err := os.ReadFile("../../../src/content/docs/blog/" + slug + ".md")
	if err != nil {
		t.Fatal(err)
	}
	metadata, _, ok := strings.Cut(strings.TrimPrefix(string(article), "---\n"), "\n---\n")
	if !ok || !slices.Contains(strings.Split(metadata, "\n"), `visibleFrom: "`+scheduled+`"`) {
		t.Fatal("the guide's publication schedule has changed")
	}
	published, err := time.Parse(time.RFC3339, scheduled)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		for _, at := range []time.Time{published.Add(-time.Nanosecond), published, published.Add(time.Second)} {
			time.Sleep(time.Until(at))
			for _, site := range []string{"", "https://public.example.invalid"} {
				b := &browser{atRoot: site != ""}
				b.page = pages(b.base(), site, webapp.ReleaseVersion{})
				for _, trial := range []struct{ lang, prefix, label string }{
					{"en", "/", "Read the website checklist"},
					{"da", "/da/", "Læs tjeklisten til din hjemmeside"},
				} {
					r := httptest.NewRequest(http.MethodGet, b.visible(websiteMaterialsPath)+"?lang="+trial.lang, nil)
					page := b.websiteMaterialsFrame(r, proposalRequestID)
					var document bytes.Buffer
					if err := b.templates().ExecuteTemplate(&document, "website-materials.html", page); err != nil {
						t.Fatal(err)
					}
					markup := document.String()
					if at.Before(published) {
						if strings.Contains(markup, slug) {
							t.Errorf("the %s guide was linked before publication", trial.lang)
						}
						continue
					}
					target := site + trial.prefix + "blog/" + slug + "/"
					link := `href="` + target + `" rel="noreferrer">` + trial.label + `</a>`
					if !strings.Contains(markup, link) || strings.Count(markup, slug) != 1 {
						t.Errorf("at %s, expected one %s guide link to %s", at.Format(time.RFC3339), trial.lang, target)
					}
				}
			}
		}
	})
}

func TestWebsiteMaterialsSaveAndReturn(t *testing.T) {
	b := websiteMaterialsFixture(t)
	var form url.Values
	for _, language := range []struct{ lang, title, retention string }{
		{"en", "What we need from you", "30 days after your website is delivered"},
		{"da", "Det skal vi bruge fra dig", "30 dage efter at hjemmesiden er leveret"},
	} {
		query := "?lang=" + language.lang
		receipt := mustPage(t, b, websiteMaterialsReceipt+query)
		if !strings.Contains(receipt, `href="`+websiteMaterialsPath+query+`"`) {
			t.Fatalf("the %s receipt has no materials link", language.lang)
		}
		status, page, header := b.request(http.MethodGet, websiteMaterialsPath+query, nil, "")
		if status != http.StatusOK || header.Get("Cache-Control") != "no-store" ||
			!strings.Contains(page, "<h1>"+language.title+"</h1>") || !strings.Contains(page, language.retention) ||
			!strings.Contains(page, `href="`+websiteMaterialsReceipt+query+`"`) {
			t.Fatalf("the %s materials page is missing its title, retention notice or return link (status %d)", language.lang, status)
		}
		form = websiteMaterialsForm(t, page)
		for _, key := range []string{"revision", "business", "services", "contact", "other"} {
			if form.Get(key) != "" {
				t.Fatalf("a new materials form has a nonempty %s", key)
			}
		}
	}

	const business = "A fictional bakery\nBread for our customers."
	const services = "A <b>fictional</b> baking class."
	form.Set("business", strings.ReplaceAll(business, "\n", "\r\n"))
	form.Set("services", services)
	location := saveFixtureWebsiteMaterials(t, b, form)
	saved := mustPage(t, b, location)
	if !strings.Contains(saved, `role="status"`) || !strings.Contains(saved, "Dine tekster er gemt.") || strings.Contains(saved, services) {
		t.Fatal("the save confirmation is absent or the saved text was not escaped")
	}
	reopened := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	revision := reopened.Get("revision")
	if !opaqueRequestID.MatchString(revision) || reopened.Get("business") != business || reopened.Get("services") != services ||
		reopened.Get("contact") != "" || reopened.Get("other") != "" {
		t.Fatal("the saved text, opaque revision, or blank optional fields were lost")
	}
	saveFixtureWebsiteMaterials(t, b, form)
	retried := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	if retried.Get("revision") != revision {
		t.Fatal("retrying the same save changed its revision")
	}
}

func TestWebsiteMaterialsRejectStaleEdits(t *testing.T) {
	b := websiteMaterialsFixture(t)
	current := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	current.Set("contact", "Original opening hours")
	saveFixtureWebsiteMaterials(t, b, current)
	current = websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	stale := cloneValues(current)
	if !opaqueRequestID.MatchString(stale.Get("revision")) {
		t.Fatal("the draft is missing its original revision")
	}
	current.Set("contact", "Fictional opening hours")
	saveFixtureWebsiteMaterials(t, b, current)
	stale.Set("business", "Fictional\fbakery")
	stale.Set("services", "Baking classes")
	stale.Set("contact", "Conflicting opening hours")
	stale.Set("other", "A fictional note")
	status, invalidPage, _ := b.request(http.MethodPost, websiteMaterialsPath, stale, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(invalidPage, `role="alert"`) {
		t.Fatalf("an invalid edit returned %d without a validation notice", status)
	}
	correction := websiteMaterialsForm(t, invalidPage)
	for _, key := range []string{"revision", "business", "services", "contact", "other"} {
		if correction.Get(key) != stale.Get(key) {
			t.Errorf("the validation page lost the submitted %s", key)
		}
	}
	correction.Set("business", "Fictional bakery")
	status, page, _ := b.request(http.MethodPost, websiteMaterialsPath, correction, b.site.URL)
	if status != http.StatusConflict || !strings.Contains(page, `role="alert"`) {
		t.Fatalf("a stale edit returned %d without a conflict notice", status)
	}
	reopened := websiteMaterialsForm(t, page)
	if reopened.Get("contact") != current.Get("contact") || !opaqueRequestID.MatchString(reopened.Get("revision")) ||
		reopened.Get("revision") == stale.Get("revision") {
		t.Fatal("the conflict page did not preserve the saved text and current revision")
	}
	for _, text := range []string{"Fictional bakery", "Baking classes", "Conflicting opening hours", "A fictional note"} {
		if !strings.Contains(page, "<textarea readonly rows=\"4\" aria-labelledby=\"unsent-title\">\n"+text+"</textarea>") {
			t.Errorf("the conflict page lost the customer's own text %q", text)
		}
	}

	// A form sent after the sign-in ended gives the same text back.
	stale.Set("csrf_token", "expired")
	if status, page, _ = b.request(http.MethodPost, websiteMaterialsPath, stale, b.site.URL); status != http.StatusForbidden ||
		!strings.Contains(page, "Baking classes</textarea>") || !strings.Contains(page, "A fictional note</textarea>") {
		t.Errorf("an expired form returned %d without the customer's text", status)
	}
}

func TestWebsiteMaterialsHideAnotherWorkspace(t *testing.T) {
	b := websiteMaterialsFixture(t)
	owner := b.client
	form := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	form.Set("other", "Private fictional materials")
	saveFixtureWebsiteMaterials(t, b, form)
	triageSignIn(t, b, "materials-stranger", "materials-other-workspace", "client")
	form.Set("csrf_token", b.csrf(codeTokenPath))
	form.Set("other", "A stranger's fictional edit")
	missingPath := "/portal/requests/" + strings.Repeat("Z", 26) + "/materials"
	for _, request := range []struct {
		method, origin string
		form           url.Values
	}{{http.MethodGet, "", nil}, {http.MethodPost, b.site.URL, form}} {
		status, body, _ := b.request(request.method, websiteMaterialsPath, request.form, request.origin)
		missingStatus, missingBody, _ := b.request(request.method, missingPath, request.form, request.origin)
		if status != http.StatusNotFound || missingStatus != status || missingBody != body {
			t.Errorf("%s distinguished another workspace's order (%d) from a missing order (%d)", request.method, status, missingStatus)
		}
	}
	b.client = owner
	if reopened := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en")); reopened.Get("other") != "Private fictional materials" {
		t.Fatal("a stranger's request changed the stored text")
	}
}

func TestWebsiteMaterialsFlagClosesLinkAndForm(t *testing.T) {
	b := websiteMaterialsFixture(t)
	form := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	form.Set("business", "A fictional bakery")
	setWebsiteMaterialsFlags(t, b, false)
	if page := mustPage(t, b, websiteMaterialsReceipt+"?lang=en"); strings.Contains(page, websiteMaterialsPath) {
		t.Error("the receipt still links to materials while the flag is off")
	}
	if status, _, _ := b.request(http.MethodGet, websiteMaterialsPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("opening materials with the flag off returned %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, websiteMaterialsPath, form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("saving materials with the flag off returned %d", status)
	}
	assertWebsiteMaterialsStored(t, b, false)
}

func assertWebsiteMaterialsStored(t *testing.T, b *browserFixture, want bool) {
	t.Helper()
	var stored bool
	err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_website_materials m
 JOIN portal_orders o ON o.id=m.order_id WHERE o.request_id=$1)`, proposalRequestID).Scan(&stored)
	if err != nil || stored != want {
		t.Fatalf("stored website materials = %t, want %t: %v", stored, want, err)
	}
}

func TestWebsiteMaterialsAreDeletedOnWithdrawal(t *testing.T) {
	b := websiteMaterialsFixture(t)
	form := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	form.Set("business", "A fictional bakery")
	saveFixtureWebsiteMaterials(t, b, form)
	assertWebsiteMaterialsStored(t, b, true)
	withdraw(t, b)
	assertWebsiteMaterialsStored(t, b, false)
	if status, _, _ := b.request(http.MethodGet, websiteMaterialsPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("opening materials after a withdrawal returned %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, websiteMaterialsPath, form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("saving materials again after a withdrawal returned %d", status)
	}
}

func TestWebsiteMaterialsExpireAfterDelivery(t *testing.T) {
	b := websiteMaterialsFixture(t)
	form := websiteMaterialsForm(t, mustPage(t, b, websiteMaterialsPath+"?lang=en"))
	form.Set("business", "A fictional bakery")
	saveFixtureWebsiteMaterials(t, b, form)
	migrator := migrationDB(t)
	now := time.Now().UTC()
	delivered := now.AddDate(0, 0, -31)
	fixtureExec(t, migrator, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject,completed_at)
 SELECT id,'fixture','operator',$2 FROM portal_orders WHERE request_id=$1`, proposalRequestID, delivered)
	if _, err := PurgeExpiredClients(t.Context(), migrator, delivered.AddDate(0, 0, 29)); err != nil {
		t.Fatal(err)
	}
	assertWebsiteMaterialsStored(t, b, true)
	if status, _, _ := b.request(http.MethodGet, websiteMaterialsPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("expired materials remained accessible before purge (status %d)", status)
	}
	if _, err := PurgeExpiredClients(t.Context(), migrator, now); err != nil {
		t.Fatal(err)
	}
	assertWebsiteMaterialsStored(t, b, false)
}
