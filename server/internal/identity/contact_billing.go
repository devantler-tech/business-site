package identity

import (
	"context"
	"errors"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// billingDetails are what the customer enters for their Numina contact. Country
// is empty until answered, "DK", or "other" for anywhere else.
type billingDetails struct{ Country, CVR, Street, Zip, City string }

const (
	countryDenmark = "DK"
	countryOther   = "other"
)

// errBillingDetails is a contact form whose billing part needs correcting.
var errBillingDetails = errors.New("billing details are not valid")

var (
	danishZip = regexp.MustCompile(`^[0-9]{4}$`)
	danishCVR = regexp.MustCompile(`^[0-9]{8}$`)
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
	b := billingDetails{
		Country: form.Get("country"),
		CVR:     strings.ReplaceAll(form.Get("cvr"), " ", ""),
		Street:  strings.TrimSpace(form.Get("street")),
		Zip:     strings.TrimSpace(form.Get("zip")),
		City:    strings.TrimSpace(form.Get("city")),
	}
	danish := b.Country == countryDenmark
	if present != len(billingFields) || (!danish && b.Country != "" && b.Country != countryOther) ||
		!contactText(b.Street, 160, danish) || !contactText(b.Zip, 16, danish) || !contactText(b.City, 80, danish) ||
		(danish && !danishZip.MatchString(b.Zip)) ||
		(b.CVR != "" && (!danish || company == "" || !danishCVR.MatchString(b.CVR))) {
		return billingDetails{}, false, errBillingDetails
	}
	return b, true, nil
}

// numinaChange is what the portal writes to a contact: the customer's name, email
// and address. Country and CVR only fill a gap, so the operator's own stay.
func (b billingDetails) numinaChange(current numina.Contact, name, email string) numina.Contact {
	change := numina.Contact{Name: name, Email: email}
	if b.Country != countryDenmark {
		return change
	}
	change.Street, change.Zip, change.City = b.Street, b.Zip, b.City
	if current.CountryCode == "" {
		change.CountryCode = countryDenmark
	}
	if current.CVR == 0 {
		change.CVR = numina.CVR(b.CVR)
	}
	return change
}

// billingStore is a pool or the transaction that places the order.
type billingStore interface {
	queryRower
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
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
	if country == countryOther {
		return false, nil
	}
	return danish(ctx, api, contactID)
}

// cardCountryOffered decides whether checkout shows card payment: the country is
// confirmed, or placing the order can confirm it from the customer's details.
func (s *Foundation) cardCountryOffered(ctx context.Context, p Principal) bool {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return false
	}
	api, writable := s.billingContactReader().(billingContactWriter)
	if !writable {
		return s.cardCountryConfirmed(ctx, s.pool, client)
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	country, err := billingCountry(check, s.pool, client)
	if err != nil || country == countryOther {
		return false
	}
	var contactID string
	err = s.pool.QueryRow(check, `SELECT coalesce((SELECT contact_id FROM portal_numina_contacts WHERE client_id=$1),'')`, client).Scan(&contactID)
	if err != nil {
		return false
	}
	if contactID == "" {
		return country == countryDenmark
	}
	contact, err := api.GetContact(check, contactID)
	return err == nil && check.Err() == nil && contact.ID == contactID &&
		(contact.CountryCode == countryDenmark || contact.CountryCode == "" && country == countryDenmark)
}

// ensureCardCountry confirms the country for a card order, creating or completing
// the customer's Numina contact first when their details say Denmark. The link is
// written in the order's transaction. If that fails, the next try finds the same
// contact through its creation key.
func (s *Foundation) ensureCardCountry(ctx context.Context, tx pgx.Tx, p Principal, client string) bool {
	if s.cardCountryConfirmed(ctx, tx, client) {
		return true
	}
	api, writable := s.billingContactReader().(billingContactWriter)
	country, err := billingCountry(ctx, tx, client)
	if !writable || err != nil || country != countryDenmark {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// An existing contact can belong to someone else who uses that address, so the
	// customer may only take it over with an address their sign-in has verified.
	mayReuse := func(email string) bool {
		var verified bool
		if tx.QueryRow(ctx, `SELECT email_verified FROM portal_contacts WHERE client_id=$1`, client).Scan(&verified) != nil {
			return false
		}
		return verified || strings.EqualFold(s.suggestedContactEmail(ctx, p), email)
	}
	if _, err = s.numinaContact(ctx, tx, api, client, s.cardBillingReady, mayReuse); err != nil {
		log.Printf("portal: card order needs the operator to link a Numina contact: %v", err)
		return false
	}
	return s.cardCountryConfirmed(ctx, tx, client)
}
