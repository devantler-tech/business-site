package identity

// cspell:words flyttet holde virke hoste

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/justinas/nosurf"
)

const existingProjectPath = "/portal/requests/existing"

// Together with their headings, the two answers fit in the 1,200 characters of a request.
const (
	existingProjectCurrentLimit = 200
	existingProjectKeepLimit    = 800
)

// existingProject is a customer's request to host a project that runs somewhere else today.
type existingProject struct {
	Key, Product, Title string
	Current             string // where it runs today
	Keep                string // what must not stop working
}

type existingProjectProblems struct {
	Form, Product        bool
	Title, Current, Keep string
}

type existingProjectPage struct {
	pageData
	Path, ArchivePath string
	Project           existingProject
	Problems          existingProjectProblems
	Invalid           bool
}

func parseExistingProject(r *http.Request) (existingProject, existingProjectProblems) {
	if !singleFormFields(r, "csrf_token", "lang", "submission_key", "product", "title", "current", "keep") {
		return existingProject{Key: secret()}, existingProjectProblems{Form: true}
	}
	text := func(name string, limit int, multiline bool) (string, string) {
		value := strings.ReplaceAll(strings.ReplaceAll(r.PostForm.Get(name), "\r\n", "\n"), "\r", "\n")
		issue := requestTextIssue(value, limit, multiline)
		if issue == "characters" {
			value = ""
		}
		return strings.TrimSpace(value), issue
	}
	d := existingProject{Key: r.PostForm.Get("submission_key"), Product: r.PostForm.Get("product")}
	var problems existingProjectProblems
	d.Title, problems.Title = text("title", 120, false)
	d.Current, problems.Current = text("current", existingProjectCurrentLimit, false)
	d.Keep, problems.Keep = text("keep", existingProjectKeepLimit, true)
	problems.Product = d.Product == "other" || !validRequestProduct(d.Product)
	if !opaqueRequestID.MatchString(d.Key) {
		d.Key, problems.Form = secret(), true
	}
	return d, problems
}

// request turns the answers into an ordinary request, so it gets the same receipt, limits,
// assessment and offer. The text says that the project exists already.
func (d existingProject) request(lang string) projectRequest {
	words := (pageData{Lang: lang}).Words
	brief := words("I already have this project and would like you to host it.", "Jeg har allerede projektet og vil gerne have, at I hoster det.") +
		"\n\n" + words("It runs here today:", "Det kører her i dag:") + "\n" + d.Current +
		"\n\n" + words("This must keep working:", "Det her må ikke holde op med at virke:") + "\n" + d.Keep
	return projectRequest{Key: d.Key, Product: d.Product, Title: d.Title, Brief: brief, Preferences: requestPreferences{Hosting: "include"}, lang: lang, hostExisting: true}
}

func (b *browser) showExistingProject(w http.ResponseWriter, r *http.Request) {
	b.renderExistingProject(w, r, http.StatusOK, existingProject{Key: secret()}, existingProjectProblems{})
}

func (b *browser) submitExistingProject(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.hostingIntakeReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	b.sendRequest(w, r, func(w http.ResponseWriter, r *http.Request, _ string) (projectRequest, bool) {
		d, problems := parseExistingProject(r)
		if problems != (existingProjectProblems{}) {
			b.renderExistingProject(w, r, http.StatusBadRequest, d, problems)
			return projectRequest{}, false
		}
		return d.request(language(r)), true
	})
}

func (b *browser) renderExistingProject(w http.ResponseWriter, r *http.Request, status int, d existingProject, problems existingProjectProblems) {
	session, ok := b.hostingIntakeSession(r)
	if !ok {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	page := b.existingProjectFrame(r, nosurf.Token(r))
	page.Project, page.Problems = d, problems
	page.Invalid = problems != (existingProjectProblems{})
	page.ClientTasks = b.clientTasks(r.Context(), "requests")
	b.writeHostingIntake(w, r, session, status, "existing-project.html", page)
}

func (b *browser) existingProjectFrame(r *http.Request, token string) existingProjectPage {
	page := existingProjectPage{pageData: b.data(r, "hosting-intake", "", token)}
	address := func(path, lang string) string {
		return b.visible(path) + "?" + url.Values{"lang": {lang}}.Encode()
	}
	page.Path = address(existingProjectPath, page.Lang)
	page.ArchivePath = address(hostingIntakePath, page.Lang)
	page.LanguageURL = address(existingProjectPath, page.Words("da", "en"))
	page.Title = page.Words("Host what I already have", "Host det, jeg allerede har")
	page.Intro = page.Words("Do you have a website, web app or integration that runs somewhere else today? Tell us about it. If we can host it, you get an offer before anything moves.",
		"Har du en hjemmeside, webapp eller integration, der kører et andet sted i dag? Fortæl os om den. Hvis vi kan hoste den, får du et tilbud, før noget bliver flyttet.")
	return page
}
