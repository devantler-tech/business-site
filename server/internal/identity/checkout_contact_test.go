package identity

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func TestCheckoutContactReturnsToTheSameOrderReview(t *testing.T) {
	for _, trial := range []struct {
		prefix, lang, edit, back, save string
	}{
		{"/portal", "en", "Edit contact details", "Back to request", "Save and return to request"},
		{"", "da", "Ret kontaktoplysninger", "Tilbage til forespørgslen", "Gem og gå tilbage til forespørgslen"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := billingFixture(t)
			if trial.prefix == "" {
				b.atRoot()
			}
			orderPath := trial.prefix + "/requests/" + proposalRequestID
			query := url.Values{"lang": {trial.lang}, "addon": {"language", "statistics"}, "units-language": {"2"}}
			status, body, _ := b.request("GET", orderPath+"?"+query.Encode(), nil, "")
			if status != http.StatusOK {
				t.Fatal("order review unavailable", status)
			}
			contactPath := checkoutContactLink(t, body, trial.edit)
			correction := map[string]string{"en": "edit your contact details", "da": "ret dine kontaktoplysninger"}[trial.lang]
			if checkoutContactLink(t, body, correction) != contactPath {
				t.Fatal("the correction link loses the checkout selection")
			}
			location, err := url.Parse(contactPath)
			if err != nil || location.IsAbs() || location.Host != "" || location.Path != trial.prefix+"/contact" ||
				location.Query().Get("checkout") != proposalRequestID || location.Query().Get("units-language") != "2" {
				t.Fatalf("checkout contact link lost its context: %q, %v", contactPath, err)
			}
			status, body, _ = b.request("GET", contactPath, nil, "")
			back := checkoutContactLink(t, body, trial.back)
			if status != http.StatusOK || !strings.Contains(body, trial.save) ||
				!strings.Contains(body, `action="`+html.EscapeString(contactPath)+`"`) {
				t.Fatal("contact edit cannot return to checkout", status)
			}
			other := "Dansk"
			if trial.lang == "da" {
				other = "English"
			}
			alternate, err := url.Parse(checkoutContactLink(t, body, other))
			if err != nil || alternate.Query().Get("checkout") != proposalRequestID ||
				alternate.Query().Get("lang") == trial.lang || alternate.Query().Get("units-language") != "2" {
				t.Fatal("language change discarded checkout context")
			}
			token := b.csrf(contactPath)
			form := contactForm(token, "1", "Fictional updated contact", "invalid address", "")
			status, body, _ = b.request("POST", contactPath, form, b.site.URL)
			if status != http.StatusBadRequest || checkoutContactLink(t, body, trial.back) != back {
				t.Fatal("invalid contact details lost the return path", status)
			}
			form.Set("email", "contact@example.invalid")
			form.Set("revision", "0")
			status, body, _ = b.request("POST", contactPath, form, b.site.URL)
			reload := "Reload contact details"
			if trial.lang == "da" {
				reload = "Genindlæs kontaktoplysninger"
			}
			if status != http.StatusConflict || checkoutContactLink(t, body, reload) != contactPath {
				t.Fatal("revision conflict lost the reload path", status)
			}
			form.Set("revision", "1")
			status, _, headers := b.request("POST", contactPath, form, b.site.URL)
			if status != http.StatusSeeOther || headers.Get("Location") != back {
				t.Fatalf("contact save = %d, destination = %q", status, headers.Get("Location"))
			}
			status, body, _ = b.request("GET", back, nil, "")
			if status != http.StatusOK || !strings.Contains(body, `name="addon" value="language:2:1500"`) ||
				!strings.Contains(body, `name="addon" value="statistics:1:75"`) {
				t.Fatal("return lost the reviewed add-ons", status)
			}
			status, body, _ = b.request("GET", trial.prefix+"/contact?lang="+trial.lang, nil, "")
			if status != http.StatusOK || !strings.Contains(body, `value="contact@example.invalid"`) {
				t.Fatal("returning to checkout lost the saved contact", status)
			}
			var orders int
			if err := b.pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_orders").Scan(&orders); err != nil || orders != 0 {
				t.Fatal("saving contact details created an order", orders, err)
			}
		})
	}
}

func TestCheckoutContactRefusesOtherWorkspaceAndInvalidDestinations(t *testing.T) {
	b := billingFixture(t)
	independentContactClient(t, b, "client-b")
	for _, query := range []url.Values{
		{"checkout": {proposalRequestID}},
		{"checkout": {"https://example.invalid/"}},
		{"checkout": {proposalRequestID, proposalRequestID}},
	} {
		path := "/portal/contact?" + query.Encode()
		status, body, _ := b.request("GET", path, nil, "")
		if status != http.StatusOK || strings.Contains(body, "Back to request") ||
			strings.Contains(body, "/portal/requests/"+proposalRequestID) || strings.Contains(body, "https://example.invalid/") {
			t.Fatal("foreign or invalid destination reached the contact form", status)
		}
		// A form naming another workspace's checkout was opened in that
		// workspace, so it reloads this workspace's details instead of saving.
		form := contactForm(b.csrf(path), "0", "Other fictional contact", "other@example.invalid", "")
		status, body, _ = b.request("POST", path, form, b.site.URL)
		if status != http.StatusConflict || strings.Contains(body, "other@example.invalid") ||
			checkoutContactLink(t, body, "Reload contact details") != "/portal/contact?lang=en" {
			t.Fatal("foreign checkout context saved or kept the form", status)
		}
		// An invalid field must not turn the refusal into draft recovery, which
		// would keep the other workspace's details on an ordinary form here.
		form = contactForm(b.csrf(path), "0", " ", "other@example.invalid", "Other Fictional ApS")
		status, body, _ = b.request("POST", path, form, b.site.URL)
		if status != http.StatusConflict || strings.Contains(body, "other@example.invalid") ||
			strings.Contains(body, "Other Fictional ApS") ||
			checkoutContactLink(t, body, "Reload contact details") != "/portal/contact?lang=en" {
			t.Fatal("an invalid foreign checkout form recovered its draft", status)
		}
	}
	status, body, _ := b.request("GET", "/portal/contact?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "other@example.invalid") {
		t.Fatal("foreign checkout context changed this workspace's contact", status)
	}
	form := contactForm(b.csrf("/portal/contact?lang=en"), "0", "Other fictional contact", "other@example.invalid", "")
	status, _, headers := b.request("POST", "/portal/contact", form, b.site.URL)
	if status != http.StatusSeeOther || headers.Get("Location") != "/portal/contact?lang=en&saved=1" {
		t.Fatalf("the ordinary form no longer saves the same details: %d %q", status, headers.Get("Location"))
	}
}

func TestCheckoutContactKeepsItsRequestOnceTheOrderReviewEnds(t *testing.T) {
	for _, trial := range []struct {
		name string
		end  func(*testing.T, *browserFixture)
	}{
		// Another participant places the order while this edit is open.
		{"ordered", placeInvoiceOrder},
		// The customer cancels the request, for example in another tab.
		{"cancelled", cancelCheckoutFixtureRequest},
	} {
		t.Run(trial.name, func(t *testing.T) {
			b := billingFixture(t)
			query := url.Values{"lang": {"en"}, "addon": {"language"}, "units-language": {"2"}, "checkout": {proposalRequestID}}
			path := "/portal/contact?" + query.Encode()
			action := `action="` + html.EscapeString(path) + `"`
			status, body, _ := b.request("GET", path, nil, "")
			if status != http.StatusOK || !strings.Contains(body, action) {
				t.Fatal("checkout contact unavailable before the order review ended", status)
			}
			back := checkoutContactLink(t, body, "Back to request")
			trial.end(t, b)
			// The request page decides what an ended review shows, so the form
			// keeps its request, and with it the workspace that issued it.
			status, body, _ = b.request("GET", path, nil, "")
			revision := regexp.MustCompile(`name="revision" value="([0-9]+)"`).FindStringSubmatch(body)
			if status != http.StatusOK || !strings.Contains(body, action) || len(revision) != 2 ||
				checkoutContactLink(t, body, "Back to request") != back {
				t.Fatal("contact edit lost its request when the order review ended", status)
			}
			// Recovering an invalid draft keeps that binding, so the recovered
			// form is still refused if it is later saved in another workspace.
			form := contactForm(b.csrf(path), revision[1], "Fictional updated contact", "invalid address", "")
			status, body, _ = b.request("POST", path, form, b.site.URL)
			if status != http.StatusBadRequest || !strings.Contains(body, action) ||
				checkoutContactLink(t, body, "Back to request") != back {
				t.Fatal("recovering an invalid draft dropped the checkout binding", status)
			}
			form.Set("email", "contact@example.invalid")
			status, _, headers := b.request("POST", path, form, b.site.URL)
			if status != http.StatusSeeOther || headers.Get("Location") != back {
				t.Fatalf("contact save after the order review ended = %d, destination = %q", status, headers.Get("Location"))
			}
			status, body, _ = b.request("GET", back, nil, "")
			if status != http.StatusOK || strings.Contains(body, `id="order-summary"`) {
				t.Fatal("the request no longer opens, or still shows the ended order review", status)
			}
		})
	}
}

// cancelCheckoutFixtureRequest records the customer's cancellation of the
// fixture's request, as the cancellation form does.
func cancelCheckoutFixtureRequest(t *testing.T, b *browserFixture) {
	t.Helper()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures
 (request_id,client_id,client_issuer,client_subject,agreed_notice) VALUES($1,'private-client-key',$2,'consent-client','Cancelled in fixture')`,
		proposalRequestID, b.svc.broker.issuer); err != nil {
		t.Fatal("seed fictional cancellation", err)
	}
}

func checkoutContactLink(t *testing.T, body, label string) string {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range serviceQuoteElements(doc, "a") {
		if serviceQuoteText(link) == label {
			for _, attr := range link.Attr {
				if attr.Key == "href" {
					return attr.Val
				}
			}
		}
	}
	t.Fatalf("missing link %q", label)
	return ""
}
