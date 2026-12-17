import test from "node:test";
import assert from "node:assert/strict";
import { createBusinessCopy, formatDkk, launchSetupOf, searchCopy, vatInclusiveOffers } from "../../src/components/business/business-copy.ts";
import { publishedFaq } from "../../src/components/business/faq-copy.ts";
import { legalPage } from "../../src/components/business/legal-copy.ts";
import { publishedOffer } from "../../src/components/business/published-offer.ts";
import { homeStructuredData } from "../../src/components/business/structured-data.ts";

const locales = ["en", "da"] as const;
const website = vatInclusiveOffers.find(offer => offer.id === "website")!;
const terms = (locale: "en" | "da") => legalPage("terms", locale, false, false).sections.flatMap(section => section.blocks).filter(block => typeof block === "string");

test("home search copy names what buyers search for and the offer's own website price", () => {
  assert.equal(searchCopy("da").title, "Få lavet hjemmeside til fast pris – Fyn | Devantler Tech");
  assert.equal(searchCopy("en").title, "Fixed-price websites and web apps | Devantler Tech");
  assert.ok(searchCopy("da").description.includes("6.000 kr. inkl. moms"));
  assert.ok(searchCopy("en").description.includes("DKK 6,000 incl. VAT"));
  for (const locale of locales) {
    const { title, description } = searchCopy(locale);
    assert.ok(description.includes(formatDkk(locale, website.setup)), `${locale}: the description price is the offer price`);
    assert.ok(description.length <= 160, `${locale}: the description fits a search result`);
    assert.ok([...title].length <= 60, `${locale}: the title, brand included, fits a search result`);
    assert.ok(title.endsWith(" | Devantler Tech"), `${locale}: the title ends with the brand`);
    assert.doesNotMatch(`${title} ${description}`, /(?<!\p{L})(?:small|små|lille)(?!\p{L})/iu, `${locale}: search copy does not undersell project size`);
    for (const offer of [false, true]) for (const identity of [false, true]) {
      const copy = createBusinessCopy(identity, offer)[locale];
      assert.equal(copy.title, title, `${locale}: every release uses the search title`);
      assert.equal(copy.description, description, `${locale}: every release uses the search description`);
    }
  }
});

test("the hero says projects can be booked now", () => {
  assert.equal(createBusinessCopy(true, false).en.availability, "Booking projects now – work starts January 2027");
  assert.equal(createBusinessCopy(true, false).da.availability, "Tager imod bestillinger nu – arbejdet starter i januar 2027");
});

test("offer copy and prices pair by position in the same order", () => {
  // The price cards and the hosting answer pair offer copy with prices by index.
  assert.deepEqual(vatInclusiveOffers.map(offer => offer.id), ["website", "app", "service"]);
  assert.deepEqual(publishedOffer.copy.en.offerCopy.map(offer => offer.title), ["A website", "A web app", "A web service"]);
  assert.deepEqual(publishedOffer.copy.da.offerCopy.map(offer => offer.title), ["En hjemmeside", "En webapp", "En webservice"]);
});

test("buyer answers come from the published offer and terms", () => {
  for (const locale of locales) {
    const copy = createBusinessCopy(true, false)[locale];
    const { entries } = publishedFaq(locale);
    assert.deepEqual(entries.map(entry => entry.id), ["website-price", "hosting", "ending-hosting", "timing", "first-conversation"]);
    const answer = (id: string) => entries.find(entry => entry.id === id)!.answer;
    const offer = publishedOffer.copy[locale].offerCopy[0];
    assert.ok(answer("website-price").includes(formatDkk(locale, website.setup)));
    assert.ok(answer("website-price").includes(formatDkk(locale, launchSetupOf(website.setup))));
    assert.ok(answer("website-price").endsWith(offer.boundary));
    for (const item of offer.includes) assert.ok(answer("website-price").toLocaleLowerCase().includes(item.toLocaleLowerCase()));
    for (const { monthly } of vatInclusiveOffers) assert.ok(answer("hosting").includes(formatDkk(locale, monthly)));
    // Each answer quotes whole paragraphs of the published terms, never a paraphrase.
    const published = terms(locale);
    const quoted = published.filter(paragraph => entries.some(entry => entry.answer.includes(paragraph)));
    assert.equal(quoted.length, 6, `${locale}: hosting cover, ending and handover, the schedule and the first conversation`);
    // Only what the terms say: the proposal's delivery window and when it starts, not the hero's booking line.
    assert.equal(answer("timing"), published.find(paragraph => paragraph.startsWith(locale === "da" ? "Dit tilbud oplyser tidsplanen." : "Your proposal states the schedule.")));
    assert.ok(!answer("timing").includes(copy.availability) && !answer("timing").includes("2027"), `${locale}: the schedule answer does not mix in the booking line`);
    assert.match(answer("first-conversation"), locale === "da" ? /Den første samtale er gratis/ : /The first conversation is free/);
    // The revised offer's terms stay out of the published answers.
    for (const entry of entries) assert.doesNotMatch(entry.answer, /Pace/);
  }
});

test("structured data repeats the page's offers without a postal address", () => {
  const offers = vatInclusiveOffers.map(offer => ({ ...offer, title: offer.id, description: offer.id }));
  const faq = publishedFaq("en").entries;
  const base = { locale: "en" as const, description: "D", catalogue: "C", offers, logo: "/favicon.png", image: "https://devantler.tech/_astro/profile.webp", sameAs: ["https://example.invalid/"] };
  const data = JSON.parse(homeStructuredData({ ...base, faq, email: "ned@devantler.tech" }));
  const [business, questions] = data["@graph"];
  assert.equal(business["@type"], "Organization");
  assert.equal(business["@id"], "https://devantler.tech/#business");
  assert.equal(business.logo, "https://devantler.tech/favicon.png");
  assert.equal(business.email, "ned@devantler.tech");
  assert.ok(!("address" in business));
  const prices = business.hasOfferCatalog.itemListElement.map((item: { price: number; priceSpecification: { valueAddedTaxIncluded: boolean } }) => [item.price, item.priceSpecification.valueAddedTaxIncluded]);
  assert.deepEqual(prices, vatInclusiveOffers.flatMap(offer => [[offer.setup, true], [offer.monthly, true]]));
  assert.equal(questions["@type"], "FAQPage");
  assert.deepEqual(questions.mainEntity.map((item: { name: string }) => item.name), faq.map(entry => entry.question));
  const withoutOptional = JSON.parse(homeStructuredData(base));
  assert.equal(withoutOptional["@graph"].length, 1, "no FAQPage without visible answers");
  assert.ok(!("email" in withoutOptional["@graph"][0]), "no email unless the page shows it");
  assert.ok(!homeStructuredData({ ...base, description: "</script><script>" }).includes("</script>"), "inline data cannot close its element");
  const danish = JSON.parse(homeStructuredData({ ...base, locale: "da" }))["@graph"][0];
  assert.equal(danish["@id"], "https://devantler.tech/da/#business", "each language describes its own page's node");
  assert.equal(danish.url, "https://devantler.tech/da/");
});

// The properties schema.org defines for each type used, own or inherited (checked on
// schema.org on 17 December 2026). Organization is not a LocalBusiness, so it needs no address.
const thing = ["name", "url", "description", "image", "sameAs"];
const creativeWork = [...thing, "inLanguage", "mainEntity", "text"];
const schemaProperties: Record<string, string[]> = {
  Organization: [...thing, "logo", "email", "founder", "areaServed", "knowsLanguage", "hasOfferCatalog", "makesOffer"],
  Person: thing,
  Country: thing,
  Place: thing,
  OfferCatalog: [...thing, "itemListElement"],
  Offer: [...thing, "itemOffered", "price", "priceCurrency", "priceSpecification", "areaServed"],
  Service: thing,
  PriceSpecification: [...thing, "price", "priceCurrency", "valueAddedTaxIncluded"],
  UnitPriceSpecification: [...thing, "price", "priceCurrency", "valueAddedTaxIncluded", "referenceQuantity", "unitCode"],
  QuantitativeValue: [...thing, "value", "unitCode"],
  FAQPage: creativeWork,
  Question: [...creativeWork, "acceptedAnswer"],
  Answer: creativeWork,
};

test("structured data uses only types and properties schema.org defines for them", () => {
  for (const locale of locales) {
    const copy = createBusinessCopy(true, false)[locale];
    const offers = vatInclusiveOffers.map((offer, index) => ({ ...offer, title: copy.offerCopy[index].title, description: copy.offerCopy[index].description }));
    const data = JSON.parse(homeStructuredData({ locale, description: copy.description, catalogue: copy.servicesTitle, offers,
      faq: publishedFaq(locale).entries, email: "ned@devantler.tech", logo: "/favicon.png", image: "/favicon.png", sameAs: ["https://example.invalid/"] }));
    assert.deepEqual(Object.keys(data), ["@context", "@graph"]);
    let checked = 0;
    const visit = (value: unknown, path: string): void => {
      if (Array.isArray(value)) return value.forEach((item, index) => visit(item, `${path}[${index}]`));
      if (!value || typeof value !== "object") return;
      const node = value as Record<string, unknown>;
      const type = node["@type"];
      assert.ok(typeof type === "string" && type in schemaProperties, `${locale} ${path}: ${String(type)} is an expected schema.org type`);
      checked++;
      for (const [key, child] of Object.entries(node)) {
        if (key === "@type" || key === "@id") continue;
        assert.ok(schemaProperties[type].includes(key), `${locale} ${path}: schema.org ${type} has no property ${key}`);
        visit(child, `${path}.${key}`);
      }
    };
    visit(data["@graph"], "@graph");
    assert.ok(checked > 20, `${locale}: the whole graph was checked`);
  }
});
