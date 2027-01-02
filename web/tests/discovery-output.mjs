import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { parse } from "parse5";
import { XMLParser, XMLValidator } from "fast-xml-parser";
import { danishListPaths, listedJournalPaths } from "../../src/data/journal.mjs";
import { readingPaths } from "../../src/data/journal-reading.mjs";
import { coachPageEntries, coachPageReleased, hostingOfferEntries, hostingOfferReleased, identityEntries, integrationExampleEntries, integrationExampleReleased, integrationOfferEntries, integrationOfferReleased, processingAgreementEntries, processingAgreementReleased, webAppOfferEntries, webAppOfferReleased, websiteCheckEntries, websiteCheckReleased, websiteOfferEntries, websiteOfferReleased } from "../src/public-routes.ts";

/** Read the complete actual artifact, not a success-shaped subset. @param {string} root @returns {Map<string,Buffer>} */
export function artifact(root) {
  const files = new Map();
  /** @param {string} directory @param {string} prefix */
  const walk = (directory, prefix = "") => {
    for (const entry of readdirSync(directory, {withFileTypes:true})) {
      const path = `${prefix}${entry.name}`;
      if (entry.isDirectory()) walk(join(directory,entry.name), `${path}/`);
      else { assert.ok(entry.isFile(), "Public discovery requires regular artifact files"); files.set(path,readFileSync(join(directory,entry.name))); }
    }
  };
  walk(root);
  return files;
}
/** @param {import('parse5').DefaultTreeAdapterMap['node']} node @returns {import('parse5').DefaultTreeAdapterMap['element'][]} */
const all = node => [...("tagName" in node ? [node] : []),...("childNodes" in node ? node.childNodes.flatMap(all) : [])];
/** @param {import('parse5').DefaultTreeAdapterMap['element']|undefined} node @param {string} name */
const attr = (node,name) => node?.attrs.find(item => item.name === name)?.value;
/** @param {Buffer} bytes */
const nodes = bytes => all(parse(bytes.toString()));
/** Width and height from a JPEG's frame header. @param {Buffer} bytes */
function jpegSize(bytes) {
  assert.equal(bytes.readUInt16BE(0),0xffd8,"Public discovery sharing card must be a JPEG");
  for (let at = 2; at + 9 < bytes.length; at += 2 + bytes.readUInt16BE(at + 2)) {
    const marker = bytes.readUInt16BE(at);
    if (marker >= 0xffc0 && marker <= 0xffc2) return [bytes.readUInt16BE(at + 7),bytes.readUInt16BE(at + 5)];
  }
  return assert.fail("Public discovery sharing card has no frame header");
}
/** @param {ReturnType<typeof nodes>} elements @param {string} key */
const meta = (elements,key) => elements.filter(node => node.tagName === "meta" && (attr(node,"property") === key || attr(node,"name") === key)).map(node => attr(node,"content") ?? "");
/** The text of the page title. @param {ReturnType<typeof nodes>} elements */
const titleOf = elements => elements.filter(node => node.tagName === "title").flatMap(node => node.childNodes).map(node => "value" in node ? node.value : "").join("");
/** @param {ReturnType<typeof nodes>} elements @param {string} rel */
const links = (elements,rel) => elements.filter(node => node.tagName === "link" && attr(node,"rel") === rel);
const origin = "https://devantler.tech";
/** @param {string} path */
const fileFor = path => path === "/" ? "index.html" : `${path.slice(1)}index.html`;
/** @param {Buffer} bytes */
const xml = bytes => { assert.equal(XMLValidator.validate(bytes.toString()),true,"Public discovery XML must be complete"); return new XMLParser().parse(bytes.toString()); };
/** @param {any} value @returns {string[]} */
const locations = value => (Array.isArray(value) ? value : [value]).map(item => item.loc);
/** @param {Map<string,Buffer>} files @param {string} path */
const get = (files,path) => { const value=files.get(path); assert.ok(value,`Public discovery missing file: ${path}`); return value; };

/** @param {Map<string,Buffer>} candidate @param {Map<string,Buffer>} baseline */
export function assertDownloads(candidate, baseline) {
  for (const path of ["pdfs/nikolai-emil-damm-cv.pdf","pdfs/thesis.pdf","favicon.png","robots.txt"]) {
    assert.ok(get(candidate,path).equals(get(baseline,path)),`Public discovery authoritative bytes changed: ${path}`);
    if (path.endsWith(".pdf")) {
      assert.match(get(candidate,path).subarray(0,8).toString(),/^%PDF-1\./,"Public discovery requires a real PDF");
      assert.match(get(candidate,path).subarray(-40).toString(),/%%EOF\s*$/,"Public discovery PDF must be complete");
    }
  }
  assert.ok(!candidate.has("CNAME") && !candidate.has("publication-source.json"),"Public discovery does not own publisher configuration or receipts");
}

// cspell:words llms
/** @param {Map<string,Buffer>} candidate */
export function assertServiceIndex(candidate) {
  const text = get(candidate,"llms.txt").toString();
  assert.match(text,/^# Devantler Tech\n/,"Public discovery service index uses the site name");
  assert.match(text,/^## English$/m,"Public discovery service index includes the English section");
  assert.match(text,/^## Dansk$/m,"Public discovery service index includes the Danish section");
  const included = locations(xml(get(candidate,"sitemap-0.xml")).urlset.url);
  const expected = [
    "/", "/websites/", "/web-apps/", "/integrations/",
    "/da/", "/da/websites/", "/da/web-apps/", "/da/integrations/",
  ].map(path => origin + path).filter(href => included.includes(href));
  const actual = [...text.matchAll(/^- \[[^\]\n]+\]\(([^)\n]+)\)$/gm)].map(match => match[1]);
  assert.deepEqual(actual,expected,"Public discovery service index lists only the admitted home and service pages");
  for (const href of actual) get(candidate,fileFor(new URL(href).pathname));
}

/** @param {Map<string,Buffer>} candidate @param {Map<string,Buffer>} baseline */
export function assertSitemap(candidate, baseline) {
  const index = locations(xml(get(candidate,"sitemap-index.xml")).sitemapindex.sitemap);
  assert.deepEqual(index,[`${origin}/sitemap-0.xml`],"Public discovery sitemap relationship");
  const actual = locations(xml(get(candidate,"sitemap-0.xml")).urlset.url);
  const baselineLocations = baseline.has("sitemap-0.xml") ? locations(xml(get(baseline,"sitemap-0.xml")).urlset.url) : null;
  const expected = baselineLocations ? baselineLocations.filter(href => {
    const page = baseline.get(fileFor(new URL(href).pathname));
    if (!page) return false;
    const elements = nodes(page);
    return !meta(elements,"robots").some(value => /\bnoindex\b/i.test(value)) && attr(links(elements,"canonical")[0],"href") === href;
  }) : [
    "/", "/da/", "/about/", "/da/about/", "/projects/", "/da/projects/",
    ...(process.env.FEATURE_COMPANY_IDENTITY === "true" ? identityEntries : []),
    ...(processingAgreementReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_OFFER_COPY) ? processingAgreementEntries : []),
    ...(integrationOfferReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_INTEGRATION_OFFER_PAGE) ? integrationOfferEntries : []),
    ...(integrationExampleReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_INTEGRATION_OFFER_PAGE, process.env.FEATURE_INTEGRATION_EXAMPLE) ? integrationExampleEntries : []),
    ...(webAppOfferReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_WEB_APP_OFFER_PAGE) ? webAppOfferEntries : []),
    ...(websiteOfferReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_OFFER_COPY, process.env.FEATURE_WEBSITE_OFFER_PAGE) ? websiteOfferEntries : []),
    ...(websiteCheckReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_OFFER_COPY, process.env.FEATURE_WEBSITE_OFFER_PAGE) ? websiteCheckEntries : []),
    ...(coachPageReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_OFFER_COPY, process.env.FEATURE_WEBSITE_OFFER_PAGE, process.env.FEATURE_COACHING_CASE_STUDY) ? coachPageEntries : []),
    ...(hostingOfferReleased(process.env.FEATURE_COMPANY_IDENTITY, process.env.FEATURE_OFFER_COPY, process.env.FEATURE_WEBSITE_OFFER_PAGE, process.env.FEATURE_HOSTING_OFFER_PAGE) ? hostingOfferEntries : []),
    ...listedJournalPaths(), ...danishListPaths(), ...readingPaths(),
  ].map(path => origin + path);
  assert.ok(expected.length > 10,"Public discovery baseline must contain real route coverage");
  const indexed = new Set(actual);
  assert.equal(indexed.size,actual.length,"Public discovery duplicate sitemap entry");
  assert.deepEqual([...actual].sort(),[...expected].sort(),"Public discovery complete canonical route membership");
  /** @type {Map<string,string>} */
  const described = new Map();
  for (const href of actual) {
    const url = new URL(href);
    assert.equal(url.origin,origin,"Public discovery sitemap stays on the canonical origin");
    const elements = nodes(get(candidate,fileFor(url.pathname)));
    assert.equal(attr(links(elements,"canonical")[0],"href"),href,"Public discovery destination canonical");
    assert.ok(!meta(elements,"robots").some(value => /\bnoindex\b/i.test(value)),"Public discovery excludes noindex pages");
    const danish = url.pathname.startsWith("/da/");
    const translation = danish ? url.pathname.slice("/da".length) : `/da${url.pathname}`;
    const shareAlternates = elements.filter(node => node.tagName === "meta" && attr(node,"property") === "og:locale:alternate");
    assert.deepEqual(shareAlternates.map(node => attr(node,"content")), indexed.has(origin+translation) ? [danish ? "en_GB" : "da_DK"] : [],
      `Public discovery alternate share locale at ${url.pathname}`);
    for (const text of [`title ${titleOf(elements)}`,`description ${meta(elements,"description")[0]}`]) {
      assert.equal(described.get(text),undefined,`Public discovery repeats a ${text} at ${href}`);
      described.set(text,href);
    }
  }
  return actual.length;
}

/** @param {Map<string,Buffer>} candidate @param {Map<string,Buffer>} baseline */
export function assertSharing(candidate, baseline) {
  for (const path of ["/","/da/","/about/","/da/about/","/projects/","/da/projects/"]) {
    const elements = nodes(get(candidate,fileFor(path)));
    const referencePage = baseline.get(fileFor(path));
    const reference = referencePage ? nodes(referencePage) : [];
    const hasReference = meta(reference,"og:title").length > 0;
    if (path.includes("projects")) {
      assert.doesNotMatch(meta(elements,"description").join(" "),/family projects|familieprojekter/i,"Public discovery must use the professional portfolio description");
    }
    for (const key of ["description","og:title","og:description","og:type","og:url","og:locale","og:image","og:image:alt","og:image:width","og:image:height","twitter:card"]) {
      if (hasReference) assert.deepEqual(meta(elements,key),meta(reference,key),`Public discovery metadata ${key} at ${path}`);
      assert.equal(meta(elements,key).length,1,`Public discovery metadata must be unique: ${key}`);
      assert.ok(meta(elements,key)[0].trim(), `Public discovery metadata must be nonempty: ${key}`);
    }
    for (const [rel,expected] of [["canonical",origin+path],["sitemap","/sitemap-index.xml"]]) assert.deepEqual(links(elements,rel).map(node=>attr(node,"href")),[expected],`Public discovery ${rel} at ${path}`);
    const icons = links(elements,"icon");
    assert.equal(icons.length,1,`Public discovery unique favicon at ${path}`);
    const favicon = attr(icons[0],"href");
    assert.ok(favicon);
    assert.match(favicon,/^\/_app\/immutable\/assets\/favicon\.[A-Za-z0-9_-]+\.png$/,"Public discovery favicon must refresh cached browser icons");
    // The image pipeline may losslessly re-encode PNGs; retain their format and dimensions.
    assert.ok(get(candidate,favicon.slice(1)).subarray(0,33).equals(get(baseline,"favicon.png").subarray(0,33)),"Public discovery fingerprinted favicon retains the PNG format and dimensions");
    const suffix = path.replace(/^\/da\//,"/");
    assert.deepEqual(links(elements,"alternate").filter(node=>attr(node,"hreflang")).map(node=>[attr(node,"hreflang"),attr(node,"href")]),[["en",origin+suffix],["da",origin+"/da"+suffix],["x-default",origin+suffix]],`Public discovery languages at ${path}`);
    assert.deepEqual(meta(elements,"og:locale"),[path.startsWith("/da/")?"da_DK":"en_GB"],"Public discovery locale");
    assert.deepEqual(meta(elements,"og:url"),[origin+path],"Public discovery social canonical");
    assert.deepEqual(meta(elements,"og:description"),meta(elements,"description"),"Public discovery social description");
    const card = new URL(meta(elements,"og:image")[0]);
    assert.equal(card.origin,origin,"Public discovery local sharing card");
    // The image pipeline may re-encode the JPEG, so check the served file's language and real size.
    assert.match(card.pathname,path.startsWith("/da/")?/\/share-da\.[A-Za-z0-9_-]+\.jpeg$/:/\/share-en\.[A-Za-z0-9_-]+\.jpeg$/,`Public discovery sharing card in the page's language at ${path}`);
    assert.deepEqual([...meta(elements,"og:image:width"),...meta(elements,"og:image:height")].map(Number),jpegSize(get(candidate,card.pathname.slice(1))),"Public discovery sharing card size");
    assert.deepEqual(jpegSize(get(candidate,card.pathname.slice(1))),[1200,630],"Public discovery sharing card uses the link preview size");
    assert.deepEqual(meta(elements,"twitter:card"),["summary_large_image"],"Public discovery large link preview");
    if (path.includes("about")) {
      const cv = elements.find(node => node.tagName === "a" && attr(node,"href") === "/pdfs/nikolai-emil-damm-cv.pdf");
      assert.ok(cv,"Public discovery CV download stays local");
      assert.ok(cv.attrs.some(item => item.name === "download"),"Public discovery CV retains explicit native download behavior");
    }
  }
}

/** The headings that the pictures show, read from the page they are drawn from. @returns {Record<string,string>} */
const drawnHeadings = () => {
  const source = /<script type="application\/json" id="cards">([\s\S]*?)<\/script>/.exec(readFileSync(new URL("../../src/assets/brand/share-card.html",import.meta.url),"utf8"));
  assert.ok(source,"Public discovery sharing card headings");
  return JSON.parse(source[1]);
};
/** The service whose picture a page shows, for every service page and the pages below one. */
const servicePages = { "/websites/":"websites", "/websites/coaches-and-therapists/":"websites", "/web-apps/":"web-apps", "/integrations/":"integrations", "/integrations/example/":"integrations" };

/** A shared link to a service shows that service, in words the page itself uses. @param {Map<string,Buffer>} candidate */
export function assertServiceSharing(candidate) {
  const headings = drawnHeadings();
  for (const [path,service] of Object.entries(servicePages)) for (const locale of ["en","da"]) {
    const localized = locale === "da" ? `/da${path}` : path;
    const page = candidate.get(fileFor(localized));
    // The sitemap check decides which pages this build must have.
    if (!page) continue;
    const elements = nodes(page);
    const drawn = headings[`${locale}-${service}`]?.replaceAll("\n"," ");
    assert.ok(drawn,`Public discovery service picture heading for ${localized}`);
    if (path === `/${service}/`) {
      const heading = elements.filter(node => node.tagName === "h1").flatMap(node => node.childNodes).map(node => "value" in node ? node.value : "").join("").trim();
      assert.equal(drawn,heading,`Public discovery service picture shows the heading of ${localized}`);
    }
    const [image,...others] = meta(elements,"og:image");
    assert.equal(others.length,0,`Public discovery one service picture at ${localized}`);
    assert.match(image,new RegExp(`^${origin}/_app/immutable/assets/share-${service}-${locale}\\.[A-Za-z0-9_-]+\\.jpeg$`),`Public discovery service picture at ${localized}`);
    assert.deepEqual(jpegSize(get(candidate,new URL(image).pathname.slice(1))),[1200,630],`Public discovery service picture size at ${localized}`);
    assert.ok(meta(elements,"og:image:alt")[0]?.includes(`: ${drawn}. `),`Public discovery service picture is described at ${localized}`);
  }
}

/** Downloads are source-bound; canonical route/locale expectations are independent of adapter output. @param {Map<string,Buffer>} candidate @param {Map<string,Buffer>} baseline */
export function assertDiscovery(candidate,baseline) {
  assertDownloads(candidate,baseline);
  const count = assertSitemap(candidate,baseline);
  assertServiceIndex(candidate);
  assertSharing(candidate,baseline);
  assertServiceSharing(candidate);
  return count;
}
