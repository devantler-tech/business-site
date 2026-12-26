import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { parse } from "parse5";
import { assertVisitorPrivacy, statisticsReleased } from "../../scripts/visitor-privacy.mjs";
import { statisticsConsentCopy, statisticsEvents, trackerAttributes, visitorStatisticsNotice } from "../../src/components/business/visitor-statistics.ts";
import { consentController, outputRoot as root } from "./site-output-fixture.mjs";

// The built visitor statistics. Released, every business page loads the local consent controller
// once, holds the reviewed tracker inert in its template until a yes, offers two equal answers
// (inline in the privacy notice and on request elsewhere), links to the
// settings from the footer and tags each way to start a conversation or sign in. Unreleased, none
// of it reaches any page. check-statistics-consent-browser.mjs checks the behaviour in a browser.
const released = statisticsReleased();
// Whether a page also asks a visitor who has not answered, released separately.
const asks = released && process.env.FEATURE_STATISTICS_QUESTION === "true";

/** @typedef {{nodeName?: string, tagName?: string, value?: string, attrs?: {name: string, value: string}[], childNodes?: OutputNode[], content?: OutputNode}} OutputNode */
/** Every node, template content included. @param {OutputNode} node @returns {OutputNode[]} */
const all = node => [node, ...(node.childNodes ?? []).flatMap(all), ...(node.content ? all(node.content) : [])];
/** @param {OutputNode} node @param {string} name */
const attr = (node, name) => node.attrs?.find(attribute => attribute.name === name)?.value;
/** @param {OutputNode} node @returns {string} */
const text = node => node.nodeName === "#text" ? node.value ?? "" : (node.childNodes ?? []).map(text).join("");
/** Each click event on a page as "name location offer". @param {OutputNode[]} nodes */
const events = nodes => nodes.filter(node => attr(node, "data-umami-event") !== undefined)
  .map(node => [attr(node, "data-umami-event"), attr(node, "data-umami-event-location"), attr(node, "data-umami-event-offer")].filter(Boolean).join(" "));
/** The two answers in a consent panel, equal in element, type and class, neither pre-selected. @param {OutputNode} panel @param {"en"|"da"} locale @param {string} name */
function assertEqualAnswers(panel, locale, name) {
  const buttons = all(panel).filter(node => node.tagName === "button" && attr(node, "data-statistics-choice") !== undefined);
  const otherButtons = all(panel).filter(node => node.tagName === "button" && attr(node, "data-statistics-choice") === undefined);
  assert.deepEqual(otherButtons.map(button => [attr(button, "type"), attr(button, "data-statistics-close"), text(button).trim()]),
    attr(panel, "data-statistics-consent") === "banner" ? [["button", "", statisticsConsentCopy[locale].close]] : [],
    `${name}: the footer panel can be dismissed without making a choice`);
  assert.deepEqual(buttons.map(button => attr(button, "data-statistics-choice")), ["yes", "no"], `${name}: Yes and No, in that order`);
  assert.deepEqual(buttons.map(button => text(button).trim()), [statisticsConsentCopy[locale].yes, statisticsConsentCopy[locale].no], `${name}: answers in the page language`);
  for (const button of buttons) {
    assert.equal(attr(button, "type"), "button", `${name}: an answer submits nothing`);
    assert.equal(attr(button, "class"), attr(buttons[0], "class"), `${name}: both answers have the same style`);
    for (const preset of ["autofocus", "aria-pressed", "aria-checked", "checked", "disabled"]) assert.equal(attr(button, preset), undefined, `${name}: no answer is pre-selected (${preset})`);
  }
  assert.ok(attr(panel, "hidden") !== undefined, `${name}: hidden in the static page`);
}

/** @param {URL} directory @returns {Promise<string[]>} */
const pages = async directory => (await readdir(directory, { recursive: true })).filter(name => name.endsWith(".html"));

let business = 0;
for (const name of await pages(root)) {
  const html = await readFile(new URL(name, root), "utf8");
  assertVisitorPrivacy(html, name, { statistics: released });
  const nodes = all(parse(html));
  const trackers = nodes.filter(node => node.tagName === "script" && attr(node, "src") === trackerAttributes.src);
  const controllers = nodes.filter(node => node.tagName === "script" && consentController.test(attr(node, "src") ?? ""));
  const panels = nodes.filter(node => attr(node, "data-statistics-consent") !== undefined);
  const settingsLinks = nodes.filter(node => attr(node, "data-statistics-settings") !== undefined);
  if (!nodes.some(node => node.tagName === "footer" && attr(node, "data-business-footer") !== undefined)) {
    assert.equal(trackers.length + controllers.length + panels.length + settingsLinks.length, 0, `${name}: pages outside the business frame carry no statistics`);
    continue;
  }
  business++;
  const found = events(nodes);
  if (!released) {
    assert.equal(trackers.length + controllers.length + panels.length + settingsLinks.length, 0, `${name}: no statistics while they are unreleased`);
    assert.deepEqual(found, [], `${name}: no click events while statistics are unreleased`);
    continue;
  }
  // The tracker is never a page script: only the copy inert in its template exists.
  const templates = nodes.filter(node => node.tagName === "template" && attr(node, "data-statistics-tracker") !== undefined);
  assert.equal(templates.length, 1, `${name}: one tracker template`);
  assert.deepEqual(trackers, (templates[0].content?.childNodes ?? []).filter(node => node.tagName === "script"), `${name}: the tracker exists only inert in its template`);
  assert.equal(trackers.length, 1, `${name}: one inert tracker`);
  assert.equal(controllers.length, 1, `${name}: the consent controller loads once`);
  /** @type {"en" | "da"} */
  const locale = name.startsWith("da/") ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const privacy = /^(?:da\/)?privacy\/index\.html$/.test(name);
  assert.deepEqual(panels.map(panel => attr(panel, "data-statistics-consent")), [privacy ? "settings" : "banner"], `${name}: one way to answer`);
  assertEqualAnswers(panels[0], locale, name);
  assert.equal(attr(panels[0], "data-statistics-ask") !== undefined, asks && !privacy, `${name}: the page asks by itself only once that is released`);
  if (privacy) {
    const section = nodes.find(node => node.tagName === "section" && attr(node, "id") === "statistics");
    assert.ok(section && all(section).includes(panels[0]), `${name}: the settings sit in the statistics section`);
  } else {
    assert.equal(attr(panels[0], "aria-labelledby"), "statistics-consent-title", `${name}: the banner is a labelled region`);
    assert.ok(all(panels[0]).some(node => node.tagName === "a" && attr(node, "href") === `${home}privacy/#statistics`), `${name}: the banner links to the privacy notice`);
  }
  assert.deepEqual(settingsLinks.map(link => [link.tagName, attr(link, "href"), text(link).trim()]), [["a", `${home}privacy/#statistics`, statisticsConsentCopy[locale].settings]],
    `${name}: one footer link to change the answer, which works without the controller`);
  const frame = [`${statisticsEvents.contact} header`, `${statisticsEvents.login} header`, `${statisticsEvents.email} footer`, `${statisticsEvents.contact} footer`, `${statisticsEvents.login} footer`];
  const homePage = /^(?:da\/)?index\.html$/.test(name) ? [
    `${statisticsEvents.contact} hero`,
    ...nodes.map(node => attr(node, "data-offer")).filter(offer => offer && offer !== "other").map(offer => `${statisticsEvents.offer} ${offer}`),
    statisticsEvents.otherRequest,
    `${statisticsEvents.email} contact`,
    statisticsEvents.linkedIn,
    `${statisticsEvents.login} contact`,
  ] : [];
  assert.deepEqual([...found].sort(), [...frame, ...homePage].sort(), `${name}: every contact and sign-in link, and nothing else, has its click event`);
  // Every one of them is a plain link: it works, and its first-party requests reach the server, without any script.
  for (const node of nodes.filter(node => attr(node, "data-umami-event") !== undefined)) {
    assert.ok(node.tagName === "a" && /^(?:#|\/|mailto:|https:\/\/)/.test(attr(node, "href") ?? ""), `${name}: ${attr(node, "data-umami-event")} is a plain link`);
  }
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
  for (const [paragraph, expected] of /** @type {const} */ ([[notice.storage, released && !asks], [notice.storageWhenAsked, asks],
    ...notice.section.blocks.map(block => /** @type {const} */ ([block, released]))])) {
    assert.equal(body.includes(paragraph), expected, `${locale} privacy notice describes the statistics exactly when they run`);
  }
}
console.log(`Visitor statistics output: ${released ? "released behind consent" : "unreleased"} across ${business} business pages`);
