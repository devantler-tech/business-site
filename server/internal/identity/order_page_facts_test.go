package identity

// cspell:words forespørgslen opsiger ordrebekræftelse ordren afgivet kalenderdage gemmes portalen Aftalegrundlag Betalingsmåder Leveringsfrist Lovpligtige Telefon Yderligere hvor omfatter opdateringer Skift bestillingssiden rette

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/webapp"
	"golang.org/x/net/html"
)

const fixtureCompanyPhone = "+45 00 00 00 00"

// orderFactsWording is what each language must state before the order button
// and in the confirmation (#908). Each fact is checked as text the customer reads.
type orderFactsWording struct {
	button, monthlyLabel                    string
	runs, endHere, endAddon, endsAfter      string
	mailEndHere, mailEndAddon               string
	delivery, includedUpdates, statutory    string
	stepsTitle, correction, languages, kept string
	methods, cardMethod, area               string
	// The correction routes the order page offers: the opening of the
	// sentence for each combination, and the claims it may only make when
	// that route exists (e-commerce act, section 10).
	fixNone, fixAddons, fixBoth    string
	claimAddons, claimMethod       string
	confirmDelivery, phone, record string
	withdrawal                     []string
	withdrawalLabel                string
	vat                            string
	invoiceReceipt                 string
}

var orderFactsWordings = map[string]orderFactsWording{
	"en": {
		button: "Order with obligation to pay", monthlyLabel: "Monthly price",
		runs: "until you end it", endHere: "on this request", endAddon: "on its own on this request",
		endsAfter:   "after the month in which you end it",
		mailEndHere: `on the request for this order under "Your project requests"`, mailEndAddon: `on its own on the request for this order under "Your project requests"`,
		delivery: "21 calendar days after the order is placed", includedUpdates: "Additional updates for 28 calendar days after delivery: Security fixes for the fictional app",
		statutory:  "Statutory updates are covered. This quote includes no additional updates.",
		stepsTitle: "How ordering works", correction: "ask for a revised proposal to change the scope or price",
		languages: "You can order in Danish or English.", kept: "Your agreement is kept in the portal",
		methods: "Accepted payment methods: Invoice (bank transfer)", cardMethod: "Card or MobilePay through Stripe", area: "customers in Denmark and the rest of the EU",
		fixNone:     `you can correct mistakes: <a href="/portal/contact?lang=en">edit your contact details</a>, or ask`,
		fixAddons:   "you can correct mistakes: change add-ons on the order page, ",
		fixBoth:     "you can correct mistakes: change add-ons and the payment method on the order page, ",
		claimAddons: "change add-ons", claimMethod: "the payment method on the order page",
		confirmDelivery: "Delivery window: 21 calendar days after the order is placed", phone: "ned@devantler.tech · Phone " + fixtureCompanyPhone,
		record:          "\nAgreement record\n",
		withdrawal:      []string{`Open the request for this order under "Your project requests"`, `select "Withdraw from contract"`},
		withdrawalLabel: "Withdraw from contract",
		vat:             "All prices include VAT.",
		invoiceReceipt:  "Pay the invoice by bank transfer. Your Numina invoice includes the payment details.",
	},
	"da": {
		button: "Bestil med betalingspligt", monthlyLabel: "Månedspris",
		runs: "indtil du opsiger", endHere: "her på forespørgslen", endAddon: "for sig her på forespørgslen",
		endsAfter:   "efter den måned, hvor du opsiger",
		mailEndHere: `på forespørgslen for denne ordre under "Dine projektforespørgsler"`, mailEndAddon: `for sig på forespørgslen for denne ordre under "Dine projektforespørgsler"`,
		delivery: "21 kalenderdage efter ordren er afgivet", includedUpdates: "Yderligere opdateringer i 28 kalenderdage efter levering: Security fixes for the fictional app",
		statutory:  "Lovpligtige opdateringer er dækket. Tilbuddet omfatter ingen yderligere opdateringer.",
		stepsTitle: "Sådan bestiller du", correction: "bed om et nyt tilbud, hvis omfang eller pris skal ændres",
		languages: "Bestilling kan ske på dansk eller engelsk.", kept: "Aftalen gemmes i portalen",
		methods: "Betalingsmåder: Faktura (bankoverførsel)", cardMethod: "Kort eller MobilePay via Stripe", area: "kunder i Danmark og resten af EU",
		fixNone:     `kan du rette fejl: <a href="/portal/contact?lang=da">Ret dine kontaktoplysninger</a>, eller bed`,
		fixAddons:   "kan du rette fejl: Skift tilvalg på bestillingssiden, ",
		fixBoth:     "kan du rette fejl: Skift tilvalg og betalingsmåde på bestillingssiden, ",
		claimAddons: "Skift tilvalg", claimMethod: "betalingsmåde på bestillingssiden",
		confirmDelivery: "Leveringsfrist: 21 kalenderdage efter ordren er afgivet", phone: "ned@devantler.tech · Telefon " + fixtureCompanyPhone,
		record:          "\nAftalegrundlag\n",
		withdrawal:      []string{`Åbn forespørgslen under "Dine projektforespørgsler"`, `vælg "Fortryd aftale"`},
		withdrawalLabel: "Fortryd aftale",
		vat:             "Alle priser er inkl. moms.",
		invoiceReceipt:  "Du betaler fakturaen med bankoverførsel. Se betalingsoplysninger på fakturaen fra Numina.",
	},
}

// orderFactsCase is one kind of order: without monthly amounts (with each kind
// of update coverage), with hosting only, and with one-time and monthly add-ons.
// A service request has no add-on to choose; card adds a second payment method.
type orderFactsCase struct {
	name, monthly, updates string
	addons                 url.Values // the checkout's add-on query
	monthlyAddons          []string
	oneTimeAddons          []string
	service, card          bool
}

var orderFactsCases = []orderFactsCase{
	{name: "one-time with additional updates", monthly: "0", updates: updateTermsIncluded},
	{name: "one-time with statutory updates only", monthly: "0", updates: updateTermsStatutory},
	{name: "monthly hosting", monthly: "99"},
	{name: "monthly hosting with add-ons", monthly: "99", addons: url.Values{"addon": {"statistics", "email", "seo"}},
		monthlyAddons: []string{"statistics", "email"}, oneTimeAddons: []string{"seo"}},
	{name: "one-time without add-on choices", monthly: "0", updates: updateTermsIncluded, service: true},
	{name: "monthly hosting with add-ons and both payment methods", monthly: "99", addons: url.Values{"addon": {"statistics", "seo"}},
		monthlyAddons: []string{"statistics"}, oneTimeAddons: []string{"seo"}, card: true},
}

// methods is the accepted payment methods line the case must show.
func (c orderFactsCase) methods(w orderFactsWording) []string {
	if c.card {
		return []string{w.methods + "; ", w.cardMethod}
	}
	return []string{w.methods + "."}
}

// correction is how the case's order page must open its correction routes.
func (c orderFactsCase) correction(w orderFactsWording) string {
	switch {
	case c.service:
		return w.fixNone
	case c.card:
		return w.fixBoth
	}
	return w.fixAddons
}

// checkCorrections finds the correction routes the case offers, and no other.
func checkCorrections(t *testing.T, page, where string, w orderFactsWording, trial orderFactsCase) {
	t.Helper()
	text := html.UnescapeString(page)
	if !strings.Contains(text, trial.correction(w)) {
		t.Errorf("the %s does not open its correction routes with %q", where, trial.correction(w))
	}
	if trial.service && strings.Contains(text, w.claimAddons) {
		t.Errorf("the %s offers to change add-ons the request has none of", where)
	}
	if !trial.card && strings.Contains(text, w.claimMethod) {
		t.Errorf("the %s offers to change the only payment method", where)
	}
}

// TestOrderPageAndConfirmationStateEveryOrderFact walks one fictional software
// quote per case and language from the shared offer to the queued confirmation.
// It checks the facts the Consumer Contracts Act (sections 8(1), 11(4), 12(1)
// and 13) and the e-commerce act (section 10) name for the order page and the
// confirmation. A fact missing from either place fails its own assertion.
func TestOrderPageAndConfirmationStateEveryOrderFact(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		for _, trial := range orderFactsCases {
			t.Run(lang+"/"+trial.name, func(t *testing.T) {
				w := orderFactsWordings[lang]
				b := orderFactsFixture(t, trial)
				path := "/portal/requests/" + proposalRequestID

				// When ordering starts: the payment methods and the service area
				// are visible, and the steps precede the review of the offer.
				offer := mustPage(t, b, path+"?lang="+lang)
				review := strings.Index(offer, path+`/proposal-review"`)
				if review < 0 {
					t.Fatal("the shared offer has no review action")
				}
				for _, fact := range append(trial.methods(w), `id="accepted-payment-methods"`, `id="checkout-service-area"`, w.area, w.stepsTitle, w.correction, w.languages, w.kept) {
					if at := strings.Index(offer, fact); at < 0 || review < at {
						t.Errorf("the shared offer does not show %q before its review", fact)
					}
				}
				status, reviewPage, _ := b.request(http.MethodPost, path+"/proposal-review", workNativeForm(t, offer, "proposal-review"), b.site.URL)
				accept := strings.Index(reviewPage, path+`/proposal-acceptance"`)
				if status != http.StatusOK || accept < 0 {
					t.Fatalf("the offer review returned %d", status)
				}
				for _, fact := range append(trial.methods(w), w.area) {
					if at := strings.Index(reviewPage, fact); at < 0 || accept < at {
						t.Errorf("the offer review does not show %q before acceptance", fact)
					}
				}
				if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", workNativeForm(t, reviewPage, "proposal-acceptance"), b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("accepting the offer returned %d", status)
				}

				query := url.Values{"lang": {lang}}
				for key, values := range trial.addons {
					query[key] = values
				}
				checkout := mustPage(t, b, path+"?"+query.Encode())
				button := strings.Index(checkout, ">"+w.button+"</button>")
				if button < 0 {
					t.Fatal("the checkout has no order button")
				}
				before := checkout[:button]
				edit := map[string]string{"en": "Edit contact details", "da": "Ret kontaktoplysninger"}[lang]
				contact := checkoutContactLink(t, checkout, edit)
				facts := []string{w.vat, w.delivery, `id="checkout-service-area"`, w.stepsTitle, w.button, w.correction, w.languages, w.kept,
					"checkout=" + proposalRequestID, `name="collection" value="invoice"`}
				switch trial.updates {
				case updateTermsIncluded:
					facts = append(facts, w.includedUpdates)
				case updateTermsStatutory:
					facts = append(facts, w.statutory)
				}
				for _, fact := range facts {
					if !strings.Contains(html.UnescapeString(before), fact) {
						t.Errorf("the checkout does not state %q before the order button", fact)
					}
				}
				if trial.updates == "" && (strings.Contains(checkout, w.includedUpdates) || strings.Contains(checkout, w.statutory)) {
					t.Error("a hosted order shows the update coverage of a project without hosting")
				}
				ack := regexp.MustCompile(`<input[^>]*name="update_acknowledged"[^>]*>`).FindString(before)
				if (ack != "") != (trial.updates == updateTermsStatutory) || strings.Contains(ack, " checked") {
					t.Error("only a quote with statutory updates may ask for its separate, unticked acknowledgement")
				}
				checkMonthlyAmountTerms(t, before, lang, trial)
				monthlyRight := map[string]string{
					"en": "A completed project does not end your right to withdraw from hosting or Pace.",
					"da": "Et færdigt projekt ophæver ikke din ret til at fortryde hosting eller Pace.",
				}[lang]
				if strings.Contains(before, monthlyRight) != (trial.monthly != "0") {
					t.Error("only orders with a monthly service should explain the separate right to withdraw")
				}
				checkCorrections(t, offer[:review], "shared offer", w, trial)
				w.fixNone = strings.Replace(w.fixNone, "/portal/contact?lang="+lang, contact, 1)
				checkCorrections(t, before, "checkout", w, trial)

				form := workNativeForm(t, checkout, "orders")
				form.Set("collection", "invoice")
				form.Del("update_acknowledged")
				if trial.updates == updateTermsStatutory {
					form.Set("update_acknowledged", "yes")
				}
				confirmation := placeOrderForConfirmation(t, b, path, form)
				summary, appendix, found := strings.Cut(confirmation, w.record)
				if !found {
					t.Fatal("the confirmation has no agreement record")
				}
				for _, fact := range append([]string{w.confirmDelivery, w.phone}, w.withdrawal...) {
					if !strings.Contains(summary, fact) {
						t.Errorf("the confirmation does not state %q", fact)
					}
				}
				switch trial.updates {
				case updateTermsIncluded:
					if !strings.Contains(summary, w.includedUpdates) {
						t.Error("the confirmation omits the additional update coverage")
					}
				case updateTermsStatutory:
					if !strings.Contains(summary, w.statutory) {
						t.Error("the confirmation omits that only statutory updates are covered")
					}
				}
				checkConfirmationMonthlyTerms(t, summary, lang, trial)
				if !strings.Contains(appendix, fixtureTermsDA) || strings.Contains(appendix, fixtureTermsEN) != (lang == "en") {
					t.Error("the confirmation does not carry the Danish terms, and the English terms only for an English order")
				}
				receipt := mustPage(t, b, path+"?lang="+lang)
				if !strings.Contains(receipt, w.invoiceReceipt) || strings.Contains(receipt, `id="ean-invoice-guidance"`) {
					t.Error("the placed order should show bank transfer and where to find the payment details")
				}
				if !strings.Contains(receipt, "<summary>"+w.withdrawalLabel+"</summary>") {
					t.Error("the withdrawal function the confirmation points to is not on the request")
				}
			})
		}
	}
}

// Each monthly amount, add-ons included, has its own duration and end rule;
// one-time amounts have none.
func checkMonthlyAmountTerms(t *testing.T, before, lang string, trial orderFactsCase) {
	t.Helper()
	w := orderFactsWordings[lang]
	prices := strings.Index(before, `<dl class="checkout-prices">`)
	if prices < 0 {
		t.Fatal("the checkout has no price summary before the order button")
	}
	doc, err := html.Parse(strings.NewReader(before[prices:]))
	if err != nil {
		t.Fatal(err)
	}
	lists := serviceQuoteElements(doc, "dl")
	if len(lists) == 0 {
		t.Fatal("the checkout has no price summary")
	}
	terms := map[string][]string{}
	var label string
	for node := lists[0].FirstChild; node != nil; node = node.NextSibling {
		switch {
		case node.Type != html.ElementNode:
		case node.Data == "dt":
			label = serviceQuoteText(node)
		case node.Data == "dd" && serviceQuoteHasAttr(node, "data-monthly-term"):
			terms[label] = append(terms[label], serviceQuoteText(node))
		}
	}
	want := map[string]bool{}
	if trial.monthly != "0" {
		want[w.monthlyLabel] = false
	}
	for _, id := range trial.monthlyAddons {
		want[orderAddon{ID: id}.Title(lang)] = true
	}
	if len(terms) != len(want) {
		t.Errorf("the checkout has a duration and end rule beside %d amounts, want %d monthly amounts", len(terms), len(want))
	}
	for label, addon := range want {
		if len(terms[label]) != 1 {
			t.Errorf("the monthly amount %q has no duration and end rule beside it", label)
			continue
		}
		checkMonthlyTermText(t, terms[label][0], w, addon, false)
	}
	for _, id := range trial.oneTimeAddons {
		if len(terms[orderAddon{ID: id}.Title(lang)]) != 0 {
			t.Error("a one-time add-on has a monthly end rule")
		}
	}
}

func checkConfirmationMonthlyTerms(t *testing.T, summary, lang string, trial orderFactsCase) {
	t.Helper()
	w := orderFactsWordings[lang]
	lines := strings.Split(summary, "\n")
	next := func(prefix string) (string, bool) {
		for i, line := range lines {
			if strings.HasPrefix(line, prefix) && i+1 < len(lines) {
				return lines[i+1], true
			}
		}
		return "", false
	}
	addonPrefix := map[string]string{"en": "Add-on: ", "da": "Tilvalg: "}[lang]
	if line, ok := next(w.monthlyLabel + ": "); trial.monthly != "0" {
		if !ok || !strings.HasPrefix(line, "  ") {
			t.Error("the confirmation has no duration and end rule beside the monthly price")
		} else {
			checkMonthlyTermText(t, line, w, false, true)
		}
	} else if ok {
		t.Error("a one-time order lists a monthly price")
	}
	for _, id := range trial.monthlyAddons {
		line, ok := next(addonPrefix + orderAddon{ID: id}.Title(lang) + ": ")
		if !ok || !strings.HasPrefix(line, "  ") {
			t.Errorf("the confirmation has no duration and end rule beside the monthly add-on %s", id)
			continue
		}
		checkMonthlyTermText(t, line, w, true, true)
	}
	for _, id := range trial.oneTimeAddons {
		if line, ok := next(addonPrefix + orderAddon{ID: id}.Title(lang) + ": "); !ok || strings.HasPrefix(line, "  ") {
			t.Errorf("the one-time add-on %s is missing or has a monthly end rule", id)
		}
	}
}

// The page points to "this request"; an email has none, so it names where the
// request is (inMail).
func checkMonthlyTermText(t *testing.T, text string, w orderFactsWording, addon, inMail bool) {
	t.Helper()
	where := w.endHere
	switch {
	case inMail && addon:
		where = w.mailEndAddon
	case inMail:
		where = w.mailEndHere
	case addon:
		where = w.endAddon
	}
	for _, fact := range []string{w.runs, where, w.endsAfter} {
		if !strings.Contains(text, fact) {
			t.Errorf("the monthly term %q does not say %q", text, fact)
		}
	}
	if inMail && strings.Contains(text, w.endHere) {
		t.Errorf("the confirmation's monthly term %q points to a request it does not show", text)
	}
}

// orderFactsFixture shares one fictional software quote with a delivery window
// and, without hosting, its update coverage. The published terms name a phone.
func orderFactsFixture(t *testing.T, trial orderFactsCase) *browserFixture {
	t.Helper()
	b := proposalFixture(t)
	enableQuoteUpdateTermsFixture(t, b)
	if trial.card {
		setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-delivery-window", "portal-update-terms", "portal-card-billing"),
			[]any{true, true, true, true, true, true, true, true, true, true})
		cardBillingFixture(t, b)
		linkFixtureBillingContact(t, b, "private-client-key")
	}
	if trial.service {
		if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_requests SET product='service' WHERE id=$1`, proposalRequestID); err != nil {
			t.Fatal(err)
		}
	}
	confirmationFixture(t, b)
	terms := checkoutFixtureTerms(fixtureTermsEN+"\n\nPhone: "+fixtureCompanyPhone, fixtureTermsDA+"\n\nTelefon: "+fixtureCompanyPhone, false)
	terms.Phone = fixtureCompanyPhone
	if err := b.svc.LinkOrderTerms(terms); err != nil {
		t.Fatal(err)
	}
	quote := proposalForm(t, b)
	quote.Set("service_kind", "software")
	quote.Set("delivery_days", "21")
	quote.Set("monthly_dkk", trial.monthly)
	if trial.monthly == "0" {
		quote.Set("monthly_terms", "")
		quote.Set("update_kind", trial.updates)
		if trial.updates == updateTermsIncluded {
			quote.Set("update_scope", "Security fixes for the fictional app")
			quote.Set("update_days", "28")
		}
		dropFixtureProcessingSchedule(quote)
	}
	saveFixtureProposal(t, b, quote)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	triageSignIn(t, b, "order-facts-buyer", "private-client-key", "client")
	insertFixtureClientContact(t, b)
	return b
}

// The sentence beside a monthly amount states the rule the portal applies:
// billing starts in the month after the order and stops after the billing
// month in which the customer ends it, on both collection paths.
func TestMonthlyAmountTermStatesTheAppliedRule(t *testing.T) {
	ordered := time.Date(2027, time.March, 31, 22, 30, 0, 0, time.UTC) // 1 April 00:30 in Copenhagen
	if first := firstOfNextMonth(ordered); !first.Equal(time.Date(2027, time.May, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("billing does not start in the month after the order: %s", first)
	}
	for _, trial := range []struct {
		collection string
		last       time.Month
	}{{"invoice", time.April}, {"card", time.March}} {
		o := projectOrder{Collection: trial.collection, MonthlyMinor: 9900, MonthlyFrom: firstOfNextMonth(ordered)}
		if last := o.renewalMonth(ordered); last.Month() != trial.last {
			t.Errorf("an end on the %s path stops after %s, want %s", trial.collection, last.Month(), trial.last)
		}
	}
	for _, lang := range []string{"en", "da"} {
		w := orderFactsWordings[lang]
		for _, addon := range []bool{false, true} {
			for _, inMail := range []bool{false, true} {
				checkMonthlyTermText(t, monthlyAmountTerm(lang, addon, inMail), w, addon, inMail)
			}
		}
		notice := monthlyBillingNotice(lang, true, true, nil)
		if !strings.Contains(notice, monthlyWordingFor(lang).last) || !strings.Contains(monthlyAmountTerm(lang, false, true), monthlyWordingFor(lang).last) {
			t.Error("the monthly amount and the checkout notice state different end rules")
		}
	}
}

// The confirmation repeats only the phone number the reviewed terms state.
func TestOrderTermsPhoneMustMatchTheTerms(t *testing.T) {
	b := newBrowserFixture(t)
	for _, trial := range []struct {
		name, en, da, phone string
		valid               bool
	}{
		{"stated in both terms", fixtureTermsEN + "\n\nPhone: " + fixtureCompanyPhone, fixtureTermsDA + "\n\nTelefon: " + fixtureCompanyPhone, fixtureCompanyPhone, true},
		{"no phone", fixtureTermsEN, fixtureTermsDA, "", true},
		{"missing from the terms", fixtureTermsEN, fixtureTermsDA, fixtureCompanyPhone, false},
		{"another number", fixtureTermsEN + "\n\nPhone: +45 11 11 11 11", fixtureTermsDA + "\n\nTelefon: +45 11 11 11 11", fixtureCompanyPhone, false},
		{"one language", fixtureTermsEN + "\n\nPhone: " + fixtureCompanyPhone, fixtureTermsDA, fixtureCompanyPhone, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			terms := webapp.TermsSnapshot{Text: [2]string{trial.en, trial.da}, Phone: trial.phone}
			if err := b.svc.LinkOrderTerms(terms); (err == nil) != trial.valid {
				t.Errorf("linking the terms returned %v", err)
			}
		})
	}
}

// The steps tell the customer to press the order button, so they appear only
// where the order form does, and name only the correction routes the order
// page offers (e-commerce act, section 10). Internal orders are the company's
// own and get no consumer guidance.
func TestOrderStepsFollowTheOrderForm(t *testing.T) {
	choices, _, _ := selectedAddons(url.Values{}, "website", false)
	if len(choices) == 0 {
		t.Fatal("the fixture product offers no add-ons")
	}
	for _, lang := range []string{"en", "da"} {
		w := orderFactsWordings[lang]
		for _, trial := range []struct {
			name                     string
			change                   func(*requestPageData)
			steps                    bool
			correction               string
			claimAddons, claimMethod bool
		}{
			{name: "invoice only without add-on choices", steps: true, correction: w.fixNone},
			{name: "add-on choices", steps: true, correction: w.fixAddons, claimAddons: true,
				change: func(p *requestPageData) { p.AddonChoices = choices }},
			{name: "both payment methods", steps: true, claimMethod: true,
				correction: map[string]string{"en": "you can correct mistakes: change the payment method on the order page, ",
					"da": "kan du rette fejl: Skift betalingsmåde på bestillingssiden, "}[lang],
				change: func(p *requestPageData) { p.CardOption = true }},
			{name: "add-on choices and both payment methods", steps: true, correction: w.fixBoth, claimAddons: true, claimMethod: true,
				change: func(p *requestPageData) { p.AddonChoices, p.CardOption = choices, true }},
			{name: "invalid add-ons", change: func(p *requestPageData) { p.AddonChoices, p.AddonsInvalid = choices, true }},
			{name: "payment unavailable", change: func(p *requestPageData) { p.InvoiceOption = false }},
			{name: "internal order", change: func(p *requestPageData) { p.InvoiceOption, p.InternalOption = false, true }},
		} {
			t.Run(lang+"/"+trial.name, func(t *testing.T) {
				page := serviceQuoteClientPage(lang)
				page.BillingEnabled, page.InvoiceOption = true, true
				page.OrderAcceptance, page.OrderProposal = "fictional-accepted-proposal", &projectProposal{OneTimeMinor: 600000}
				page.OrderTerms = &orderTermsCopy{Primary: "Fictional agreement"}
				if trial.change != nil {
					trial.change(&page)
				}
				_, body := serviceQuoteRender(t, "requests.html", page)
				button := strings.Index(body, ">"+w.button+"</button>")
				steps := strings.Index(body, `id="checkout-steps"`)
				if (steps >= 0) != trial.steps || (button >= 0) != trial.steps {
					t.Fatalf("the steps (%t) and the order button (%t) do not appear together as expected (%t)", steps >= 0, button >= 0, trial.steps)
				}
				if note := strings.Contains(body, w.vat); note == page.InternalOption {
					t.Errorf("the page calls its prices VAT-inclusive: %t", note)
				}
				if !trial.steps {
					return
				}
				if button < steps {
					t.Fatal("the steps follow the order button")
				}
				if !strings.Contains(body[:button], `<details class="order-terms" id="checkout-steps">`) {
					t.Error("the detailed ordering steps are not collapsed by default")
				}
				text := html.UnescapeString(body[steps:button])
				if !strings.Contains(text, trial.correction) {
					t.Errorf("the steps do not open their correction routes with %q", trial.correction)
				}
				if strings.Contains(text, w.claimAddons) != trial.claimAddons || strings.Contains(text, w.claimMethod) != trial.claimMethod {
					t.Error("the steps name a correction route the order page does not offer, or omit one it does")
				}
			})
		}
	}
}
