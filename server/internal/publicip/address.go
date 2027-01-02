// Package publicip checks destinations for services reached on the public internet.
package publicip

import "net/netip"

// These conservative exceptional-use exclusions follow the IANA special-purpose
// registries. Go's global-unicast classification alone also includes private,
// documentation and other addresses that are unsuitable provider destinations.
// https://www.iana.org/assignments/iana-ipv4-special-registry/
// https://www.iana.org/assignments/iana-ipv6-special-registry/
var exceptionalAddressRanges = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

// https://www.iana.org/assignments/ipv6-unicast-address-assignments/
var ordinaryIPv6Unicast = netip.MustParsePrefix("2000::/3")

// Allowed reports whether address belongs to ordinary public unicast space.
func Allowed(address netip.Addr) bool {
	if address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || (address.Is6() && !ordinaryIPv6Unicast.Contains(address)) {
		return false
	}
	for _, exceptional := range exceptionalAddressRanges {
		if exceptional.Contains(address) {
			return false
		}
	}
	return true
}
