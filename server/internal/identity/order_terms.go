package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"unicode"
	"unicode/utf8"
)

var errOrderConfirmation = errors.New("order confirmation is unavailable")

type agreementTerms struct{ text [2]string }

// orderTermsCopy is the approved set shown at checkout and frozen in the email.
// English orders include Danish as well, since these services are marketed in Danish.
type orderTermsCopy struct {
	Primary string
	Danish  string
}

func (t orderTermsCopy) body() string {
	if t.Danish == "" {
		return t.Primary
	}
	return t.Primary + "\n\nDanish terms and withdrawal form\n\n" + t.Danish
}

// LinkOrderTerms installs complete EN/DA terms from the admitted serving snapshot.
// It neither enables ordering nor sends mail; absent terms keep new orders closed.
func (s *Foundation) LinkOrderTerms(en, da string) error {
	for _, text := range []string{en, da} {
		if text == "" || len(text) > 65536 || !utf8.ValidString(text) {
			return errOrderConfirmation
		}
		for _, r := range text {
			if (unicode.IsControl(r) && r != '\n') || unicode.Is(unicode.Cf, r) {
				return errOrderConfirmation
			}
		}
	}
	s.orderTerms.Store(&agreementTerms{[2]string{en, da}})
	return nil
}

func (s *Foundation) termsFor(lang string) (*orderTermsCopy, string) {
	if s.isCustomerView() {
		return s.previewAuthority.termsFor(lang)
	}
	terms := s.orderTerms.Load()
	if terms == nil {
		return nil, ""
	}
	document := &orderTermsCopy{Primary: terms.text[1]}
	if lang != "da" {
		document.Primary, document.Danish = terms.text[0], terms.text[1]
	}
	sum := sha256.Sum256([]byte(document.body()))
	return document, hex.EncodeToString(sum[:])
}
