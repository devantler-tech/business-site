package identity

import (
	"bytes"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// offerings.json mirrors the published offerings and VAT-inclusive prices
// (src/components/business, #154). scripts/proposal-offerings.test.mjs fails
// when the two differ, so a generated quote always matches the public site.
//
//go:embed offerings.json
var offeringsJSON []byte

type offeringText struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Includes    []string `json:"includes"`
	Boundary    string   `json:"boundary"`
}

type publishedOffering struct {
	ID         string                  `json:"id"`
	SetupDKK   int64                   `json:"setup"`
	MonthlyDKK int64                   `json:"monthly"`
	Text       map[string]offeringText `json:"text"`
	PaceText   map[string]offeringText `json:"paceText"`
}

// launchOffer is the published launch discount: `Percent` off the one-time price for
// the first `Limit` customers whose order includes hosting, on orders placed before
// `Until`. Hosting stays at full price. Applying it and counting customers belong to
// quotes, orders and invoices.
type launchOffer struct {
	Percent         int64             `json:"percent"`
	Limit           int64             `json:"limit"`
	AppliesTo       string            `json:"appliesTo"`
	RequiresHosting bool              `json:"requiresHosting"`
	Until           time.Time         `json:"until"`
	Text            map[string]string `json:"text"`
}

// addonText is an add-on's published title and description in one language.
type addonText struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// addonOffer is a published standard add-on with a fixed VAT-inclusive price
// in whole kroner: kind "one-time" or "monthly" (monthly ones need hosting),
// for the listed offerings, up to Max units (default 1). Tier names a
// pace (paces); an order has at most one.
type addonOffer struct {
	ID        string               `json:"id"`
	Kind      string               `json:"kind"`
	Price     int64                `json:"price"`
	Offerings []string             `json:"offerings"`
	Max       int                  `json:"max,omitempty"`
	Tier      string               `json:"tier,omitempty"`
	Text      map[string]addonText `json:"text"`
}

type offeringCatalogue struct {
	Offerings      []publishedOffering `json:"offerings"`
	Hosting        map[string]string   `json:"hosting"`
	PaceHosting    map[string]string   `json:"paceHosting"`
	ProjectStop    map[string]string   `json:"projectStop"` // what the customer gets when we have to stop a project early
	HostingEnd     map[string]string   `json:"hostingEnd"`  // our notice and the handover, which the terms leave to the offer
	VAT            map[string]string   `json:"vat"`
	LaunchDiscount *launchOffer        `json:"launchDiscount"`
	Consultation   map[string]string   `json:"consultation"`
	Addons         []addonOffer        `json:"addons"`
}

var offerings = mustOfferings(offeringsJSON)
var offeringCatalogueKey = hex.EncodeToString(digest(string(offeringsJSON)))

func mustOfferings(raw []byte) offeringCatalogue {
	var c offeringCatalogue
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		panic("identity: invalid embedded offerings: " + err.Error())
	}
	// The portal implements only this rule; a catalogue that says otherwise
	// must not change what orders cost without a code change.
	if d := c.LaunchDiscount; d != nil && (d.Percent < 1 || d.Percent > 99 || d.Limit < 1 || d.AppliesTo != "setup" || !d.RequiresHosting || d.Until.IsZero() || d.Text["en"] == "" || d.Text["da"] == "") {
		panic("identity: unsupported launch discount in embedded offerings")
	}
	if !validAddons(c) {
		panic("identity: invalid add-ons in embedded offerings")
	}
	for _, lang := range []string{"en", "da"} {
		if c.ProjectStop[lang] == "" {
			panic("identity: missing project stop terms in embedded offerings")
		}
		if c.HostingEnd[lang] == "" {
			panic("identity: missing hosting end terms in embedded offerings")
		}
		if c.PaceHosting[lang] == "" {
			panic("identity: missing Pace hosting terms in embedded offerings")
		}
		for _, offering := range c.Offerings {
			t := offering.PaceText[lang]
			if t.Title == "" || t.Description == "" || len(t.Includes) == 0 || t.Boundary == "" {
				panic("identity: missing Pace offer text in embedded offerings")
			}
		}
	}
	return c
}

// generatedProposal drafts a proposal version from the request's published
// offering, in lang (ADR 0030, #552): the customer's language when it is known. Prices are the
// published VAT-inclusive totals in minor units. A request outside the published
// offerings has no generated version: its scope and price are set by hand.
// The draft is only a starting value; the operator still saves and shares it.
func generatedProposal(product, title, lang string, paceOffer bool) (projectProposal, bool) {
	if lang != "da" {
		lang = "en"
	}
	for _, o := range offerings.Offerings {
		if o.ID != product {
			continue
		}
		t, hosting, vat := o.Text[lang], offerings.Hosting[lang], offerings.VAT[lang]
		if paceOffer {
			t, hosting = o.PaceText[lang], offerings.PaceHosting[lang]
		}
		return projectProposal{
			Scope:        t.Title + ": " + strings.TrimSpace(title) + "\n\n" + t.Description,
			Deliverables: "- " + strings.Join(t.Includes, "\n- ") + "\n- " + offerings.ProjectStop[lang] + "\n- " + offerings.HostingEnd[lang],
			Currency:     "DKK",
			OneTimeMinor: o.SetupDKK * 100,
			MonthlyMinor: o.MonthlyDKK * 100,
			OneTimeTerms: t.Boundary + " " + offerings.Consultation[lang] + " " + vat,
			MonthlyTerms: hosting + " " + vat,
		}, true
	}
	return projectProposal{}, false
}

func catalogueProposal(request projectRequest, lang string, paceOffer bool) (projectProposal, bool) {
	draft, ok := generatedProposal(request.Product, request.Title, lang, paceOffer)
	if !ok {
		return projectProposal{}, false
	}
	if request.Preferences.Hosting == "standalone" {
		draft.MonthlyMinor = 0
		draft.MonthlyTerms = ""
		for _, end := range offerings.HostingEnd {
			draft.Deliverables = strings.TrimSuffix(draft.Deliverables, "\n- "+end)
		}
	}
	// The price fingerprint is language-independent and cannot select a price.
	// The save transaction independently rebuilds it for the same request.
	snapshot := fmt.Sprintf("%s:%s:%d:%s:%t:%d:%d", offeringCatalogueKey, request.ID, request.Revision,
		request.Product, paceOffer, draft.OneTimeMinor, draft.MonthlyMinor)
	draft.CataloguePriceKey = hex.EncodeToString(digest(snapshot))
	return draft, true
}

type catalogueOptionPrice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	UnitMinor int64  `json:"unitMinor"`
}

func (p catalogueOptionPrice) PriceDKK() int64 { return p.UnitMinor / 100 }

// requestedCatalogueOptions returns catalogue reference prices for checkout options.
func requestedCatalogueOptions(request projectRequest, lang string) []catalogueOptionPrice {
	preferences := request.Preferences
	var prices []catalogueOptionPrice
	for _, offer := range availableAddons(request.Product, preferences.Hosting == "include") {
		requested := slices.Contains(preferences.Addons, offer.ID)
		if offer.Kind == "monthly" {
			requested = offer.Tier != "" && offer.ID == preferences.Pace
		}
		if requested {
			prices = append(prices, catalogueOptionPrice{
				ID: offer.ID, Title: offer.text(lang).Title, Kind: offer.Kind, UnitMinor: offer.Price * 100,
			})
		}
	}
	return prices
}

// validAddons admits only add-ons the portal can sell: unique lowercase ids,
// a known kind, a positive whole-krone price, existing offerings, a unit limit
// of at most 10, a tier only on monthly add-ons, and both languages.
func validAddons(c offeringCatalogue) bool {
	offered := map[string]bool{}
	for _, o := range c.Offerings {
		offered[o.ID] = true
	}
	seen := map[string]bool{}
	for _, a := range c.Addons {
		if !addonID.MatchString(a.ID) || seen[a.ID] || (a.Kind != "one-time" && a.Kind != "monthly") || a.Price < 1 || a.Price > 100000 ||
			len(a.Offerings) == 0 || a.Max < 0 || a.Max > 10 || (a.Tier != "" && (a.Kind != "monthly" || !slices.Contains(paces, a.Tier))) {
			return false
		}
		seen[a.ID] = true
		for _, o := range a.Offerings {
			if !offered[o] {
				return false
			}
		}
		for _, lang := range []string{"en", "da"} {
			if a.Text[lang].Title == "" || a.Text[lang].Description == "" {
				return false
			}
		}
	}
	return true
}

var addonID = regexp.MustCompile(`^[a-z][a-z-]{1,30}$`)
