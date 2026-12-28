package identity

// cspell:words behandlingsbilag Telefon

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/webapp"
)

var errOrderConfirmation = errors.New("order confirmation is unavailable")

// danishTermsNote stands above the Danish copy, on the page and in the email.
const danishTermsNote = "This is the Danish version of the terms and withdrawal form above, for your records."

// orderTermsCopy is the approved set shown at checkout and frozen in the email.
// English orders include Danish as well, since these services are marketed in Danish.
type orderTermsCopy struct {
	Primary             string
	Danish              string
	ProcessingTitle     string
	ProcessingAgreement string
	// Phone is the published company number. The terms text already contains
	// it, so it is covered by their digest; the confirmation also names it.
	Phone string
}

// DanishNote gives the page the same note as the email.
func (orderTermsCopy) DanishNote() string { return danishTermsNote }

func (t orderTermsCopy) body() string {
	body := t.Primary
	if t.Danish != "" {
		body += "\n\nDanish terms and withdrawal form\n\n" +
			danishTermsNote + "\n\n" + t.Danish
	}
	return body + t.processingSection()
}

func (t orderTermsCopy) processingSection() string {
	if t.ProcessingAgreement == "" {
		return ""
	}
	return "\n\n" + t.ProcessingTitle + "\n\n" + t.ProcessingAgreement
}

// LinkOrderTerms installs complete EN/DA terms from the admitted serving snapshot.
// It neither enables ordering nor sends mail; absent terms keep new orders closed.
func (s *Foundation) LinkOrderTerms(terms webapp.TermsSnapshot) error {
	for _, text := range terms.Text {
		if text == "" || len(text) > 65536 || !utf8.ValidString(text) {
			return errOrderConfirmation
		}
		for _, r := range text {
			if (unicode.IsControl(r) && r != '\n') || unicode.Is(unicode.Cf, r) {
				return errOrderConfirmation
			}
		}
	}
	if terms.ProcessingAgreement != (webapp.ProcessingAgreement{}) && !terms.ProcessingAgreement.Valid() {
		return errOrderConfirmation
	}
	// A named phone must be the one both terms already state, so the digest the
	// customer reviewed also covers the number the confirmation repeats.
	if terms.Phone != "" && (len(terms.Phone) > 48 || strings.ContainsFunc(terms.Phone, unicode.IsControl) ||
		!strings.HasSuffix(terms.Text[0], "\n\nPhone: "+terms.Phone) || !strings.HasSuffix(terms.Text[1], "\n\nTelefon: "+terms.Phone)) {
		return errOrderConfirmation
	}
	s.orderTerms.Store(&terms)
	return nil
}

func (s *Foundation) usesPaceOffer() bool {
	terms := s.publishedOrderTerms()
	return terms != nil && terms.PaceOffer
}

func (s *Foundation) publishedOrderTerms() *webapp.TermsSnapshot {
	if s.isCustomerView() {
		return s.previewAuthority.orderTerms.Load()
	}
	return s.orderTerms.Load()
}

func (s *Foundation) termsFor(lang string, hosted bool) (*orderTermsCopy, string) {
	terms := s.publishedOrderTerms()
	if terms == nil {
		return nil, ""
	}
	document := &orderTermsCopy{Primary: terms.Text[1], Phone: terms.Phone}
	if lang != "da" {
		document.Primary, document.Danish = terms.Text[0], terms.Text[1]
	}
	if hosted {
		processing := terms.ProcessingAgreement
		if processing.Version == "" {
			return nil, ""
		}
		document.ProcessingTitle = "Data processing agreement, version " + processing.Version
		document.ProcessingAgreement = processing.Text[0]
		if lang == "da" {
			document.ProcessingTitle = "Databehandleraftale, version " + processing.Version
			document.ProcessingAgreement = processing.Text[1]
		}
	}
	return document, document.digest()
}

func (t orderTermsCopy) digest() string {
	sum := sha256.Sum256([]byte(t.body()))
	return hex.EncodeToString(sum[:])
}

func (s *Foundation) termsForOrder(lang string, hosted bool, proposal *projectProposal) (*orderTermsCopy, string) {
	if !hosted {
		return s.termsFor(lang, false)
	}
	if proposal == nil {
		return nil, ""
	}
	return s.termsWithProcessingSchedule(lang, proposal.Processing)
}

func (s *Foundation) termsForPace(lang string, order projectOrder) (*orderTermsCopy, string) {
	// Existing orders keep their established Pace path. A newly placed hosted
	// order carries the schedule from its original immutable proposal.
	if order.processing == (processingSchedule{}) {
		return s.termsFor(lang, true)
	}
	return s.termsWithProcessingSchedule(lang, order.processing)
}

func (s *Foundation) termsWithProcessingSchedule(lang string, schedule processingSchedule) (*orderTermsCopy, string) {
	if !schedule.complete() {
		return nil, ""
	}
	document, _ := s.termsFor(lang, true)
	if document == nil {
		return nil, ""
	}
	heading := "Project processing schedule"
	if lang == "da" {
		heading = "Projektets behandlingsbilag"
	}
	document.ProcessingAgreement += "\n\n" + heading + "\n\n" + schedule.forLanguage(lang)
	return document, document.digest()
}
