package identity

// cspell:words Vurder oplyst

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// billingDetails are what the customer enters for their Numina contact. Country
// is empty until answered, "DK", another EU country, or "other" for anywhere else.
// VATNumber is for a company in another EU country and starts with its prefix.
type billingDetails struct{ Country, CVR, VATNumber, Street, Zip, City string }

const (
	countryDenmark = "DK"
	countryOther   = "other"
)

// errBillingDetails is a contact form whose billing part needs correcting.
var errBillingDetails = errors.New("billing details are not valid")

var (
	danishZip = regexp.MustCompile(`^[0-9]{4}$`)
	danishCVR = regexp.MustCompile(`^[0-9]{8}$`)
	euVAT     = regexp.MustCompile(`^[A-Z]{2}[0-9A-Z+*]{2,12}$`)
)

// billingFields are the optional fields of the contact form, in display order.
var billingFields = []string{"country", "cvr", "street", "zip", "city"}

// parseBilling reads the billing part of a contact form. A form without it, such
// as one opened before a release, keeps the saved details.
func parseBilling(form url.Values, company string) (billingDetails, bool, error) {
	present := 0
	for _, key := range billingFields {
		if len(form[key]) == 1 {
			present++
		}
	}
	if present == 0 {
		return billingDetails{}, false, nil
	}
	b := billingInput(form)
	if present != len(billingFields) || len(billingErrors(b, company)) != 0 {
		return billingDetails{}, false, errBillingDetails
	}
	return b, true, nil
}

// billingInput tidies the typed billing details without judging them.
func billingInput(form url.Values) billingDetails {
	b := billingDetails{
		Country: form.Get("country"),
		CVR:     strings.ReplaceAll(form.Get("cvr"), " ", ""),
		Street:  strings.TrimSpace(form.Get("street")),
		Zip:     strings.TrimSpace(form.Get("zip")),
		City:    strings.TrimSpace(form.Get("city")),
	}
	if len(form["vat_number"]) == 1 {
		b.VATNumber = euVATNumber(b.Country, form.Get("vat_number"))
	}
	return b
}

// euVATNumber tidies a typed VAT number and adds the country prefix if it is missing.
// A number that starts with another EU country's prefix is left as it is, and refused.
func euVATNumber(country, typed string) string {
	number := strings.ToUpper(strings.NewReplacer(" ", "", ".", "", "-", "").Replace(typed))
	if country == "GR" {
		number = strings.TrimPrefix(number, "GR")
	}
	if number == "" || !euCountry(country) || slices.ContainsFunc(euCountries, func(c euCountryName) bool { return strings.HasPrefix(number, vatPrefix(c.Code)) }) {
		return number
	}
	return vatPrefix(country) + number
}

// parseInvoiceDelivery reads whether and where card invoices are emailed. A form
// without the choice keeps the saved one.
func parseInvoiceDelivery(form url.Values) (off bool, to string, given bool, err error) {
	choice, address := form["invoice_emails"], form["invoice_email"]
	if len(choice) == 0 && len(address) == 0 {
		return false, "", false, nil
	}
	if len(choice) != 1 || len(address) != 1 || (choice[0] != "yes" && choice[0] != "no") {
		return false, "", false, ErrDenied
	}
	to = mail.ReadableAddress(strings.TrimSpace(address[0]))
	if to != "" && !contactEmail(to) {
		return false, "", false, errBillingDetails
	}
	return choice[0] == "no", to, true, nil
}

// numinaChange is what the portal writes to a contact: the customer's name, email
// and address. Country, CVR and VAT number only fill a gap, so the operator's own stay,
// and a contact in a different country keeps its address.
func (b billingDetails) numinaChange(current numina.Contact, name, email string) numina.Contact {
	change := numina.Contact{Name: name}
	// Numina lists all of a contact's recipients in one comma-separated value, and
	// an update that names an email replaces them all.
	change.Email = email
	var recipients []string
	listed, corrected := false, false
	for known := range strings.SplitSeq(current.Email, ",") {
		known = strings.TrimSpace(known)
		if mail.SameAddress(known, email) {
			// An older contact can have a domain that Numina cannot send to.
			corrected = corrected || deliveryEmail(known) != known
			if listed {
				continue
			}
			listed, known = true, deliveryEmail(known)
		}
		recipients = append(recipients, known)
	}
	if corrected {
		change.Email = strings.Join(recipients, ",")
	} else if listed {
		change.Email = ""
	}
	if (b.Country != countryDenmark && !euCountry(b.Country)) || (current.CountryCode != "" && current.CountryCode != b.Country) {
		return change
	}
	change.Street, change.Zip, change.City = b.Street, b.Zip, b.City
	if current.CountryCode == "" {
		change.CountryCode = b.Country
	}
	if current.CVR == 0 {
		change.CVR = numina.CVR(b.CVR)
	}
	if current.VATNumber == "" {
		change.VATNumber = b.VATNumber
	}
	return change
}

// billingContactWriter is the part of the Numina client that prepares a contact.
type billingContactWriter interface {
	BillingContactReader
	billingContactDirectory
	CreateContact(ctx context.Context, key string, contact numina.Contact) (numina.Contact, error)
	UpdateContact(ctx context.Context, id string, change numina.Contact) error
}

func billingCountry(ctx context.Context, db queryRower, client string) (string, error) {
	var country string
	err := db.QueryRow(ctx, `SELECT coalesce((SELECT billing_country FROM portal_contacts WHERE client_id=$1),'')`, client).Scan(&country)
	return country, err
}

// danishCustomer requires Numina's country to be Denmark and the customer not to
// have answered that they are billed elsewhere.
func (s *Foundation) danishCustomer(ctx context.Context, db queryRower, api BillingContactReader, client, contactID string) (bool, error) {
	country, err := billingCountry(ctx, db, client)
	if err != nil {
		return false, errTriageStorage
	}
	if country != "" && country != countryDenmark {
		return false, nil
	}
	return danish(ctx, api, contactID)
}

// cardOffer decides whether checkout shows card payment, and the VAT treatment the
// order would get. The hold is empty, or names what stands in the way. The billing
// country is confirmed, or placing the order can confirm it from the customer's
// details. It reads Numina with the rules the order uses, so it does not offer what
// the order would refuse.
func (s *Foundation) cardOffer(ctx context.Context, p Principal) (saleVAT, string) {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return saleVAT{Treatment: vatDanish}, "country"
	}
	sale, err := s.saleFor(ctx, client)
	if err != nil {
		return sale, saleHold(err)
	}
	if !s.cardBillingReady(ctx) {
		return sale, "country"
	}
	if s.cardCountryConfirmed(ctx, s.pool, client, sale) || s.cardCountryPreparable(ctx, p, client, sale) {
		return sale, ""
	}
	if country, err := billingCountry(ctx, s.pool, client); err == nil && country == sale.contactCountry() {
		// The details are complete, but do not match the customer's contact in Numina.
		return sale, "unconfirmed"
	}
	if s.euSalesReady(ctx) {
		return sale, "details"
	}
	return sale, "country"
}

func (s *Foundation) cardCountryPreparable(ctx context.Context, p Principal, client string, sale saleVAT) bool {
	api, writable := s.billingContactReader().(billingContactWriter)
	if !writable {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	profile, err := readBillingProfile(check, s.pool, client)
	if err != nil || profile.Billing.Country != sale.contactCountry() {
		return false
	}
	contact, err := findNuminaContact(check, s.pool, api, client, &profile, s.signInEmail(check, p))
	if err != nil || check.Err() != nil || (contact.CountryCode != "" && contact.CountryCode != sale.contactCountry()) {
		return false
	}
	// A reverse charge contact must carry the verified number, or be able to get it.
	return !sale.Reverse() || sale.sameNumber(contact.VATNumber) || (contact.VATNumber == "" && profile.Billing.VATNumber == sale.Number)
}

type billingContactStore interface {
	queryRower
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// prepareBillingContact creates or completes a contact after the order checks.
// The card path passes its own transaction so the request stays locked without
// needing a second pool connection while checking and linking the contact.
func (s *Foundation) prepareBillingContact(
	ctx context.Context,
	db billingContactStore,
	p Principal,
	client, collection string,
	sale saleVAT,
) error {
	api, writable := s.billingContactReader().(billingContactWriter)
	if !writable {
		return nil
	}
	country, err := billingCountry(ctx, db, client)
	if err != nil {
		return err
	}
	if country != countryDenmark && !euCountry(country) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ready := func(ctx context.Context) bool { return s.pathReady(collection)(ctx) && s.saleOpen(ctx, sale) }
	_, err = numinaContact(ctx, db, api, client, func(b billingDetails) bool { return sale.matches(b.Country, b.VATNumber) }, ready, s.signInEmail(ctx, p))
	return err
}

// prepareCardOrderContact uses a savepoint so a failed contact write does not
// poison the order transaction. A card order still needs a confirmed country.
func (s *Foundation) prepareCardOrderContact(ctx context.Context, tx pgx.Tx, p Principal, client string, sale saleVAT) error {
	if _, writable := s.billingContactReader().(billingContactWriter); writable {
		contactWrite, err := tx.Begin(ctx)
		if err != nil {
			return errTriageStorage
		}
		if err := s.prepareBillingContact(ctx, contactWrite, p, client, "card", sale); err != nil {
			logOrderContactError("card", err)
			if err := contactWrite.Rollback(ctx); err != nil {
				return errTriageStorage
			}
		} else if err := contactWrite.Commit(ctx); err != nil {
			return errTriageStorage
		}
	}
	if !s.cardCountryConfirmed(ctx, tx, client, sale) {
		return ErrDenied
	}
	return nil
}

func logOrderContactError(collection string, err error) {
	if err != nil {
		log.Printf("portal: the billing contact for a new %s order is not ready in Numina: %v", collection, err)
	}
}

// signInEmail looks up the address the customer's sign-in has verified.
func (s *Foundation) signInEmail(ctx context.Context, p Principal) func() string {
	return func() string { return s.suggestedContactEmail(ctx, p) }
}

// customerNumber marks the contact the portal creates for a workspace, so the
// portal knows it again when Numina's reply was lost.
func customerNumber(client string) string {
	return "P-" + strings.ToUpper(hex.EncodeToString(digest("numina-contact\n" + client))[:12])
}

// billingProfile is the saved contact profile as Numina and Stripe get it.
type billingProfile struct {
	Name, Attn, Email string
	EmailVerified     bool
	Billing           billingDetails
}

func readBillingProfile(ctx context.Context, db queryRower, client string) (billingProfile, error) {
	var p billingProfile
	var company string
	err := db.QueryRow(ctx, `SELECT name,email,email_verified,company,billing_country,cvr,vat_number,street,zip,city FROM portal_contacts WHERE client_id=$1`, client).
		Scan(&p.Name, &p.Email, &p.EmailVerified, &company, &p.Billing.Country, &p.Billing.CVR, &p.Billing.VATNumber, &p.Billing.Street, &p.Billing.Zip, &p.Billing.City)
	if errors.Is(err, pgx.ErrNoRows) {
		// Without contact details there is nobody to invoice yet.
		return p, errChargeHeld
	}
	if err != nil {
		return p, errTriageStorage
	}
	if company != "" {
		p.Name, p.Attn = company, p.Name
	}
	p.Email = deliveryEmail(p.Email)
	return p, nil
}

// findNuminaContact returns the client's linked contact, the one the portal
// created for them, an existing one with their email address, or none. It leaves
// these to the operator: two contacts with the address, a contact of another
// workspace, and one whose address the customer's sign-in has not verified,
// because it can belong to someone else. A CVR or VAT number that a different contact has
// also stops a new link. A contact already linked keeps working without it.
func findNuminaContact(ctx context.Context, db queryRower, api billingContactWriter, client string, profile *billingProfile, signInEmail func() string) (numina.Contact, error) {
	var none, found numina.Contact
	var linked string
	err := db.QueryRow(ctx, `SELECT coalesce((SELECT contact_id FROM portal_numina_contacts WHERE client_id=$1),'')`, client).Scan(&linked)
	if err != nil {
		return none, errTriageStorage
	}
	cvr, vat := numina.CVR(profile.Billing.CVR), profile.Billing.VATNumber
	if linked != "" {
		if found, err = api.GetContact(ctx, linked); err != nil {
			return none, err
		}
		if found.ID != linked {
			return none, errors.New("numina: another contact was returned")
		}
		if (cvr == 0 || found.CVR != 0) && (vat == "" || found.VATNumber != "") {
			return found, nil
		}
	}
	all, err := api.ListContacts(ctx)
	if err != nil {
		return none, err
	}
	if linked == "" {
		if found, err = matchNuminaContact(ctx, db, all, client, *profile, signInEmail); err != nil {
			return none, err
		}
	}
	if found.CVR == 0 && cvr != 0 && slices.ContainsFunc(all, func(c numina.Contact) bool { return c.CVR == cvr && c.ID != found.ID }) {
		if linked == "" {
			return none, errChargeHeld
		}
		profile.Billing.CVR = ""
	}
	if found.VATNumber == "" && vat != "" && slices.ContainsFunc(all, func(c numina.Contact) bool { return c.ID != found.ID && profile.Billing.sameVATNumber(c) }) {
		if linked == "" {
			return none, errChargeHeld
		}
		profile.Billing.VATNumber = ""
	}
	return found, nil
}

// sameVATNumber finds the number however the operator typed it. Without the prefix
// it only counts for a contact in the same country, or in none.
func (b billingDetails) sameVATNumber(c numina.Contact) bool {
	return (saleVAT{Country: b.Country, Number: b.VATNumber}).sameNumber(c.VATNumber) && (c.CountryCode == "" || c.CountryCode == b.Country)
}

// matchNuminaContact picks a workspace's contact when none is linked yet.
func matchNuminaContact(ctx context.Context, db queryRower, all []numina.Contact, client string, profile billingProfile, signInEmail func() string) (numina.Contact, error) {
	var none numina.Contact
	own := slices.IndexFunc(all, func(c numina.Contact) bool { return c.ID != "" && c.CustomerNumber == customerNumber(client) })
	if own >= 0 {
		return all[own], nil
	}
	id, err := uniqueBillingContactID(all, profile.Email)
	if err != nil || id == "" {
		return none, err
	}
	var taken bool
	if err = db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM portal_numina_contacts WHERE contact_id=$1)`, id).Scan(&taken); err != nil {
		return none, errTriageStorage
	}
	if taken || (!profile.EmailVerified && (signInEmail == nil || !mail.SameAddress(signInEmail(), profile.Email))) {
		return none, errChargeHeld
	}
	return all[slices.IndexFunc(all, func(c numina.Contact) bool { return c.ID == id })], nil
}

// errDetailsNotPermitted means the saved details are not the ones the caller decided on.
var errDetailsNotPermitted = errors.New("the billing details may not be sent to Numina")

// numinaContact returns the client's Numina contact, creating or completing it
// from the saved contact profile. It writes nothing when permits refuses the very
// details it would send, because the customer can change them at any time.
func numinaContact(ctx context.Context, db billingContactStore, api billingContactWriter, client string, permits func(billingDetails) bool, ready func(context.Context) bool, signInEmail func() string) (string, error) {
	profile, err := readBillingProfile(ctx, db, client)
	if err != nil {
		return "", err
	}
	if !permits(profile.Billing) {
		return "", errDetailsNotPermitted
	}
	contact, err := findNuminaContact(ctx, db, api, client, &profile, signInEmail)
	if err != nil {
		return "", err
	}
	if !ready(ctx) {
		return "", errBillingPaused
	}
	change := profile.Billing.numinaChange(contact, profile.Name, profile.Email)
	created := contact.ID == ""
	if created {
		change.AttnPerson, change.CustomerNumber = profile.Attn, customerNumber(client)
		if contact, err = api.CreateContact(ctx, contactKey(client, change), change); err != nil {
			return "", heldOnConflict(err)
		}
		if contact.ID == "" {
			return "", errors.New("numina: created contact has no id")
		}
	}
	if _, err = db.Exec(ctx, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES($1,$2) ON CONFLICT(client_id) DO NOTHING`, client, contact.ID); err != nil {
		return "", errTriageStorage
	}
	// A workspace link can win while this is talking to Numina. Keep the recorded
	// contact even if our insert lost that race.
	var id string
	if err = db.QueryRow(ctx, `SELECT contact_id FROM portal_numina_contacts WHERE client_id=$1`, client).Scan(&id); err != nil {
		return "", errTriageStorage
	}
	if created || id != contact.ID {
		return id, nil
	}
	return id, heldOnConflict(api.UpdateContact(ctx, id, change))
}

// heldOnConflict leaves details that clash with another contact to the operator.
// Numina also answers 409 while an identical creation is still running, and that
// one is worth another try.
func heldOnConflict(err error) error {
	var refused *numina.Error
	if errors.As(err, &refused) && refused.Status == http.StatusConflict && refused.Code != "idempotency_key_in_use" {
		return errChargeHeld
	}
	return err
}

// contactKey is stable for one client and one set of details, so a repeated
// creation returns the first contact, and changed details are a new request.
func contactKey(client string, contact numina.Contact) string {
	return "portal-contact-" + hex.EncodeToString(digest(fmt.Sprintf("%s\n%+v", client, contact)))
}

// readRequestCountry names the billing country of the request's customer for an
// operator who is about to share an offer. The operator is checked before and after the read.
func (s *Foundation) readRequestCountry(ctx context.Context, p Principal, id, lang string) (string, error) {
	if err := s.proposalOperator(ctx, p); err != nil {
		return "", err
	}
	var country string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(c.billing_country,'') FROM portal_requests q LEFT JOIN portal_contacts c ON c.client_id=q.client_id WHERE q.id=$1`, id).Scan(&country)
	if err != nil {
		return "", errTriageStorage
	}
	if err := s.proposalOperator(ctx, p); err != nil {
		return "", err
	}
	da := lang == "da"
	switch {
	case country == countryDenmark && da:
		return "Danmark", nil
	case country == countryDenmark:
		return "Denmark", nil
	case country == countryOther && da:
		return "Uden for Danmark og EU. Vurder projektet, før du deler et tilbud.", nil
	case country == countryOther:
		return "Outside Denmark and the EU. Assess the project before you share an offer.", nil
	}
	for _, c := range euCountries {
		if c.Code == country {
			return c.Name(lang), nil
		}
	}
	if da {
		return "Ikke oplyst endnu", nil
	}
	return "Not given yet", nil
}
