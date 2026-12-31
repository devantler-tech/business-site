package identity

import (
	"context"
	"time"
)

type cardCountryReader struct{ BillingContactReader }

// LinkBillingContactReader supplies the Numina contacts for card checkout.
func (s *Foundation) LinkBillingContactReader(reader BillingContactReader) {
	if reader == nil {
		s.billingContacts.Store(nil)
		return
	}
	s.billingContacts.Store(&cardCountryReader{reader})
}

func (s *Foundation) billingContactReader() BillingContactReader {
	if reader := s.billingContacts.Load(); reader != nil {
		return reader.BillingContactReader
	}
	return nil
}

// cardCountryConfirmed checks the workspace's linked Numina contact against the VAT
// treatment, so what is charged and what is booked agree on the country. It never
// matches by an address supplied at checkout or changes a provider contact.
func (s *Foundation) cardCountryConfirmed(ctx context.Context, db queryRower, client string, sale saleVAT) bool {
	reader := s.billingContactReader()
	if reader == nil {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var contact string
	if err := db.QueryRow(check, "SELECT contact_id FROM portal_numina_contacts WHERE client_id=$1", client).Scan(&contact); err != nil {
		return false
	}
	if sale.Abroad() {
		country, number, err := billingRegion(check, db, client)
		if err != nil || !sale.matches(country, number) {
			return false
		}
		linked, err := reader.GetContact(check, contact)
		return err == nil && check.Err() == nil && linked.ID == contact && linked.CountryCode == sale.Country &&
			(!sale.Reverse() || sale.sameNumber(linked.VATNumber))
	}
	confirmed, err := s.danishCustomer(check, db, reader, client, contact)
	return err == nil && confirmed && check.Err() == nil
}

func (s *Foundation) customerCardCountryConfirmed(ctx context.Context, p Principal, sale saleVAT) bool {
	client, err := s.requestClient(ctx, p)
	return err == nil && s.cardCountryConfirmed(ctx, s.pool, client, sale)
}

// customerBillingMatches reports whether the saved details are complete and still
// those the order was placed with, so asking for them again would not help. A Danish
// customer linked by the operator may have saved no country.
func (s *Foundation) customerBillingMatches(ctx context.Context, p Principal, sale saleVAT) bool {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return false
	}
	country, number, err := billingRegion(ctx, s.pool, client)
	if err == nil && country == "" && !sale.Abroad() {
		linked := false
		err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_numina_contacts WHERE client_id=$1)`, client).Scan(&linked)
		return err == nil && linked
	}
	return err == nil && country == sale.contactCountry() && sale.matches(country, number)
}
