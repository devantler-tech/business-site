package identity

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/devantler-tech/business-site/server/internal/vies"
	"github.com/justinas/nosurf"
)

// The operator's customer view is the customer's portal over a fictional store. It
// offers what the portal offers, so it has what the portal has. What a customer would
// meet outside the portal ends here: nothing is sent, charged or started.

const outsidePath = "/portal/preview/outside"

// isCustomerView reports whether s is the store behind the operator's customer view.
func (s *Foundation) isCustomerView() bool { return s != nil && s.previewAuthority != nil }

// customerWorkspacePicker describes navigation after the client route has loaded
// the session. The customer view's picker uses the fictional store.
func (b *browser) customerWorkspacePicker(ctx context.Context) bool {
	return !inCompanyWorkspace(ctx) && (b.foundation.isCustomerView() || b.signedInCustomer(ctx))
}

// sender is the portal's mail sender, or nil without one.
func (s *Foundation) sender() *mailer {
	if !s.isCustomerView() {
		return s.mail.Load()
	}
	if s.previewAuthority.sender() == nil {
		return nil
	}
	return &mailer{outsideMail{}}
}

// cardBilling is the portal's card path, or nil without one.
func (s *Foundation) cardBilling() *CardBilling {
	if !s.isCustomerView() {
		return s.cards.Load()
	}
	if s.previewAuthority.cardBilling() == nil {
		return nil
	}
	return &CardBilling{Stripe: outsideStripe{}, TaxRate: "txr_fictional", Now: time.Now}
}

// The practice checkout shows the same choices without using the real Stripe client.
func (s *Foundation) offersCardPace(ctx context.Context) bool {
	if s.isCustomerView() {
		return s.previewAuthority.cardPaceReady(ctx)
	}
	return s.cardPaceReady(ctx)
}

// invoiceBillingIsWithheld reports whether the portal withheld the invoice
// path. The customer view follows the portal, so it shows what a customer sees.
func (s *Foundation) invoiceBillingIsWithheld() bool {
	if s.isCustomerView() {
		return s.previewAuthority.invoiceBillingIsWithheld()
	}
	return s.invoiceBillingWithheld.Load()
}

// domainAddresses are what customers' domains point at, or nil. The customer view follows the portal.
func (s *Foundation) domainAddresses() []netip.Addr {
	if s.isCustomerView() {
		return s.previewAuthority.domainAddresses()
	}
	if addresses := s.hostedAddresses.Load(); addresses != nil {
		return *addresses
	}
	return nil
}

// billingContactReader supplies an isolated contact for the practice workspace.
func (s *Foundation) billingContactReader() BillingContactReader {
	if s.isCustomerView() {
		if s.previewAuthority.billingContactReader() == nil {
			return nil
		}
		return outsideBillingContact{s.pool}
	}
	if reader := s.billingContacts.Load(); reader != nil {
		return reader.BillingContactReader
	}
	return nil
}

const previewBillingContactID = "fictional-billing-contact"

// outsideBillingContact agrees with the practice workspace's own billing details.
type outsideBillingContact struct{ db queryRower }

func (c outsideBillingContact) GetContact(ctx context.Context, id string) (numina.Contact, error) {
	if id != previewBillingContactID {
		return numina.Contact{}, errOutside
	}
	country, number, err := billingRegion(ctx, c.db, previewWorkspace)
	if err != nil {
		return numina.Contact{}, errOutside
	}
	if !euCountry(country) {
		country = countryDenmark
	}
	return numina.Contact{ID: id, CountryCode: country, VATNumber: number}, nil
}

// previewContactEmail stands in for the verified address of a customer's account.
func (s *Foundation) previewContactEmail() string {
	if !s.isCustomerView() || s.previewAuthority.customers == nil {
		return ""
	}
	return "client@example.com"
}

// clientWorkspaceName provides the same workspace label throughout the client portal.
func (s *Foundation) clientWorkspaceName(ctx context.Context, p Principal, workspace, lang string) (string, error) {
	if p.isClientPreview() {
		return previewWorkspaceName(lang), nil
	}
	return workspaceDisplayName(ctx, s.pool, workspace)
}

func previewWorkspaceName(lang string) string {
	if lang == "da" {
		return "Arbejdsområde til test"
	}
	return "Demo workspace"
}

var errOutside = errors.New("the customer view reaches nothing outside the portal")

// outsideMail lets an order be confirmed. No worker reads the fictional outbox.
type outsideMail struct{}

func (outsideMail) Send(context.Context, mail.Message) error { return errOutside }

// outsideStripe answers the card path from inside the view. A Checkout leads to the
// view's own page instead of to Stripe.
type outsideStripe struct{}

func (outsideStripe) CreateCheckout(_ context.Context, _ string, checkout stripe.Checkout) (stripe.Session, error) {
	back, err := url.Parse(checkout.CancelURL)
	if err != nil {
		return stripe.Session{}, errOutside
	}
	root, _, found := strings.Cut(back.Path, "/requests/")
	if !found {
		return stripe.Session{}, errOutside
	}
	back.Path = root + strings.TrimPrefix(outsidePath, internalRoot)
	return stripe.Session{ID: "cs_fictional_" + secret(), URL: back.String(), ExpiresAt: time.Now().Add(24 * time.Hour).Unix()}, nil
}

func (outsideStripe) ExpireCheckout(context.Context, string) error { return nil }

func (outsideStripe) SaveReverseChargeCustomer(context.Context, string, string, stripe.ReverseChargeCustomer) (string, error) {
	return "cus_fictional", nil
}

func (outsideStripe) PaymentReferences(context.Context, string) ([]string, error) { return nil, nil }

func (outsideStripe) ListChargeRefunds(context.Context, string) ([]stripe.Refund, error) {
	return nil, errOutside
}

func (outsideStripe) CancelSubscriptionAt(_ context.Context, _ string, at time.Time) (time.Time, error) {
	return at, nil
}

func (outsideStripe) CancelSubscriptionNow(context.Context, string) (time.Time, error) {
	return time.Now(), nil
}

func (outsideStripe) GetInvoice(context.Context, string) (stripe.Invoice, error) {
	return stripe.Invoice{}, errOutside
}

func (outsideStripe) CheckoutInvoice(context.Context, string) (string, error) {
	return "", errOutside
}

func (outsideStripe) InvoicePDF(context.Context, stripe.Invoice) ([]byte, error) {
	return nil, errOutside
}

func (outsideStripe) GetTaxRate(context.Context, string) (stripe.TaxRate, error) {
	return stripe.TaxRate{Active: true, Inclusive: true, Percentage: 25}, nil
}

func (outsideStripe) RemoveSubscriptionAddon(context.Context, string, string) error { return nil }

// leadOutside ends a step that a customer takes outside the portal.
func (b *browser) leadOutside(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, outsidePath+"?lang="+language(r), http.StatusSeeOther)
}

// outside says where a customer would be now. The page holds nothing of anyone's.
func (b *browser) outside(w http.ResponseWriter, r *http.Request) {
	b.render(w, r, http.StatusOK, "preview-outside", "", nosurf.Token(r))
}

// openFictionalWorkspace opens the view's one workspace, which is open already.
func (b *browser) openFictionalWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := b.contactClient(w, r); !ok {
		return
	}
	if r.ParseForm() != nil || len(r.PostForm["workspace"]) != 1 || r.PostForm.Get("workspace") != previewWorkspace {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	b.csrf.RegenerateToken(w, r)
	http.Redirect(w, r, "/portal/?lang="+language(r), http.StatusSeeOther)
}

// outsideVAT confirms every VAT number, so the view reaches the reverse charge prices.
type outsideVAT struct{}

func (outsideVAT) Check(context.Context, string) (vies.Result, error) {
	return vies.Result{Valid: true, Name: "Example company"}, nil
}

// vatChecker is the portal's VAT number check, or nil without one.
func (s *Foundation) vatChecker() *vatChecks {
	if !s.isCustomerView() {
		return s.vatChecks.Load()
	}
	if s.previewAuthority.vatChecker() == nil {
		return nil
	}
	return &vatChecks{api: outsideVAT{}, known: map[string]vatAnswer{}}
}

// outsideProjectCode packs a fictional project, so the view reads no repository.
type outsideProjectCode struct{}

func (outsideProjectCode) Export(context.Context, string) ([]byte, string, error) {
	return exampleArchive("README.md")
}

func (outsideProjectCode) ExportWithWork(_ context.Context, _ string, paid []string, _ []int) ([]byte, string, []string, bool, error) {
	files := []string{"README.txt", "default/README.md"}
	var work []string
	if len(paid) > 0 {
		files = append(files, "unfinished/001/README.txt", "unfinished/001/files/README.md")
		work = []string{strings.Repeat("1", 40)}
	}
	data, revision, err := exampleArchive(files...)
	return data, revision, work, false, err
}

// cspell:words Eksempelprojekt
func exampleArchive(files ...string) ([]byte, string, error) {
	var archive bytes.Buffer
	pack := zip.NewWriter(&archive)
	for _, name := range files {
		file, err := pack.Create(name)
		if err != nil {
			return nil, "", err
		}
		label := "# Example project\n"
		if strings.HasSuffix(name, ".txt") {
			label = "Example project / Eksempelprojekt\n"
		}
		if _, err := file.Write([]byte(label)); err != nil {
			return nil, "", err
		}
	}
	if err := pack.Close(); err != nil {
		return nil, "", err
	}
	return archive.Bytes(), strings.Repeat("0", 40), nil
}

// projectCode is the portal's export of a project's code, or nil without one.
func (s *Foundation) projectCode() ProjectCode {
	if !s.isCustomerView() {
		return s.code
	}
	if s.previewAuthority.projectCode() == nil {
		return nil
	}
	return outsideProjectCode{}
}
