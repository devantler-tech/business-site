package identity

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func TestAddonChoicesAreValidated(t *testing.T) {
	got, ok := parseAddons([]string{"statistics:1:75", "language:2:1500", "contact-form:1:1500"}, "app", true)
	want := []orderAddon{
		{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500},
		{ID: "language", Kind: "one-time", Quantity: 2, UnitMinor: 150000},
		{ID: "contact-form", Kind: "one-time", Quantity: 1, UnitMinor: 150000},
	}
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("valid add-ons were not read in catalogue order: %v %v", got, ok)
	}
	for name, values := range map[string][]string{
		"an unknown add-on":                 {"logo-kit:1:500"},
		"another offering's add-on":         {"news:1:2500"},
		"a repeated add-on":                 {"seo:1:1000", "seo:1:1000"},
		"more units than the add-on allows": {"language:6:1500"},
		"units on a single add-on":          {"seo:2:1000"},
		"no units":                          {"seo:0:1000"},
		"a malformed value":                 {"seo:1"},
		"a price the client was not shown":  {"seo:1:900"},
		"two paces":                         {"pace-slow:1:500", "pace-fast:1:3000"},
		"a monthly add-on without hosting":  {"statistics:1:75"},
		"a pace without hosting":            {"pace-fast:1:3000"},
	} {
		hosting := name != "a monthly add-on without hosting" && name != "a pace without hosting"
		if _, ok := parseAddons(values, "app", hosting); ok {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, ok := parseAddons([]string{"news:1:2500", "migration:1:1500"}, "website", false); !ok {
		t.Fatal("one-time website add-ons need no hosting")
	}
	for _, query := range []url.Values{
		{"pace": {"pace-slow", "pace-fast"}},
		{"pace": {"seo"}},
		{"pace": {"pace-slow"}, "addon": {"pace-fast"}},
	} {
		if _, selected, valid := selectedAddons(query, "website", true); valid || len(selected) != 0 {
			t.Errorf("an invalid Pace selection produced a payable order: %v", query)
		}
	}
	for bad, replacement := range map[string]string{`"kind": "monthly"`: `"kind": "weekly"`, `"tier": "slow"`: `"tier": "gold"`} {
		raw := strings.Replace(string(offeringsJSON), bad, replacement, 1)
		if raw == string(offeringsJSON) {
			t.Fatalf("the mutation %s found nothing to change", bad)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a catalogue with an invalid add-on (%s) loaded", bad)
				}
			}()
			mustOfferings([]byte(raw))
		}()
	}
}

// TestAddonsOrderAndInvoice orders with add-ons the client chose on the
// receipt: the summary, the order, its confirmation and the Numina invoice
// carry one line per add-on, and the prices add up.
func TestAddonsOrderAndInvoice(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	query := url.Values{"lang": {"en"}, "addon": {"contact-form", "language", "statistics"}, "units-language": {"2"}}
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?"+query.Encode(), nil, "")
	_, summary, _ := strings.Cut(body, `id="order-boundary"`)
	button := strings.Index(summary, ">Order with obligation to pay</button>")
	if status != 200 || button < 0 {
		t.Fatalf("the order summary has no payment button: HTTP %d", status)
	}
	doc, err := xhtml.Parse(strings.NewReader(summary[:button]))
	if err != nil {
		t.Fatal(err)
	}
	prices := make(map[string]string)
	for _, label := range serviceQuoteElements(doc, "dt") {
		value := label.NextSibling
		for value != nil && value.Type != xhtml.ElementNode {
			value = value.NextSibling
		}
		if value != nil && value.Data == "dd" {
			prices[serviceQuoteText(label)] = serviceQuoteText(value)
		}
	}
	if prices["Extra language × 2"] != "3,000 DKK" || prices["Total"] != "7,495 DKK once and 174 DKK a month" {
		t.Fatal("the chosen add-on and exact total must appear before the payment button")
	}
	f, _ := orderFormFields(t, b, "en")
	f.Set("collection", "invoice")
	f["addon"] = regexp.MustCompile(`name="addon" value="([a-z-]+:[0-9]+:[0-9]+)"`).FindAllString(summary, -1)
	for i, v := range f["addon"] {
		f["addon"][i] = strings.TrimSuffix(strings.TrimPrefix(v, `name="addon" value="`), `"`)
	}
	if !slices.Equal(f["addon"], []string{"language:2:1500", "contact-form:1:1500", "statistics:1:75"}) && !slices.Equal(f["addon"], []string{"statistics:1:75", "language:2:1500", "contact-form:1:1500"}) {
		t.Fatalf("the order form does not carry the chosen add-ons: %v", f["addon"])
	}
	path := "/portal/requests/" + proposalRequestID + "/orders"
	wrong := url.Values{}
	for k, v := range f {
		wrong[k] = slices.Clone(v)
	}
	wrong["addon"] = append(wrong["addon"], "news:1:2500")
	if status, _, _ := b.request("POST", path, wrong, b.site.URL); status != 409 {
		t.Fatalf("an add-on outside the offering was ordered: %d", status)
	}
	for range 2 {
		if status, _, _ := b.request("POST", path, f, b.site.URL); status != 303 {
			t.Fatalf("order/retry=%d", status)
		}
	}
	changed := url.Values{}
	for k, v := range f {
		changed[k] = slices.Clone(v)
	}
	changed["addon"] = []string{"seo:1:1000"}
	if status, _, _ := b.request("POST", path, changed, b.site.URL); status != 409 {
		t.Fatalf("a retry with other add-ons was admitted: %d", status)
	}
	// A later catalogue price leaves the order and its retry as they were.
	saved := offerings.Addons
	t.Cleanup(func() { offerings.Addons = saved })
	offered := slices.Clone(saved)
	for i := range offered {
		if offered[i].ID == "contact-form" {
			offered[i].Price = 2000
		}
	}
	offered = slices.DeleteFunc(offered, func(a addonOffer) bool { return a.ID == "statistics" })
	offerings.Addons = offered
	if status, _, _ := b.request("POST", path, f, b.site.URL); status != 303 {
		t.Fatalf("a retry after a catalogue change was refused: %d", status)
	}
	offerings.Addons = saved
	var oneTime, monthly int64
	var addons int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT o.one_time_minor,o.monthly_minor,(SELECT count(*) FROM portal_order_addons a WHERE a.order_id=o.id) FROM portal_orders o`).Scan(&oneTime, &monthly, &addons); err != nil || oneTime != 749500 || monthly != 17400 || addons != 3 {
		t.Fatalf("order=%d/%d add-ons=%d %v", oneTime, monthly, addons, err)
	}
	var mail string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil || !strings.Contains(mail, "One-time price: 2,995 DKK") || !strings.Contains(mail, "Add-on: Extra language × 2: 3,000 DKK once") ||
		!strings.Contains(mail, "Add-on: Visitor statistics: 75 DKK a month") || !strings.Contains(mail, "Total: 7,495 DKK once and 174 DKK a month") {
		t.Fatalf("the order confirmation does not list the add-ons: %v", err)
	}
	for _, inv := range acceptanceInvoice(t, b, fake, cfg) {
		if len(inv.Items) != 3 || inv.Items[0].UnitPrice != "2396.00" || inv.Items[1].Description != "Ekstra sprog × 2" || inv.Items[1].Quantity != 2 || inv.Items[1].UnitPrice != "1200.00" ||
			inv.Items[2].Description != "Kontaktformular" || inv.Items[2].UnitPrice != "1200.00" {
			t.Fatalf("the invoice has no line per one-time add-on: %+v", inv.Items)
		}
	}
	var order string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT id FROM portal_orders`).Scan(&order); err != nil {
		t.Fatal(err)
	}
	month := billingCharge{Order: billingOrder{ID: order, Scope: "Fictional scope"}, Period: "2026-12", GrossMinor: 17400}
	items, err := b.svc.invoiceItems(t.Context(), cfg, month)
	if err != nil || len(items) != 2 || items[0].UnitPrice != "79.20" || items[1].Description != "Besøgsstatistik (månedligt)" || items[1].UnitPrice != "60.00" {
		t.Fatalf("the monthly invoice does not add the monthly add-on: %+v %v", items, err)
	}
	if _, receipt, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en", nil, ""); !strings.Contains(receipt, "<dt>Add-on</dt><dd>Visitor statistics: 75 DKK a month, included above</dd>") {
		t.Fatal("the order receipt does not list the add-ons")
	}
}

// TestAddonsCardPaymentAndLaunchDiscount pays add-ons by card, each on its own
// Stripe line, with the launch discount on the project's own price only.
func TestAddonsCardPaymentAndLaunchDiscount(t *testing.T) {
	b, fake := cardOrderFixture(t, 600000, 30000)
	withLaunch(t, 50)
	f, body := launchOrderForm(t, b, "en", "card")
	_, editor, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en&edit-addons=1", nil, "")
	if f.Get("launch") != "yes" || !strings.Contains(body, "Choose add-ons") || !strings.Contains(editor, `name="addon" value="seo"`) {
		t.Fatal("the receipt offers no add-ons or no launch discount")
	}
	f["addon"] = []string{"seo:1:1000", "email:1:100"}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("card order=%d", status)
	}
	var oneTime, monthly int64
	if err := b.pool.QueryRow(b.f.ctx, `SELECT one_time_minor,monthly_minor FROM portal_orders`).Scan(&oneTime, &monthly); err != nil || oneTime != 550000 || monthly != 40000 {
		t.Fatalf("order=%d/%d %v: the launch discount must take 1500 DKK off 6000 DKK only", oneTime, monthly, err)
	}
	for _, s := range fake.sessions() {
		switch s.Get("mode") {
		case "payment":
			if s.Get("line_items[0][price_data][unit_amount]") != "450000" || !strings.Contains(s.Get("line_items[0][price_data][product_data][name]"), "25% introductory discount") ||
				s.Get("line_items[1][price_data][unit_amount]") != "100000" || s.Get("line_items[1][price_data][product_data][name]") != "Search engine setup" || s.Has("line_items[2][quantity]") {
				t.Fatalf("one-time lines: %v", s)
			}
		case "subscription":
			if s.Get("line_items[0][price_data][unit_amount]") != "30000" || s.Get("line_items[1][price_data][unit_amount]") != "10000" || s.Get("line_items[1][price_data][product_data][name]") != "Email sending (monthly)" {
				t.Fatalf("monthly lines: %v", s)
			}
		}
	}
}

// TestAddonInvalidChoiceIsKept preserves valid independent choices while the
// customer resolves an ambiguous Pace selection before ordering.
func TestAddonInvalidChoiceIsKept(t *testing.T) {
	b := billingFixture(t)
	query := url.Values{"lang": {"en"}, "addon": {"pace-slow", "pace-fast", "seo"}}
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request("GET", path+"?"+query.Encode(), nil, "")
	doc, err := xhtml.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	alerts := serviceQuoteElements(doc, "p")
	if status != 200 || !slices.ContainsFunc(alerts, func(p *xhtml.Node) bool {
		return serviceQuoteAttr(p, "role") == "alert" &&
			strings.TrimSpace(serviceQuoteText(p)) == "That combination of add-ons is unavailable. Change your choices and select Review total."
	}) {
		t.Fatalf("an impossible add-on choice needs a recovery message: HTTP %d", status)
	}
	if slices.ContainsFunc(serviceQuoteElements(doc, "form"), func(form *xhtml.Node) bool {
		return serviceQuoteAttr(form, "action") == path+"/orders"
	}) || strings.Contains(body, ">Order with obligation to pay</button>") {
		t.Fatal("checkout offered an order despite an impossible add-on choice")
	}
	if !strings.Contains(body, `value="seo" checked`) {
		t.Error("the independent search-engine setup choice was cleared")
	}
	for _, pace := range []string{"pace-slow", "pace-fast"} {
		if !strings.Contains(body, `<option value="`+pace+`">`) {
			t.Errorf("the customer could not choose %s again", pace)
		}
	}
}

func TestCheckoutReviewsAddonChangesBeforeOrdering(t *testing.T) {
	for _, tt := range []struct {
		lang, choose, change, review, back, order string
	}{
		{"en", "Choose add-ons", "Change add-ons", "Review total", "Back to order summary", "Order with obligation to pay"},
		{"da", "Vælg tilvalg", "Ret tilvalg", "Gennemgå prisen", "Tilbage til bestilling", "Bestil med betalingspligt"},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			b := billingFixture(t)
			path := "/portal/requests/" + proposalRequestID
			page := func(values url.Values) string {
				t.Helper()
				values.Set("lang", tt.lang)
				status, body, _ := b.request("GET", path+"?"+values.Encode(), nil, "")
				if status != 200 {
					t.Fatalf("checkout status=%d", status)
				}
				return body
			}
			editor := `type="checkbox" name="addon"`
			pay := ">" + tt.order + "</button>"
			if body := page(url.Values{}); strings.Contains(body, editor) || !strings.Contains(body, pay) || !strings.Contains(body, tt.choose) {
				t.Error("initial checkout shows editable add-ons beside the order button or lacks the add-on action")
			}
			edit := url.Values{"edit-addons": {"1"}}
			if body := page(edit); !strings.Contains(body, editor) || strings.Contains(body, pay) ||
				!strings.Contains(body, tt.review) || !strings.Contains(body, tt.back) {
				t.Error("the add-on editor offers no way back or lets the customer order without reviewing the price")
			}
			pace := url.Values{"pace": {"pace-medium"}, "addon": {"seo"}}
			if body := page(pace); !strings.Contains(body, `name="addon" value="pace-medium:1:1500"`) ||
				!strings.Contains(body, `name="addon" value="seo:1:1000"`) || !strings.Contains(body, pay) {
				t.Error("the Pace selector and independent add-on must reach the reviewed order together")
			}
			pace.Set("edit-addons", "1")
			if body := page(pace); !strings.Contains(body, `id="checkout-pace" name="pace"`) ||
				!strings.Contains(body, `<option value="pace-medium" selected>`) || strings.Contains(body, pay) {
				t.Error("reopening the editor must preserve the selected Pace without offering to order")
			}
			if body := page(url.Values{"pace": {""}, "addon": {"seo"}}); !strings.Contains(body, pay) ||
				!strings.Contains(body, `name="addon" value="seo:1:1000"`) || strings.Contains(body, `name="addon" value="pace-medium:1:1500"`) {
				t.Error("choosing no Pace must leave independent add-ons available")
			}

			selected := url.Values{"addon": {"language"}, "units-language": {"2"}}
			body := page(selected)
			if strings.Contains(body, editor) || !strings.Contains(body, tt.change) || !strings.Contains(body, dkk(tt.lang, 5995)) ||
				!strings.Contains(body, `name="addon" value="language:2:1500"`) || !strings.Contains(body, pay) {
				t.Error("the reviewed total and the order do not agree on the selected add-on")
			}

			selected.Set("edit-addons", "1")
			editorBody := page(selected)
			if strings.Contains(editorBody, pay) || !strings.Contains(editorBody, `value="language" checked`) ||
				!strings.Contains(editorBody, `name="units-language" value="2"`) || !strings.Contains(editorBody, tt.back) {
				t.Error("reopening the editor loses the reviewed selection or offers to order")
			}
			other := map[string]string{"en": "da", "da": "en"}[tt.lang]
			language := regexp.MustCompile(`href="([^"]+)" lang="` + other + `"`).FindStringSubmatch(editorBody)
			if len(language) == 2 {
				status, localized, _ := b.request("GET", html.UnescapeString(language[1]), nil, "")
				if status != 200 || !strings.Contains(localized, `value="language" checked`) ||
					!strings.Contains(localized, `<option value="2" selected>2</option>`) {
					t.Error("the language link lost the current add-on edit")
				}
			} else {
				t.Error("the editor lacks a language link")
			}

			selected.Del("edit-addons")
			if body := page(selected); !strings.Contains(body, pay) || !strings.Contains(body, `name="addon" value="language:2:1500"`) {
				t.Error("returning to the order summary does not restore the last reviewed selection")
			}

			if !strings.Contains(editorBody, `name="reviewed-addons" value="language:2:1500"`) {
				t.Error("the editor loses the last reviewed selection when it submits a change")
			}
			invalid := url.Values{"addon": {"language"}, "units-language": {"99"}, "reviewed-addons": {"language:2:1500"}}
			invalidBody := page(invalid)
			if !strings.Contains(invalidBody, editor) || strings.Contains(invalidBody, pay) || !strings.Contains(invalidBody, tt.review) {
				t.Error("an invalid selection is not returned to the editor")
			}
			back := regexp.MustCompile(`(?s)<form method="get" action="[^"]*#order-summary">(.*?)</form>`).FindStringSubmatch(invalidBody)
			if len(back) != 2 || !strings.Contains(back[1], `name="addon" value="language"`) ||
				!strings.Contains(back[1], `name="units-language" value="2"`) {
				t.Error("Back after an invalid edit does not restore the last reviewed selection")
			}
			if !strings.Contains(invalidBody, "<strong>"+tt.review+"</strong>") || strings.Contains(invalidBody, "Show the price with add-ons") || strings.Contains(invalidBody, "Vis prisen med tilvalg") {
				t.Error("checkout instructions do not refer to the current review action")
			}

			revised := url.Values{"addon": {"language"}, "units-language": {"1"}}
			body = page(revised)
			if strings.Contains(body, editor) || !strings.Contains(body, dkk(tt.lang, 4495)) || !strings.Contains(body, pay) {
				t.Error("the new total is not shown before the order button")
			}
			chosen := regexp.MustCompile(`name="addon" value="(language:[0-9]+:[0-9]+)"`).FindStringSubmatch(body)
			if len(chosen) != 2 || chosen[1] != "language:1:1500" {
				t.Fatal("the payable form does not carry the corrected quantity")
			}
			order := checkoutFormFields(t, 200, body, tt.lang)
			order.Set("collection", "invoice")
			order["addon"] = []string{chosen[1]}
			if status, _, _ := b.request("POST", path+"/orders", order, b.site.URL); status != 303 {
				t.Fatalf("corrected order status=%d", status)
			}
			var units int
			if err := b.pool.QueryRow(t.Context(), `SELECT quantity FROM portal_order_addons WHERE addon_id='language'`).Scan(&units); err != nil || units != 1 {
				t.Fatalf("stored language quantity=%d: %v", units, err)
			}
		})
	}
}

func TestCheckoutWithoutAddonsKeepsTheOrderForm(t *testing.T) {
	catalogue := offerings.Addons
	offerings.Addons = nil
	t.Cleanup(func() { offerings.Addons = catalogue })
	b := billingFixture(t)
	for _, lang := range []string{"en", "da"} {
		_, body := orderFormFields(t, b, lang)
		if strings.Contains(body, `name="edit-addons"`) || strings.Contains(body, `type="checkbox" name="addon"`) {
			t.Errorf("%s checkout shows an empty add-on editor", lang)
		}
	}
}
