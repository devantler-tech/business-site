package webapp

import (
	"strings"
	"testing"
	"testing/fstest"
)

func orderTermsFixture() fstest.MapFS {
	source := companyFixture()
	source["terms/index.html"] = &fstest.MapFile{Data: []byte(`<html><body><nav>Navigation must stay out</nav><main data-legal-page="terms"><h1>Project terms</h1><section><h2>Withdrawal form</h2><p>Keep this complete agreement.</p><ul><li>To: Devantler Tech, [postal address on the company information page], ned@devantler.tech</li><li>I/We withdraw from the following service:</li></ul><p><a href="https://example.invalid/help">Complaints help</a></p><p><a href="/company/">Company information</a></p></section></main></body></html>`)}
	source["da/terms/index.html"] = &fstest.MapFile{Data: []byte(`<main data-legal-page="terms"><h1>Handelsbetingelser</h1><h2>Standardfortrydelsesformular</h2><p>Gem hele denne aftale.</p><ul><li>Til: Devantler Tech, [postadressen under virksomhedsoplysninger], ned@devantler.tech</li><li>Jeg/vi ønsker at fortryde følgende tjenesteydelse:</li></ul><p><a href="/da/company/">Virksomhedsoplysninger</a></p></main>`)}
	return source
}

func TestOrderTermsReadOnlyCompleteVersionedProcessingAgreements(t *testing.T) {
	const english = `<main data-processing-agreement="2027.1"><p>Fixture agreement in English.</p></main>`
	const danish = `<main data-processing-agreement="2027.1"><p>Aftale til test.</p></main>`
	for _, trial := range []struct {
		name, en, da string
		valid        bool
	}{
		{"bilingual", english, danish, true},
		{"legacy release", "", "", false},
		{"missing Danish", english, "", false},
		{"different version", english, strings.Replace(danish, "2027.1", "2027.2", 1), false},
		{"duplicate agreement", english + english, danish, false},
		{"invalid version", strings.Replace(english, "2027.1", "2027 1", 1), strings.Replace(danish, "2027.1", "2027 1", 1), false},
		{"empty content", `<main data-processing-agreement="2027.1"></main>`, danish, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			source := orderTermsFixture()
			for route, document := range map[string]string{
				"processing-agreement/index.html": trial.en, "da/processing-agreement/index.html": trial.da,
			} {
				if document != "" {
					source[route] = &fstest.MapFile{Data: []byte(document)}
				}
			}
			terms, err := disclosedOrderTerms(t, source)
			if err != nil || terms.Text[0] == "" || terms.Text[1] == "" {
				t.Fatalf("standalone terms unavailable: %v", err)
			}
			want := ProcessingAgreement{}
			if trial.valid {
				want = ProcessingAgreement{Version: "2027.1", Text: [2]string{"Fixture agreement in English.", "Aftale til test."}}
			}
			if terms.ProcessingAgreement != want {
				t.Fatalf("processing agreement = %#v, want %#v", terms.ProcessingAgreement, want)
			}
		})
	}
}

func disclosedOrderTerms(t *testing.T, source fstest.MapFS) (TermsSnapshot, error) {
	t.Helper()
	artifact, err := Load(source)
	if err != nil {
		t.Fatal(err)
	}
	served, err := artifact.WithCompanyDisclosure("Example Road 1\n1234 Exampletown")
	if err != nil {
		t.Fatal(err)
	}
	return served.OrderTerms()
}

// A mutable URL, missing paragraphs or unfilled disclosure must never become
// the customer's supposedly complete durable agreement.
func TestOrderTermsSnapshotIncludesFullTextAndPrivateDisclosure(t *testing.T) {
	source := orderTermsFixture()
	artifact, err := Load(source)
	if err != nil {
		t.Fatal(err)
	}
	served, err := artifact.WithCompanyDisclosure("Example & Sample Road 1\n1234 Exampletown")
	if err != nil {
		t.Fatal(err)
	}
	terms, err := served.OrderTerms()
	if err != nil || terms.PaceOffer {
		t.Fatal("complete synthetic agreement refused")
	}
	for i, wants := range [][]string{
		{"Project terms", "Withdrawal form", "Keep this complete agreement.", "To: Devantler Tech, Example & Sample Road 1, 1234 Exampletown, ned@devantler.tech", "I/We withdraw from the following service:", "https://example.invalid/help", "Company information  (https://devantler.tech/company/)"},
		{"Handelsbetingelser", "Standardfortrydelsesformular", "Gem hele denne aftale.", "Til: Devantler Tech, Example & Sample Road 1, 1234 Exampletown, ned@devantler.tech", "Jeg/vi ønsker at fortryde følgende tjenesteydelse:", "Virksomhedsoplysninger  (https://devantler.tech/da/company/)"},
	} {
		for _, want := range wants {
			if !strings.Contains(terms.Text[i], want) {
				t.Error("agreement omitted required synthetic content")
			}
		}
		for _, forbidden := range []string{"Navigation must stay out", "__BUSINESS_ADDRESS", "[postal address", "[postadressen", "<main", "&amp;"} {
			if strings.Contains(terms.Text[i], forbidden) {
				t.Error("agreement leaked navigation, markup or unfinished disclosure")
			}
		}
	}
	// Changes to mutable source files cannot replace an admitted agreement.
	source["terms/index.html"].Data = []byte("replacement")
	again, err := served.OrderTerms()
	if err != nil || again != terms {
		t.Fatal("agreement did not retain the immutable public snapshot")
	}
}

func TestOrderTermsBindsTheOfferAcrossBothLanguages(t *testing.T) {
	for _, tc := range []struct {
		name, en, da string
		valid        bool
	}{
		{"pace", `data-offer-profile="pace"`, `data-offer-profile="pace"`, true},
		{"unmatched", `data-offer-profile="pace"`, "", false},
		{"unknown", `data-offer-profile="future"`, `data-offer-profile="future"`, false},
		{"empty", `data-offer-profile=""`, `data-offer-profile=""`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := orderTermsFixture()
			for path, attrs := range map[string]string{"terms/index.html": tc.en, "da/terms/index.html": tc.da} {
				source[path].Data = []byte(strings.Replace(string(source[path].Data), `<main data-legal-page="terms"`, `<main data-legal-page="terms" `+attrs, 1))
			}
			terms, err := disclosedOrderTerms(t, source)
			if !tc.valid {
				if err != ErrArtifact || terms != (TermsSnapshot{}) {
					t.Fatal("unknown or inconsistent offer was eligible for use")
				}
				return
			}
			if err != nil || !terms.PaceOffer || terms.Text[0] == "" || terms.Text[1] == "" {
				t.Fatal("bilingual Pace offer lost its profile or agreement text")
			}
		})
	}
}

func TestOrderTermsBindsPublishedCompanyPhone(t *testing.T) {
	const phone = `<a data-company-phone href="tel:+4500000000">+45 00 00 00 00</a>`
	for _, tc := range []struct {
		name, en, da string
		valid        bool
	}{
		{"bilingual", phone, phone, true},
		{"no phone in legacy artifact", "", "", true},
		{"missing from one language", phone, "", false},
		{"different company numbers", phone, `<a data-company-phone href="tel:+4500000001">+45 00 00 00 01</a>`, false},
		{"duplicate phone", phone + phone, phone, false},
		{"visible number differs from dial link", `<a data-company-phone href="tel:+4500000001">+45 00 00 00 00</a>`, phone, false},
		{"wrong marker tag", `<span data-company-phone>+45 00 00 00 00</span>`, phone, false},
		{"nested phone markup", `<a data-company-phone href="tel:+4500000000"><span>+45 00 00 00 00</span></a>`, phone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := orderTermsFixture()
			for route, contact := range map[string]string{"company/index.html": tc.en, "da/company/index.html": tc.da} {
				source[route].Data = []byte(strings.Replace(companyTemplate, "</body>", contact+"</body>", 1))
			}
			terms, err := disclosedOrderTerms(t, source)
			if !tc.valid {
				if err != ErrArtifact || terms != (TermsSnapshot{}) {
					t.Fatal("an invalid business phone was admitted into the agreement")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range []string{"Phone: +45 00 00 00 00", "Telefon: +45 00 00 00 00"} {
				if strings.Contains(terms.Text[i], line) != (tc.en != "") {
					t.Error("agreement does not match the published company phone")
				}
			}
			if want := map[bool]string{true: "+45 00 00 00 00", false: ""}[tc.en != ""]; terms.Phone != want {
				t.Error("the snapshot does not carry the published company phone for the confirmation")
			}
		})
	}
}

func TestOrderTermsRefuseIncompleteOrAmbiguousSnapshot(t *testing.T) {
	for _, mode := range []string{"missing-terms", "duplicate-terms", "wrong-kind", "empty", "missing-address", "duplicate-address", "unfilled-address", "active-content", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			source := orderTermsFixture()
			switch mode {
			case "missing-terms":
				delete(source, "da/terms/index.html")
			case "duplicate-terms":
				source["terms/index.html"].Data = append(source["terms/index.html"].Data, []byte(`<main data-legal-page="terms">Other terms</main>`)...)
			case "wrong-kind":
				source["terms/index.html"].Data = []byte(`<main data-legal-page="privacy">Wrong document</main>`)
			case "empty":
				source["terms/index.html"].Data = []byte(`<main data-legal-page="terms"></main>`)
			case "missing-address":
				delete(source, "da/company/index.html")
			case "duplicate-address":
				source["company/index.html"].Data = []byte(`<address data-company-address>First</address><address data-company-address>Second</address>`)
			case "active-content":
				source["terms/index.html"].Data = []byte(`<main data-legal-page="terms"><script>Do not send this</script></main>`)
			case "oversized":
				source["terms/index.html"].Data = []byte(`<main data-legal-page="terms">` + strings.Repeat("long ", 20000) + `</main>`)
			}
			if mode != "unfilled-address" {
				for _, path := range []string{"company/index.html", "da/company/index.html"} {
					if page := source[path]; page != nil {
						page.Data = []byte(strings.NewReplacer("__BUSINESS_ADDRESS_LINE_1__", "Example Road", "__BUSINESS_ADDRESS_LINE_2__", "1234 Exampletown").Replace(string(page.Data)))
					}
				}
			}
			artifact, err := Load(source)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := artifact.OrderTerms(); err != ErrArtifact || got != (TermsSnapshot{}) {
				t.Fatal("incomplete agreement was accepted or private partial content returned")
			}
		})
	}
}
