// cspell:words butik introduktions opdigtet ordrer playsinline regnskabet
import { existsSync } from "node:fs";
import { readFile, readdir, stat } from "node:fs/promises";
import { readingPaths } from "../../src/data/journal-reading.mjs";
import assert from "node:assert/strict";
import { parse } from "parse5";
import { readerText } from "../../scripts/reader-text.mjs";
import { coachPageFrom, isVisible, launchOffered, netPricesFrom, serviceAnswersFrom, websiteCheckFrom } from "../../src/data/schedule.mjs";
import { elementsIn, outputEnabled, outputRoot as root, outputScripts, readOutputPage } from "./site-output-fixture.mjs";
import { checkServiceEnquiry, hostingEnquiry, serviceEnquiries } from "./service-enquiries.mjs";
import { checkNotFoundOutput } from "./check-not-found-output.mjs";

/** @param {import("parse5").DefaultTreeAdapterTypes.Element} element @param {string} name */
const attributeOf = (element, name) => element.attrs.find(value => value.name === name)?.value;

const enabled = outputEnabled(process.argv[2]);
const readings = readingPaths();
const integrationOffer = enabled && process.env.FEATURE_INTEGRATION_OFFER_PAGE === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
const webAppOffer = enabled && process.env.FEATURE_WEB_APP_OFFER_PAGE === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
const websiteOffer = enabled && process.env.FEATURE_WEBSITE_OFFER_PAGE === "true" && process.env.FEATURE_OFFER_COPY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
const hostingOffer = websiteOffer && process.env.FEATURE_HOSTING_OFFER_PAGE === "true";
const enquiries = { ...serviceEnquiries, hosting: hostingEnquiry };
const githubOrganizationProfile = "https://github.com/devantler-tech";
const githubHost = new URL(githubOrganizationProfile).hostname;
const founderLinkedInProfile = "https://www.linkedin.com/in/nikolai-emil-damm-14a786150/";
/** @type {{ addons: { id: string, price: number }[] }} What the portal sells, and for how much. */
const { addons: soldAddons } = JSON.parse(await readFile(new URL("../../server/internal/identity/offerings.json", import.meta.url), "utf8"));
await checkNotFoundOutput(root, enabled, { websites: websiteOffer, "web-apps": webAppOffer, integrations: integrationOffer });
const pages = [
  ["index.html", "en", "I build websites"],
  ["da/index.html", "da", "Jeg bygger hjemmesider"],
  ["about/index.html", "en", "About Devantler Tech"],
  ["da/about/index.html", "da", "Om Devantler Tech"],
];
for (const [path, locale, title] of pages) {
  const html = await readOutputPage(path, enabled, `missing enabled candidate route: ${path}`);
  if (html === null) continue;
  assert.ok(html.includes(`<html lang="${locale}">`));
  assert.ok(html.includes(`<h1`) && html.includes(title));
  assert.ok(html.includes("Nikolai Emil Damm"));
  const document = parse(html);
  const isHome = path === "index.html" || path === "da/index.html";
  const suffix = isHome ? "" : "about/";
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech/${locale === "da" ? "da/" : ""}${suffix}"`));
  for (const language of ["en", "da", "x-default"]) assert.ok(html.includes(`hreflang="${language}"`));
  assert.ok(html.includes('id="theme-select"'));
  const languageGroup = html.match(/<div\b[^>]*class="languages(?:\s[^"]*)?"[^>]*>/)?.[0] ?? "";
  const languageLabel = locale === "da" ? "Vælg sprog" : "Choose language";
  assert.ok(languageGroup.includes("role=\"group\"") && languageGroup.includes(`aria-label="${languageLabel}"`), "language choices have a localized accessible group name");
  const footer = html.match(/<footer\b[^>]*data-business-footer[^>]*>[\s\S]*?<\/footer>/)?.[0] ?? "";
  assert.equal(footer.split('<span data-release-version="footer" hidden=""></span>').length, 2, "one hidden deployment-version slot in the shared footer");
  const header = html.match(/<header\b[^>]*>[\s\S]*?<\/header>/)?.[0] ?? "";
  const start = locale === "da" ? "/da/" : "/";
  for (const [service, released] of /** @type {const} */ ([["websites", websiteOffer], ["web-apps", webAppOffer], ["integrations", integrationOffer], ["hosting", hostingOffer]])) {
    assert.equal(footer.includes(`href="${start}${service}/"`), released, `the footer links to ${service} only when released`);
    assert.equal(header.includes(`href="${start}${service}/"`), released, `the menu links to ${service} only when released`);
  }
  assert.equal(header.split(`href="${start}#services"`).length, 2, "the menu leads to the prices once");
  assert.ok(header.includes('popovertarget="site-menu"') && /<nav id="site-menu" popover/.test(header), "the phone menu opens without a script");
  assert.ok(!html.includes('href="https://devantler.tech/blog/"'), "migrated Journal archive actions stay local");
  if (!isHome) assert.ok(html.includes("/pdfs/nikolai-emil-damm-cv.pdf"));
  if (isHome) {
    assert.doesNotMatch(html, /earlier research|tidligere forskning/i, "Home introduces selected professional work");
    for (const section of ["hero-title", "quality-title", "services", "work", "process", "contact"]) {
      assert.ok(html.includes(`id="${section}"`), `missing homepage destination ${section}`);
    }
    assert.ok(html.indexOf('id="quality-title"') < html.indexOf('id="services"'), "quality precedes prices");
    for (const [id, setup, monthly] of [["website",6000,300],["app",15000,800],["service",9500,500]]) {
      assert.match(html, new RegExp(`data-offer="${id}"[^>]*data-setup="${setup}"[^>]*data-monthly="${monthly}"`));
    }
    const services = html.match(/<section\b[^>]*id="services"[^>]*>([\s\S]*?)<\/section>/)?.[1] ?? "";
    const priceClarityPreview = process.env.FEATURE_PROJECT_PRICE_CLARITY === "true";
    const regularPriceLabel = locale === "da" ? "Normalpris uden introduktionsrabat" : "Normal price without the introductory discount";
    const currentPriceLabel = locale === "da" ? "Normalpris efter introduktionstilbuddet" : "Normal price after the introductory offer";
    const noHostingPriceNote = locale === "da"
      ? "Bestiller du uden hosting, gælder den normale engangspris."
      : "The normal one-time price applies to projects ordered without hosting.";
    const offered = launchOffered();
    const fixedPriceLabel = locale === "da" ? "Fast pris" : "Fixed price";
    assert.equal(services.split(new RegExp(`>${!offered ? fixedPriceLabel : priceClarityPreview ? regularPriceLabel : currentPriceLabel}\\b`)).length - 1, 3,
      "each price card uses the regular-price label for the selected build");
    assert.doesNotMatch(services, /<(?:del|s)\b/, "no price is struck through: nobody has paid the normal price yet");
    assert.equal(services.match(/data-launch-setup="\d+"[^>]*>\s*<span\b[\s\S]*?<strong\b[^>]*>[^<]+<\/strong>(?:<!--[^>]*-->|\s|<span class="net-price[^>]*>[^<]*<\/span>)*<span class="launch-after/g)?.length ?? 0, offered ? 3 : 0,
      "a screen reader hears the introductory amount right after its label, before the price afterwards");
    assert.equal(services.split(locale === "da" ? "dog senest til og med 31. marts 2027" : "until 31 March 2027 at the latest").length - 1, offered ? 3 : 0,
      "each price card names the last day of the introductory price");
    if (!offered) for (const shown of [readerText(html), ...[...html.matchAll(/\bcontent="([^"]*)"/g)].map(match => match[1])]) {
      assert.doesNotMatch(shown, /introductory (?:price|offer|discount)|introduktions(?:pris|rabat|tilbud)/i, "Home no longer mentions the ended offer");
    }
    assert.equal(services.includes(`<a href="${locale === "da" ? "/da" : ""}/terms/#withdrawal"`), process.env.FEATURE_COMPANY_IDENTITY === "true",
      "the prices link to the right of withdrawal when the terms page exists");
    assert.equal(services.includes(noHostingPriceNote), priceClarityPreview && offered,
      "the price without hosting is explained only when the clarification is enabled");
    const integrationPath = locale === "da" ? "/da/integrations/" : "/integrations/";
    assert.equal(services.includes(`href="${integrationPath}"`), integrationOffer, "Home links to the localized integration offer only when enabled");
    assert.equal(services.includes('id="offer-service"'), integrationOffer, "the integration offer links back to the exact price card");
    assert.equal(services.includes(`href="${locale === "da" ? "/da/" : "/"}web-apps/"`), webAppOffer, "Home links to the localized web-app offer only when enabled");
    assert.equal(services.includes(`href="${locale === "da" ? "/da/" : "/"}websites/"`), websiteOffer, "Home links to the localized website offer only when enabled");
    assert.equal(services.includes(`href="${locale === "da" ? "/da/" : "/"}hosting/"`), hostingOffer, "Home links to the page about moving an existing project only when enabled");
    assert.equal(/<article\b[^>]*id="offer-web-app"[^>]*data-offer="app"/.test(services), webAppOffer, "the web-app price card has a stable anchor");
    const location = services.match(/<p\b[^>]*data-hosting-location[^>]*>([\s\S]*?)<\/p>/)?.[1];
    assert.ok(location, "the verified hosting location sits with the hosting offer");
    assert.match(location, locale === "da" ? /i EU på servere hos Hetzner/ : /in the EU, on Hetzner servers/);
    assert.match(location, locale === "da" ? /andre leverandører og placeringer/ : /other providers and locations/, "connected services are not claimed to stay in the EU");
    assert.doesNotMatch(location, /Denmark|Danmark|GDPR|certif|complian|all (?:customer )?data|alle data/i, "no residency, compliance or certification claim");
    assert.ok(html.includes('href="https://ascoachingogvaner.dk/"'));
    const caseStudyPreview = process.env.FEATURE_COACHING_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
    const caseStudyPath = `/${locale === "da" ? "da/" : ""}projects/#as-coaching-og-vaner`;
    assert.equal(html.includes(`href="${caseStudyPath}"`), caseStudyPreview, "the homepage links to its localized case study only in the preview");
    assert.ok(html.includes(`href="/${locale === "da" ? "da/" : ""}projects/"`));
    assert.ok(html.includes(`href="/${locale === "da" ? "da/" : ""}about/"`));
    assert.ok(html.includes('href="/" lang="en"') && html.includes('href="/da/" lang="da"'));
    assert.doesNotMatch(html, /Family project|family member|Familieprojekt|familiemedlem|Wedding App/);
    const publicHosts = elementsIn(document, "a").map(link => new URL(attributeOf(link, "href") ?? "", "https://devantler.tech").hostname);
    assert.ok(!publicHosts.some(host => host === githubHost || host.endsWith(`.${githubHost}`)), "Home has no visible GitHub links");
    assert.ok(!readerText(html).toLowerCase().includes(githubHost), "Home has no visible GitHub address");
    assert.equal(/mailto:|CVR|46830385/.test(html),process.env.FEATURE_COMPANY_IDENTITY === "true", "company disclosure follows the declared build profile");
    assert.ok(html.includes(`href="${founderLinkedInProfile}"`));
    assert.ok(html.includes("<picture") && html.includes('type="image/avif"') && html.includes('type="image/webp"'));
  }
  const emitted = outputScripts(html);
  const structured = emitted.filter(script => script.attrs.some(attribute => attribute.name === "type" && attribute.value === "application/ld+json"));
  assert.equal(structured.length, isHome ? 1 : 0, "Home carries the business structured data and About carries none");
  if (isHome) checkHomeStructuredData(html, locale, structured[0]);
  const scripts = emitted.filter(script => !structured.includes(script));
  const expected = [/^\/_app\/immutable\/assets\/theme\.[A-Za-z0-9_-]+\.js$/];
  if (isHome) expected.push(/^\/_app\/immutable\/assets\/film\.[A-Za-z0-9_-]+\.js$/);
  if (isHome && html.includes("data-copy-address")) expected.unshift(/^\/_app\/immutable\/assets\/copy-address\.[A-Za-z0-9_-]+\.js$/);
  assert.equal(scripts.length, expected.length, "only the local controllers for this route");
  for (const [index, script] of scripts.entries()) {
    const src = script.attrs.find(attribute => attribute.name === "src")?.value;
    assert.ok(src, "every script has a local asset");
    assert.match(src, expected[index]);
    const type = script.attrs.find(attribute => attribute.name === "type")?.value;
    assert.equal(type, src.includes("/copy-address.") ? "module" : undefined, "only the copy controller is a module");
    await readFile(new URL(src.slice(1), root));
  }
  const film = elementsIn(document, "figure").find(node => attributeOf(node, "data-film") !== undefined);
  assert.equal(film !== undefined, isHome, "only the home page shows the film");
  if (film) {
    const [video] = elementsIn(film, "video");
    // It has no sound, waits for a click, stops by itself, and can be controlled without the script.
    for (const name of ["muted", "playsinline", "controls"]) assert.notEqual(attributeOf(video, name), undefined, `the film is ${name}`);
    for (const name of ["autoplay", "loop"]) assert.equal(attributeOf(video, name), undefined, `the film has no ${name}`);
    assert.equal(attributeOf(video, "preload"), "none", "the film costs nothing until somebody starts it");
    assert.ok(attributeOf(video, "aria-label"), "the film says what it shows");
    const sources = elementsIn(video, "source").map(node => attributeOf(node, "src") ?? "");
    assert.equal(new Set(sources).size, 4, "one film for computers and one for phones, each in two formats");
    for (const source of sources) {
      assert.match(source, new RegExp(`/film-${locale}-`), "the film speaks the language of the page");
      const { size } = await stat(new URL(source.slice(1), root));
      assert.ok(size > 100_000 && size < 3_200_000, `${source} is a whole film that still loads quickly`);
    }
  }
  assert.doesNotMatch(html, /sveltekit\.start|data:text\/javascript/, "no application hydration or inline program URLs");
}

/**
 * Read one localized offer page and check its language, heading, title, addresses and price card link.
 * @param {boolean} released @param {"en"|"da"} locale @param {keyof typeof enquiries} route @param {string} priceCard
 */
async function readOfferPage(released, locale, route, priceCard) {
  const home = locale === "da" ? "/da/" : "/";
  const path = `${home}${route}/`;
  const html = await readOutputPage(`${path.slice(1)}index.html`, released, `missing localized offer: ${path}`);
  if (html === null) return null;
  const offer = enquiries[route][locale];
  const inquiry = checkServiceEnquiry(html, path, locale, offer);
  const { title } = offer;
  assert.ok(html.includes(`<title>${title} | Devantler Tech</title>`));
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech${path}"`));
  assert.ok(html.includes(`hreflang="en" href="https://devantler.tech/${route}/"`));
  assert.ok(html.includes(`hreflang="da" href="https://devantler.tech/da/${route}/"`));
  assert.ok(html.includes(`href="${home}#${priceCard}"`), "the offer opens the local price card");
  // A visitor sees which service this is and reaches the other two from the same bar.
  const bar = html.match(/<nav class="service-nav[^"]*"[\s\S]*?<\/nav>/)?.[0] ?? "";
  assert.match(bar, new RegExp(`<a href="${path}" aria-current="page"`), "the service bar marks this page");
  const document = parse(html);
  if (route !== "hosting") checkServiceStructuredData(document, locale, path);
  checkClosingInquiry(document, path, inquiry);
  return { html, inquiry };
}

/**
 * The questions and the address can be read without an email app.
 * @param {import("parse5").DefaultTreeAdapterTypes.Document} document @param {string} path @param {URL} inquiry
 */
function checkClosingInquiry(document, path, inquiry) {
  const closing = elementsIn(document, "section").find(section => attributeOf(section, "aria-labelledby") === "closing-title");
  assert.ok(closing, `${path} ends with the inquiry`);
  assert.ok(elementsIn(closing, "a").some(link => attributeOf(link, "href") === inquiry.href), `${path} opens the email from the closing inquiry`);
  assert.deepEqual(elementsIn(closing, "li").map(textOf), inquiry.searchParams.get("body")?.split("\r\n\r\n"), `${path} shows the questions the email asks`);
  assert.ok(elementsIn(closing, "p").some(node => node.childNodes.length === 1 && node.childNodes[0]?.nodeName === "#text" && textOf(node).includes(inquiry.pathname)), `${path} shows the address as plain text`);
}

/**
 * From their moment on, each price has the same price without VAT right after it, and never before (#2441).
 * @param {string} prices @param {number[]} amounts @param {string} locale
 */
function checkNetPrices(prices, amounts, locale) {
  const expected = amounts.map((amount, i) => {
    const net = new Intl.NumberFormat(locale === "da" ? "da-DK" : "en-GB").format(amount / 1.25);
    const month = i === amounts.length - 1;
    return locale === "da" ? `${net} kr.${month ? " / måned" : ""} ekskl. moms` : `DKK ${net}${month ? " / month" : ""} excl. VAT`;
  });
  const shown = [...prices.matchAll(/class="net-price[^"]*"[^>]*>([^<]*)</g)];
  assert.deepEqual(shown.map(([, text]) => text.trim()), isVisible(netPricesFrom) ? expected : [], "each price shows what it is without VAT, from its moment on");
  for (const [i, { index }] of shown.entries()) {
    const gross = new Intl.NumberFormat(locale === "da" ? "da-DK" : "en-GB").format(amounts[i]);
    assert.ok(prices.slice(shown[i - 1]?.index ?? 0, index).includes(gross), `the price with VAT, ${gross}, is read first`);
  }
}

/**
 * The amounts must be the ones on the homepage card a buyer compares them with. Returns that card.
 * @param {string} pricing @param {string} locale @param {string} id
 */
async function assertHomepagePrice(pricing, locale, id) {
  const homePage = await readOutputPage(`${locale === "da" ? "da/" : ""}index.html`, true, "missing homepage");
  const card = homePage?.match(new RegExp(`<article\\b[^>]*data-offer="${id}"[^>]*>[\\s\\S]*?</article>`))?.[0] ?? "";
  const offered = launchOffered();
  const amounts = [/data-setup="(\d+)"/, ...(offered ? [/data-launch-setup="(\d+)"/] : []), /data-monthly="(\d+)"/].map(pattern => Number(card.match(pattern)?.[1]));
  assert.ok(amounts.every(amount => amount > 0), "the homepage card states every amount");
  for (const amount of amounts) {
    const grouped = new Intl.NumberFormat(locale === "da" ? "da-DK" : "en-GB").format(amount);
    assert.ok(pricing.includes(locale === "da" ? `${grouped} kr.` : `DKK ${grouped}`), `the page shows the homepage amount ${grouped}`);
  }
  assert.equal((locale === "da" ? /de første 50 kunder, der vælger hosting/ : /first 50 customers who choose hosting/).test(pricing), offered, "launch eligibility sits with the price while the offer runs");
  assert.equal(pricing.split(locale === "da" ? "inkl. moms" : "incl. VAT").length - 1, amounts.length, "every amount carries its VAT marker");
  checkNetPrices(card, amounts, locale);
  checkNetPrices(pricing, amounts, locale);
  return card;
}

const integrationQuestions = {
  en: ["What happens today?", "Which systems should send and receive the information?", "When would you like it ready? (Optional)"],
  da: ["Hvordan foregår arbejdet i dag?", "Hvilke systemer skal sende og modtage oplysningerne?", "Hvornår skal det være klar? (Valgfrit)"],
};
for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const page = await readOfferPage(integrationOffer, locale, "integrations", "offer-service");
  if (page === null) continue;
  const { html, inquiry } = page;
  assert.equal(html.includes(`href="${home}projects/#bookkeeper-integration"`), process.env.FEATURE_BOOKKEEPER_CASE_STUDY === "true", "the example links only to a released case");
  assert.match(html, /id="numina-title"[^>]*>[^<]+ Numina\?</, "Numina users see what has been built for them");

  await assertHomepagePrice(html.match(/<section\b[^>]*data-offer-price[^>]*>[\s\S]*?<\/section>/)?.[0] ?? "", locale, "service");

  assert.deepEqual(inquiry.searchParams.get("body")?.split("\r\n\r\n"), integrationQuestions[locale]);
}

for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const page = await readOfferPage(webAppOffer, locale, "web-apps", "offer-web-app");
  if (page === null) continue;
  const { html, inquiry } = page;
  assert.equal(html.includes(`href="${home}projects/#workshop-demo"`), process.env.FEATURE_WORKSHOP_CASE_STUDY === "true", "the demo links only to a released case");
  assert.match(html, /CSV/);

  await assertHomepagePrice(html.match(/<section\b[^>]*data-offer-price[^>]*>[\s\S]*?<\/section>/)?.[0] ?? "", locale, "app");

  assert.equal(inquiry.searchParams.get("body")?.split("\r\n\r\n").length, 3, "the email asks three editable questions");
}

const integrationExample = integrationOffer && process.env.FEATURE_INTEGRATION_EXAMPLE === "true";
const exampleTitles = { en: "See an order reach the accounts", da: "Se en ordre lande i regnskabet" };
for (const locale of /** @type {const} */ (["en", "da"])) {
  const start = locale === "da" ? "/da/integrations/" : "/integrations/";
  const path = `${start}example/`;
  const service = await readOutputPage(`${start.slice(1)}index.html`, integrationOffer, "the integrations page");
  if (service !== null) assert.equal(service.includes(`href="${path}"`), integrationExample, "the integrations page leads to the example only when it is released");
  const html = await readOutputPage(`${path.slice(1)}index.html`, integrationExample, "the integration example");
  if (html === null) continue;
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech${path}"`));
  assert.ok(html.includes(`href="${start}#pricing-title"`), "the example leads to the localized price");
  assert.ok(service?.includes('id="pricing-title"'), "the price link has a place to land");
  const inquiry = checkServiceEnquiry(html, path, locale, { title: exampleTitles[locale], subject: enquiries.integrations[locale].subject });
  assert.deepEqual(inquiry.searchParams.get("body")?.split("\r\n\r\n"), integrationQuestions[locale], `${path} opens the three integration questions`);
  checkClosingInquiry(parse(html), path, inquiry);
  assert.match(html, locale === "da" ? /opdigtet butik og opdigtede ordrer/ : /made-up shop and made-up orders/, "the example says that it is made up");
  assert.match(html, /data-example-controls[^>]* hidden/, "without a script there is no button that does nothing");
  assert.equal(outputScripts(html).filter(script => /\/integration-example\.[A-Za-z0-9_-]+\.js$/.test(attributeOf(script, "src") ?? "")).length, 1, "one local script runs it");
}

/** @param {any} node @returns {string} */
function textOf(node) {
  return node.nodeName === "#text" ? node.value : (node.childNodes ?? []).map(textOf).join("");
}

/**
 * Check the structured price against the amount a visitor reads.
 * @param {any} offer @param {string} id @param {string} shown @param {"en"|"da"} locale @param {boolean} monthly
 */
function checkServicePrice(offer, id, shown, locale, monthly) {
  assert.equal(offer?.["@id"], id, `${id} is published`);
  assert.equal(offer["@type"], "Offer", `${id} is an Offer`);
  const period = locale === "da" ? " / måned" : " / month";
  if (monthly) assert.ok(shown.endsWith(period), `${id} shows the monthly period`);
  const amount = monthly ? shown.slice(0, -period.length) : shown;
  const digits = amount.match(locale === "da" ? /^(\d+(?:\.\d{3})*) kr\.$/ : /^DKK (\d+(?:,\d{3})*)$/)?.[1];
  assert.ok(digits, `${id} shows a DKK amount`);
  const price = Number(digits.replace(/[.,]/g, ""));
  assert.equal(offer.price, price, `${id} matches the amount on the page`);
  assert.equal(offer.priceCurrency, "DKK", `${id} is in DKK`);
  const specification = offer.priceSpecification;
  assert.equal(specification?.["@type"], monthly ? "UnitPriceSpecification" : "PriceSpecification", `${id} has the right billing type`);
  assert.equal(specification.price, price, `${id} specifies the displayed price`);
  assert.equal(specification.priceCurrency, "DKK", `${id} specifies DKK`);
  assert.equal(specification.valueAddedTaxIncluded, true, `${id} includes VAT`);
  assert.deepEqual(specification.referenceQuantity, monthly ? { "@type": "QuantitativeValue", value: 1, unitCode: "MON" } : undefined,
    `${id} specifies the displayed billing period`);
}

/** @param {any[]} graph @param {string} path */
function checkBusinessIdentity(graph, path) {
  const organizations = graph.filter(item => item["@type"] === "Organization");
  assert.equal(organizations.length, 1, `${path} describes one Organization`);
  const [business] = organizations;
  assert.equal(business["@id"], "https://devantler.tech/#business", `${path} uses the canonical Organization ID`);
  assert.deepEqual(business.sameAs, [githubOrganizationProfile], `${path} lists exactly one GitHub organization profile`);
  for (const service of graph.filter(item => item["@type"] === "Service")) {
    assert.deepEqual(service.provider, { "@id": business["@id"] }, `${service["@id"]} identifies its provider`);
  }
  return business;
}

/** @param {any[]} graph @param {string} brand @param {string} path */
function checkWebsiteIdentity(graph, brand, path) {
  const websites = graph.filter(item => item["@type"] === "WebSite");
  assert.equal(websites.length, 1, `${path} describes one WebSite`);
  const [website] = websites;
  assert.equal(website.name, brand, `${path} uses the visible brand as the site name`);
  assert.equal(website.url, "https://devantler.tech/", `${path} uses the domain root for the site URL`);
  return website;
}

/** @param {import("parse5").DefaultTreeAdapterTypes.Element} footer @param {string} path */
function footerBrand(footer, path) {
  const brand = elementsIn(footer, "a").find(link => (attributeOf(link, "class") ?? "").split(/\s+/).includes("brand"));
  assert.ok(brand, `${path} shows the name of the business in the footer`);
  return brand;
}

/**
 * Check the service graph against this localized page's heading, introduction, prices and footer.
 * @param {import("parse5").DefaultTreeAdapterTypes.Document} document @param {"en"|"da"} locale @param {string} path
 */
function checkServiceStructuredData(document, locale, path) {
  const [head] = elementsIn(document, "head");
  const scripts = elementsIn(document, "script").filter(script => attributeOf(script, "type") === "application/ld+json");
  assert.equal(scripts.length, 1, `${path} has one structured data block`);
  assert.ok(scripts[0].parentNode === head, `${path} publishes structured data in the head`);
  const { "@context": context, "@graph": graph } = JSON.parse(textOf(scripts[0]));
  assert.equal(context, "https://schema.org", `${path} uses Schema.org`);
  assert.ok(Array.isArray(graph), `${path} publishes a graph`);
  assert.deepEqual(graph.map(item => item["@type"]).sort(), ["BreadcrumbList", "Organization", "Service", "Service"],
    `${path} describes the business, project, optional hosting and breadcrumbs`);
  assert.doesNotMatch(JSON.stringify(graph), /"(?:aggregateRating|review|streetAddress|postalCode)"\s*:/,
    `${path} carries no ratings, reviews or private address`);

  const canonical = elementsIn(head, "link").find(link => attributeOf(link, "rel") === "canonical");
  assert.ok(canonical, `${path} has a canonical link`);
  const url = attributeOf(canonical, "href");
  assert.equal(url, `https://devantler.tech${path}`);
  const [heading] = elementsIn(document, "h1");
  assert.ok(heading?.parentNode, `${path} shows a service heading`);
  const [intro] = elementsIn(heading.parentNode, "p");
  assert.ok(intro && textOf(intro).trim(), `${path} shows an introduction alongside the heading`);

  const [footer] = elementsIn(document, "footer");
  const brand = footerBrand(footer, path);
  const home = `https://devantler.tech/${locale === "da" ? "da/" : ""}`;
  assert.equal(new URL(attributeOf(brand, "href") ?? "", url).href, home, `${path} links to the localized homepage`);
  const business = checkBusinessIdentity(graph, path);
  assert.equal(business.name, textOf(brand), `${path} identifies the business named in the footer`);
  assert.equal(business.url, home);
  const place = locale === "da" ? "Fyn" : "Funen, Denmark";
  const country = locale === "da" ? "Danmark" : "Denmark";
  assert.deepEqual(business.location, { "@type": "Place", name: place });
  assert.ok(textOf(footer).includes(place), `${path} shows the business location`);
  assert.ok(textOf(footer).includes(locale === "da" ? "i Danmark og EU" : "in Denmark and the EU"), `${path} shows the service area`);

  const service = graph.find(item => item["@id"] === `${url}#service`);
  const hosting = graph.find(item => item["@id"] === `${url}#hosting`);
  assert.equal(service?.["@type"], "Service", `${path} identifies the project service`);
  assert.equal(hosting?.["@type"], "Service", `${path} identifies the hosting service`);
  assert.equal(service.url, url, `${path} identifies the canonical service page`);
  assert.equal(service.name, textOf(heading), `${path} names the service shown in the heading`);
  assert.equal(service.description, textOf(intro), `${path} describes the service using the visible introduction`);
  for (const item of [service, hosting]) {
    assert.deepEqual(item.areaServed, [{ "@type": "Country", name: country }, { "@type": "Place", name: "EU" }],
      `${item["@id"]} identifies the advertised service area`);
  }

  const pricingHeading = elementsIn(document, "h2").find(node => attributeOf(node, "id") === "pricing-title");
  const pricingSection = pricingHeading?.parentNode;
  assert.ok(pricingSection, `${path} shows the prices`);
  const pricing = pricingSection.childNodes.find(node => "tagName" in node && attributeOf(node, "data-website-price") !== undefined) ?? pricingSection;
  const amounts = elementsIn(pricing, "dd").filter(node => attributeOf(node, "class")?.split(/\s+/).includes("net-price") !== true).map(node => textOf(node).trim());
  const labels = elementsIn(pricing, "dt").map(textOf);
  const vat = locale === "da" ? ", inkl. moms" : ", incl. VAT";
  const offered = launchOffered();
  assert.equal(amounts.length, offered ? 2 : 1, `${path} shows the introductory price only while eligible`);
  assert.equal(labels.length, amounts.length, `${path} labels each project price`);
  assert.ok(labels.every(label => label.endsWith(vat)), `${path} shows that all project prices include VAT`);
  assert.ok(Array.isArray(service.offers), `${path} lists its project offers`);
  assert.equal(service.offers.length, amounts.length, `${path} publishes exactly the visible project offers`);
  const projectId = `${url}#project-offer`;
  const project = service.offers.find((/** @type {any} */ item) => item["@id"] === projectId);
  checkServicePrice(project, projectId, amounts[0], locale, false);
  assert.equal(project.name, labels[0].slice(0, -vat.length), `${path} names the visible regular price`);
  const introId = `${url}#introductory-offer`;
  const introductory = service.offers.find((/** @type {any} */ item) => item["@id"] === introId);
  const note = elementsIn(pricing, "p").find(node => (attributeOf(node, "class") ?? "").split(/\s+/).includes("note"));
  if (offered) {
    checkServicePrice(introductory, introId, amounts[1], locale, false);
    assert.equal(introductory.name, labels[1].slice(0, -vat.length), `${path} names the visible introductory price`);
    assert.ok(note, `${path} shows the introductory conditions`);
    assert.equal(introductory.description, textOf(note), `${path} publishes the visible introductory conditions`);
  } else {
    assert.equal(note, undefined, `${path} has no visible introductory conditions after expiry`);
    assert.doesNotMatch(JSON.stringify(graph), /introductory-offer|introductory (?:price|offer|discount)|introduktions(?:pris|rabat|tilbud)/i,
      `${path} carries no structured introductory offer after expiry`);
  }
  const hostingLabel = locale === "da" ? "Valgfri hosting" : "Optional hosting";
  const hostingLine = elementsIn(pricing, "p").find(node => textOf(node).startsWith(`${hostingLabel}:`));
  assert.ok(hostingLine, `${path} shows that hosting is optional`);
  assert.ok(textOf(hostingLine).includes(vat.slice(2)), `${path} shows that hosting includes VAT`);
  const [monthly] = elementsIn(hostingLine, "b");
  assert.ok(monthly, `${path} shows a hosting amount`);
  checkServicePrice(hosting.offers, `${url}#hosting-offer`, textOf(monthly).trim(), locale, true);
  assert.equal(hosting.name, hostingLabel, `${path} names the optional hosting service`);
  assert.equal(hosting.offers.name, hostingLabel, `${path} names the optional hosting offer`);

  const breadcrumbs = graph.find(item => item["@type"] === "BreadcrumbList");
  assert.deepEqual(breadcrumbs.itemListElement, [
    { "@type": "ListItem", position: 1, name: textOf(brand), item: home },
    { "@type": "ListItem", position: 2, name: textOf(heading), item: url },
  ], `${path} breadcrumbs use the localized canonical pages and visible names`);
}

/** Each question heading with the paragraph right after it, as a reader sees them. @param {string} html @returns {string[]} */
function questionsIn(html) {
  return elementsIn(parse(html), "h3").flatMap(heading => {
    const siblings = (heading.parentNode?.childNodes ?? []).filter(node => "tagName" in node);
    const answer = siblings[siblings.indexOf(heading) + 1];
    return textOf(heading).endsWith("?") && answer?.tagName === "p" ? [`${textOf(heading)} ${textOf(answer)}`] : [];
  });
}

// The pages about web apps and integrations answer the questions about cost from their moment on, never before (#2309).
for (const locale of /** @type {const} */ (["en", "da"])) for (const [service, released, card] of /** @type {const} */ ([["web-apps", webAppOffer, "offer-web-app"], ["integrations", integrationOffer, "offer-service"]])) {
  const page = await readOfferPage(released, locale, service, card);
  if (page === null) continue;
  const answers = questionsIn(page.html);
  assert.equal(answers.length, isVisible(serviceAnswersFrom) ? 3 : 0, `${locale} ${service}: the answers about cost appear at their moment`);
  assert.equal(page.html.includes("data-offer-answers"), answers.length > 0, "the hidden answers leave no empty section");
}

/** The email the free website check opens, for each language that shows the check. @type {Map<string, string>} */
const checkedByEmail = new Map();
for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const page = await readOfferPage(websiteOffer, locale, "websites", "services");
  if (page === null) continue;
  const { html, inquiry } = page;
  const card = await assertHomepagePrice(html.match(/data-website-price[\s\S]*?data-website-answers/)?.[0] ?? "", locale, "website");
  /** The text of each list item, as a reader sees it. @param {string} source */
  const items = source => [...source.matchAll(/<li\b[^>]*>([\s\S]*?)<\/li>/g)].map(([, item]) => readerText(item));
  const scope = html.match(/<section\b[^>]*data-website-scope[^>]*>[\s\S]*?<\/section>/)?.[0] ?? "";
  assert.ok(items(card).length >= 4, "the homepage card lists what a website includes");
  assert.deepEqual(items(scope), items(card), "the page lists exactly what the homepage card includes");

  // Every answer is the homepage's own answer to the same question.
  const homePage = await readOutputPage(`${home.slice(1)}index.html`, true, "missing homepage") ?? "";
  const shown = questionsIn(html);
  assert.equal(shown.length, 5, "the page answers five questions about cost and preparation");
  for (const entry of shown) assert.ok(questionsIn(homePage).includes(entry), `Home gives the same answer: ${entry.slice(0, 60)}`);
  assert.equal(html.includes(`href="${home}projects/#as-coaching-og-vaner"`), process.env.FEATURE_COACHING_CASE_STUDY === "true", "the example links only to a released case");

  assert.equal(inquiry.searchParams.get("body")?.split("\r\n\r\n").length, 3, "the email asks three editable questions");

  // The news section costs what the portal charges for it.
  const newsPrice = soldAddons.find(({ id }) => id === "news")?.price;
  const news = readerText(html.match(/<section\b[^>]*data-website-news[^>]*>[\s\S]*?<\/section>/)?.[0] ?? "");
  assert.ok(newsPrice && news.replaceAll(/[.,]/g, "").includes(String(newsPrice)), "the news section has the portal's price");

  // The free check has an email of its own, so its enquiries can be counted. Before its time no part of it is in the page.
  const subject = { en: "Free website check", da: "Gratis gennemgang af hjemmeside" }[locale];
  const check = elementsIn(parse(html), "section").find(section => attributeOf(section, "aria-labelledby") === "check-title");
  assert.equal(check !== undefined, isVisible(websiteCheckFrom), "the free website check is shown from its moment on");
  if (check === undefined) assert.ok(!html.includes(subject) && !html.includes(encodeURIComponent(subject)), "the hidden check is not in the page's data either");
  else {
    const draft = new URL(attributeOf(elementsIn(check, "a")[0], "href") ?? "");
    assert.equal(draft.pathname, inquiry.pathname, "the check is asked for by email to the company");
    assert.equal(draft.searchParams.get("subject"), subject, "the check has its own subject");
    assert.equal(draft.searchParams.get("body")?.split("\r\n\r\n").length, 2, "the email asks for the address of the website");
    checkedByEmail.set(locale, draft.href);
    assert.equal(attributeOf(elementsIn(check, "a")[1], "href"), `${home}website-check/`, "the block leads to the page about the check");
  }
}

// The page about the free check appears with its block and opens the same email, so the enquiries are counted together.
for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const html = await readOutputPage(`${home.slice(1)}website-check/index.html`, checkedByEmail.has(locale), "the page about the free check");
  if (html === null) continue;
  assert.ok(html.includes(`<html lang="${locale}">`));
  assert.ok(html.includes({ en: "<h1>Free check of your website</h1>", da: "<h1>Gratis tjek af din hjemmeside</h1>" }[locale]));
  const drafts = elementsIn(parse(html), "a").map(link => attributeOf(link, "href") ?? "").filter(href => href.startsWith("mailto:") && href.includes("?subject="));
  assert.deepEqual(drafts, [checkedByEmail.get(locale), checkedByEmail.get(locale)], "both buttons open the email of the block");
  for (const target of ["privacy/", "websites/"]) assert.ok(html.includes(`href="${home}${target}"`), `the page leads to ${home}${target}`);
}

// The page for coaches and therapists shows the published price and scope, and its email has a subject of its own.
for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const released = websiteOffer && process.env.FEATURE_COACHING_CASE_STUDY === "true" && isVisible(coachPageFrom);
  const websites = await readOutputPage(`${home.slice(1)}websites/index.html`, websiteOffer, "missing website page");
  if (websites !== null) assert.equal(websites.includes(`href="${home}websites/coaches-and-therapists/"`), released, "the website page links to the page for coaches only when it is there");
  const html = await readOutputPage(`${home.slice(1)}websites/coaches-and-therapists/index.html`, released, "the page for coaches and therapists");
  if (html === null || websites === null) continue;
  assert.ok(html.includes(`<html lang="${locale}">`));
  assert.ok(html.includes({ en: "<h1>A website for coaches and therapists</h1>", da: "<h1>Hjemmeside til coach og terapeut</h1>" }[locale]));
  assert.doesNotMatch(readerText(html), /family project|family member|member of my family|familieprojekt|familiemedlem/i, "the example describes the website without referring to family");
  await assertHomepagePrice(html.match(/data-website-price[\s\S]*?data-website-more/)?.[0] ?? "", locale, "website");
  /** What the price includes, as a reader sees it. @param {string} source */
  const scopeOf = source => readerText(source.match(/<section\b[^>]*data-website-scope[^>]*>([\s\S]*?)<\/section>/)?.[1].replace(/<h2[\s\S]*?<\/h2>/, "") ?? "");
  assert.ok(scopeOf(html).length > 0);
  assert.equal(scopeOf(html), scopeOf(websites), "the page includes exactly what the website page includes");
  const drafts = elementsIn(parse(html), "a").map(link => attributeOf(link, "href") ?? "").filter(href => href.startsWith("mailto:") && href.includes("?subject="));
  assert.equal(drafts.length, 2, "a button at the top and one at the end");
  assert.equal(drafts[0], drafts[1], "both buttons open the same email");
  assert.equal(new URL(drafts[0]).searchParams.get("subject"), { en: "Website for a coach or therapist", da: "Hjemmeside til coach eller terapeut" }[locale]);
  assert.ok(!websites.includes(drafts[0]), "enquiries from this page can be counted on their own");
  for (const target of ["projects/#as-coaching-og-vaner", "websites/"]) assert.ok(html.includes(`href="${home}${target}"`), `the page leads to ${home}${target}`);
}

/** The two posts about changing supplier lead to the page while it is there, and no other page of the Journal does. */
for (const path of readings) {
  const html = await readOutputPage(`${path.slice(1)}index.html`, enabled, "missing post");
  if (html === null) continue;
  const main = html.match(/<main\b[\s\S]*<\/main>/)?.[0] ?? "";
  const about = ["change-website-supplier-checklist", "fix-or-replace-your-website"].includes(path.split("/").at(-2) ?? "");
  assert.equal(main.includes(`href="${path.startsWith("/da/") ? "/da/" : "/"}hosting/"`), hostingOffer && about, `${path} leads to the hosting page only when it is about changing supplier and the page is there`);
}

// The page about hosting what an owner already has repeats the offer and adds no amount of its own (#2260).
for (const locale of /** @type {const} */ (["en", "da"])) {
  const home = locale === "da" ? "/da/" : "/";
  const page = await readOfferPage(hostingOffer, locale, "hosting", "services");
  if (page === null) continue;
  for (const target of ["websites/", "terms/"]) assert.ok(page.html.includes(`href="${home}${target}"`), `the page leads to ${target}`);
  const { html, inquiry } = page;
  const homePage = await readOutputPage(`${home.slice(1)}index.html`, true, "missing homepage") ?? "";
  const monthly = [...homePage.matchAll(/data-offer="(website|app|service)"[^>]*data-monthly="(\d+)"/g)];
  assert.equal(monthly.length, 3, "Home has a monthly price for each kind of project");
  const prices = elementsIn(parse(html), "section").find(section => attributeOf(section, "aria-labelledby") === "pricing-title");
  assert.ok(prices, "the page has its prices");
  const perMonth = { en: "/ month", da: "/ måned" }[locale];
  const vat = { en: "incl. VAT", da: "inkl. moms" }[locale];
  const names = new Map(locale === "da"
    ? [["website", "Hjemmeside"], ["app", "Webapp"], ["service", "Integration"]]
    : [["website", "Website"], ["app", "Web app"], ["service", "Integration"]]);
  const expectedPrices = monthly.map(([, kind, amount]) => [
    `${names.get(kind)}, ${vat}`,
    locale === "da" ? `${amount} kr. ${perMonth}` : `DKK ${amount} ${perMonth}`,
  ]);
  const labels = elementsIn(prices, "dt").map(textOf);
  const amounts = elementsIn(prices, "dd").map(textOf);
  assert.equal(labels.length, amounts.length, `${locale}: every hosting amount has a label`);
  assert.deepEqual(labels.map((label, index) => [label, amounts[index]]), expectedPrices,
    `${locale}: each hosting price matches the homepage offer for its project type`);
  /** Every amount of money in a text. @param {string} text */
  const money = text => text.match(/DKK\s?[\d.,]+|[\d.,]+\s?(?:kr\b|DKK)/g) ?? [];
  assert.equal(money(readerText(html)).length, 3, "the page names no other amount");
  const covers = { en: "Optional hosting covers", da: "Valgfri hosting dækker" }[locale];
  const cover = elementsIn(prices, "p").map(textOf).find(text => text.startsWith(covers)) ?? "";
  assert.ok(cover !== "" && readerText(homePage).includes(cover), "Home describes hosting in the same words");
  const answers = questionsIn(html).filter(entry => questionsIn(homePage).includes(entry));
  assert.equal(answers.length, 2, "the answers about the domain and about ending hosting are Home's own");
  assert.equal(inquiry.searchParams.get("body")?.split("\r\n\r\n").length, 3, "the email asks three editable questions");
}

/** The website, web-app, integration and hosting pages lead to the posts for their buyers, in the page's own language, once they are visible. */
for (const [released, route, ...ids] of /** @type {[boolean, string, ...string[]][]} */ ([
  [websiteOffer, "websites", "what-a-small-website-costs", "what-to-have-ready-before-you-order-a-website", "who-owns-the-website-you-pay-for"],
  [webAppOffer, "web-apps", "when-a-web-app-beats-a-shared-spreadsheet", "what-a-web-app-costs"],
  [integrationOffer, "integrations", "when-to-connect-two-systems", "connect-to-e-conomic-or-dinero-cost"],
  [hostingOffer, "hosting", "change-website-supplier-checklist", "fix-or-replace-your-website"],
])) for (const locale of ["", "da/"]) {
  const html = await readOutputPage(`${locale}${route}/index.html`, released, "missing offer page");
  if (html === null) continue;
  const links = [...html.matchAll(/href="(\/(?:da\/)?blog\/[^"]+)"/g)].map(([, href]) => href);
  const guides = ids.map(id => `/${locale}blog/${id}/`).filter(guide => readings.includes(guide));
  assert.deepEqual(links, guides, `the ${locale}${route} page leads to its posts only once they are visible`);
}

/** A post for buyers ends at the enquiry on its offer page, where the email gets the subject that is counted. */
if (websiteOffer) for (const locale of ["", "da/"]) for (const id of ["what-a-small-website-costs", "what-to-have-ready-before-you-order-a-website", "who-owns-the-website-you-pay-for"]) {
  const post = `/${locale}blog/${id}/`;
  if (!readings.includes(post)) continue;
  const target = `/${locale}websites/#closing-title`;
  const page = await readOutputPage(`${post.slice(1)}index.html`, true, "missing post") ?? "";
  assert.ok(page.includes(`href="https://devantler.tech${target}"`), `${post} ends at ${target}`);
  const offer = await readOutputPage(`${locale}websites/index.html`, true, "missing offer page") ?? "";
  assert.match(offer, /<section aria-labelledby="closing-title">(?:(?!<\/section>)[\s\S])*href="mailto:[^"]*subject=/, `${target} opens the website enquiry`);
}

/**
 * Check Home's schema.org data against the brand, prices and questions the page itself shows.
 * @param {string} html @param {string} locale @param {import("parse5").DefaultTreeAdapterTypes.Element} script
 */
function checkHomeStructuredData(html, locale, script) {
  /** @type {any[]} */
  const graph = JSON.parse(script.childNodes.map(child => "value" in child ? child.value : "").join(""))["@graph"];
  const home = locale === "da" ? "/da/" : "/";
  const document = parse(html);
  const [footer] = elementsIn(document, "footer");
  const siteName = textOf(footerBrand(footer, home));
  const website = checkWebsiteIdentity(graph, siteName, home);
  const business = checkBusinessIdentity(graph, home);
  if (locale === "da") {
    const mismatchedGraph = graph.map(item => item === website ? { ...item, name: "Other site" } : item);
    assert.throws(() => checkWebsiteIdentity(mismatchedGraph, siteName, home), /uses the visible brand as the site name/);
    const splitGraph = graph.map(item => item === business ? { ...item, "@id": "https://devantler.tech/da/#business" } : item);
    assert.throws(() => checkBusinessIdentity(splitGraph, home), /uses the canonical Organization ID/, "a separate Danish Organization ID is rejected");
    const withoutProfile = { ...business };
    delete withoutProfile.sameAs;
    for (const [label, invalidBusiness] of [
      ["a missing organization profile", withoutProfile],
      ["the founder's personal profile", { ...business, sameAs: [founderLinkedInProfile] }],
      ["a duplicate organization profile", { ...business, sameAs: [githubOrganizationProfile, githubOrganizationProfile] }],
    ]) {
      const invalidGraph = graph.map(item => item === business ? invalidBusiness : item);
      assert.throws(() => checkBusinessIdentity(invalidGraph, home), /lists exactly one GitHub organization profile/, `${label} is rejected`);
    }
  }
  assert.equal(business.name, "Devantler Tech");
  assert.equal(business.url, `https://devantler.tech${home}`);
  assert.equal(business.logo, "https://devantler.tech/favicon.png", "the logo is the stable favicon route, not a hashed asset");
  assert.ok(existsSync(new URL("favicon.png", root)), "the build serves the logo at /favicon.png");
  const title = html.match(/<title>([^<]*)<\/title>/)?.[1] ?? "";
  assert.ok([...title].length <= 60 && title.endsWith(" | Devantler Tech"), `Home title fits a search result with the brand: ${title}`);
  assert.ok(!("address" in business) && !/streetAddress|postalCode|PostalAddress/.test(JSON.stringify(graph)), "no postal address outside the company page");
  assert.equal("email" in business, process.env.FEATURE_COMPANY_IDENTITY === "true", "the email follows the company identity release");
  assert.equal(business.founder?.["@type"], "Person");
  assert.deepEqual(business.founder.sameAs, [founderLinkedInProfile], "the founder lists the personal LinkedIn profile");
  assert.deepEqual(business.areaServed.map((/** @type {any} */ area) => area["@type"]), ["Country", "Place"]);
  /** @type {any[]} */
  const offers = business.hasOfferCatalog.itemListElement;
  for (const [id, setup, monthly] of [["website",6000,300],["app",15000,800],["service",9500,500]]) {
    assert.match(html, new RegExp(`data-offer="${id}"[^>]*data-setup="${setup}"[^>]*data-monthly="${monthly}"`), "structured prices are the page's prices");
    // Each structured Offer is matched by its own id, never by price, so swapped prices fail.
    const project = offers.find(item => item["@id"] === `${business.url}#offer-${id}`);
    const hosting = offers.find(item => item["@id"] === `${business.url}#offer-${id}-hosting`);
    assert.ok(project && hosting, `${id} has a project and a hosting Offer`);
    for (const [offer, price] of [[project, setup], [hosting, monthly]]) {
      assert.ok(offer.price === price && offer.priceSpecification.price === price && offer.priceCurrency === "DKK" && offer.priceSpecification.valueAddedTaxIncluded === true, `${offer["@id"]} lists DKK ${price} including VAT`);
    }
    assert.ok(project.priceSpecification["@type"] === "PriceSpecification" && !("referenceQuantity" in project.priceSpecification) && !("unitCode" in project.priceSpecification), `${id}: the one-time price has no unit`);
    assert.ok(hosting.priceSpecification["@type"] === "UnitPriceSpecification" && hosting.priceSpecification.referenceQuantity?.value === 1 && hosting.priceSpecification.referenceQuantity?.unitCode === "MON", `${id}: the hosting price is per month`);
  }
  assert.equal(offers.length, 6, "three projects and their optional hosting");
  // The VAT-inclusive prices hold for every private customer and every business in Denmark;
  // the terms explain the EU business exception, so no Offer is limited to a region.
  for (const offer of offers) assert.ok(!("eligibleRegion" in offer), `${offer["@id"]}: no region limit`);
  const faq = graph.find(item => item["@type"] === "FAQPage");
  /** @param {any} node @returns {any[]} */
  const nodes = node => [node, ...(node.childNodes ?? []).flatMap(nodes)];
  const visible = nodes(document).filter(node => node.tagName === "article" && node.attrs.some((/** @type {any} */ attribute) => attribute.name === "data-faq"))
    .map(article => ["h3", "p"].map(tag => textOf(nodes(article).find(node => node.tagName === tag))));
  // The answers quote the customer terms, which are public only with company identity.
  const cardLink = html.includes('href="#faq"');
  if (process.env.FEATURE_COMPANY_IDENTITY !== "true") {
    assert.ok(!faq && !visible.length && !cardLink, "no published answers without the published terms");
    return;
  }
  const revised = process.env.FEATURE_OFFER_COPY === "true";
  assert.equal(cardLink, revised && !websiteOffer, "the website card leads to the website answers until the page about websites is released");
  assert.ok(faq && visible.length === (revised ? 8 : 4), "Home answers the offer's buyer questions");
  assert.ok(!visible.some(([question]) => /How long does a project take|Hvor lang tid tager et projekt/.test(question)), "no project-duration question until the January wording changes (#1495)");
  assert.deepEqual(faq.mainEntity.map((/** @type {any} */ item) => [item.name, item.acceptedAnswer.text]), visible, "structured answers match the visible answers");
  if (revised) {
    assert.equal(faq.mainEntity[0].acceptedAnswer.text.includes(locale === "da" ? "8.100 kr." : "DKK 8,100"), launchOffered(), "the first year also names the launch price and 12 months of hosting while the offer runs");
    return;
  }
  assert.equal(faq.mainEntity[0].acceptedAnswer.text.includes(locale === "da"
    ? "betaler 4.500 kr. inkl. moms som projektets engangspris. Hosting koster derudover den normale månedspris."
    : "pay DKK 4,500 incl. VAT as the one-time project price. Hosting is charged on top at the normal monthly price."), launchOffered(), "the launch price is the one-time project price, with hosting on top");
}

/** The error documents are standalone files, not pages the app renders. */
const errorDocuments = ["404.html", "da/404.html"].map(path => new URL(path, root).href);
/**
 * True only when the wrapper's one effective rule is `display: contents`: comments and strings are
 * ignored, and a rule inside an at-rule, or a second rule for the wrapper, is refused.
 * @param {string} css
 */
function stylesWrapper(css) {
  const source = css.replace(/\/\*[\s\S]*?\*\/|"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'/g, match => match.startsWith("/*") ? "" : '""');
  /** @type {{ nested: boolean, selector: string, body: string }[]} */
  const rules = [];
  let depth = 0;
  let end = 0;
  for (const { 0: brace, index } of source.matchAll(/[{}]/g)) {
    if (brace === "}") depth -= 1;
    else {
      const selector = source.slice(end, index).split(";").at(-1)?.trim() ?? "";
      if (selector.includes("[data-business-site-root]")) {
        rules.push({ nested: depth > 0, selector, body: source.slice(index + 1).split("}", 1)[0] });
      }
      depth += 1;
    }
    end = index + 1;
  }
  return rules.length === 1 && !rules[0].nested && rules[0].selector === "[data-business-site-root]"
    && /^\s*display\s*:\s*contents\s*;?\s*$/.test(rules[0].body);
}
const wrapperRule = "[data-business-site-root]{display:contents}";
for (const css of [wrapperRule, `a{color:red}/* note */${wrapperRule}@media print{a{color:blue}}`, `@import "x.css";a::before{content:"}"}${wrapperRule}`]) {
  assert.ok(stylesWrapper(css), `accept the wrapper rule in: ${css}`);
}
for (const css of ["", `/*${wrapperRule}*/`, `@media print{${wrapperRule}}`, `${wrapperRule}[data-business-site-root]{display:block}`,
  `${wrapperRule}@media print{[data-business-site-root]{display:block}}`, "[data-business-site-root]{display:contents;display:block}",
  "main [data-business-site-root]{display:contents}"]) {
  assert.ok(!stylesWrapper(css), `refuse the wrapper rule in: ${css}`);
}

/** @param {import("parse5").DefaultTreeAdapterTypes.Document} document @param {URL} file */
async function checkPageWrapper(document, file) {
  const [body] = elementsIn(document, "body");
  assert.ok(body, "the rendered page must have a body");
  const wrappers = body.childNodes.flatMap(node =>
    "tagName" in node && node.tagName === "div" && attributeOf(node, "data-business-site-root") !== undefined ? [node] : []
  );
  assert.equal(wrappers.length, 1, "the rendered page must keep one SvelteKit wrapper");
  assert.equal(attributeOf(wrappers[0], "style"), undefined, "the SvelteKit wrapper must use its stylesheet");
  const [head] = elementsIn(document, "head");
  assert.ok(head, "the rendered page must have a head");
  const inline = elementsIn(head, "style").flatMap(style =>
    style.childNodes.flatMap(node => "value" in node ? [node.value] : [])
  );
  const route = new URL(file.href.slice(root.href.length), "https://build.invalid/");
  const links = elementsIn(head, "link").flatMap(link => {
    const href = attributeOf(link, "href");
    if (attributeOf(link, "rel") !== "stylesheet" || !href) return [];
    const url = new URL(href, route);
    return url.origin === route.origin && url.pathname.startsWith("/_app/immutable/") ? [url.pathname] : [];
  });
  const stylesheets = await Promise.all(links.map(href => readFile(new URL(href.slice(1), root), "utf8")));
  assert.ok(stylesWrapper([...inline, ...stylesheets].join("\n")),
    "the page head must style the wrapper before rendering");
}
/** @param {URL} dir @returns {Promise<URL[]>} */
async function walk(dir) {
  const files = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const url = new URL(entry.name + (entry.isDirectory() ? "/" : ""), dir);
    if (entry.isDirectory()) files.push(...(await walk(url)));
    else files.push(url);
  }
  return files;
}
for (const file of await walk(root)) {
  assert.ok(!file.pathname.includes("/portal/"), "private routes cannot enter this static artifact");
  if (file.pathname.endsWith(".html")) {
    const html = await readFile(file, "utf8");
    assert.ok(!/fixture-only|PORTAL_|portal_identity_test|COMPANY_POSTAL_ADDRESS/.test(html));
    if (enabled && !errorDocuments.includes(file.href)) {
      const document = parse(html);
      await checkPageWrapper(document, file);
      if (file.href === new URL("index.html", root).href) {
        const wrapper = elementsIn(document, "div").find(element => attributeOf(element, "data-business-site-root") !== undefined);
        assert.ok(wrapper);
        const attributes = wrapper.attrs;
        wrapper.attrs = attributes.filter(value => value.name !== "data-business-site-root");
        await assert.rejects(checkPageWrapper(document, file), /must keep one SvelteKit wrapper/);
        wrapper.attrs = attributes;

        const [head] = elementsIn(document, "head");
        assert.ok(head);
        head.childNodes = head.childNodes.filter(node =>
          !("tagName" in node && (node.tagName === "style" || (node.tagName === "link" && attributeOf(node, "rel") === "stylesheet")))
        );
        await assert.rejects(checkPageWrapper(document, file), /must style the wrapper/);
      }
    }
    if (html.includes("data-business-footer")) {
      assert.match(html, /<a\b[^>]*\shref="#main"[^>]*>/, `missing skip link on ${file.pathname}`);
      assert.match(html, /<main\b(?=[^>]*\sid="main")(?=[^>]*\stabindex="-1")[^>]*>/,
        `skip link must focus the main content on ${file.pathname}`);
    }
  }
}
console.log(`Svelte frontend output: ${enabled ? "enabled bilingual routes" : "no candidate routes"} verified`);
