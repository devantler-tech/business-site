import { readFile, readdir } from "node:fs/promises";
import assert from "node:assert/strict";
import { parse } from "parse5";

/**
 * @param {import("parse5").DefaultTreeAdapterTypes.Node} node
 * @param {string} tagName
 * @returns {import("parse5").DefaultTreeAdapterTypes.Element[]}
 */
function elementsIn(node, tagName) {
  if ("tagName" in node && node.tagName === tagName) return [node];
  return "childNodes" in node ? node.childNodes.flatMap(child => elementsIn(child, tagName)) : [];
}

/** @param {import("parse5").DefaultTreeAdapterTypes.Element} element @param {string} name */
const attribute = (element, name) => element.attrs.find(value => value.name === name)?.value;

const enabled = process.argv[2] === "enabled";
assert.ok(enabled || process.argv[2] === "disabled", "declare enabled or disabled output");
const root = new URL("../build/", import.meta.url);
const pages = [
  ["index.html", "en", "I build websites"],
  ["da/index.html", "da", "Jeg bygger hjemmesider"],
  ["about/index.html", "en", "About Devantler Tech"],
  ["da/about/index.html", "da", "Om Devantler Tech"],
];
for (const [path, locale, title] of pages) {
  if (!enabled) {
    await assert.rejects(readFile(new URL(path, root)), { code: "ENOENT" });
    continue;
  }
  let html = "";
  await assert.doesNotReject(async () => { html = await readFile(new URL(path, root), "utf8"); }, `missing enabled candidate route: ${path}`);
  assert.ok(html.includes(`<html lang="${locale}">`));
  assert.ok(html.includes(`<h1`) && html.includes(title));
  assert.ok(html.includes("Nikolai Emil Damm"));
  const isHome = path === "index.html" || path === "da/index.html";
  const suffix = isHome ? "" : "about/";
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech/${locale === "da" ? "da/" : ""}${suffix}"`));
  for (const language of ["en", "da", "x-default"]) assert.ok(html.includes(`hreflang="${language}"`));
  assert.ok(html.includes('href="#main"') && html.includes('id="main"'));
  assert.ok(html.includes('id="theme-select"'));
  const languageGroup = html.match(/<div\b[^>]*class="languages(?:\s[^"]*)?"[^>]*>/)?.[0] ?? "";
  const languageLabel = locale === "da" ? "Vælg sprog" : "Choose language";
  assert.ok(languageGroup.includes("role=\"group\"") && languageGroup.includes(`aria-label="${languageLabel}"`), "language choices have a localized accessible group name");
  const footer = html.match(/<footer\b[^>]*data-business-footer[^>]*>[\s\S]*?<\/footer>/)?.[0] ?? "";
  assert.equal(footer.split('<span data-release-version="footer" hidden=""></span>').length, 2, "one hidden deployment-version slot in the shared footer");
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
    assert.ok(!/Family project|family member|Familieprojekt|familiemedlem|Wedding App|github\.com/.test(html));
    assert.equal(/mailto:|CVR|46830385/.test(html),process.env.FEATURE_COMPANY_IDENTITY === "true", "company disclosure follows the declared build profile");
    assert.ok(html.includes('href="https://www.linkedin.com/in/nikolai-emil-damm-14a786150/"'));
    assert.ok(html.includes("<picture") && html.includes('type="image/avif"') && html.includes('type="image/webp"'));
  }
  const scripts = elementsIn(parse(html), "script");
  const expected = [/^\/_app\/immutable\/assets\/theme\.[A-Za-z0-9_-]+\.js$/];
  assert.equal(scripts.length, expected.length, "only the local controllers for this route");
  for (const [index, script] of scripts.entries()) {
    const src = script.attrs.find(attribute => attribute.name === "src")?.value;
    assert.ok(src, "every script has a local asset");
    assert.match(src, expected[index]);
    const type = script.attrs.find(attribute => attribute.name === "type")?.value;
    assert.equal(type, index === 1 ? "module" : undefined, "only the collector controller is a module");
    await readFile(new URL(src.slice(1), root));
  }
  assert.doesNotMatch(html, /sveltekit\.start|data:text\/javascript/, "no application hydration or inline program URLs");
}
/** @param {import("parse5").DefaultTreeAdapterTypes.Document} document @param {URL} file */
async function checkPageWrapper(document, file) {
  const [body] = elementsIn(document, "body");
  assert.ok(body, "the rendered page must have a body");
  const wrappers = body.childNodes.flatMap(node =>
    "tagName" in node && node.tagName === "div" && attribute(node, "data-business-site-root") !== undefined ? [node] : []
  );
  assert.equal(wrappers.length, 1, "the rendered page must keep one SvelteKit wrapper");
  assert.equal(attribute(wrappers[0], "style"), undefined, "the SvelteKit wrapper must use its stylesheet");
  const [head] = elementsIn(document, "head");
  assert.ok(head, "the rendered page must have a head");
  const inline = elementsIn(head, "style").flatMap(style =>
    style.childNodes.flatMap(node => "value" in node ? [node.value] : [])
  );
  const route = new URL(file.href.slice(root.href.length), "https://build.invalid/");
  const links = elementsIn(head, "link").flatMap(link => {
    const href = attribute(link, "href");
    if (attribute(link, "rel") !== "stylesheet" || !href) return [];
    const url = new URL(href, route);
    return url.origin === route.origin && url.pathname.startsWith("/_app/immutable/") ? [url.pathname] : [];
  });
  const stylesheets = await Promise.all(links.map(href => readFile(new URL(href.slice(1), root), "utf8")));
  assert.match([...inline, ...stylesheets].join("\n"), /\[data-business-site-root\]\s*\{\s*display\s*:\s*contents\s*;?\s*\}/,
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
    if (enabled && file.href !== new URL("404.html", root).href) {
      const document = parse(html);
      await checkPageWrapper(document, file);
      if (file.href === new URL("index.html", root).href) {
        const wrapper = elementsIn(document, "div").find(element => attribute(element, "data-business-site-root") !== undefined);
        assert.ok(wrapper);
        const attributes = wrapper.attrs;
        wrapper.attrs = attributes.filter(value => value.name !== "data-business-site-root");
        await assert.rejects(checkPageWrapper(document, file), /must keep one SvelteKit wrapper/);
        wrapper.attrs = attributes;

        const [head] = elementsIn(document, "head");
        assert.ok(head);
        head.childNodes = head.childNodes.filter(node =>
          !("tagName" in node && (node.tagName === "style" || (node.tagName === "link" && attribute(node, "rel") === "stylesheet")))
        );
        await assert.rejects(checkPageWrapper(document, file), /must style the wrapper/);
      }
    }
  }
}
console.log(`Svelte frontend output: ${enabled ? "enabled bilingual routes" : "no candidate routes"} verified`);
