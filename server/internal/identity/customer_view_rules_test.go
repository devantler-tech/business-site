package identity

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/webapp"
)

// customerViewCode is every function outside the customer view's own files that treats
// the view differently from a customer, and why. A new one needs a reason that doesn't
// change what a customer would see; otherwise it is drift, and belongs in no list.
var customerViewCode = map[string]string{
	// Whose session it is, and that the operator behind it still has their authority.
	"appointment_cancellation.go cancelAppointmentWithAuthority": "authority",
	"appointment_cancellation.go requireAppointmentWriteMember":  "authority",
	// Agent page views read the operator area and company workspace, which the view has neither of.
	"agent_view.go serveAgentPage":                        "authority",
	"browser.go Browser":                                  "authority",
	"browser.go principal":                                "authority",
	"browser.go sessionPrincipal":                         "authority",
	"company_workspace.go companyOperatorAllowed":         "authority",
	"company_workspace.go companyWorkspaceReady":          "authority",
	"company_workspace.go switchCompanyWorkspace":         "authority",
	"contact.go saveContact":                              "authority",
	"contact.go updateContact":                            "authority",
	"contact_response.go captureDurableResponse":          "authority",
	"contact_response.go durableSnapshotAllowed":          "authority",
	"contact_response.go unifiedPreviewResponseAllowed":   "authority",
	"customer_workspaces.go loadCustomerAccount":          "authority",
	"identity.go canInvite":                               "authority",
	"identity.go completeSignInProof":                     "authority",
	"identity.go membershipState":                         "authority",
	"identity.go ready":                                   "authority",
	"proposal_acceptance.go beginClientProposalWrite":     "authority",
	"proposal_response.go captureProposalDecisionSession": "authority",
	"request.go persistRequest":                           "authority",
	"runtime_role.go CheckPreviewReceiptRole":             "authority",
	"service_start_request.go beginClientServiceRequest":  "authority",
	"work_review_browser.go captureWorkResponse":          "authority",
	"proposal_write.go lockProposalClient":                "authority",
	"triage.go readTriage":                                "authority",
	"migrate.go grantRuntime":                             "authority",
	// Account settings use each view's own durable sign-in authority.
	"review_invitation_preferences.go reviewPreferenceAuthority": "authority",
	// The fictional workspace is not a customer, so the operator's own pages leave it out.
	// The offline check likewise keeps fictional history out of customer deadlines.
	"customer_approval.go readCustomerApproval":                "operator",
	"customer_approval.go approvedCustomerGate":                "operator",
	"customer_approval.go readWaitingCustomers":                "operator",
	"customer_retention.go checkRetentionPage":                 "operator",
	"customer_workspaces.go customerWorkspaces":                "operator",
	"hosting_period_record.go writeHostingForm":                "operator",
	"identity.go invite":                                       "operator",
	"included_task.go showIncludedTasks":                       "operator",
	"operator_account_deletion.go LinkCustomerAccountDeletion": "operator",
	"operator_account_deletion.go deleteCustomerAccount":       "operator",
	"operator_customer_accounts.go customerAccountAccess":      "operator",
	"operator_customer_accounts.go loadCustomerAccounts":       "operator",
	"operator_invitation.go validCustomerWorkspace":            "operator",
	"operator_sign_in_mail.go sendSignInMail":                  "operator",
	"operator_support.go supportReady":                         "operator",
	"operator_workspace_directory.go readStaleWorkspaces":      "operator",
	"review_invitation_retention.go signInsPastLastDay":        "operator",
	"triage.go showTriage":                                     "operator",
	// What would leave the portal ends in the view, and what belongs to the portal as a
	// whole is read from there. The comparison of the pages covers each of them.
	"appointment_paid.go confirmPaidAppointment": "stand-in",
	"browser.go data":                                  "stand-in",
	"browser.go routes":                                "stand-in",
	"contact.go suggestedContactEmail":                 "stand-in",
	"contact_verification.go beginContactVerification": "stand-in",
	"customer_workspaces.go openCustomerWorkspace":     "stand-in",
	"launch.go openLaunchPlace":                        "stand-in",
	"order.go placeOrder":                              "stand-in",
	"order_terms.go publishedOrderTerms":               "stand-in",
}

// TestCustomerViewDiffersOnlyWhereItSaysWhy finds a new way to tell the view apart.
func TestCustomerViewDiffersOnlyWhereItSaysWhy(t *testing.T) {
	found := map[string]bool{}
	function := regexp.MustCompile(`^func (?:\([^)]*\) )?([A-Za-z0-9_]+)`)
	apart := regexp.MustCompile(`(?i:clientPreview)|isCustomerView|[pP]review(Authority|Workspace|Subject|Session|Available|Owner|Client|Principal|ContactEmail|Operator)|checkPreviewWrite|portal_preview_web|portal_preview'`)
	for name, source := range packageSources(t) {
		if strings.HasPrefix(name, "preview") {
			continue
		}
		where := ""
		for _, line := range strings.Split(source, "\n") {
			if match := function.FindStringSubmatch(line); match != nil {
				where = name + " " + match[1]
			} else if line == "}" || strings.HasPrefix(line, "type ") {
				where = ""
			}
			code, _, _ := strings.Cut(line, "//")
			if where != "" && apart.MatchString(code) {
				found[where] = true
			}
		}
	}
	for where := range found {
		if customerViewCode[where] == "" {
			t.Errorf("%s treats the operator's customer view differently from a customer. Let the view do what a customer's portal does", where)
		}
	}
	for where := range customerViewCode {
		if !found[where] {
			t.Errorf("%s no longer treats the customer view differently: take it off the list", where)
		}
	}
}

// TestCustomerViewHasTheCustomersTemplates keeps the view out of the pages: only the
// frame in the shared header knows about it.
func TestCustomerViewHasTheCustomersTemplates(t *testing.T) {
	frames := 0
	err := fs.WalkDir(browserFiles, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		data, err := fs.ReadFile(browserFiles, path)
		if err != nil {
			return err
		}
		for rest := string(data); ; {
			_, after, some := strings.Cut(rest, "ClientPreview")
			if !some {
				return nil
			}
			if !strings.HasPrefix(after, "}}\n<div class=\"preview-mode\">") {
				t.Errorf("%s: a page asks whether it is the customer view", path)
			}
			frames, rest = frames+1, after
		}
	})
	if err != nil || frames != 1 {
		t.Fatalf("%d frames around the customer view: %v", frames, err)
	}
}

// TestOperatorCustomerViewHasWhatThePortalHas classifies everything the portal is linked
// to. A new link must be one the view shares, or have a stand-in there, or be nothing
// that a customer's page depends on.
func TestOperatorCustomerViewHasWhatThePortalHas(t *testing.T) {
	const shared, standIn, own, notShown = "shared with the portal", "a stand-in", "the view's own", "nothing a customer is shown"
	kinds := map[string]string{
		"broker": shared, "flags": shared, "site": shared, "releaseVersion": shared, "endSession": shared, "endSessionClient": shared, "operators": shared,
		"cards": standIn, "billingContacts": standIn, "vatChecks": standIn, "mail": standIn, "orderTerms": standIn, "customers": standIn, "introBooking": standIn, "code": standIn,
		// The view reads the portal's own decision, so it withholds what the portal withholds.
		"invoiceBillingWithheld": standIn, "hostedAddresses": standIn, "pool": own, "vatRate": own, "portal": own, "previewAuthority": own, "previewStoreCheck": own, "previewStoreVerified": own,
		"clientPreview": notShown, "previewSessions": notShown, "customerDeletion": notShown, "customerDeletionJournal": notShown, "agents": notShown, "workers": notShown,
		"companyTransactions": notShown, "applicationFiles": notShown, "applicationReading": notShown, "practiceEntryRetired": notShown, "companyStripe": notShown, "companyStripeRequired": notShown, "operatorMail": notShown, "signInMailChecked": notShown,
		// Only the production worker may reconcile against the real calendar.
		"introCalendar": notShown,
	}
	b := newBrowserFixture(t)
	demo, _ := unifiedPreviewFixture(t, b.pool)
	release, err := webapp.ParseReleaseVersion("3.52.0")
	if err != nil {
		t.Fatal(err)
	}
	b.svc.LinkReleaseVersion(release)
	workers := newWorkerPolicyFixture(t, "customer-view-worker", workerCurrentAction)
	for _, err := range []error{b.svc.LinkOperators([]string{sharedOperator}), b.svc.LinkPublicSite(fixtureSite),
		b.svc.LinkUpstreamLogout("https://accounts.example.invalid/end", "fixture"), b.svc.LinkWorkers(workers.policy(t)),
		b.svc.LinkClientPreview(demo, func(context.Context) error { return nil })} {
		if err != nil {
			t.Fatal(err)
		}
	}
	portal, view := reflect.ValueOf(b.svc).Elem(), reflect.ValueOf(b.svc.clientPreview).Elem()
	for i := range portal.NumField() {
		name := portal.Type().Field(i).Name
		kind := kinds[name]
		delete(kinds, name)
		switch kind {
		case "":
			t.Errorf("%s: say whether the customer view shares it, stands in for it, or shows nothing of it", name)
		case shared:
			if portal.Field(i).IsZero() || fmt.Sprint(portal.Field(i)) != fmt.Sprint(view.Field(i)) {
				t.Errorf("%s is not shared with the customer view", name)
			}
		case standIn, notShown:
			if !view.Field(i).IsZero() {
				t.Errorf("%s: the customer view holds the portal's own", name)
			}
		}
	}
	for name := range kinds {
		t.Errorf("%s is classified but gone", name)
	}
	// The stand-ins are there when the portal has the link, whenever it was linked.
	svc := b.svc.clientPreview
	if svc.sender() != nil || svc.cardBilling() != nil || svc.billingContactReader() != nil || svc.vatChecker() != nil || svc.projectCode() != nil || svc.previewContactEmail() != "" {
		t.Error("the customer view offers what the portal doesn't have")
	}
	if svc.invoiceBillingIsWithheld() {
		t.Error("the customer view withholds invoice ordering the portal offers")
	}
	b.svc.WithholdInvoiceBilling()
	if !svc.invoiceBillingIsWithheld() || svc.invoiceBillingWithheld.Load() {
		t.Error("the customer view does not follow the portal's withheld invoice ordering")
	}
	if err := b.svc.EnableHostedAddresses("192.0.2.7"); err != nil || len(svc.domainAddresses()) != 1 || svc.hostedAddresses.Load() != nil {
		t.Errorf("the customer view does not follow the portal's addresses: %v", err)
	}
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "SE"})
	reader := svc.billingContactReader()
	if reader == nil {
		t.Fatal("the customer view has no isolated billing contact")
	}
	confirmed, err := danish(t.Context(), reader, previewBillingContactID)
	if err != nil || !confirmed {
		t.Fatal("the customer view did not use its own fictional confirmation")
	}
	if terms, _ := svc.termsFor("da", false); terms != nil {
		t.Error("the customer view has terms that the portal doesn't have")
	}
	confirmationFixture(t, b)
	b.svc.cards.Store(&CardBilling{})
	b.svc.customers = &managementDirectory{}
	if err := b.svc.LinkProjectCode(&fakeProjectCode{}); err != nil {
		t.Fatal(err)
	}
	if svc.sender() == nil || svc.cardBilling() == nil || svc.projectCode() != (outsideProjectCode{}) || svc.previewContactEmail() == "" {
		t.Error("the customer view lacks what the portal has")
	}
	if terms, _ := svc.termsFor("da", false); terms == nil || terms.Primary != fixtureTermsDA || terms.Danish != "" {
		t.Error("the customer view has other terms than the portal")
	}
}

// TestOperatorCustomerViewServesNothingElse: the view's routes are the customer's, even
// for a request that got past the portal's own check, and it opens no real workspace.
func TestOperatorCustomerViewServesNothingElse(t *testing.T) {
	b := newBrowserFixture(t)
	demo, _ := unifiedPreviewFixture(t, b.pool)
	confirmationFixture(t, b)
	creditFixtureFlags(t, b)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkClientPreview(demo, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	portal, err := (&browser{foundation: b.svc}).routes()
	if err != nil {
		t.Fatal(err)
	}
	view, err := (&browser{foundation: b.svc.clientPreview}).routes()
	if err != nil {
		t.Fatal(err)
	}
	served := 0
	for pattern, audience := range portal.audiences {
		method, path, _ := strings.Cut(pattern, " ")
		request := httptest.NewRequest(method, strings.NewReplacer("{$}", "", "{id}", proposalRequestID, "{picture}", websiteLogoPicture).Replace(path), nil)
		customerRoute := audience == customerAudience || audience == companyCustomerAudience
		if _, found := view.Handler(request); (found == pattern) != customerRoute {
			t.Errorf("%s: the customer view serves it=%t", pattern, found == pattern)
		}
		served++
	}
	if served < 40 {
		t.Fatalf("only %d routes were looked at", served)
	}
	b.atRoot()
	if status, _, _ := b.request(http.MethodPost, "/contact?lang=en", nil, "https://other.example.invalid"); status != http.StatusForbidden {
		t.Fatalf("an unrelated origin reached the browser session: %d", status)
	}
	b.invite(customerSubject, "fixture-customer", "client")
	b.as(sharedOperator)
	callback := b.startAt("/sign-in?lang=en")
	if status, _, _ := b.request(http.MethodGet, callback, nil, ""); status != http.StatusSeeOther {
		t.Fatalf("sign-in failed: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, rootPath(outsidePath), nil, ""); status != http.StatusNotFound {
		t.Errorf("a page of the view answers outside it: %d", status)
	}
	form := url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, "/preview", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the customer view did not open: %d", status)
	}
	form.Set("csrf_token", b.csrf("/"))
	for _, workspace := range []string{"fixture-customer", operatorWorkspace, ""} {
		form.Set("workspace", workspace)
		if status, _, _ := b.request(http.MethodPost, "/workspaces/open", form, b.site.URL); status != http.StatusForbidden {
			t.Errorf("the customer view opened %q: %d", workspace, status)
		}
	}
	for pattern, audience := range portal.audiences {
		method, path, _ := strings.Cut(pattern, " ")
		path = rootPath(strings.NewReplacer("{$}", "", "{id}", proposalRequestID, "{picture}", websiteLogoPicture).Replace(path))
		want := http.StatusForbidden
		switch audience {
		case entryAudience:
			want = http.StatusSeeOther
		case operatorAudience:
		default:
			continue
		}
		status, _, header := b.request(method, path, url.Values{"csrf_token": form["csrf_token"], "lang": {"en"}}, b.site.URL)
		if status != want || want == http.StatusSeeOther && header.Get("Location") != "/?lang=en" {
			t.Errorf("%s answers %d %s in the customer view", pattern, status, header.Get("Location"))
		}
	}
	// The membership behind the view ends with it.
	if _, err := demo.Exec(t.Context(), `UPDATE portal_memberships SET revoked=true WHERE client_id=$1`, previewWorkspace); err != nil {
		t.Fatal(err)
	}
	form.Set("workspace", previewWorkspace)
	if status, _, _ := b.request(http.MethodPost, "/workspaces/open", form, b.site.URL); status == http.StatusSeeOther {
		t.Error("a revoked fictional membership still opened the workspace")
	}
}
