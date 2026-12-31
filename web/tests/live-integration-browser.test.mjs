import assert from "node:assert/strict";
import { mkdtemp, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { launchBrowser } from "../../scripts/browser.mjs";
import { captureIntegrationJourney, checkIntegrationJourneys } from "./check-live-integration-journey.mjs";
import { liveSiteOrigin } from "./live-public-capture.mjs";

test("Chromium captures the localized offer and example at both buyer walkthrough widths", async t => {
  const directory = await mkdtemp(join(tmpdir(), "integration-journey-"));
  t.after(() => rm(directory, { recursive: true }));
  const browser = await launchBrowser();
  t.after(() => browser.close());
  const captures = [];
  const expectedFiles = [];
  const screens = { phone: { width: 390, height: 844 }, desktop: { width: 1440, height: 900 } };
  for (const locale of /** @type {const} */ (["en", "da"])) {
    const prefix = locale === "da" ? "/da" : "";
    const offer = `${prefix}/integrations/`;
    const example = `${offer}example/`;
    const html = new Map([
      [`${prefix}/`, `<a href="${offer}">Integrations</a>`],
      [offer, `<section data-offer-price><dl><dt>Starting price</dt><dd>7.500 kr.</dd></dl></section><a href="${example}">Example</a>`],
      [example, '<h1>An example integration</h1><div data-integration-example><div data-example-controls>Example controls</div></div>'],
    ]);
    for (const [screen, viewport] of Object.entries(screens)) {
      const context = await browser.newContext({ viewport });
      try {
        /** @type {string[]} */
        const visited = [];
        await context.route("**/*", route => {
          const request = route.request();
          const url = new URL(request.url());
          const body = html.get(url.pathname);
          if (url.origin !== liveSiteOrigin || request.method() !== "GET" || !request.isNavigationRequest() || !body) return route.abort();
          visited.push(url.pathname);
          return route.fulfill({ contentType: "text/html", body: `<!doctype html><html lang="${locale}"><main>${body}</main><footer data-business-footer><span class="release-version">v4.5.6</span></footer></html>` });
        });
        captures.push(await captureIntegrationJourney(await context.newPage(), directory, locale, screen));
        assert.deepEqual(visited, [`${prefix}/`, offer, example]);
        expectedFiles.push(`integration-${locale}-${screen}-offer.png`, `integration-${locale}-${screen}-example.png`);
      } finally {
        await context.close();
      }
    }
  }
  checkIntegrationJourneys(captures);
  assert.deepEqual((await readdir(directory)).sort(), expectedFiles.sort());
});
