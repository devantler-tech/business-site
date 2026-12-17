import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { parse } from "parse5";
import { assertVisitorPrivacy, statisticsReleased } from "../../scripts/visitor-privacy.mjs";
import { statisticsEvents, trackerAttributes, visitorStatisticsNotice } from "../../src/components/business/visitor-statistics.ts";
import { outputRoot as root } from "./site-output-fixture.mjs";

// The built visitor statistics: with FEATURE_VISITOR_STATISTICS released, every business page
// loads the reviewed tracker once and tags each way to start a conversation or sign in, and
// the privacy notice describes it. Unreleased, none of it reaches any page.
const released = statisticsReleased();

/** @typedef {{nodeName?: string, tagName?: string, value?: string, attrs?: {name: string, value: string}[], childNodes?: OutputNode[]}} OutputNode */
/** @param {OutputNode} node @returns {OutputNode[]} */
const all = node => [node, ...(node.childNodes ?? []).flatMap(all)];
/** @param {OutputNode} node @param {string} name */
const attr = (node, name) => node.attrs?.find(attribute => attribute.name === name)?.value;
/** @param {OutputNode} node @returns {string} */
const text = node => node.nodeName === "#text" ? node.value ?? "" : (node.childNodes ?? []).map(text).join("");
/** Each click event on a page as "name location offer". @param {OutputNode[]} nodes */
const events = nodes => nodes.filter(node => attr(node, "data-umami-event") !== undefined)
  .map(node => [attr(node, "data-umami-event"), attr(node, "data-umami-event-location"), attr(node, "data-umami-event-offer")].filter(Boolean).join(" "));

/** @param {URL} directory @returns {Promise<string[]>} */
const pages = async directory => (await readdir(directory, { recursive: true })).filter(name => name.endsWith(".html"));

let business = 0;
for (const name of await pages(root)) {
  const html = await readFile(new URL(name, root), "utf8");
  assertVisitorPrivacy(html, name, { statistics: released });
  const nodes = all(parse(html));
  const trackers = nodes.filter(node => node.tagName === "script" && attr(node, "src") === trackerAttributes.src);
  if (!nodes.some(node => node.tagName === "footer" && attr(node, "data-business-footer") !== undefined)) {
    assert.equal(trackers.length, 0, `${name}: pages outside the business frame load no tracker`);
    continue;
  }
  business++;
  assert.equal(trackers.length, released ? 1 : 0, `${name}: the tracker loads once when statistics are released, never otherwise`);
  const found = events(nodes);
  if (!released) {
    assert.deepEqual(found, [], `${name}: no click events while statistics are unreleased`);
    continue;
  }
  const frame = [`${statisticsEvents.contact} header`, `${statisticsEvents.login} header`, `${statisticsEvents.email} footer`, `${statisticsEvents.contact} footer`, `${statisticsEvents.login} footer`];
  const home = /^(?:da\/)?index\.html$/.test(name) ? [
    `${statisticsEvents.contact} hero`,
    ...nodes.map(node => attr(node, "data-offer")).filter(offer => offer && offer !== "other").map(offer => `${statisticsEvents.offer} ${offer}`),
    statisticsEvents.otherRequest,
    `${statisticsEvents.email} contact`,
    statisticsEvents.linkedIn,
    `${statisticsEvents.login} contact`,
  ] : [];
  assert.deepEqual([...found].sort(), [...frame, ...home].sort(), `${name}: every contact and sign-in link, and nothing else, has its click event`);
}
assert.ok(business > 0, "the build has business pages to check");

for (const [locale, path] of /** @type {const} */ ([["en", "privacy/index.html"], ["da", "da/privacy/index.html"]])) {
  const html = await readFile(new URL(path, root), "utf8").catch(() => undefined);
  if (html === undefined) {
    assert.ok(!released, "released statistics require the published privacy notice");
    continue;
  }
  const body = text(parse(html)).replace(/\s+/g, " ");
  const notice = visitorStatisticsNotice[locale];
  for (const paragraph of [notice.storage, ...notice.visiting]) {
    assert.equal(body.includes(paragraph), released, `${locale} privacy notice describes the statistics exactly when they run`);
  }
}
console.log(`Visitor statistics output: ${released ? "released" : "unreleased"} across ${business} business pages`);
