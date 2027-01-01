// cspell:words introduktions

import test from "node:test";
import assert from "node:assert/strict";
import { createBusinessCopy, formatDkk, launchAvailability, launchDiscount, launchEnds, launchSetupOf, searchCopy, vatInclusiveOffers, withdrawalCopy } from "../../src/components/business/business-copy.ts";
import { costFaq, publishedFaq, websiteFaq } from "../../src/components/business/faq-copy.ts";
import { legalPage } from "../../src/components/business/legal-copy.ts";
import { publishedOffer } from "../../src/components/business/published-offer.ts";
import { homeStructuredData } from "../../src/components/business/structured-data.ts";
import company from "../../src/data/company.json" with { type: "json" };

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
    // The price includes Danish VAT, which every private customer pays, in Denmark and the
    // rest of the EU, and so do businesses in Denmark. EU businesses outside Denmark do not.
    assert.match(description, locale === "da" ? /inkl\. moms for privatkunder i Danmark og EU samt virksomheder i Danmark\./ : /incl\. VAT for private customers in Denmark and the EU and businesses in Denmark\./,
      `${locale}: the VAT-inclusive price is offered to private customers in Denmark and the EU and to businesses in Denmark`);
    assert.doesNotMatch(description, locale === "da" ? /virksomheder(?! i Danmark\.)/ : /businesses(?! in Denmark\.)/, `${locale}: no business outside Denmark is offered the VAT-inclusive price`);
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

test("the contact note mentions only instant support, never booking", () => {
  for (const offer of [false, true]) for (const identity of [false, true]) {
    const copy = createBusinessCopy(identity, offer);
    assert.match(copy.en.contactNote, /There is no instant-support service\.$/);
    assert.match(copy.da.contactNote, /Der er ingen øjeblikkelig support\.$/);
    for (const locale of locales) assert.doesNotMatch(copy[locale].contactNote, /booking/i);
  }
});

test("offer copy and prices pair by position in the same order", () => {
  // The price cards and the hosting answer pair offer copy with prices by index.
  assert.deepEqual(vatInclusiveOffers.map(offer => offer.id), ["website", "app", "service"]);
  assert.deepEqual(publishedOffer.copy.en.offerCopy.map(offer => offer.title), ["A website", "A web app", "An integration"]);
  assert.deepEqual(publishedOffer.copy.da.offerCopy.map(offer => offer.title), ["En hjemmeside", "En webapp", "En integration"]);
});

// The opening words of each terms paragraph an answer quotes, in order. The answers pick
// paragraphs by position, so a reordered terms section fails here instead of quoting the
// wrong paragraph.
const quotedOpenings: Record<"en" | "da", Record<string, readonly string[]>> = {
  en: {
    "website-price": [],
    hosting: ["Hosting is optional."],
    "ending-hosting": ["Hosting is paid monthly and continues until it is ended.", "As a private customer you can in any case end hosting", "When hosting ends, I hand over your content and code"],
    "first-conversation": ["Get in touch and we’ll talk through your idea"],
  },
  da: {
    "website-price": [],
    hosting: ["Hosting er valgfri."],
    "ending-hosting": ["Hosting betales månedligt og fortsætter, indtil den opsiges.", "Som privatkunde kan du under alle omstændigheder opsige hostingen", "Når hostingen ophører, overdrager jeg dit indhold og din kode"],
    "first-conversation": ["Kontakt mig, så taler vi om din idé"],
  },
};

test("buyer answers come from the published offer and terms", () => {
  for (const locale of locales) {
    const { entries } = publishedFaq(locale);
    assert.deepEqual(entries.map(entry => entry.id), ["website-price", "hosting", "ending-hosting", "first-conversation"]);
    const answer = (id: string) => entries.find(entry => entry.id === id)!.answer;
    const offer = publishedOffer.copy[locale].offerCopy[0];
    assert.ok(answer("website-price").includes(formatDkk(locale, website.setup)));
    assert.ok(answer("website-price").includes(formatDkk(locale, launchSetupOf(website.setup))));
    // Like the launch note: the launch price is the one-time project price, and hosting is extra.
    assert.ok(answer("website-price").includes(locale === "da"
      ? `betaler ${formatDkk(locale, launchSetupOf(website.setup))} inkl. moms som projektets engangspris. Hosting koster derudover den normale månedspris.`
      : `pay ${formatDkk(locale, launchSetupOf(website.setup))} incl. VAT as the one-time project price. Hosting is charged on top at the normal monthly price.`), `${locale}: the launch price is the project price, with hosting on top`);
    assert.ok(answer("website-price").endsWith(offer.boundary));
    for (const item of offer.includes) assert.ok(answer("website-price").toLocaleLowerCase().includes(item.toLocaleLowerCase()));
    for (const { monthly } of vatInclusiveOffers) assert.ok(answer("hosting").includes(formatDkk(locale, monthly)));
    // Each answer quotes whole paragraphs of the published terms, never a paraphrase, and
    // exactly the paragraphs its question is about.
    const published = terms(locale);
    assert.deepEqual(Object.keys(quotedOpenings[locale]), entries.map(entry => entry.id), `${locale}: every answer lists the paragraphs it quotes`);
    for (const [id, openings] of Object.entries(quotedOpenings[locale])) {
      const expected = openings.map(opening => {
        const found = published.filter(paragraph => paragraph.startsWith(opening));
        assert.equal(found.length, 1, `${locale}: one terms paragraph opens with "${opening}"`);
        return found[0];
      });
      assert.deepEqual(published.filter(paragraph => answer(id).includes(paragraph)), expected, `${locale} ${id}: quotes the paragraphs that open with ${JSON.stringify(openings)}`);
      const positions = expected.map(paragraph => answer(id).indexOf(paragraph));
      assert.deepEqual(positions, [...positions].sort((a, b) => a - b), `${locale} ${id}: quotes them in this order`);
    }
    assert.ok(answer("hosting").startsWith(published.find(paragraph => paragraph.startsWith(quotedOpenings[locale].hosting[0]))!));
    assert.match(answer("first-conversation"), locale === "da" ? /Den første samtale er gratis/ : /The first conversation is free/);
    // The revised offer's terms stay out of the published answers.
    for (const entry of entries) assert.doesNotMatch(entry.answer, /Pace/);
  }
});

// Each answer restates these sentences of the revised terms. Changed terms fail here, so the
// answers are read again instead of silently promising something else (#1717).
const restatedTerms = {
  en: {
    "first-year": ["Domains, external services and usage-based charges are not part of the fixed prices."],
    "project-payment": ["Your proposal states when to pay.", "Work can begin once any required payment is confirmed."],
    "hosting-start": ["Hosting is paid from the 1st of the month after you order it and is free until then.", "You never pay for part of a month.", "are each paid in advance for each calendar month"],
    "hosting-end": ["Open your project request in the client portal to end Pace or all monthly services.", "Monthly billing ends after the billing month in which you cancel.", "When hosting ends, I hand over your content and code as described in your proposal."],
    "without-hosting": [`The first ${launchDiscount.limit} customers who order a project together with hosting get ${launchDiscount.percent}% off the project’s one-time price.`],
    domain: ["Your proposal states any such costs, or how they are calculated, before you accept."],
    "hosting-stops": ["Your proposal states the notice I give if I end hosting.", "If you have paid for a period after the end date, I refund that amount immediately."],
    prepare: [],
  },
  da: {
    "first-year": ["Domæner, eksterne tjenester og forbrugsafhængige gebyrer indgår ikke i de faste priser."],
    "project-payment": ["Dit tilbud oplyser, hvornår du skal betale", "Arbejdet kan begynde, når en eventuel påkrævet betaling er bekræftet."],
    "hosting-start": ["Hosting betales fra den 1. i måneden efter din bestilling og er gratis indtil da.", "Du betaler aldrig for en del af en måned.", "betales hver for sig forud for hver kalendermåned"],
    "hosting-end": ["Du kan opsige Pace eller alle månedlige ydelser ved at åbne din projektforespørgsel i kundeportalen.", "Den månedlige betaling ophører efter den faktureringsmåned, hvor du opsiger.", "Når hostingen ophører, overdrager jeg dit indhold og din kode som beskrevet i dit tilbud."],
    "without-hosting": [`De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, får ${launchDiscount.percent} % rabat på projektets engangspris.`],
    domain: ["Dit tilbud oplyser sådanne udgifter, eller hvordan de beregnes, før du accepterer."],
    "hosting-stops": ["Dit tilbud oplyser, med hvilket varsel jeg kan opsige hostingen.", "Har du betalt for en periode efter ophøret, tilbagebetaler jeg straks beløbet for den periode."],
    prepare: [],
  },
} as const;

test("website answers follow the offer data and the revised terms", () => {
  for (const locale of locales) {
    const { entries } = websiteFaq(locale);
    const answer = (id: string) => entries.find(entry => entry.id === id)!.answer;
    const revised = legalPage("terms", locale, true, true).sections.flatMap(section => section.blocks).filter(block => typeof block === "string").join("\n");
    assert.deepEqual(entries.map(entry => entry.id), Object.keys(restatedTerms[locale]));
    for (const [id, sentences] of Object.entries(restatedTerms[locale])) for (const sentence of sentences) assert.ok(revised.includes(sentence), `${locale} ${id}: the terms still say "${sentence}"`);
    const year = 12 * website.monthly;
    for (const amount of [website.setup, website.monthly, website.setup + year, launchSetupOf(website.setup), launchSetupOf(website.setup) + year]) assert.ok(answer("first-year").includes(formatDkk(locale, amount)), `${locale}: ${amount}`);
    assert.ok(answer("first-year").includes(`${formatDkk(locale, launchSetupOf(website.setup) + year)}${locale === "da" ? "" : "."} ${launchAvailability(locale)}`), `${locale}: the caveat follows the launch price`);
    assert.ok(answer("without-hosting").includes(formatDkk(locale, website.setup)));
    assert.match(answer("without-hosting"), locale === "da" ? /Introduktionsprisen gælder kun sammen med hosting/ : /The introductory price only applies together with hosting/);
    // No delivery time is promised (#903).
    for (const { question, answer: text } of entries) assert.doesNotMatch(question + text, /How long|Hvor lang tid|\b(?:weeks|uger)\b/i);
  }
});

test("the web app and integration answers use their own prices and the website's terms", () => {
  for (const locale of locales) for (const offer of vatInclusiveOffers) {
    const { entries } = costFaq(locale, offer.id);
    const site = websiteFaq(locale).entries;
    assert.deepEqual(entries.map(entry => entry.id), ["first-year", "without-hosting", "hosting-end"]);
    // The terms are the same for every service, and the test above compares the website's answers with them.
    assert.deepEqual(entries[2], site.find(entry => entry.id === "hosting-end"));
    const year = 12 * offer.monthly;
    const launch = launchSetupOf(offer.setup);
    for (const amount of [offer.setup, offer.monthly, offer.setup + year, launch, launch + year]) assert.ok(entries[0].answer.includes(formatDkk(locale, amount)), `${locale} ${offer.id}: ${amount}`);
    assert.ok(entries[1].answer.includes(formatDkk(locale, offer.setup)));
    assert.ok(entries[0].answer.includes(launchAvailability(locale)), "the introductory price keeps its caveat");
    // A price names its own service, also in the middle of a sentence.
    const others = { website: /website|hjemmeside/i, app: /web ?app/i, service: /integration/i };
    for (const [id, name] of Object.entries(others)) assert.equal(name.test(entries.slice(0, 2).map(entry => entry.question + entry.answer).join(" ")), id === offer.id, `${locale} ${offer.id}: ${id}`);
    const ended = costFaq(locale, offer.id, false).entries.map(entry => entry.answer).join("\n");
    assert.doesNotMatch(ended, /introductory|introduktions(?:pris|tilbud)| {2}|\.\.|undefined|false/i, `${locale} ${offer.id}: the offer is gone and the sentences are whole`);
    for (const amount of [launch, launch + year]) assert.ok(!ended.includes(formatDkk(locale, amount)), `${locale} ${offer.id}: no introductory amount`);
  }
});

test("the launch price is never named without its availability caveat", () => {
  for (const locale of locales) {
    const caveat = launchAvailability(locale);
    assert.match(caveat, new RegExp(`${launchDiscount.limit}`), `${locale}: the caveat names the order that ends the offer`);
    assert.ok(caveat.includes(launchEnds[locale]), `${locale}: the caveat names the last day`);
    assert.match(caveat, locale === "da" ? /Dit skriftlige tilbud bekræfter, om der stadig er en plads/ : /Your proposal confirms whether the introductory price is still available/);
    // The same sentences close the launch note on the price cards, in every release.
    for (const offer of [false, true]) for (const identity of [false, true]) {
      assert.ok(createBusinessCopy(identity, offer)[locale].launchNote.endsWith(` ${caveat}`), `${locale}: the launch note ends with the caveat`);
    }
    const priceAnswer = publishedFaq(locale).entries.find(entry => entry.id === "website-price")!.answer;
    const launchPrice = formatDkk(locale, launchSetupOf(website.setup));
    assert.ok(priceAnswer.indexOf(caveat) > priceAnswer.indexOf(launchPrice), `${locale}: the caveat follows the launch price`);
  }
});

test("no answer names the introductory price once the offer has ended", () => {
  for (const locale of locales) {
    const year = 12 * website.monthly;
    for (const faq of [publishedFaq(locale, false), websiteFaq(locale, false)]) {
      const text = faq.entries.map(entry => entry.answer).join("\n");
      assert.doesNotMatch(text, /introductory|introduktions(?:pris|tilbud|rabat)|first 50|første 50|31 March|31\. marts/i, `${locale}: the offer is gone`);
      for (const amount of [launchSetupOf(website.setup), launchSetupOf(website.setup) + year]) assert.ok(!text.includes(formatDkk(locale, amount)), `${locale}: no introductory amount`);
      assert.doesNotMatch(text, / {2}|\.\.|undefined|false/, `${locale}: the shorter answers read as whole sentences`);
    }
    const answers = websiteFaq(locale, false).entries;
    assert.ok(answers[0].answer.includes(formatDkk(locale, website.setup + year)), `${locale}: the first year keeps its normal price`);
    assert.ok(answers.find(entry => entry.id === "without-hosting")!.answer.endsWith(locale === "da" ? `Uden hosting koster hjemmesiden ${formatDkk(locale, website.setup)} inkl. moms.` : `Without hosting, the website costs ${formatDkk(locale, website.setup)} incl. VAT.`));
    assert.deepEqual(answers.map(entry => entry.id), websiteFaq(locale).entries.map(entry => entry.id), `${locale}: the same questions`);
  }
});

test("project duration waits for the January wording (#1495)", () => {
  for (const locale of locales) {
    const { entries } = publishedFaq(locale);
    assert.ok(!entries.some(entry => entry.id === "timing"), `${locale}: no timing answer`);
    for (const entry of entries) assert.doesNotMatch(entry.question, /How long does a project take|Hvor lang tid tager et projekt/);
    const schedule = terms(locale).find(paragraph => paragraph.startsWith(locale === "da" ? "Dit tilbud oplyser tidsplanen." : "Your proposal states the schedule."));
    assert.ok(schedule, `${locale}: the terms still state the schedule`);
    for (const entry of entries) assert.ok(!entry.answer.includes(schedule), `${locale}: no answer quotes the delivery window`);
  }
});

test("structured data repeats the page's offers without a postal address", () => {
  const offers = vatInclusiveOffers.map(offer => ({ ...offer, title: offer.id, description: offer.id }));
  const faq = publishedFaq("en").entries;
  const base = { locale: "en" as const, description: "D", catalogue: "C", offers, logo: "/favicon.png", image: "https://devantler.tech/_astro/profile.webp", founderSameAs: ["https://example.invalid/"] };
  const data = JSON.parse(homeStructuredData({ ...base, faq, email: "ned@devantler.tech" }));
  const [business, website, questions] = data["@graph"];
  assert.deepEqual(website, { "@type": "WebSite", name: company.name, url: "https://devantler.tech/" });
  assert.equal(business["@type"], "Organization");
  assert.equal(business["@id"], "https://devantler.tech/#business");
  assert.equal(business.logo, "https://devantler.tech/favicon.png");
  assert.equal(business.email, "ned@devantler.tech");
  assert.ok(!("address" in business));
  assert.deepEqual(business.sameAs, ["https://github.com/devantler-tech"], "the business lists its public GitHub profile");
  assert.deepEqual(business.founder, { "@type": "Person", name: company.owner, sameAs: ["https://example.invalid/"] });
  const prices = business.hasOfferCatalog.itemListElement.map((item: { price: number; priceSpecification: { valueAddedTaxIncluded: boolean } }) => [item.price, item.priceSpecification.valueAddedTaxIncluded]);
  assert.deepEqual(prices, vatInclusiveOffers.flatMap(offer => [[offer.setup, true], [offer.monthly, true]]));
  type StructuredOfferNode = { "@id": string; price: number; priceSpecification: { "@type": string; price: number; valueAddedTaxIncluded: boolean; referenceQuantity?: { value: number; unitCode: string } } };
  const items: StructuredOfferNode[] = business.hasOfferCatalog.itemListElement;
  // The VAT-inclusive prices hold for every private customer and every business in Denmark,
  // so no Offer is limited to a region; the terms explain the EU business exception.
  for (const item of items) assert.ok(!("eligibleRegion" in item), `${item["@id"]}: no region limit`);
  assert.deepEqual(business.areaServed.map((area: { name: string }) => area.name), ["Denmark", "European Union"], "the business still serves the EU");
  for (const offer of vatInclusiveOffers) {
    const setup = items.find(item => item["@id"] === `https://devantler.tech/#offer-${offer.id}`)!;
    const hosting = items.find(item => item["@id"] === `https://devantler.tech/#offer-${offer.id}-hosting`)!;
    assert.deepEqual([setup.price, setup.priceSpecification.price, setup.priceSpecification["@type"]], [offer.setup, offer.setup, "PriceSpecification"]);
    assert.ok(!("referenceQuantity" in setup.priceSpecification), `${offer.id}: the one-time price has no unit`);
    assert.deepEqual([hosting.price, hosting.priceSpecification.price, hosting.priceSpecification["@type"]], [offer.monthly, offer.monthly, "UnitPriceSpecification"]);
    assert.deepEqual(hosting.priceSpecification.referenceQuantity, { "@type": "QuantitativeValue", value: 1, unitCode: "MON" });
  }
  assert.equal(questions["@type"], "FAQPage");
  assert.deepEqual(questions.mainEntity.map((item: { name: string; acceptedAnswer: { text: string } }) => [item.name, item.acceptedAnswer.text]), faq.map(entry => [entry.question, entry.answer]));
  assert.ok(questions.mainEntity[0].acceptedAnswer.text.includes(launchAvailability("en")), "the structured launch price keeps its caveat");
  const withoutOptional = JSON.parse(homeStructuredData(base));
  assert.deepEqual(withoutOptional["@graph"].map((item: { "@type": string }) => item["@type"]), ["Organization", "WebSite"], "no FAQPage without visible answers");
  assert.ok(!("email" in withoutOptional["@graph"][0]), "no email unless the page shows it");
  assert.ok(!homeStructuredData({ ...base, description: "</script><script>" }).includes("</script>"), "inline data cannot close its element");
  const [danish, danishWebsite] = JSON.parse(homeStructuredData({ ...base, locale: "da" }))["@graph"];
  assert.deepEqual(danishWebsite, website, "both homepages describe the same site");
  assert.equal(danish["@id"], business["@id"], "both homepages describe the same business");
  assert.deepEqual(danish.sameAs, business.sameAs, "both homepages list the same business profile");
  assert.equal(danish.url, "https://devantler.tech/da/");
});

test("hosting offer names keep acronyms in the project title", () => {
  const base = { description: "D", catalogue: "C", logo: "/favicon.png", image: "/favicon.png", founderSameAs: [] };
  const offer = { id: "api", description: "D", setup: 1, monthly: 1 };
  const hostingName = (locale: "en" | "da", title: string) =>
    JSON.parse(homeStructuredData({ ...base, locale, offers: [{ ...offer, title }] }))["@graph"][0].hasOfferCatalog.itemListElement[1].name;
  assert.equal(hostingName("en", "A web API"), "Hosting for a web API");
  assert.equal(hostingName("da", "En web-API"), "Hosting af en web-API");
  assert.equal(hostingName("en", "A website"), "Hosting for a website");
});

// The properties schema.org defines for each type used, own or inherited (checked on
// schema.org on 17 December 2026). Organization is not a LocalBusiness, so it needs no address.
const thing = ["name", "url", "description", "image", "sameAs"];
const creativeWork = [...thing, "inLanguage", "mainEntity", "text"];
const schemaProperties: Record<string, string[]> = {
  WebSite: creativeWork,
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
      faq: publishedFaq(locale).entries, email: "ned@devantler.tech", logo: "/favicon.png", image: "/favicon.png", founderSameAs: ["https://example.invalid/"] }));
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

test("the right of withdrawal by the prices links to a section the terms have", () => {
  for (const locale of ["en", "da"] as const) {
    const { sections } = legalPage("terms", locale, true, true);
    assert.equal(sections.filter(section => section.title === withdrawalCopy[locale].section).length, 1, locale);
  }
});
