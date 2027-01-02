import assert from "node:assert/strict";
import { mkdtemp, readFile, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { launchBrowser } from "../../scripts/browser.mjs";
import { integrationExampleCopy } from "../../src/components/business/integration-example-copy.ts";
import { captureIntegrationJourney, checkIntegrationJourneys } from "./check-live-integration-journey.mjs";
import { liveSiteOrigin } from "./live-public-capture.mjs";

const screens = { phone: { width: 390, height: 844 }, desktop: { width: 1440, height: 900 } };
const scriptUrl = `${liveSiteOrigin}/_app/immutable/assets/integration-example.js`;

/** @param {string} value */
function escapeHtml(value) {
  return value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll('"', "&quot;");
}

/** @param {string} caption @param {string[]} columns */
function exampleTable(caption, columns) {
  return `<table>
    <caption>${escapeHtml(caption)}</caption>
    <thead><tr>${columns.map(column => `<th scope="col">${escapeHtml(column)}</th>`).join("")}</tr></thead>
    <tbody></tbody>
  </table>`;
}

/** @param {import("playwright-core").Browser} browser @param {string} directory @param {keyof typeof integrationExampleCopy} locale @param {keyof typeof screens} screen @param {string} [script] */
async function captureFixtureJourney(browser, directory, locale, screen, script) {
  const copy = integrationExampleCopy[locale];
  const { columns } = copy;
  const home = `${liveSiteOrigin}${locale === "da" ? "/da/" : "/"}`;
  const offer = `${home}integrations/`;
  const example = `${offer}example/`;
  const hasScript = script !== undefined;
  const html = new Map([
    [home, `<a href="${new URL(offer).pathname}">${locale === "da" ? "Integrationer" : "Integrations"}</a>`],
    [offer, `<section data-offer-price><dl><dt>Starting price</dt><dd>7.500 kr.</dd></dl></section><a href="${new URL(example).pathname}">${escapeHtml(copy.link)}</a>`],
    [example, `
      <h1>${escapeHtml(copy.title)}</h1>
      <p>${escapeHtml(copy.intro)}</p>
      <p>${escapeHtml(copy.note)}</p>
      <div data-integration-example="${escapeHtml(JSON.stringify(copy.script))}">
        <p data-example-fallback${hasScript ? "" : " hidden"}>${escapeHtml(copy.fallback)}</p>
        <div data-example-controls${hasScript ? " hidden" : ""}>
          <button type="button">${escapeHtml(copy.order)}</button>
          <button type="button">${escapeHtml(copy.orderSilent)}</button>
        </div>
        <p role="status"></p>
        ${exampleTable(copy.shop, [columns.order, columns.item, columns.state])}
        ${exampleTable(copy.accounts, [columns.order, columns.net, columns.vat])}
      </div>`],
  ]);
  const context = await browser.newContext({ viewport: screens[screen], serviceWorkers: "block" });
  /** @type {string[]} */
  const visited = [];
  /** @type {string[]} */
  const scriptRequests = [];
  try {
    await context.route("**/*", route => {
      const request = route.request();
      const url = request.url();
      if (request.method() !== "GET") return route.abort();
      if (hasScript && url === scriptUrl && request.resourceType() === "script") {
        scriptRequests.push(url);
        return route.fulfill({ contentType: "text/javascript", body: script });
      }
      const body = html.get(url);
      if (!request.isNavigationRequest() || !body) return route.abort();
      visited.push(url);
      const head = hasScript && url === example ? `<script src="${scriptUrl}" type="module"></script>` : "";
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html lang="${locale}">
        <head><meta charset="utf-8">${head}</head>
        <main>${body}</main><footer data-business-footer><span class="release-version">v4.5.6</span></footer></html>` });
    });
    return await captureIntegrationJourney(await context.newPage(), directory, locale, screen);
  } finally {
    await context.close();
    assert.deepEqual(visited, [home, offer, example]);
    assert.deepEqual(scriptRequests, hasScript ? [scriptUrl] : []);
  }
}

test("Chromium captures the localized offer and example at both buyer walkthrough widths", async t => {
  const directory = await mkdtemp(join(tmpdir(), "integration-journey-"));
  t.after(() => rm(directory, { recursive: true }));
  const browser = await launchBrowser();
  t.after(() => browser.close());
  const script = await readFile(new URL("../../src/components/business/integration-example.js", import.meta.url), "utf8");
  const captures = [];
  const expectedFiles = [];
  for (const locale of /** @type {const} */ (["en", "da"])) {
    for (const screen of /** @type {const} */ (["phone", "desktop"])) {
      captures.push(await captureFixtureJourney(browser, directory, locale, screen, script));
      expectedFiles.push(`integration-${locale}-${screen}-offer.png`, `integration-${locale}-${screen}-example.png`);
    }
  }
  checkIntegrationJourneys(captures);
  assert.deepEqual((await readdir(directory)).sort(), expectedFiles.sort());

  await t.test("visible inert controls fail the walkthrough", async t => {
    const directory = await mkdtemp(join(tmpdir(), "integration-inert-"));
    t.after(() => rm(directory, { recursive: true }));
    await assert.rejects(captureFixtureJourney(browser, directory, "en", "phone"), /en-phone completes the ordinary order/);
  });
});
