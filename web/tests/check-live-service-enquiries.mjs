// cspell:words bingbot googlebot
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { pathToFileURL } from "node:url";
import { promisify } from "node:util";
import { XMLParser, XMLValidator } from "fast-xml-parser";
import { parse } from "parse5";
import company from "../../src/data/company.json" with { type: "json" };
import { liveReleaseVersion, liveSiteOrigin as origin } from "./live-public-capture.mjs";
import { all, attr, hasClass } from "./markup.mjs";
import { blockedOfferPaths } from "./offer-crawl-rules.mjs";
import { checkServiceEnquiry, serviceEnquiries } from "./service-enquiries.mjs";

const robotsPath = "/robots.txt";
const sitemapIndexPath = "/sitemap-index.xml";
const sitemapPath = "/sitemap-0.xml";
const imageFormat = /^ghcr\.io\/devantler-tech\/business-site@sha256:[a-f0-9]{64}$/u;
const runFile = promisify(execFile);
const offerLocales = [["en", ""], ["da", "/da"]];
const homepages = offerLocales.map(([locale, prefix]) => ({ path: `${prefix}/`, locale }));
const offers = Object.entries(serviceEnquiries).flatMap(([service, languages]) =>
  Object.entries(languages).map(([locale, offer]) => ({
    path: `/${locale === "da" ? "da/" : ""}${service}/`,
    service,
    locale,
    offer,
  })),
);

/** @typedef {{
 *   metadata?: { generation?: number, deletionTimestamp?: string },
 *   spec?: { replicas?: number, template?: { spec?: { containers?: {name: string, image: string}[] } } },
 *   status?: { observedGeneration?: number, replicas?: number, updatedReplicas?: number, readyReplicas?: number, availableReplicas?: number }
 * }} Deployment */
/** @typedef {{ items?: Deployment[] }} Deployments */
/** @typedef {() => Promise<Deployments> | Deployments} DeploymentReader */
/** @typedef {(url: string, options: RequestInit) => Promise<Response>} PageReader */

/** @returns {Promise<Deployments>} */
async function readDeployment() {
  const { stdout } = await runFile("kubectl", [
    "get", "deployment", "-n", "business-site", "-l", "app.kubernetes.io/name=business-site",
    "--request-timeout=8s", "-o", "json",
  ], { timeout: 10_000 });
  return JSON.parse(stdout);
}

/** @param {string} expectedImage @param {DeploymentReader} getDeployment */
async function servesImage(expectedImage, getDeployment) {
  try {
    const { items } = await getDeployment();
    if (!Array.isArray(items) || items.length !== 1) return false;
    const [deployment] = items;
    const { spec, status, metadata } = deployment;
    const app = spec?.template?.spec?.containers?.find(container => container.name === "business-site");
    const desired = spec?.replicas;
    const observed = metadata?.generation;
    return app?.image === expectedImage && !metadata?.deletionTimestamp && typeof observed === "number" &&
      status?.observedGeneration === observed && typeof desired === "number" && Number.isInteger(desired) && desired > 0 &&
      status.replicas === desired && status.updatedReplicas === desired && status.readyReplicas === desired && status.availableReplicas === desired;
  } catch {
    return false;
  }
}

/** @param {string} xml @param {string} root @param {string} element */
function sitemapLocations(xml, root, element) {
  assert.ok(XMLValidator.validate(xml) === true, "the sitemap must be valid XML");
  const parsed = new XMLParser({
    isArray: (_name, path) => path === `${root}.${element}`,
    parseTagValue: false,
    processEntities: false,
  }).parse(xml);
  const entries = parsed[root]?.[element];
  assert.ok(Array.isArray(entries), "the sitemap must contain URL entries");
  return new Set(entries.map(entry => entry.loc));
}

/** @param {string} value */
const blocksIndexing = value => value.split(",").some(directive =>
  /^(?:(?:googlebot(?:-news)?|bingbot)\s*:\s*)?(?:noindex|none)$/iu.test(directive.trim()),
);

/** @param {ReturnType<typeof all>} nodes @param {Headers} headers @param {string} page */
function checkIndexing(nodes, headers, page) {
  const robots = nodes.filter(node => node.tagName === "meta" &&
    /^(?:robots|googlebot(?:-news)?|bingbot)$/iu.test(attr(node, "name") ?? ""));
  assert.ok(!robots.some(node => blocksIndexing(attr(node, "content") ?? "")), `${page}'s robots metadata allows indexing`);
  assert.ok(!blocksIndexing(headers.get("x-robots-tag") ?? ""), `${page}'s X-Robots-Tag allows indexing`);
}

/** @param {string} html @param {string} path @param {string} page */
function canonicalHead(html, path, page) {
  const documentNodes = all(parse(html));
  const head = documentNodes.find(node => node.tagName === "head");
  assert.ok(head, `${page} has a document head`);
  const nodes = all(head);
  const canonical = nodes.filter(node => node.tagName === "link" && attr(node, "rel") === "canonical");
  assert.ok(canonical.length === 1 && attr(canonical[0], "href") === origin + path,
    `${page} has one self-canonical URL`);
  return { nodes, documentNodes };
}

/** @param {ReturnType<typeof all>} documentNodes @param {string} path */
function documentBaseURL(documentNodes, path) {
  const pageURL = origin + path;
  const base = documentNodes.find(node => node.tagName === "base" && attr(node, "href") !== undefined);
  return URL.parse(attr(base, "href") ?? pageURL, pageURL)?.href ?? pageURL;
}

/** @param {string} html @param {Headers} headers @param {string} path @param {string} locale */
function checkHomepage(html, headers, path, locale) {
  const { nodes, documentNodes } = canonicalHead(html, path, "the homepage");
  checkIndexing(nodes, headers, "the homepage");
  const scripts = documentNodes.filter(node => node.tagName === "script" &&
    attr(node, "type")?.toLowerCase() === "application/ld+json");
  const websites = scripts.flatMap(script => {
    let data;
    try {
      data = JSON.parse((script.childNodes ?? []).map(child => child.value).join(""));
    } catch {
      assert.fail("the homepage has valid JSON-LD");
    }
    const nodes = Array.isArray(data) ? data : [data];
    return nodes.flatMap(node => Array.isArray(node?.["@graph"]) ? [node, ...node["@graph"]] : [node]);
  }).filter(node => [node?.["@type"]].flat().includes("WebSite"));
  assert.ok(websites.length === 1, "the homepage describes one WebSite");
  const [website] = websites;
  assert.ok(website.name === company.name, "the homepage declares the configured site name");
  assert.ok(website.url === `${origin}/`, "the homepage declares the shared site root URL");

  const main = documentNodes.find(node => node.tagName === "main");
  assert.ok(main, "the homepage has main content");
  const baseURL = documentBaseURL(documentNodes, path);
  const destinations = new Set(all(main)
    .filter(node => node.tagName === "a")
    .map(node => {
      const href = attr(node, "href");
      return href?.trim() ? URL.parse(href, baseURL)?.href : undefined;
    }));
  for (const offer of offers.filter(offer => offer.locale === locale)) {
    assert.ok(destinations.has(origin + offer.path), `the homepage main content links to ${offer.path}`);
  }
}

/** @param {string} html @param {Headers} headers @param {string} path @param {string} service */
function checkSearchMetadata(html, headers, path, service) {
  const { nodes, documentNodes } = canonicalHead(html, path, "the offer");
  const alternates = nodes.filter(node => node.tagName === "link" && attr(node, "rel") === "alternate");
  for (const [locale, prefix] of offerLocales) {
    const links = alternates.filter(node => attr(node, "hreflang")?.toLowerCase() === locale);
    assert.ok(links.length === 1 && attr(links[0], "href") === `${origin}${prefix}/${service}/`,
      `the offer links to the ${locale} language version`);
  }
  checkIndexing(nodes, headers, "the offer");
  return { nodes, documentNodes };
}

/** @param {ReturnType<typeof all>} documentNodes @param {string} path @param {string} service @param {string} locale */
function checkLanguageSwitch(documentNodes, path, service, locale) {
  const controls = documentNodes.filter(node => hasClass(node, "business-header") && node.parentNode?.tagName === "header")
    .flatMap(all).filter(node => hasClass(node, "languages") && attr(node, "role") === "group");
  assert.ok(controls.length === 1, "the offer has one header language control");
  const links = all(controls[0]).filter(node => node.tagName === "a");
  assert.ok(links.length === offerLocales.length, "the offer's header language control has two language links");

  const baseURL = documentBaseURL(documentNodes, path);
  for (const [language, prefix] of offerLocales) {
    const localized = links.filter(node => attr(node, "lang")?.toLowerCase() === language);
    const href = attr(localized[0], "href");
    assert.ok(localized.length === 1 && href?.trim() && URL.parse(href, baseURL)?.href === `${origin}${prefix}/${service}/`,
      `the offer's ${language} language link points to its matching offer`);
    const current = attr(localized[0], "aria-current");
    assert.ok(language === locale ? current === "page" : !current || current === "false",
      "the offer marks only the current language in the header language control");
  }
}

/**
 * @param {ReturnType<typeof all>} nodes
 * @param {string} path
 * @param {string} title
 * @param {string} card
 */
function shareImagePath(nodes, path, title, card) {
  /** @param {string} property */
  const content = property => {
    const tags = nodes.filter(node => node.tagName === "meta" && attr(node, "property") === property);
    const value = attr(tags[0], "content");
    assert.ok(tags.length === 1 && value, `the offer has one ${property} value`);
    return value;
  };
  assert.ok(content("og:title") === `${title} | ${company.name}`, "the offer's og:title has its localized title");
  assert.ok(content("og:url") === origin + path, "the offer's og:url matches its canonical URL");
  const image = content("og:image");
  const url = URL.parse(image);
  assert.ok(url && image === origin + url.pathname, "the offer's og:image is an absolute same-origin URL");
  const imagePath = new RegExp(`^/_app/immutable/assets/share-${card}\\.[A-Za-z0-9_-]+\\.jpeg$`, "u");
  assert.match(url.pathname, imagePath, "the offer's og:image matches its service and language");
  return url.pathname;
}

/** @param {PageReader} getPage @param {string} path @param {string} [resource] */
async function getPublic(getPage, path, resource) {
  const response = await getPage(origin + path, {
    method: "GET", redirect: "manual", cache: "no-store", signal: AbortSignal.timeout(10_000),
  });
  if (response.status !== 200) {
    await response.body?.cancel();
    throw new Error(`${resource ? `${resource} ` : ""}HTTP ${response.status}`);
  }
  return response;
}

/** @param {PageReader} getPage @param {ReturnType<typeof all>} nodes @param {typeof offers[number]} page */
async function checkShareImage(getPage, nodes, { service, locale, offer, path }) {
  const imagePath = shareImagePath(nodes, path, offer.title, `${service}-${locale}`);
  const image = await getPublic(getPage, imagePath, "share image");
  await image.body?.cancel();
  const mediaType = image.headers.get("content-type")?.split(";", 1)[0].trim().toLowerCase();
  assert.ok(mediaType === "image/jpeg", "the offer's share image is served as image/jpeg");
}

/** @param {string} expectedVersion @param {PageReader} [getPage] */
export async function checkLiveServiceSharePreviews(expectedVersion, getPage = fetch) {
  assert.match(expectedVersion, liveReleaseVersion, "Supply the published website version as vX.Y.Z");
  const checked = [];
  const failures = [];
  for (const page of offers) {
    try {
      const response = await getPublic(getPage, page.path);
      const { nodes, documentNodes } = canonicalHead(await response.text(), page.path, "the offer");
      const footers = documentNodes.filter(node => node.tagName === "footer" && attr(node, "data-business-footer") !== undefined);
      assert.ok(footers.length === 1, "the offer has one business footer");
      const versions = all(footers[0]).slice(1).filter(node => hasClass(node, "release-version"));
      assert.ok(versions.length === 1, "the offer has one release version in its footer");
      const version = all(versions[0]).filter(node => node.nodeName === "#text").map(node => node.value).join("").trim();
      assert.ok(version === expectedVersion, `the offer footer must show release ${expectedVersion}`);
      await checkShareImage(getPage, nodes, page);
      checked.push(page.path);
    } catch (error) {
      failures.push(`${page.path} ${error instanceof Error ? error.message : "Unable to read the offer"}`);
    }
  }
  return { status: failures.length > 0 ? "failed" : "passed", failures, checked };
}

/** @param {string} expectedImage @param {DeploymentReader} [getDeployment] @param {PageReader} [getPage] */
export async function checkLiveServiceEnquiries(expectedImage, getDeployment = readDeployment, getPage = fetch) {
  assert.match(expectedImage, imageFormat, "Supply the immutable business-site image from the signed publication");
  if (!await servesImage(expectedImage, getDeployment)) return { status: "pending", failures: [] };

  const failures = [];
  let sitemap;
  let discoveryPath = robotsPath;
  try {
    const robots = (await (await getPublic(getPage, robotsPath)).text()).split(/\r\n?|\n/u);
    assert.ok(robots.some(line => {
      const declaration = /^sitemap\s*:\s*(\S+)$/iu.exec(line.split("#", 1)[0].trim());
      return declaration?.[1] === origin + sitemapIndexPath;
    }), "must advertise the public sitemap index");
    for (const { agent, path } of blockedOfferPaths(robots, [...homepages, ...offers].map(page => page.path))) {
      failures.push(`${robotsPath} blocks ${path} for ${agent}`);
    }

    discoveryPath = sitemapIndexPath;
    const index = sitemapLocations(await (await getPublic(getPage, sitemapIndexPath)).text(), "sitemapindex", "sitemap");
    assert.ok(index.has(origin + sitemapPath), "must list the public offer sitemap");

    discoveryPath = sitemapPath;
    sitemap = sitemapLocations(await (await getPublic(getPage, sitemapPath)).text(), "urlset", "url");
  } catch (error) {
    failures.push(`${discoveryPath} ${error instanceof Error ? error.message : "Unable to read sitemap discovery"}`);
  }
  for (const { path, locale } of homepages) {
    if (sitemap && !sitemap.has(origin + path)) failures.push(`${path} is missing from the sitemap`);
    try {
      const response = await getPublic(getPage, path);
      checkHomepage(await response.text(), response.headers, path, locale);
    } catch (error) {
      failures.push(`${path} ${error instanceof Error ? error.message : "Unable to read the homepage"}`);
    }
  }
  for (const page of offers) {
    const { service, locale, offer, path } = page;
    if (sitemap && !sitemap.has(origin + path)) failures.push(`${path} is missing from the sitemap`);
    try {
      const response = await getPublic(getPage, path);
      const html = await response.text();
      const { nodes, documentNodes } = checkSearchMetadata(html, response.headers, path, service);
      checkServiceEnquiry(html, path, locale, offer);
      checkLanguageSwitch(documentNodes, path, service, locale);
      await checkShareImage(getPage, nodes, page);
    } catch (error) {
      failures.push(`${path} ${error instanceof Error ? error.message : "Unable to read the offer"}`);
    }
  }

  if (!await servesImage(expectedImage, getDeployment)) return { status: "pending", failures: [] };
  return { status: failures.length > 0 ? "failed" : "passed", failures };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [expectedImage, ...extra] = process.argv.slice(2);
  if (expectedImage === "--share-previews") {
    const [expectedVersion] = extra;
    if (extra.length !== 1 || !liveReleaseVersion.test(expectedVersion)) {
      console.error("Usage node web/tests/check-live-service-enquiries.mjs --share-previews <published website version as vX.Y.Z>");
      process.exitCode = 1;
    } else {
      const { status, failures, checked } = await checkLiveServiceSharePreviews(expectedVersion);
      for (const path of checked) console.log(`${path} share image passed for ${expectedVersion}`);
      for (const failure of failures) console.error(failure);
      if (status === "failed") process.exitCode = 1;
    }
  } else if (!expectedImage || extra.length > 0 || !imageFormat.test(expectedImage)) {
    console.error("Usage node web/tests/check-live-service-enquiries.mjs <immutable published business-site image>");
    process.exitCode = 1;
  } else {
    const { status, failures } = await checkLiveServiceEnquiries(expectedImage);
    if (status === "pending") {
      console.error("Live service enquiries pending. The expected image is not verified on all serving replicas.");
      process.exitCode = 2;
    } else if (status === "failed") {
      for (const failure of failures) console.error(failure);
      process.exitCode = 1;
    } else {
      console.log("Site names, service enquiries, offer language switches and localized share previews passed for the expected release image.");
    }
  }
}
