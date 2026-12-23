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

// cardCountryConfirmed uses the workspace's existing Numina binding. It never
// matches by an address supplied at checkout or changes a provider contact.
func (s *Foundation) cardCountryConfirmed(ctx context.Context, db queryRower, client string) bool {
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
	confirmed, err := s.danishCustomer(check, db, reader, client, contact)
	return err == nil && confirmed && check.Err() == nil
}

func (s *Foundation) customerCardCountryConfirmed(ctx context.Context, p Principal) bool {
	client, err := s.requestClient(ctx, p)
	return err == nil && s.cardCountryConfirmed(ctx, s.pool, client)
}
