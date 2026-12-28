package identity

// cspell:words behandlingsbilag databehandleraftalen oplysninger tilbuddet tabindex

import (
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

// orderPageText reads the request as the customer sees it.
func orderPageText(t *testing.T, b *browserFixture, query string) string {
	t.Helper()
	return html.UnescapeString(mustPage(t, b, "/portal/requests/"+proposalRequestID+"?"+query))
}

func fixtureOrderCount(t *testing.T, b *browserFixture) int {
	t.Helper()
	var orders int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil {
		t.Fatal(err)
	}
	return orders
}

// A change while the order form is open requires another review. The customer
// can switch languages without losing the explanation or eligible choices.
func TestPriceChangeKeepsEligibleCheckoutChoices(t *testing.T) {
	for _, trial := range []struct {
		change, value, en, da string
	}{
		{"launch", "ended", "The price below no longer includes the discount.", "Prisen herunder er nu uden rabat."},
		{"vat", "changed", "Your order was not placed.", "Ordren blev ikke afgivet."},
	} {
		for lang, other := range map[string]string{"en": "da", "da": "en"} {
			t.Run(trial.change+"/"+lang, func(t *testing.T) {
				b, stripe, _, _ := euOrderFixture(t)
				mustSaveBilling(t, b, nil)
				launch := trial.change == "launch"
				if launch {
					withLaunch(t, 1)
				}
				path := "/portal/requests/" + proposalRequestID
				review := mustPage(t, b, path+"?lang="+lang+"&pace=pace-medium&addon=language&units-language=2&addon=statistics")
				stale := workNativeForm(t, review, "orders")
				stale.Set("collection", "card")
				if stale.Has("launch") != launch || !stale.Has("pace_early_start") || len(stale["addon"]) != 3 {
					t.Fatal("the initial review is missing a choice or has the wrong discount")
				}
				if launch {
					fillLaunchPlaces(t, 1, 1)
				} else {
					mustSaveBilling(t, b, germanCompany)
				}

				status, _, headers := b.request(http.MethodPost, path+"/orders", stale, b.site.URL)
				back, err := url.Parse(headers.Get("Location"))
				if status != http.StatusSeeOther || err != nil || back.IsAbs() || back.Host != "" || back.Path != path || back.Fragment != "portal-order" {
					t.Fatalf("the stale order did not return to its review (%d)", status)
				}
				want := url.Values{"lang": {lang}, trial.change: {trial.value}, "addon": {"language", "pace-medium", "statistics"},
					"units-language": {"2"}, "units-pace-medium": {"1"}, "units-statistics": {"1"}}
				query := back.Query()
				slices.Sort(query["addon"])
				if query.Encode() != want.Encode() {
					t.Error("only the language, reason, catalogue choices and quantities should return")
				}
				page := mustPage(t, b, back.RequestURI())
				reason := map[string]string{"en": trial.en, "da": trial.da}
				checkRepricedOrder(t, page, lang, reason[lang], launch)
				link := checkoutContactLink(t, page, map[string]string{"da": "Dansk", "en": "English"}[other])
				if !strings.HasSuffix(link, "#portal-order") {
					t.Error("the language switch lost the order review destination")
				}
				if !launch && strings.Contains(link, "pace-medium") {
					t.Error("the language switch restored a plan no longer offered")
				}
				checkRepricedOrder(t, mustPage(t, b, link), other, reason[other], launch)
				noOrders(t, b)
				if len(stripe.sessions()) != 0 {
					t.Fatal("a stale order started payment")
				}
			})
		}
	}
}

func checkRepricedOrder(t *testing.T, page, lang, reason string, keepPace bool) {
	t.Helper()
	form := workNativeForm(t, page, "orders")
	if form.Get("lang") != lang || !strings.Contains(page, reason) {
		t.Errorf("%s: missing explanation for the new price", lang)
	}
	if !strings.Contains(page, `<h2 id="portal-order" tabindex="-1">`) {
		t.Error("the order review heading must receive focus before the price change notice")
	}
	addons := []string{"language:2:1500", "statistics:1:75"}
	if keepPace {
		addons = append(addons, "pace-medium:1:1500")
	} else if form.Get("vat") != "eu-reverse:DE:DE123456789" {
		t.Error("the VAT treatment was not refreshed")
	}
	slices.Sort(form["addon"])
	slices.Sort(addons)
	if form.Has("launch") || form.Has("pace_early_start") != keepPace || !slices.Equal(form["addon"], addons) {
		t.Errorf("%s: the new review did not keep just the eligible choices", lang)
	}
	doc, err := xhtml.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	controls := serviceQuoteControls(doc)
	for _, field := range []string{"terms_accepted", "early_start", "pace_early_start"} {
		if field == "pace_early_start" && !keepPace {
			continue
		}
		input := controls[field]
		if len(input) != 1 || serviceQuoteAttr(input[0], "type") != "checkbox" ||
			!serviceQuoteHasAttr(input[0], "required") || serviceQuoteHasAttr(input[0], "checked") {
			t.Errorf("%s: the new review needs fresh consent for %s", lang, field)
		}
	}
}

// TestOrderPageAsksForMissingContactDetails covers #1709: the confirmation needs
// a name and email, and the invoice a country and address.
func TestOrderPageAsksForMissingContactDetails(t *testing.T) {
	const (
		noContact = `DELETE FROM portal_contacts`
		noBilling = `UPDATE portal_contacts SET billing_country='',cvr='',street='',zip='',city=''`
	)
	for _, trial := range []struct{ name, lang, change, revision, notice, link, button, refused string }{
		{"no details", "en", noContact, "0", "Before you can order, add your name, email, country and address.", "Add your details", ">Order with obligation to pay</button>", "Your order was not placed."},
		{"no details", "da", noContact, "0", "Udfyld navn, e-mail, land og adresse, før du kan bestille.", "Udfyld dine oplysninger", ">Bestil med betalingspligt</button>", "Ordren blev ikke afgivet."},
		{"name and email only", "en", noBilling, "1", "Before you can order, add your country and address.", "Add your details", ">Order with obligation to pay</button>", "Your order was not placed."},
		{"name and email only", "da", noBilling, "1", "Udfyld land og adresse, før du kan bestille.", "Udfyld dine oplysninger", ">Bestil med betalingspligt</button>", "Ordren blev ikke afgivet."},
	} {
		t.Run(trial.name+" "+trial.lang, func(t *testing.T) {
			b := billingFixture(t)
			orders := "/portal/requests/" + proposalRequestID + "/orders"
			choices := url.Values{"lang": {trial.lang}, "addon": {"language", "statistics"}, "units-language": {"2"}}
			stale := orderForm(t, b, trial.lang)
			stale["addon"] = []string{"language:2:1500", "statistics:1:75"}
			fixtureExec(t, b.pool, trial.change)

			page := orderPageText(t, b, choices.Encode())
			if !strings.Contains(page, trial.notice) || strings.Contains(page, trial.button) {
				t.Fatal("the order page does not ask for the missing details in place of the order button")
			}
			contact := checkoutContactLink(t, page, trial.link)

			// A page opened earlier still has the button. Its order is refused
			// before it is saved, and the customer keeps the chosen add-ons.
			stale.Set("csrf_token", b.csrf("/portal/contact"))
			status, _, headers := b.request(http.MethodPost, orders, stale, b.site.URL)
			back, err := url.Parse(headers.Get("Location"))
			if status != http.StatusSeeOther || err != nil || back.Path != "/portal/requests/"+proposalRequestID ||
				back.Query().Get("units-language") != "2" || len(back.Query()["addon"]) != 2 {
				t.Fatalf("an order without the details returned %d to %q", status, headers.Get("Location"))
			}
			if orders := fixtureOrderCount(t, b); orders != 0 {
				t.Fatalf("an order without the details was saved: %d", orders)
			}
			refused := orderPageText(t, b, back.RawQuery)
			if !strings.Contains(refused, trial.notice) || !strings.Contains(refused, trial.refused) {
				t.Fatal("the refused order does not say so and lead to the missing details")
			}

			form := contactForm(b.csrf(contact), trial.revision, "Fictional Client", "client@example.invalid", "")
			for name, value := range map[string]string{"lang": trial.lang, "country": "DK", "cvr": "", "street": "Testvej 1", "zip": "1000", "city": "Testby"} {
				form.Set(name, value)
			}
			status, _, headers = b.request(http.MethodPost, contact, form, b.site.URL)
			back, err = url.Parse(headers.Get("Location"))
			if status != http.StatusSeeOther || err != nil || back.Path != "/portal/requests/"+proposalRequestID {
				t.Fatalf("saving the details returned %d to %q", status, headers.Get("Location"))
			}
			page = orderPageText(t, b, back.RawQuery)
			if strings.Contains(page, trial.notice) || !strings.Contains(page, trial.button) ||
				!strings.Contains(page, `name="addon" value="language:2:1500"`) || !strings.Contains(page, `name="addon" value="statistics:1:75"`) {
				t.Fatal("the customer cannot order with the same add-ons after adding the details")
			}
			ready := checkoutFormFields(t, http.StatusOK, page, trial.lang)
			ready.Set("collection", "invoice")
			ready["addon"] = stale["addon"]
			if status, _, _ = b.request(http.MethodPost, orders, ready, b.site.URL); status != http.StatusSeeOther || fixtureOrderCount(t, b) != 1 {
				t.Fatalf("the completed customer could not order: %d", status)
			}
		})
	}
}

// A workspace the operator linked to a Numina contact can be outside Denmark and
// the EU, which only the saved country tells. It gives the same details as anyone else.
func TestOrderNeedsTheCountryOfALinkedNuminaContact(t *testing.T) {
	b := billingFixture(t)
	fixtureExec(t, b.pool, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES('private-client-key','fixture-linked')`)
	form := orderForm(t, b, "en")
	order := func() int {
		status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
		return status
	}
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',street='',zip='',city=''`)
	if page := orderPageText(t, b, "lang=en"); !strings.Contains(page, "Before you can order, add your country and address.") {
		t.Fatal("a linked customer was not asked for a country and address")
	}
	if page := orderPageText(t, b, "lang=da"); !strings.Contains(page, "Udfyld land og adresse, før du kan bestille.") {
		t.Fatal("en tilknyttet kunde blev ikke bedt om land og adresse")
	}
	if order(); fixtureOrderCount(t, b) != 0 {
		t.Fatal("a linked customer ordered without a country")
	}
	fixtureExec(t, b.pool, `DELETE FROM portal_contacts`)
	insertFixtureClientContact(t, b)
	if status := order(); status != http.StatusSeeOther || fixtureOrderCount(t, b) != 1 {
		t.Fatalf("a linked customer could not order with a country: %d", status)
	}
}

// TestHostingOfferNeedsItsScheduleBeforeSharing covers #1710 for the operator.
func TestHostingOfferNeedsItsScheduleBeforeSharing(t *testing.T) {
	b := sharingFixtureWithSchedule(t, false)
	path := "/portal/operator/requests/" + proposalRequestID
	for _, trial := range []struct{ lang, notice, followUp, share string }{
		{"en", "Complete the project processing schedule in both languages before sharing the offer.", "Update the offer", "Share version 1 for review"},
		{"da", "Udfyld projektets behandlingsbilag på begge sprog, før du deler tilbuddet.", "Opdater tilbuddet", "Del version 1 til gennemgang"},
	} {
		page := html.UnescapeString(mustPage(t, b, path+"?lang="+trial.lang))
		if !strings.Contains(page, trial.notice) || !strings.Contains(page, trial.followUp) || strings.Contains(page, trial.share) ||
			!strings.Contains(page, "reissue=1#processing-schedule") {
			t.Errorf("%s operator page does not say what the offer is missing", trial.lang)
		}
		share := visibilityForm(t, b, "0", "1", "1", "share")
		share.Set("lang", trial.lang)
		status, body, _ := b.request(http.MethodPost, path+"/proposal-visibility", share, b.site.URL)
		if status != http.StatusConflict || !strings.Contains(html.UnescapeString(body), trial.notice) {
			t.Errorf("%s share without a schedule returned %d", trial.lang, status)
		}
	}
	var shared int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_visibility`).Scan(&shared); err != nil || shared != 0 {
		t.Fatalf("the incomplete offer was shared %d times: %v", shared, err)
	}
	if page := mustPage(t, b, path+"?lang=en&reissue=1"); !strings.Contains(page, `<details class="offer-terms" open>`) {
		t.Error("the new draft hides the missing schedule in a closed section")
	}
	draft := proposalForm(t, b)
	addFixtureProcessingSchedule(draft)
	saveFixtureProposal(t, b, draft)
	saveVisibility(t, b, visibilityForm(t, b, "0", "2", "2", "share"))
}

// shareHostingOfferWithoutSchedule records an offer as releases before #1710 could share it.
func shareHostingOfferWithoutSchedule(t *testing.T) *browserFixture {
	t.Helper()
	b := sharingFixtureWithSchedule(t, false)
	fixtureExec(t, b.pool, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,operator_issuer,operator_subject)
 VALUES($1,'private-client-key',1,0,1,1,'share',$2,$3,'proposal-operator')`, proposalRequestID, secret(), b.f.issuer)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	return b
}

// acceptHostingOfferWithoutSchedule records a customer's acceptance of that offer.
func acceptHostingOfferWithoutSchedule(t *testing.T) *browserFixture {
	t.Helper()
	b := shareHostingOfferWithoutSchedule(t)
	quote, err := scanProposal(b.pool.QueryRow(t.Context(), `SELECT `+proposalColumns+` FROM portal_proposals p WHERE p.request_id=$1`, proposalRequestID))
	if err != nil {
		t.Fatal(err)
	}
	hash, err := proposalContentHash(quote)
	if err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash)
 VALUES($1,$2,'private-client-key',$3,'consent-client',$4,1,1,$5)`, secret(), proposalRequestID, b.f.issuer, secret(), hash)
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	insertFixtureClientContact(t, b)
	return b
}

// TestSharedHostingOfferWithoutScheduleSaysWhatHappensNext covers #1710 for
// offers shared, and possibly accepted, before the requirement.
func TestSharedHostingOfferWithoutScheduleSaysWhatHappensNext(t *testing.T) {
	notices := []struct{ lang, notice, action string }{
		{"en", "Devantler Tech needs to finish the data processing agreement in this proposal before you can order.", "Update the offer"},
		{"da", "Devantler Tech skal gøre databehandleraftalen i tilbuddet færdig, før du kan bestille.", "Opdater tilbuddet"},
	}
	check := func(t *testing.T, b *browserFixture) {
		t.Helper()
		for _, trial := range notices {
			page := orderPageText(t, b, "lang="+trial.lang)
			if strings.Count(page, trial.notice) != 1 || !strings.Contains(page, `href="mailto:ned@devantler.tech"`) ||
				strings.Contains(page, `name="terms_hash"`) {
				t.Errorf("%s customer is not told once what happens next", trial.lang)
			}
		}
		triageSignIn(t, b, "schedule-operator", "operator-workspace", "operator")
		for _, trial := range notices {
			list := html.UnescapeString(mustPage(t, b, "/portal/operator/requests?lang="+trial.lang))
			detail := html.UnescapeString(mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+trial.lang))
			if !strings.Contains(list, trial.action) || !strings.Contains(detail, trial.action) {
				t.Errorf("%s operator is not told that the offer needs an update", trial.lang)
			}
		}

		// The completed offer replaces the old one, and the customer can order it.
		saveFixtureProposal(t, b, proposalForm(t, b))
		saveVisibility(t, b, visibilityForm(t, b, "1", "2", "2", "share"))
		b.signOut()
		b.as("consent-client")
		b.finish(b.start())
		if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the customer could not accept the completed offer: %d", status)
		}
		placeInvoiceOrder(t, b)
		if fixtureOrderCount(t, b) != 1 {
			t.Fatal("the completed offer was not ordered")
		}
	}
	t.Run("shared", func(t *testing.T) {
		b := shareHostingOfferWithoutSchedule(t)
		status, body, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-review", acceptanceReviewForm(t, b), b.site.URL)
		if status != http.StatusOK || strings.Contains(body, `id="confirm-proposal"`) || !strings.Contains(body, notices[0].notice) {
			t.Errorf("the incomplete offer can still be accepted: %d", status)
		}
		review, err := b.svc.prepareProposalReview(t.Context(), authenticateExistingMember(t, b, "consent-client"), proposalRequestID)
		if err != nil {
			t.Fatal(err)
		}
		accept := url.Values{"csrf_token": {b.csrf("/portal/contact")}, "context_key": {review.Key}, "confirm": {"yes"}, "lang": {"en"}}
		status, body, _ = b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", accept, b.site.URL)
		var accepted int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_acceptances`).Scan(&accepted); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusConflict || !strings.Contains(body, notices[0].notice) || accepted != 0 {
			t.Errorf("a direct acceptance returned %d and saved %d records", status, accepted)
		}
		billingFlags(t, b, true)
		confirmationFixture(t, b)
		cardBillingFixture(t, b)
		cardFlags(t, b, true)
		if page := orderPageText(t, b, "lang=en"); !strings.Contains(page, notices[0].notice) || strings.Contains(page, `id="portal-order"`) {
			t.Error("an offer that cannot be ordered shows an empty payment section")
		}
		insertFixtureClientContact(t, b)
		cardFlags(t, b, false)
		check(t, b)
	})
	t.Run("accepted", func(t *testing.T) {
		check(t, acceptHostingOfferWithoutSchedule(t))
	})
}

// placeOlderInvoiceOrder leaves an order as releases before #1709 accepted it:
// from a customer without a country.
func placeOlderInvoiceOrder(t *testing.T, b *browserFixture) {
	t.Helper()
	placeInvoiceOrder(t, b)
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',cvr='',street='',zip='',city=''`)
}

// The company's own workspace needs no customer agreement, so its hosting offer
// is shared, accepted and listed without a schedule.
func TestCompanyHostingOfferNeedsNoSchedule(t *testing.T) {
	b := internalOrderWithProposal(t, operatorWorkspace, func(t *testing.T, b *browserFixture) url.Values {
		form := proposalForm(t, b)
		dropFixtureProcessingSchedule(form)
		return form
	})
	b.signOut()
	b.as("internal-test-operator")
	b.finish(b.start())
	for _, path := range []string{"/portal/operator/requests?lang=en", "/portal/operator/requests/" + proposalRequestID + "?lang=en"} {
		if page := mustPage(t, b, path); !strings.Contains(page, "Fictional order") || strings.Contains(page, "Update the offer") {
			t.Errorf("%s asks the operator to add a schedule to the company's own offer", path)
		}
	}
}
