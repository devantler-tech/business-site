package identity

import (
	"bytes"
	"errors"
	"html/template"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

var workRenderViews = []string{"absent", "current", "paused", "expired", "selected", "eligible", "ineligible", "history", "closed"}

// workRenderFixture is fictional presentation input, never authorization.
func workRenderFixture(view string) (workReviewData, bool) {
	at := time.Date(2026, 10, 1, 12, 0, 0, 123456000, time.UTC)
	d := workReviewData{Request: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", State: workAbsent, CanReview: view != "closed"}
	if view == "current" || view == "paused" || view == "expired" || view == "selected" || view == "closed" {
		d.State = workReviewState(view)
		if view == "closed" {
			d.State = workPaused
		}
		d.Pointer = workPointer{ID: "BBBBBBBBBBBBBBBBBBBBBBBBBB", Generation: 3}
		d.Current = workApprovalReceipt{ID: d.Pointer.ID, Decided: at, Expires: at.Add(168 * time.Hour)}
	}
	selected := view == "eligible" || view == "ineligible" || view == "selected"
	if view == "eligible" {
		proposal := projectProposal{Scope: "<script>inert</script>", Deliverables: "Fictional deliverables", OneTimeMinor: 375000, MonthlyMinor: 12500, OneTimeTerms: "Fictional iteration terms", MonthlyTerms: "Fictional monthly terms", Version: 1}
		order := workOrder{ID: "FFFFFFFFFFFFFFFFFFFFFFFFFF", Collection: "invoice", OneTimeMinor: 375000, MonthlyMinor: 12500}
		funding := workFunding{Period: "acceptance", Reference: "fixture-payment-01", GrossMinor: 375000, NetMinor: 300000, VATMinor: 75000, Settled: at}
		d.Candidate = &workCandidate{Evidence: workEvidence{Acceptance: "CCCCCCCCCCCCCCCCCCCCCCCCCC", Proposal: proposal, Order: order, Funding: funding}, Input: workApprovalInput{Key: "DDDDDDDDDDDDDDDDDDDDDDDDDD", Acceptance: "CCCCCCCCCCCCCCCCCCCCCCCCCC", Order: order.ID, EvidenceHash: strings.Repeat("a", 64)}}
	}
	if view == "history" {
		alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
		for i := range workHistorySize {
			d.History = append(d.History, workHistoryItem{ID: strings.Repeat("A", 25) + string(alphabet[i]), Period: "acceptance", Version: 1, Decided: at, Expires: at.Add(168 * time.Hour), Terminal: "superseded", Ended: &at})
		}
		d.History[0].Terminal = "revoked"
		d.Next = triageCursor{ID: d.History[19].ID, Submitted: at}
	}
	return d, selected
}

// renderedWorkLinkPagesFor exercises both languages of each explicit work state
// through the actual template set for method-aware route and asset validation.
func renderedWorkLinkPagesFor(templates *template.Template, b *browser) ([]linkPage, error) {
	var pages []linkPage
	for _, lang := range []string{"en", "da"} {
		for _, view := range workRenderViews {
			d, review := workRenderFixture(view)
			r := httptest.NewRequest("GET", "https://portal.example.invalid/portal/operator/requests/"+d.Request+"/work-review?lang="+lang, nil)
			if review {
				q := r.URL.Query()
				q.Set("review", "funding")
				r.URL.RawQuery = q.Encode()
			}
			page := b.workPage(r, d, review)
			page.CSRF, page.RevocationKey = "fictional-form-nonce", "EEEEEEEEEEEEEEEEEEEEEEEEEE"
			var body bytes.Buffer
			if err := templates.ExecuteTemplate(&body, "work-review.html", page); err != nil {
				return nil, err
			}
			pages = append(pages, linkPage{uri: r.URL.RequestURI(), markup: body.String()})
		}
	}
	return pages, nil
}

// checkWorkDocument uses explicit state/form expectations, separate from the
// renderer. It does not regenerate or replace the 98 historical body oracles.
func checkWorkDocument(markup, lang, view string) error {
	if err := checkMaintenanceDocument(markup, lang, false, false); err != nil {
		return err
	}
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return err
	}
	state := view
	if view == "eligible" || view == "ineligible" || view == "history" {
		state = "absent"
	}
	if view == "closed" {
		state = "paused"
	}
	counts := map[string]int{}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "p" && linkAttribute(n, "data-work-state") == state && maintenanceRendered(n) {
			counts["state"]++
		}
		if n.Data == "section" {
			counts[linkAttribute(n, "aria-labelledby")]++
		}
		if n.Data == "h2" && maintenanceRendered(n) {
			counts["heading-"+linkAttribute(n, "id")]++
		}
		if n.Data == "form" {
			suffix := "work-revocations"
			fields := map[string]string{"csrf_token": "fictional-form-nonce", "lang": lang, "work_key": "EEEEEEEEEEEEEEEEEEEEEEEEEE", "work_expected": "3", "approval": "BBBBBBBBBBBBBBBBBBBBBBBBBB"}
			if view == "eligible" {
				suffix = "work-approvals"
				fields = map[string]string{"csrf_token": "fictional-form-nonce", "lang": lang, "work_key": "DDDDDDDDDDDDDDDDDDDDDDDDDD", "work_expected": "0", "acceptance": "CCCCCCCCCCCCCCCCCCCCCCCCCC", "order": "FFFFFFFFFFFFFFFFFFFFFFFFFF", "evidence_hash": strings.Repeat("a", 64)}
			}
			if !maintenanceRendered(n) || linkAttribute(n, "method") != "post" || linkAttribute(n, "action") != "/portal/operator/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ/"+suffix {
				return errors.New("work form is inactive or has a different action")
			}
			seen, buttons := map[string]int{}, 0
			for child := range n.Descendants() {
				if child.Type != html.ElementNode {
					continue
				}
				if child.Data == "input" {
					field := linkAttribute(child, "name")
					value, known := fields[field]
					if !known || linkAttribute(child, "type") != "hidden" || linkAttribute(child, "value") != value {
						return errors.New("work form has an unexpected comparison")
					}
					seen[field]++
				}
				if child.Data == "button" && linkAttribute(child, "type") == "submit" && maintenanceRendered(child) && linkAttribute(child, "formaction") == "" {
					buttons++
				}
			}
			for field := range fields {
				if seen[field] != 1 {
					return errors.New("work comparison is missing or duplicated")
				}
			}
			if buttons != 1 {
				return errors.New("explicit work submit action missing")
			}
			counts["form"]++
		}
	}
	for _, field := range []string{"state", "work-current", "work-review", "work-history"} {
		if counts[field] != 1 || (field != "state" && counts["heading-"+field] != 1) {
			return errors.New("complete work state/section missing")
		}
	}
	forms := 1
	if view == "absent" || view == "ineligible" || view == "history" {
		forms = 0
	}
	if counts["form"] != forms || strings.Contains(markup, "<script>inert</script>") {
		return errors.New("wrong state actions or escaped evidence")
	}
	if view == "eligible" {
		for _, want := range []string{`data-work-price="one-time">` + dkk(lang, 3750), `data-work-price="monthly">125 DKK`, "Fictional deliverables", "Fictional iteration terms", "Fictional monthly terms", `data-work-funding="acceptance"`, ": " + dkk(lang, 3750) + "</dd>", "<code>FFFFFFFFFFFFFFFFFFFFFFFFFF</code>", "<code>fixture-payment-01</code>", "2026-10-01 12:00:00 UTC", "&lt;script&gt;inert&lt;/script&gt;"} {
			if !strings.Contains(markup, want) {
				return errors.New("exact agreement or funding fact missing")
			}
		}
	}
	return nil
}

// TestWorkReviewRenderedInventory preserves all eighteen explicit documents and
// catches missing evidence, wrong states and forged native-form compositions.
func TestWorkReviewRenderedInventory(t *testing.T) {
	pages, err := renderedLinkPages("work-review.html")
	if err != nil || len(pages) != 18 {
		t.Fatal("complete 18-document work inventory required", err)
	}
	for i, page := range pages {
		lang := "en"
		if i >= 9 {
			lang = "da"
		}
		view := workRenderViews[i%9]
		if err := checkWorkDocument(page.markup, lang, view); err != nil {
			t.Fatalf("%s/%s: %v", lang, view, err)
		}
		for _, bad := range []string{strings.Replace(page.markup, `data-work-state=`, `hidden data-work-state=`, 1), strings.Replace(page.markup, `id="work-review"`, `id="lost-review"`, 1), strings.Replace(page.markup, `name="work_expected"`, `name="lost-comparison"`, 1)} {
			if bad != page.markup && checkWorkDocument(bad, lang, view) == nil {
				t.Fatalf("%s/%s accepted damaged state/section/form", lang, view)
			}
		}
	}
}

func TestWorkReviewSeparatesDecisions(t *testing.T) {
	b := new(browser)
	for _, lang := range []string{"en", "da"} {
		for _, trial := range []struct{ view, first string }{
			{"absent", "work-current"}, {"current", "work-current"}, {"closed", "work-current"},
			{"eligible", "work-review"}, {"ineligible", "work-review"}, {"selected", "work-review"}, {"history", "work-history"},
		} {
			d, review := workRenderFixture(trial.view)
			path := "/portal/operator/requests/" + d.Request + "/work-review?lang=" + lang
			if review {
				path += "&review=funding"
			}
			if trial.view == "history" {
				path += "&cursor=" + encodeTriageCursor(projectRequest{ID: d.Next.ID, Submitted: d.Next.Submitted})
			}
			if trial.view == "selected" {
				// One order can have both a previous selection and a fresh candidate.
				fresh, _ := workRenderFixture("eligible")
				d.Candidate = fresh.Candidate
				d.Candidate.Input.Expected = d.Pointer.Generation
			}
			page := b.workPage(httptest.NewRequest("GET", path, nil), d, review)
			page.TriageEnabled, page.OperatorMenu, page.CSRF = true, true, "fictional-form-nonce"
			var body bytes.Buffer
			if err := b.templates().ExecuteTemplate(&body, "work-review.html", page); err != nil {
				t.Fatal(err)
			}
			markup := body.String()
			checkWorkspaceMenu(t, markup, lang, true)
			_, top, found := strings.Cut(markup, `class="project-next"`)
			top, panels, tabs := strings.Cut(top, `class="project-tabs"`)
			if !found || !tabs || strings.Count(top, `class="button"`) != 1 || !strings.Contains(top, "data-work-state=") ||
				strings.Count(panels, `data-first="yes"`) != 1 || !strings.Contains(panels, `aria-labelledby="`+trial.first+`" data-first="yes"`) {
				t.Fatalf("%s/%s must show the state, one next step and the requested section", lang, trial.view)
			}
			next := page.Base + "?lang=" + lang
			if d.Candidate != nil {
				next = "#work-review"
			} else if trial.view == "absent" || trial.view == "history" {
				next = page.Path + "?review=funding&amp;lang=" + lang
			}
			if !strings.Contains(top, `href="`+next+`"`) {
				t.Fatalf("%s/%s next step should lead to %s", lang, trial.view, next)
			}
			for _, id := range []string{"work-current", "work-review", "work-history"} {
				_, content, found := strings.Cut(panels, `class="project-pane" aria-labelledby="`+id+`"`)
				content, _, closed := strings.Cut(content, "</section>")
				if !found || !closed || !strings.Contains(panels, `href="#`+id+`"`) ||
					!strings.Contains(content, `id="`+id+`" tabindex="-1"`) || strings.Count(content, "<form") > 1 ||
					strings.Contains(content, `/work-revocations"`) != (id == "work-current" && d.Current.ID != "") ||
					strings.Contains(content, `/work-approvals"`) != (id == "work-review" && d.Candidate != nil) {
					t.Fatalf("%s/%s has a missing destination or the wrong decision form in %s", lang, trial.view, id)
				}
			}
		}
	}
}
