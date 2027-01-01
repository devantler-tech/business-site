//go:build portalvisual

package identity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/repository"
)

// Reuse the link checker's fictional documents, including each error and empty
// state. Never write these fixtures into the public build or serve them over HTTP.
func TestPortalAccessibilityPages(t *testing.T) {
	dir := os.Getenv("PORTAL_ACCESSIBILITY_DIR")
	if dir == "" {
		t.Fatal("missing temporary fixture directory")
	}
	type document struct{ Name, Language, HTML string }
	var documents []document
	files, err := browserFiles.ReadDir("web")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := file.Name()
		// These two partials render inside the operator page.
		if !strings.HasSuffix(name, ".html") || name == "operator-customers.html" || name == "operator-workspaces.html" {
			continue
		}
		pages, err := renderedLinkPages(name)
		if err != nil || len(pages) == 0 {
			t.Fatalf("no link fixtures for %s: %v", name, err)
		}
		count := map[string]int{}
		for i, p := range pages {
			lang := "en"
			if strings.Contains(p.uri, "lang=da") {
				lang = "da"
			}
			count[lang]++
			documents = append(documents, document{fmt.Sprintf("%s-%02d", strings.TrimSuffix(name, ".html"), i), lang, p.markup})
		}
		if count["en"] != count["da"] {
			t.Fatalf("missing language variants for %s: %v", name, count)
		}
	}
	for _, lang := range []string{"en", "da"} {
		render := func(name, file string, view any) {
			t.Helper()
			var html strings.Builder
			if err := browserPage.ExecuteTemplate(&html, file+".html", view); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			documents = append(documents, document{name + "-" + lang, lang, html.String()})
		}
		accessibilityFrames(t, lang, render)
		accessibilityRequests(t, lang, render)
	}
	out, err := os.OpenFile(filepath.Join(dir, "portal.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(out).Encode(documents)
	if closeErr := out.Close(); err != nil || closeErr != nil {
		t.Fatal("writing portal fixture pages failed")
	}
}

type renderDocument func(name, file string, view any)

func accessibilityFrames(t *testing.T, lang string, render renderDocument) {
	b := new(browser)
	r := httptest.NewRequest("GET", "/portal/?lang="+lang, nil)
	r.SetPathValue("id", proposalRequestID)
	frame := func(kind string) pageData { return b.data(r, kind, "Example", "fixture") }
	for _, kind := range []string{
		"sign-in-required", "sign-in-interrupted", "no-workspaces",
		"operator-sign-in-required", "operator-access-denied", "operator-account-deletion-error", "operator-workspace-billing-error",
		"operator-workspace-purge-error", "operator-billing-contact-error", "operator-project-error", "operator-project-exists-error",
		"operator-action-error", "operator-invitation-error", "hosting-decision-error", "hosting-period-error", "included-task-error",
		"appointment-booking-error", "appointment-cancellation-error", "order-refused", "order-unconfirmed", "form-refused", "page-refused", "not-found",
		"project-repository-refused", "project-progress-conflict", "project-code-unavailable", "project-code-limit", "project-feedback-conflict", "project-feedback-invalid",
		"progress-answer-outdated", "progress-answer-conflict", "progress-answer-invalid", "pace-review-conflict", "proposal-ordered",
		"delivery-window-unavailable", "delivery-window-share", "processing-schedule-share", "update-terms-share",
		"broker-handoff", "sign-out-handoff", "github-handoff",
	} {
		page := frame(kind)
		if strings.HasSuffix(kind, "-handoff") {
			page.BrokerURL = "https://broker.invalid/"
		}
		render(kind, "portal", page)
	}
	repositories := b.repositoriesFrame(r, "fixture")
	render("repositories", "repositories", repositories)
	repositories.Connected = []connectedRepository{{ID: 31, Name: "example/" + strings.Repeat("long-name-", 9)}, {ID: 32}}
	for _, problem := range []repositoryProblem{
		repositoryVisitEnded, repositoryNoAccount, repositoryNeedsApproval, repositoryUnconfirmed, repositoryNoneToChoose, repositoryNoAnswer,
	} {
		repositories.Problem = problem
		render("repositories-"+string(problem), "repositories", repositories)
	}
	repositories.Problem, repositories.Disconnecting = "", 31
	render("repositories-disconnect", "repositories", repositories)
	repositories.Disconnecting = 0
	repositories.Choosing = true
	repositories.Choices = []repository.Choice{{Connection: repository.Connection{ID: 31}, FullName: "example/" + strings.Repeat("long-name-", 9), Private: true}, {Connection: repository.Connection{ID: 32}, FullName: "example/blog"}}
	for _, problem := range []repositoryProblem{"", repositoryNotChosen, repositoryElsewhere} {
		repositories.Problem = problem
		render("repository-choices"+string(problem), "repositories", repositories)
	}
	starterPage := b.repositoriesFrame(r, "fixture")
	starterPage.Connected = []connectedRepository{{ID: 31, Name: "example/shop"}}
	starterPage.CanWriteFile = true
	starterPage.Starter = repositoryStarterForm{
		Repository: "31", Title: "Example shop", Product: "website", Address: "https://shop.example.test/",
	}
	file, err := repositoryStarterFile("example/shop", starterPage.Starter.Title, starterPage.Starter.Product, starterPage.Starter.Address)
	if err != nil {
		t.Fatal(err)
	}
	starterPage.Starter.File = file
	render("repository-application-file", "repositories", starterPage)
	picker := frame("workspace-picker")
	picker.Workspaces = []customerWorkspaceChoice{{ID: "first", Name: "Example", Current: true}, {ID: "second", Name: "Example 2", Invited: true}}
	render("picker", "portal", picker)
	preferences := frame("email-preferences")
	preferences.ReviewPreferencesAvailable = true
	render("preferences", "portal", preferences)
	preferences.ReviewInvitationsOptedOut = true
	render("opted-out", "portal", preferences)
	overview := b.operatorData(r, "operator", "Example")
	overview.TriageEnabled = true
	overview.urgentTasks(triagePageData{WebsiteAlerts: []hostedWebsite{{Request: proposalRequestID, Result: "failed"}},
		ReturnedMail: []returnedEmail{{Name: "Example", Workspace: "example", Kind: "invoice"}}})
	overview.OperatorTasks[0].Title, overview.OperatorTasks[0].Customer = "example.example.example.example.example.example.example", "Example"
	render("operator-overview", "operator", overview)
	title := overview.OperatorTasks[0].Title
	overview.Agents = &agentActivity{
		Needs: []agentNeed{{Title: title, Request: proposalRequestID, Stop: workStop{Sequence: 4, Reason: "legal", Explanation: "Show this number? Private. | Ask first."}}},
		Projects: []agentProject{{Title: title, Customer: "Example", Request: proposalRequestID, Delayed: true,
			Now: title, Next: title, Recent: title, Last: "2026-03-02", Website: "https://example.invalid/"}},
	}
	overview.agentDecisions(triagePageData{})
	render("agent-overview", "operator", overview)
	contact := b.contactPage(r, contactData{}, "invalid", false)
	contact.FieldErrors = contactFieldErrors(nil)
	render("contact-errors", "contact", contact)
	signup := httptest.NewRequest("POST", "/portal/sign-up", strings.NewReader("lang="+lang))
	signup.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form, _, _ := readSignUpForm(signup)
	render("sign-up-errors", "sign-up", signUpPage{pageData: frame("sign-up"), Form: form})
	for _, problem := range []string{"early", "unavailable"} {
		render("sign-up-"+problem, "sign-up", signUpPage{pageData: frame("sign-up"), Problem: problem})
	}
	report := issueReportPage{pageData: frame("issue-report"), Problem: "invalid", IsProblem: true}
	report.HostingNoticesEnabled, report.IssueReportsEnabled = true, true
	report.Form = issueReportForm{Category: "other", Lang: lang, Invalid: issueReportFieldErrors{Reason: true, Location: true, Email: true}}
	render("report-errors", "issue-report", report)
	report.IsProblem = false
	report.Form.Invalid = issueReportFieldErrors{Email: true}
	render("hosting-errors", "issue-report", report)
	report.Form.Invalid = issueReportFieldErrors{}
	for _, problem := range []string{"conflict", "unavailable"} {
		report.Problem = problem
		render("hosting-"+problem, "issue-report", report)
	}
	now := time.Date(2027, time.January, 4, 0, 0, 0, 0, copenhagen)
	start := now.Add(10 * time.Hour)
	end := start.Add(introductionDuration)
	history := frame("appointments")
	history.AppointmentBookingEnabled = true
	render("empty-history", "portal", history)
	next := appointmentHistoryLabel(start, end, true, false, lang)
	next.Cancellation = &appointmentCancellation{Reservation: proposalRequestID, Revision: 1, Deadline: now.Format(time.RFC3339), DeadlineText: now.Format(time.DateOnly)}
	dashboard := frame("home")
	dashboard.RequestsEnabled, dashboard.AppointmentsEnabled = true, true
	dashboard.NextOffer = &homeOfferAction{ID: proposalRequestID, Title: "Example"}
	dashboard.RecentRequests = []homeRequestSummary{{ID: proposalRequestID, Title: "Example", ProjectProgress: true}}
	dashboard.NextAppointment = &next
	render("customer-dashboard", "portal", dashboard)
	dashboard.ClientTasks = clientTaskNavigation{Area: "home", ChatBinding: "fictional-workspace"}
	render("workspace-chat", "portal", dashboard)
	history.UpcomingAppointments = []appointmentHistoryItem{next}
	history.PastAppointments = []appointmentHistoryItem{appointmentHistoryLabel(start, end, true, true, lang)}
	render("history", "portal", history)
	week := booking.Interval{Start: now, End: now.AddDate(0, 0, 7)}
	calendar := frame("appointment-booking")
	calendar.AppointmentDate = now.Format(time.DateOnly)
	calendar.AppointmentFirstDate, calendar.AppointmentLastDate = calendar.AppointmentDate, week.End.Format(time.DateOnly)
	calendar.AppointmentNextDay = calendar.AppointmentLastDate
	calendar.AppointmentShowWeek = true
	calendar.AppointmentSlotDays = groupAppointmentSlots(week, nil, lang)
	render("no-slots", "portal", calendar)
	calendar.AppointmentAvailabilityUnavailable = true
	calendar.AppointmentRetryURL = "/portal/appointments/new?lang=" + lang
	render("calendar-unavailable", "portal", calendar)
	calendar.AppointmentAvailabilityUnavailable = false
	calendar.AppointmentHasSlots = true
	calendar.AppointmentSlotDays = groupAppointmentSlots(week, []booking.Interval{{Start: start, End: end}}, lang)
	render("week", "portal", calendar)
	calendar.AppointmentShowWeek = false
	render("day", "portal", calendar)
}

func accessibilityRequests(t *testing.T, lang string, render renderDocument) {
	t.Helper()
	b := new(browser)
	r := httptest.NewRequest("POST", "/portal/requests/"+proposalRequestID+"/orders?lang="+lang, nil)
	request := serviceQuoteClientPage(lang).Request
	for _, view := range []string{"edit", "edit-conflict", "edit-closed", "decline-conflict", "cancel", "cancel-refused", "delivery-window-missing", "processing-schedule-missing", "update-terms-missing", "update-terms-acknowledgement", "update-terms-mismatch", "terms-not-accepted", "project-start-required", "checkout-pace-start", "pace-change-terms", "pace-change-start", "pace-country"} {
		page := b.requestPage(r, view, request, nil, "")
		page.Cancellation = requestCancellation{Request: request, Notice: cancellationNotice(lang, 1, true), Key: request.ID}
		b.requestRefusal(r, &page)
		render(view, "requests", page)
	}
	invalid := b.requestPage(r, "new", request, nil, "invalid")
	invalid.InputErrors = requestInputErrors{Title: "missing", Brief: "missing", Product: true}
	render("request-errors", "requests", invalid)
	// Withdrawable checks the wall clock. A fixed date would silently lose the
	// withdrawal form once the fixture was more than two weeks old.
	now := time.Now().In(copenhagen)
	page := b.requestPage(r, "receipt", request, nil, "")
	offer, ok := generatedProposal(request.Product, request.Title, lang, true)
	if !ok {
		t.Fatal("missing example proposal")
	}
	offer.Version = 1
	page.CanAccept, page.CanDecline, page.AcceptanceEnabled = true, true, true
	page.SharedProposal = &offer
	render("offer", "requests", page)
	page.View = "review"
	page.Review = &proposalReview{Key: request.ID, Proposal: offer}
	page.DeclineFeedback = true
	render("proposal-review", "requests", page)
	page.View, page.Review = "receipt", nil
	page.SharedProposal = nil
	page.Acceptances = []proposalAcceptance{{ID: request.ID, Proposal: offer, Recorded: now, Current: true}}
	page.OrderAcceptance, page.OrderProposal = request.ID, &offer
	page.BillingEnabled, page.InvoiceOption, page.CardOption = true, true, true
	site := new(Foundation)
	if err := site.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	page.OrderTerms, page.OrderTermsHash = site.termsFor(lang, true)
	if page.OrderTerms == nil || page.OrderTerms.ProcessingTitle == "" {
		t.Fatal("missing example processing agreement")
	}
	render("checkout", "requests", page)
	editor := page
	editor.checkoutAddons(url.Values{"edit-addons": {"1"}}, offer)
	render("checkout-addons", "requests", editor)
	editor = page
	editor.VATChanged, editor.OrderIntakePaused = true, true
	render("checkout-paused", "requests", editor)
	page.OrderAcceptance = ""
	page.Order = &projectOrder{ID: request.ID, Collection: "card", Version: 1, OneTimeMinor: offer.OneTimeMinor, MonthlyMinor: offer.MonthlyMinor, Placed: now, MonthlyFrom: now.AddDate(0, 1, 0)}
	page.Checkouts = []orderCheckout{{Purpose: "one-time", State: "open", URL: "https://checkout.invalid/once"}, {Purpose: "monthly", State: "open", URL: "https://checkout.invalid/monthly"}}
	render("payment", "requests", page)
	for _, reason := range []string{"mismatch", "unconfirmed", "contact-us"} {
		held := page
		held.PaymentReturned, held.CardCountryHold, held.CardHold = "one-time", true, reason
		render("payment-"+reason, "requests", held)
	}
	page.Checkouts = nil
	invoice := *page.Order
	invoice.Collection = "invoice"
	bill := page
	bill.Order = &invoice
	render("invoice", "requests", bill)
	change := quotePaceChange(invoice, request.Product, now, nil, true, true)
	bill.PaceChange = &change
	render("pace-options", "requests", bill)
	if len(change.Options) == 0 {
		t.Fatal("missing Pace choices")
	}
	change = quotePaceChange(invoice, request.Product, now, []string{change.Options[0].ID}, true, true)
	change.Terms = page.OrderTerms
	render("pace-confirm", "requests", bill)
	page.BillingEndReviews = []billingEndReview{reviewBillingEnd(*page.Order, nil, now, lang)}
	render("ending-options", "requests", page)
	page.selectBillingEnd("hosting")
	render("ending", "requests", page)
	page.EndReview = nil
	page.BillingEndReviews = nil
	for _, action := range []string{"choose", "request", "hosting", "confirm"} {
		operator := b.triagePage(r, []projectRequest{request}, request.ID, triageListQuery{})
		operator.Order = &invoice
		operator.Feature = &featureState{Hosting: true}
		q := url.Values{"end": {action}}
		if action == "confirm" {
			q.Set("end", "hosting")
			q.Set("last_month", monthPeriod(firstOfNextMonth(now)))
		}
		operator.selectEnding(q)
		render("operator-end-"+action, "triage", operator)
	}
	accessibilityDeletion(b, r, request, render)
	page.Order.Withdrawn = &now
	render("withdrawn", "requests", page)
	page.Order.Withdrawn = nil
	page.Order.End = &orderEnd{LastMonth: now, EndedAt: &now}
	render("ended", "requests", page)
	page.Order.Completed = &now
	page.Progress.Handoff = &projectHandoff{Outcome: "complete", Event: 1, At: now}
	page.CodeOffered = true
	render("delivered", "requests", page)
	page.Progress.Feedback = &projectFeedback{Answer: "works", At: now}
	render("feedback", "requests", page)
}

func accessibilityDeletion(b *browser, r *http.Request, request projectRequest, render renderDocument) {
	closed := request.Submitted
	request.Closed = &closed
	first := workspaceDeletionProject{ID: request.ID, Name: request.Title, Reason: "eligible"}
	second := workspaceDeletionProject{ID: otherFixtureRequest, Name: "Example 2", Reason: "payment"}
	for name, items := range map[string][]workspaceDeletionProject{"one": {first}, "several": {first, {ID: otherFixtureRequest, Name: "Example 2", Reason: "eligible"}}, "refused": {first, second}} {
		page := b.triagePage(r, []projectRequest{request}, "", triageListQuery{ClosedOnly: true})
		token := "fixture"
		if name == "refused" {
			token = ""
		}
		page.reviewDeletion(items, token, true)
		page.NameDiffers = name == "one"
		render("delete-"+name, "triage", page)
	}
}
