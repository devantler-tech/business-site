package identity

// cspell:words tabindex

import (
	"errors"
	"html/template"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/webapp"
	"golang.org/x/net/html"
)

// TestPrivateFrameChangeReachesEveryPage catches a page that retains an
// independent document/header/footer when the common frame changes. It renders
// the real page inventory with changed partials, not a mocked page or source grep.
func TestPrivateFrameChangeReachesEveryPage(t *testing.T) {
	for _, name := range []string{"portal.html", "contact.html", "requests.html", "triage.html", "work-review.html", "included-tasks.html", "project-news.html", "project-hours.html", "website-materials.html"} {
		t.Run(name, func(t *testing.T) {
			pages, err := template.New("portal").Funcs(templateFuncs(internalRoot, "", webapp.ReleaseVersion{})).ParseFS(browserFiles, "web/*.html")
			if err != nil {
				t.Fatal(err)
			}
			_, err = pages.Parse(`{{define "portal-head"}}<html lang="{{.Lang}}"><head data-frame-probe="head"><title>Fictional frame</title></head><body>{{end}}
{{define "portal-header"}}<header data-frame-probe="header">Fictional frame</header>{{end}}
{{define "portal-footer"}}<footer data-frame-probe="footer">Fictional frame</footer></body></html>{{end}}`)
			if err != nil {
				t.Fatal(err)
			}
			rendered, err := renderedLinkPagesUsing(name, pages)
			if err != nil || len(rendered) == 0 {
				t.Fatalf("cannot render real page inventory: %v", err)
			}
			for i, page := range rendered {
				for _, part := range []string{"head", "header", "footer"} {
					if strings.Count(page.markup, `data-frame-probe="`+part+`"`) != 1 {
						t.Fatalf("view %d does not use the common %s", i, part)
					}
				}
			}
		})
	}
}

// TestPrivateFramePreservesDocumentControls characterizes the real EN/DA
// documents: private metadata, skip target, native forms and public-only assets
// must survive moving their frame into shared templates.
func TestPrivateFramePreservesDocumentControls(t *testing.T) {
	for _, name := range []string{"portal.html", "contact.html", "requests.html", "triage.html", "work-review.html", "included-tasks.html", "project-news.html", "project-hours.html", "website-materials.html"} {
		t.Run(name, func(t *testing.T) {
			checkPrivateFrameDocuments(t, name, func(i int, page linkPage, doc *html.Node) {
				counts := map[string]int{}
				inbox := name == "triage.html" && strings.HasPrefix(page.uri, "/portal/operator/requests?lang=")
				for n := range doc.Descendants() {
					if n.Type != html.ElementNode {
						continue
					}
					counts[n.Data]++
					if n.Data == "html" && linkAttribute(n, "lang") != "en" && linkAttribute(n, "lang") != "da" {
						t.Fatal("document language lost")
					}
					if n.Data == "meta" && linkAttribute(n, "name") == "robots" && linkAttribute(n, "content") == "noindex,nofollow" {
						counts["private-robots"]++
					}
					if n.Data == "select" && linkAttribute(n, "id") == "theme" {
						counts["theme-control"]++
					}
					if n.Data == "link" && linkAttribute(n, "rel") == "stylesheet" && linkAttribute(n, "href") == "/portal/assets/portal.css" {
						counts["public-style"]++
					}
					if n.Data == "script" && linkAttribute(n, "src") == "/portal/assets/portal.js" {
						counts["public-script"]++
					}
					if n.Data == "form" {
						method := linkAttribute(n, "method")
						if inbox && method == "get" && linkAttribute(n, "role") == "search" &&
							linkAttribute(n, "class") == "operator-request-search" &&
							linkAttribute(n, "action") == "/portal/operator/requests" {
							counts["request-search"]++
							continue
						}
						if method != "post" {
							t.Fatal("native private form lost its POST method")
						}
						csrf := 0
						for child := range n.Descendants() {
							if child.Type == html.ElementNode && child.Data == "input" && linkAttribute(child, "name") == "csrf_token" && linkAttribute(child, "type") == "hidden" {
								csrf++
							}
						}
						if csrf != 1 {
							t.Fatal("native private form lost its unique CSRF field")
						}
					}
				}
				if inbox && counts["request-search"] != 1 {
					t.Fatalf("view %d: inbox search form count=%d, want one", i, counts["request-search"])
				}
				for _, control := range []string{"html", "head", "body", "title", "header", "footer", "main", "private-robots", "theme-control", "public-style", "public-script", "script"} {
					if counts[control] != 1 {
						t.Fatalf("view %d: %s count=%d, want one", i, control, counts[control])
					}
				}
				if strings.Contains(page.markup, "<script>inert</script>") {
					t.Fatal("private proposal content escaped its text context")
				}
			})
		})
	}
}

func TestPrivateFrameSkipTargetsPageContent(t *testing.T) {
	for _, name := range []string{"portal.html", "contact.html", "requests.html", "triage.html", "work-review.html", "included-tasks.html", "project-news.html", "project-hours.html", "website-materials.html", "operator.html", "issue-report.html", "sign-up.html"} {
		t.Run(name, func(t *testing.T) {
			checkPrivateFrameDocuments(t, name, func(i int, _ linkPage, doc *html.Node) {
				if err := checkPortalSkipFocus(doc); err != nil {
					t.Fatalf("view %d: %v", i, err)
				}
			})
		})
	}
}

func checkPrivateFrameDocuments(t *testing.T, name string, check func(int, linkPage, *html.Node)) {
	t.Helper()
	pages, err := renderedLinkPages(name)
	if err != nil || len(pages) == 0 {
		t.Fatalf("cannot render real page inventory: %v", err)
	}
	for i, page := range pages {
		doc, err := html.Parse(strings.NewReader(page.markup))
		if err != nil {
			t.Fatalf("view %d: %v", i, err)
		}
		check(i, page, doc)
	}
}

func checkPortalSkipFocus(doc *html.Node) error {
	var link, target *html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "a" && linkAttribute(n, "class") == "skip" {
			if link != nil {
				return errors.New("portal has multiple skip links")
			}
			link = n
		}
		if linkAttribute(n, "id") == "main" {
			if target != nil {
				return errors.New("portal has multiple skip targets")
			}
			target = n
		}
		if linkAttribute(n, "class") == "operator-navigation" && target != nil {
			return errors.New("skip target precedes the operator navigation")
		}
	}
	if link == nil || link.Parent.Data != "body" || linkAttribute(link, "href") != "#main" ||
		linkAttribute(link, "tabindex") != "0" || !maintenanceRendered(link) {
		return errors.New("portal needs a skip link that accepts keyboard focus")
	}
	for prior := link.PrevSibling; prior != nil; prior = prior.PrevSibling {
		if prior.Type == html.ElementNode {
			return errors.New("skip link is not the first body control")
		}
	}
	if target == nil || linkAttribute(target, "tabindex") != "-1" || !maintenanceRendered(target) {
		return errors.New("portal content must accept focus")
	}
	if target.Data == "main" && linkAttribute(target, "class") != "operator-page" {
		return nil
	}
	if target.Data != "div" || linkAttribute(target, "class") != "operator-content" ||
		target.Parent.Data != "main" || linkAttribute(target.Parent, "class") != "operator-page" {
		return errors.New("skip target is not the portal page content")
	}
	return nil
}
