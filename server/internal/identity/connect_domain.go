package identity

// cspell:words blåbærgård publicsuffix

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// domainConnection is what a hosted customer enters at the supplier of the domain.
type domainConnection struct {
	Name       string // as people write it, such as blåbærgård.example
	Domain     string // as DNS has it
	IPv4, IPv6 string // IPv6 is empty when we have none
	Host, WWW  string // the names to enter at the supplier, counted from the domain that is registered there
	domainStates
}

func (c domainConnection) States(lang string) []domainStateRow { return c.rows(c.Name, lang) }

// ParseHostedAddresses reads the public addresses that customers' domains point at: one IPv4
// address, and one IPv6 address when there is one.
func ParseHostedAddresses(list string) ([]netip.Addr, error) {
	var addresses []netip.Addr
	for value := range strings.SplitSeq(list, ",") {
		address, err := netip.ParseAddr(value)
		if err != nil || address.Zone() != "" || !address.IsGlobalUnicast() || address.IsPrivate() ||
			address.Is4() != (len(addresses) == 0) || address.Is4In6() || len(addresses) == 2 {
			return nil, errors.New("the hosted addresses are not one public IPv4 address and at most one public IPv6 address")
		}
		addresses = append(addresses, address)
	}
	return addresses, nil
}

// EnableHostedAddresses lets customers see how to connect their domain. Without it nobody does.
func (s *Foundation) EnableHostedAddresses(list string) error {
	addresses, err := ParseHostedAddresses(list)
	if err != nil {
		return err
	}
	s.hostedAddresses.Store(&addresses)
	return nil
}

// readDomainConnection returns nothing until the operator has saved the domain of a hosted
// project. The customer must still be a member of its workspace at the time of the read.
func (s *Foundation) readDomainConnection(ctx context.Context, p Principal, id, client string) (*domainConnection, error) {
	addresses := s.hostedAddresses.Load()
	if addresses == nil || len(*addresses) == 0 || !s.hostedDomainReady(ctx) {
		return nil, nil
	}
	var domain string
	var states domainStates
	err := s.pool.QueryRow(ctx, `SELECT d.domain,`+domainStateFields+` FROM portal_orders o JOIN portal_hosted_domains d USING (request_id,client_id)
 WHERE (o.request_id,o.client_id)=($1,$2) AND `+liveHostedProject+`
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($3,$4,$5::uuid)
 AND m.role='client' AND m.client_id=o.client_id AND NOT m.revoked)`, id, client, p.issuer, p.subject, p.membershipIncarnation).Scan(&domain, &states.State, &states.WWWState)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	connection := connectDomain(domain, *addresses)
	connection.domainStates = states
	return connection, nil
}

func connectDomain(domain string, addresses []netip.Addr) *domainConnection {
	connection := &domainConnection{Name: domain, Domain: domain, IPv4: addresses[0].String(), Host: "@", WWW: "www"}
	if registered, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil && registered != domain {
		connection.Host = strings.TrimSuffix(domain, "."+registered)
		connection.WWW = "www." + connection.Host
	}
	if name, err := idna.Lookup.ToUnicode(domain); err == nil {
		connection.Name = name
	}
	if len(addresses) == 2 {
		connection.IPv6 = addresses[1].String()
	}
	return connection
}
