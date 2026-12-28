package mail

// cspell:words blåbærgård

import (
	"errors"
	"net/mail"
	"strings"

	"golang.org/x/net/idna"
)

// ErrAddressLetters is an address with letters such as "ø" before the @. Amazon
// SES delivers to no such address, and few mailboxes have one.
var ErrAddressLetters = errors.New("mail: the address has letters outside ASCII before the @")

var errAddress = errors.New("mail: invalid address")

// deliveryDomain maps capitals and split letters like idna.Lookup, and also refuses names
// that are too long for DNS.
var deliveryDomain = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.VerifyDNSLength(true))

// DeliveryAddress returns a bare address in the form email providers accept. A domain
// such as "blåbærgård.example" becomes its ASCII name ("xn--…"), which is the same
// domain in DNS. The part before the @ has no such form.
func DeliveryAddress(address string) (string, error) {
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Name != "" || parsed.Address != address {
		return "", errAddress
	}
	at := strings.LastIndexByte(address, '@')
	local, domain := address[:at], address[at+1:]
	if !ascii(local) {
		return "", ErrAddressLetters
	}
	if !ascii(domain) {
		if domain, err = deliveryDomain.ToASCII(domain); err != nil {
			return "", errAddress
		}
	}
	if address = local + "@" + domain; len(address) > 254 {
		return "", errAddress
	}
	return address, nil
}

// ReadableAddress returns an address with its domain as people write it. An address
// without such a form stays as it is.
func ReadableAddress(address string) string {
	at := strings.LastIndexByte(address, '@')
	if at < 0 || !strings.Contains(strings.ToLower(address[at:]), "xn--") {
		return address
	}
	domain, err := idna.Display.ToUnicode(address[at+1:])
	if err != nil {
		return address
	}
	return address[:at+1] + domain
}

// SameAddress reports whether two addresses reach the same mailbox, however their
// domain is written.
func SameAddress(a, b string) bool {
	return strings.EqualFold(deliveryForm(a), deliveryForm(b))
}

// MailboxKey returns one spelling for every way of writing the same address, to look it up by.
func MailboxKey(address string) string { return strings.ToLower(deliveryForm(address)) }

func deliveryForm(address string) string {
	address = strings.TrimSpace(address)
	if delivery, err := DeliveryAddress(address); err == nil {
		return delivery
	}
	return address
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > 127 })
}
