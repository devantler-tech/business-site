package identity

// cspell:words fristen regnes aftalegrundlag betingelser betalingsvejledningen trin ordresiden

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/webapp"
	"github.com/jackc/pgx/v5/pgxpool"
)

const fixtureTermsEN = "Project terms\n\nWithdrawal form\nTo: Devantler Tech, Example Road 1, 1234 Exampletown, ned@devantler.tech\nI/We withdraw from the following service:"
const fixtureTermsDA = "Handelsbetingelser\n\nStandardfortrydelsesformular\nTil: Devantler Tech, Example Road 1, 1234 Exampletown, ned@devantler.tech\nJeg/vi ønsker at fortryde følgende tjenesteydelse:"

func checkoutFixtureTerms(english, danish string, pace bool) webapp.TermsSnapshot {
	return webapp.TermsSnapshot{
		Text: [2]string{english, danish}, PaceOffer: pace,
		ProcessingAgreement: webapp.ProcessingAgreement{
			Version: "fixture-1",
			Text:    [2]string{"Fictional processing agreement.", "Aftale til test."},
		},
	}
}

// fakeMailer records what the portal sends and can refuse it.
type fakeMailer struct {
	mu   sync.Mutex
	sent []mail.Message
	fail bool
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("mail: server unreachable")
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMailer) messages() []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mail.Message(nil), f.sent...)
}

func mailFixture(t *testing.T, b *browserFixture) *fakeMailer {
	t.Helper()
	m := &fakeMailer{}
	if err := b.svc.EnableMail(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func confirmationFixture(t *testing.T, b *browserFixture) {
	t.Helper()
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, false)); err != nil {
		t.Fatal(err)
	}
	mailFixture(t, b)
}

func deliverFixtureMail(t *testing.T, b *browserFixture, m *fakeMailer) []mail.Message {
	t.Helper()
	if err := b.svc.EnableMail(m); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	return m.messages()
}

// TestOrderAndWithdrawalAreConfirmedByEmail queues the order's confirmation
// (Consumer Contracts Act, section 13) and the withdrawal's receipt (section
// 20 a) with what causes them, in the client's language, and sends each once.
func TestOrderAndWithdrawalAreConfirmedByEmail(t *testing.T) {
	b := billingFixture(t)
	m := mailFixture(t, b)
	config := b.pool.Config()
	config.MaxConns, config.MinConns, config.MinIdleConns = 1, 0, 0
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	dispatcher := New(pool, b.svc.broker, b.svc.flags)
	if err := dispatcher.EnableMail(m); err != nil {
		t.Fatal(err)
	}
	dispatch := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		return dispatcher.SendQueuedMail(ctx)
	}
	f := orderForm(t, b, "da")
	f.Set("early_start", "yes")
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("order refused: %d", status)
	}
	m.fail = true
	if err := dispatch(); err == nil || len(m.messages()) != 0 {
		t.Fatal("a refused email counted as sent")
	}
	m.fail = false
	// Closing the portal stops delivery; reopening it resumes.
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing"), []any{false, true, true, true, true, true, true})
	if err := dispatch(); err != nil || len(m.messages()) != 0 {
		t.Fatal("mail was sent with the portal closed", err)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_mail_retries SET retry_at=clock_timestamp()-interval '1 second'`)
	billingFlags(t, b, true)
	for range 2 {
		if err := dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	sent := m.messages()
	order := orderID(t, b)
	var deliverables string
	if err := b.pool.QueryRow(t.Context(), `SELECT deliverables FROM portal_proposals ORDER BY version DESC LIMIT 1`).Scan(&deliverables); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].To != "client@example.invalid" || sent[0].Subject != "Ordrebekræftelse fra Devantler Tech" {
		t.Fatalf("order confirmation not sent once to the client: %+v", sent)
	}
	for _, want := range []string{fixtureTermsDA, "Ordre: " + order, "Leverancer:\n" + deliverables, "Engangspris: 2.995 DKK", "Månedspris: 99 DKK", "Betaling: faktura", "Du bad om, at arbejdet begynder inden fortrydelsesfristens udløb", "regnes fristen fra den dag, du modtager dem", "ned@devantler.tech", "CVR 46830385"} {
		if !strings.Contains(sent[0].Body, want) {
			t.Errorf("confirmation lacks %q:\n%s", want, sent[0].Body)
		}
	}
	w := withdrawalForm(t, b, "en")
	if status, _, _ := b.request("POST", withdrawalPath, w, b.site.URL); status != 303 {
		t.Fatalf("withdrawal refused: %d", status)
	}
	if err := dispatch(); err != nil {
		t.Fatal(err)
	}
	if sent = m.messages(); len(sent) != 2 || sent[1].Subject != "Receipt for your withdrawal" || !strings.Contains(sent[1].Body, "We have received your withdrawal from order "+order) || !strings.Contains(sent[1].Body, "You pay for the work done until you withdrew") {
		t.Fatalf("withdrawal receipt not sent: %+v", sent)
	}
	if status, _, _ := b.request("POST", withdrawalPath, w, b.site.URL); status != 303 {
		t.Fatalf("repeated withdrawal refused: %d", status)
	}
	if err := dispatch(); err != nil || len(m.messages()) != 2 {
		t.Fatal("a repeated withdrawal sent a second receipt", err)
	}
	_, body, _ := operatorOrderForm(t, b, "mail-operator")
	if !strings.Contains(body, "Order confirmation: sent ") || !strings.Contains(body, "Withdrawal receipt: sent ") || !strings.Contains(body, "The portal emails the client a receipt") {
		t.Fatal("the operator page does not show the emails")
	}
}

func TestOrderConfirmationSummarizesOrderAndLinksToPortal(t *testing.T) {
	for _, trial := range []struct {
		lang, terms, materials string
		sections               []string
	}{
		{"en", fixtureTermsEN, "Add your logo, text and photos on the order page.", []string{
			"Your order is confirmed", "Payment and next steps", "Payment: invoice. Payment instructions come with the invoice.",
			"Prices", "What you ordered", "Start and withdrawal", "Agreement record", "Agreement terms and model withdrawal form",
		}},
		{"da", fixtureTermsDA, "Gem logo, tekst og billeder på ordresiden.", []string{
			"Din ordre er bekræftet", "Betaling og næste trin", "Betaling: faktura. Betalingsvejledningen følger med fakturaen.",
			"Priser", "Det har du bestilt", "Opstart og fortrydelse", "Aftalegrundlag", "Betingelser og standardfortrydelsesformular",
		}},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := billingFixture(t)
			fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET product='website' WHERE id=$1`, proposalRequestID)
			setWebsiteMaterialsFlags(t, b, true)
			path := "/portal/requests/" + proposalRequestID
			if status, _, _ := b.request(http.MethodPost, path+"/orders", orderForm(t, b, trial.lang), b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("order refused: %d", status)
			}
			messages := deliverFixtureMail(t, b, &fakeMailer{})
			if len(messages) != 1 {
				t.Fatalf("got %d confirmations, want one", len(messages))
			}
			body := messages[0].Body
			remaining := "\n" + body
			for _, section := range trial.sections {
				_, rest, found := strings.Cut(remaining, "\n"+section+"\n")
				if !found {
					t.Fatalf("confirmation section %q is missing or out of order", section)
				}
				remaining = "\n" + rest
			}
			summary, agreement, _ := strings.Cut(body, "\n"+trial.sections[6]+"\n")
			if !strings.Contains(remaining, trial.terms) || !strings.Contains(agreement, "SHA256:") || strings.Contains(summary, "SHA256:") {
				t.Fatal("the agreement appendix is missing or technical references precede the order details")
			}
			if !strings.Contains(summary, trial.materials) {
				t.Fatal("the confirmation does not tell the customer where to add website materials")
			}
			link := regexp.MustCompile(regexp.QuoteMeta(b.site.URL) + `/portal[^\s)]*`).FindString(body)
			entry, err := url.Parse(link)
			if err != nil || link == "" {
				t.Fatal("confirmation is missing its portal link")
			}

			b.signOut()
			status, _, headers := b.request(http.MethodGet, entry.RequestURI(), nil, "")
			if status != http.StatusSeeOther || !strings.HasPrefix(headers.Get("Location"), b.broker.URL+"/") {
				t.Fatalf("the link did not start shared sign-in when signed out: %d", status)
			}
			callback := b.authorize(headers.Get("Location"))
			status, _, headers = b.request(http.MethodGet, callback, nil, "")
			if status != http.StatusSeeOther || headers.Get("Location") != path+"?lang="+trial.lang {
				t.Fatalf("sign-in did not open the order in %s: %d, %s", trial.lang, status, headers.Get("Location"))
			}
			order := regexp.MustCompile(`(?m)^(?:Order|Ordre): (\S+)$`).FindStringSubmatch(body)
			status, page, _ := b.request(http.MethodGet, headers.Get("Location"), nil, "")
			if status != http.StatusOK || order == nil || !strings.Contains(page, order[1]) {
				t.Fatalf("the link did not show the confirmed order: %d", status)
			}
			if !strings.Contains(page, `href="`+websiteMaterialsPath+"?lang="+trial.lang+`"`) {
				t.Fatal("the confirmed order does not link to website materials")
			}
			// A customer who is already signed in goes straight to the order.
			if status, _, headers = b.request(http.MethodGet, entry.RequestURI(), nil, ""); status != http.StatusSeeOther || headers.Get("Location") != path+"?lang="+trial.lang {
				t.Fatalf("the link did not open the order when signed in: %d, %s", status, headers.Get("Location"))
			}
			_ = withdrawalForm(t, b, trial.lang)
		})
	}
}

// An order must not bind when there is nowhere to send its durable confirmation.
func TestOrderWithoutContactDoesNotBind(t *testing.T) {
	b := billingFixture(t)
	m := mailFixture(t, b)
	f := orderForm(t, b, "en")
	if _, err := migrationDB(t).Exec(t.Context(), `DELETE FROM portal_contacts`); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("order without confirmation contact was not refused: %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(m.messages()) != 0 {
		t.Fatal("an email was sent without a contact address", err)
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders)+(SELECT count(*) FROM portal_mail_outbox)+(SELECT count(*) FROM portal_launch_places)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("a refused confirmation left an order, mail or launch place", err)
	}
	if err := (&Foundation{}).SendQueuedMail(t.Context()); err == nil {
		t.Fatal("sending without a sender did not fail")
	}
}

func TestOrderConfirmationRetainsOriginalAgreementOnRetry(t *testing.T) {
	b := billingFixture(t)
	m := mailFixture(t, b)
	f := orderForm(t, b, "en")
	path := "/portal/requests/" + proposalRequestID + "/orders"
	if status, _, _ := b.request("POST", path, f, b.site.URL); status != 303 {
		t.Fatalf("order refused: %d", status)
	}
	var original, acceptance string
	var version int
	if err := b.pool.QueryRow(t.Context(), `SELECT m.body,a.id,a.proposal_version FROM portal_mail_outbox m JOIN portal_orders o ON o.id=m.order_id JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id`).Scan(&original, &acceptance, &version); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fixtureTermsEN, "Acceptance: " + acceptance, fmt.Sprintf("Proposal version: %d", version), "Agreement terms SHA256: " + f.Get("terms_hash")} {
		if !strings.Contains(original, want) {
			t.Error("confirmation omitted its frozen agreement or acceptance identity")
		}
	}
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN+"\nReplacement terms", fixtureTermsDA, false)); err != nil {
		t.Fatal(err)
	}
	if _, err := migrationDB(t).Exec(t.Context(), `DELETE FROM portal_contacts`); err != nil {
		t.Fatal(err)
	}
	// A changed release, removed contact and missing sender cannot replace or
	// invalidate the original successful order's idempotent acknowledgement.
	b.svc.mail.Store(nil)
	if status, _, _ := b.request("POST", path, f, b.site.URL); status != 303 {
		t.Fatalf("original order retry rebound to new prerequisites: %d", status)
	}
	sent := deliverFixtureMail(t, b, m)
	if len(sent) != 1 || sent[0].Body != original || sent[0].To != "client@example.invalid" {
		t.Fatal("retry replaced, duplicated or redirected the original confirmation")
	}
}

func TestOrderConfirmationRetainsThePublishedCompanyPhone(t *testing.T) {
	const company = `<address data-company-address data-pagefind-ignore><span>__BUSINESS_ADDRESS_LINE_1__</span><span>__BUSINESS_ADDRESS_LINE_2__</span></address>`
	const phone = `<a data-company-phone href="tel:+4500000000">+45 00 00 00 00</a>`
	source := fstest.MapFS{
		"index.html":            {Data: []byte("home")},
		"da/index.html":         {Data: []byte("dansk")},
		"company/index.html":    {Data: []byte(company + phone)},
		"da/company/index.html": {Data: []byte(company + phone)},
		"terms/index.html":      {Data: []byte(`<main data-legal-page="terms"><p>To: [postal address on the company information page]</p></main>`)},
		"da/terms/index.html":   {Data: []byte(`<main data-legal-page="terms"><p>Til: [postadressen under virksomhedsoplysninger]</p></main>`)},
	}
	artifact, err := webapp.Load(source)
	if err != nil {
		t.Fatal(err)
	}
	served, err := artifact.WithCompanyDisclosure("Example Road 1\n1234 Exampletown")
	if err != nil {
		t.Fatal(err)
	}
	terms, err := served.OrderTerms()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ lang, line string }{
		{"en", "Phone: +45 00 00 00 00"},
		{"da", "Telefon: +45 00 00 00 00"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			b := billingFixture(t)
			m := mailFixture(t, b)
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(terms.Text[0], terms.Text[1], terms.PaceOffer)); err != nil {
				t.Fatal(err)
			}
			form, checkout := orderFormFields(t, b, tc.lang)
			if !strings.Contains(html.UnescapeString(checkout), tc.line) {
				t.Error("the agreement shown before ordering omits the published company phone")
			}
			form.Set("collection", "invoice")
			path := "/portal/requests/" + proposalRequestID + "/orders"
			if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("placing the order returned %d", status)
			}
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, false)); err != nil {
				t.Fatal(err)
			}
			if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("retrying the order returned %d", status)
			}
			if sent := deliverFixtureMail(t, b, m); len(sent) != 1 || !strings.Contains(sent[0].Body, tc.line) {
				t.Error("retry did not retain the original company phone in the confirmation")
			}
		})
	}
}

func TestNewOrderRefusesMissingConfirmationPrerequisites(t *testing.T) {
	for _, missing := range []string{"terms", "sender"} {
		t.Run(missing, func(t *testing.T) {
			b := billingFixture(t)
			f := orderForm(t, b, "en")
			if missing == "terms" {
				b.svc.orderTerms.Store(nil)
			} else {
				b.svc.mail.Store(nil)
			}
			if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 503 {
				t.Fatalf("order bound without %s: %d", missing, status)
			}
			var count int
			if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders)+(SELECT count(*) FROM portal_mail_outbox)+(SELECT count(*) FROM portal_launch_places)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("refused confirmation left durable side effects", err)
			}
		})
	}
}

func TestNewOrderRequiresTheTermsShownToTheClient(t *testing.T) {
	b := billingFixture(t)
	f := orderForm(t, b, "en")
	path := "/portal/requests/" + proposalRequestID + "/orders"
	originalHash := f.Get("terms_hash")
	for _, hash := range []string{"", strings.Repeat("0", 64)} {
		f.Set("terms_hash", hash)
		if status, _, _ := b.request("POST", path, f, b.site.URL); status != 409 {
			t.Fatalf("missing/forged agreement revision accepted: %d", status)
		}
	}
	f.Set("terms_hash", originalHash)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN+"\nReviewed replacement terms", fixtureTermsDA, false)); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request("POST", path, f, b.site.URL); status != 409 {
		t.Fatalf("stale agreement revision accepted: %d", status)
	}
	fresh := orderForm(t, b, "en")
	if fresh.Get("terms_hash") == f.Get("terms_hash") {
		t.Fatal("new terms retained the old agreement revision")
	}
	if status, _, _ := b.request("POST", path, fresh, b.site.URL); status != 303 {
		t.Fatalf("fresh agreement refused: %d", status)
	}
}

func TestWithdrawalRetainsReceiptWithoutCurrentContact(t *testing.T) {
	b := billingFixture(t)
	m := mailFixture(t, b)
	placeInvoiceOrder(t, b)
	if _, err := migrationDB(t).Exec(t.Context(), `DELETE FROM portal_contacts`); err != nil {
		t.Fatal(err)
	}
	b.svc.orderTerms.Store(nil)
	b.svc.mail.Store(nil)
	if status, _, _ := b.request("POST", withdrawalPath, withdrawalForm(t, b, "en"), b.site.URL); status != 303 {
		t.Fatalf("withdrawal depended on new-order prerequisites: %d", status)
	}
	sent := deliverFixtureMail(t, b, m)
	if len(sent) != 2 || sent[1].Subject != "Receipt for your withdrawal" || sent[1].To != "client@example.invalid" {
		t.Fatal("withdrawal lost its receipt after the contact changed")
	}
}
