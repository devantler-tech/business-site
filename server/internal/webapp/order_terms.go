package webapp

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
)

// TermsSnapshot contains the complete bilingual terms and the offer they describe.
type TermsSnapshot struct {
	Text                [2]string
	PaceOffer           bool
	ProcessingAgreement ProcessingAgreement
	// Phone is the published company number already appended to Text, so an
	// order confirmation can name it beside the email address (#908).
	Phone string
}

// ProcessingAgreement is the bilingual legal text for new hosted orders.
type ProcessingAgreement struct {
	Version string
	Text    [2]string
}

var processingAgreementVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,39}$`)

// Valid checks the version and complete, bounded text in both languages.
func (d ProcessingAgreement) Valid() bool {
	if !processingAgreementVersion.MatchString(d.Version) {
		return false
	}
	for _, text := range d.Text {
		if strings.TrimSpace(text) == "" || len(text) > 65536 || !utf8.ValidString(text) {
			return false
		}
		for _, r := range text {
			if (unicode.IsControl(r) && r != '\n') || unicode.Is(unicode.Cf, r) {
				return false
			}
		}
	}
	return true
}

// OrderTerms copies the complete EN/DA terms and offer profile from the admitted serving snapshot,
// filling the model form with its already-confined trader disclosure. It never
// fetches a mutable website or exposes private partial content on failure (#654).
func (a *Artifact) OrderTerms() (TermsSnapshot, error) {
	if a == nil {
		return TermsSnapshot{}, ErrArtifact
	}
	result, err := orderTerms(a.files)
	if err != nil {
		return TermsSnapshot{}, err
	}
	if !a.sameTerms(result) {
		return TermsSnapshot{}, ErrArtifact
	}
	return result, nil
}

// sameTerms reports whether every scheduled version has exactly these terms.
// Orders copy the terms once at start, so terms may never change by the clock.
func (a *Artifact) sameTerms(terms TermsSnapshot) bool {
	for _, site := range a.scheduled {
		// An unreadable page yields empty terms, which equal only empty terms.
		if later, _ := orderTerms(site.files); later != terms {
			return false
		}
	}
	return true
}

// CheckScheduledTerms refuses a package whose terms, processing agreement, address
// or phone change at a set moment. It runs while the package is built, because a
// running server would otherwise only stop taking orders. The address is still a
// placeholder then, so every version gets the same stand-in first.
func (a *Artifact) CheckScheduledTerms() error {
	if len(a.scheduled) == 0 {
		return nil
	}
	checked := a
	if a.HasCompanySlots() {
		var err error
		if checked, err = a.WithCompanyDisclosure("Address line 1\nAddress line 2"); err != nil {
			return err
		}
	}
	// A site without published terms takes no orders, and then no version may have them.
	terms, _ := orderTerms(checked.files)
	if !checked.sameTerms(terms) {
		return ErrArtifact
	}
	return nil
}

// orderTerms reads the terms of one version of the site.
func orderTerms(files map[string][]byte) (TermsSnapshot, error) {
	var result TermsSnapshot
	var businessPhone string
	for i, prefix := range []string{"", "da/"} {
		page, err := agreementPage(files[prefix+"terms/index.html"])
		if err != nil {
			return TermsSnapshot{}, ErrArtifact
		}
		terms, kind, err := agreementMarker(page, "data-legal-page")
		if err != nil || terms == nil || terms.Data != "main" || kind != "terms" {
			return TermsSnapshot{}, ErrArtifact
		}
		pace, err := paceTermsProfile(terms)
		if err != nil || (i != 0 && pace != result.PaceOffer) {
			return TermsSnapshot{}, ErrArtifact
		}
		result.PaceOffer = pace
		company, err := agreementPage(files[prefix+"company/index.html"])
		if err != nil {
			return TermsSnapshot{}, ErrArtifact
		}
		address, marker, err := agreementMarker(company, "data-company-address")
		if err != nil || address == nil || address.Data != "address" || marker != "" {
			return TermsSnapshot{}, ErrArtifact
		}
		phone, err := publishedCompanyPhone(company)
		if err != nil || (i != 0 && phone != businessPhone) {
			return TermsSnapshot{}, ErrArtifact
		}
		businessPhone = phone
		text, ok := documentText(terms)
		postal, addressOK := documentText(address)
		placeholder := []string{"[postal address on the company information page]", "[postadressen under virksomhedsoplysninger]"}[i]
		if !ok || !addressOK || strings.Contains(postal, "__BUSINESS_ADDRESS_") || strings.Count(text, placeholder) != 1 {
			return TermsSnapshot{}, ErrArtifact
		}
		postal = strings.Join(strings.Split(postal, "\n\n"), ", ")
		result.Text[i] = strings.Replace(text, placeholder, postal, 1)
		if phone != "" {
			label := [2]string{"Phone", "Telefon"}[i]
			result.Text[i] += "\n\n" + label + ": " + phone
		}
		if len(result.Text[i]) > 65536 {
			return TermsSnapshot{}, ErrArtifact
		}
	}
	result.ProcessingAgreement = processingAgreement(files)
	result.Phone = businessPhone
	return result, nil
}

// Incomplete hosting terms leave standalone checkout available.
func processingAgreement(files map[string][]byte) ProcessingAgreement {
	var agreement ProcessingAgreement
	for i, path := range []string{"processing-agreement/index.html", "da/processing-agreement/index.html"} {
		page, err := agreementPage(files[path])
		if err != nil {
			return ProcessingAgreement{}
		}
		main, version, err := agreementMarker(page, "data-processing-agreement")
		if err != nil || main == nil || main.Data != "main" || (i != 0 && version != agreement.Version) {
			return ProcessingAgreement{}
		}
		body, ok := documentText(main)
		if !ok {
			return ProcessingAgreement{}
		}
		agreement.Version, agreement.Text[i] = version, body
	}
	if !agreement.Valid() {
		return ProcessingAgreement{}
	}
	return agreement
}

// Older packages have no profile marker and carry the original hosting terms.
func paceTermsProfile(terms *xhtml.Node) (bool, error) {
	pace := false
	for _, attribute := range terms.Attr {
		if attribute.Key != "data-offer-profile" {
			continue
		}
		if pace || attribute.Val != "pace" {
			return false, ErrArtifact
		}
		pace = true
	}
	return pace, nil
}

func agreementPage(data []byte) (*xhtml.Node, error) {
	if len(data) == 0 || len(data) > 1<<20 || !utf8.Valid(data) {
		return nil, ErrArtifact
	}
	doc, err := xhtml.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, ErrArtifact
	}
	return doc, nil
}

// agreementMarker finds a unique published field regardless of its tag. The caller
// validates its expected tag and value, and decides whether absence is allowed.
func agreementMarker(doc *xhtml.Node, key string) (*xhtml.Node, string, error) {
	var found *xhtml.Node
	var value string
	for node := range doc.Descendants() {
		if node.Type != xhtml.ElementNode {
			continue
		}
		for _, attr := range node.Attr {
			if attr.Key != key {
				continue
			}
			if found != nil {
				return nil, "", ErrArtifact
			}
			found, value = node, attr.Val
		}
	}
	return found, value, nil
}

var internationalPhone = regexp.MustCompile(`^\+[1-9][0-9]{2,14}$`)

// publishedCompanyPhone accepts only the company link's plain visible number
// and its matching international dial target. Old artifacts may omit both.
func publishedCompanyPhone(doc *xhtml.Node) (string, error) {
	link, marker, err := agreementMarker(doc, "data-company-phone")
	if err != nil || link == nil {
		return "", err
	}
	text := link.FirstChild
	if marker != "" || link.Data != "a" || text == nil || text != link.LastChild || text.Type != xhtml.TextNode {
		return "", ErrArtifact
	}
	phone := strings.TrimSpace(text.Data)
	dial := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(phone)
	if len(phone) > 48 || !internationalPhone.MatchString(dial) {
		return "", ErrArtifact
	}
	var hrefCount int
	for _, attr := range link.Attr {
		if attr.Key == "href" {
			hrefCount++
			if attr.Val != "tel:"+dial {
				return "", ErrArtifact
			}
		}
	}
	if hrefCount != 1 {
		return "", ErrArtifact
	}
	return phone, nil
}

// siteOrigin completes the site's own links in copied text, where a path alone
// leads nowhere.
const siteOrigin = "https://devantler.tech"

// documentText retains every paragraph/list item and link destination in plain
// text. Active content and control characters refuse the whole document.
func documentText(root *xhtml.Node) (string, bool) {
	var out strings.Builder
	valid := true
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			for _, r := range n.Data {
				if (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.Is(unicode.Cf, r) {
					valid = false
				}
			}
			out.WriteString(" " + strings.Join(strings.Fields(n.Data), " ") + " ")
			return
		}
		block := false
		if n.Type == xhtml.ElementNode {
			switch n.Data {
			case "script", "style", "iframe", "object", "embed", "form", "input", "button":
				valid = false
				return
			case "h1", "h2", "h3", "p", "li", "br", "address":
				block = true
			case "span":
				block = n.Parent != nil && n.Parent.Data == "address"
			}
		}
		if block {
			out.WriteByte('\n')
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
		if n.Type == xhtml.ElementNode && n.Data == "a" {
			for _, attr := range n.Attr {
				if attr.Key == "href" {
					target := attr.Val
					if strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "//") {
						target = siteOrigin + target
					}
					out.WriteString(" (" + target + ") ")
				}
			}
		}
		if block {
			out.WriteByte('\n')
		}
	}
	walk(root)
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	text := strings.Join(lines, "\n\n")
	return text, valid && text != "" && len(text) <= 65536
}
