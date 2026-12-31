import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { consentStorageKey } from "../../src/components/business/visitor-statistics.ts";
import { checkMobilePricing, measureMobilePricing, mobilePricingViewport } from "./mobile-pricing.mjs";

const origin = "https://devantler.tech";
const homepages = { en: `${origin}/`, da: `${origin}/da/` };

/** @param {import("playwright-core").Route} route @param {string} homepage @param {string[]} failures */
export async function handleLivePricingRequest(route, homepage, failures) {
  const request = route.request();
  const url = new URL(request.url());
  const asset = url.pathname.startsWith("/_app/immutable/") || url.pathname.startsWith("/_astro/") || url.pathname === "/favicon.png";
  const allowed = request.isNavigationRequest() ? url.href === homepage : asset;
  if (url.origin !== origin || url.username || url.password || !["GET", "HEAD"].includes(request.method()) || !allowed) return route.abort();

  let response;
  try {
    // Playwright routing sees only the first URL in a redirect chain. Fetch just that URL.
    response = await route.fetch({ maxRedirects: 0, timeout: 15000 });
  } catch {
    failures.push(`${url.pathname} could not be fetched`);
    return route.abort();
  }
  const status = response.status();
  if (!response.ok()) failures.push(`${url.pathname} returned HTTP ${status}`);
  if (status >= 300 && status < 400) return route.abort();
  return route.fulfill({ response });
}

/** @typedef {{label: string, colorScheme: string, version: string, view: Awaited<ReturnType<typeof measureMobilePricing>>}} PricingCapture */

/** @param {PricingCapture[]} captures */
export function checkLivePricingResults(captures) {
  assert.deepEqual(captures.map(({ label }) => label).sort(), ["da-dark", "da-light", "en-dark", "en-light"]);
  const [{ version: liveVersion }] = captures;
  for (const { label, colorScheme, version, view } of captures) {
    assert.match(version, /^v(?:0|[1-9]\d{0,14})(?:\.(?:0|[1-9]\d{0,14})){2}$/, `${label} reports a stable runtime version in the footer`);
    assert.equal(version, liveVersion, `${label} serves the same live version as the other views`);
    checkMobilePricing(view, colorScheme, label);
  }
}

/** @param {string} directory */
async function captureLivePricing(directory) {
  await mkdir(directory, { recursive: true });
  const { launchBrowser } = await import("../../scripts/browser.mjs");
  // Chromium keeps its loopback-only DNS rules. Playwright's API client fetches the allowed requests.
  const browser = await launchBrowser();
  /** @type {PricingCapture[]} */
  const captures = [];
  try {
    for (const [locale, homepage] of Object.entries(homepages)) {
      for (const colorScheme of /** @type {const} */ (["light", "dark"])) {
        const label = `${locale}-${colorScheme}`;
        const context = await browser.newContext({ viewport: mobilePricingViewport, colorScheme, serviceWorkers: "block" });
        try {
          context.setDefaultTimeout(10000);
          /** @type {string[]} */
          const failures = [];
          await context.route("**/*", route => handleLivePricingRequest(route, homepage, failures));
          await context.routeWebSocket("**/*", socket => socket.close());
          const page = await context.newPage();
          const response = await page.goto(homepage);
          assert.ok(response?.ok(), `${label} homepage returned HTTP ${response?.status() ?? "unknown"}`);
          assert.equal(page.url(), homepage);
          assert.equal(await page.locator("html").getAttribute("lang"), locale);
          const banner = page.locator('[data-statistics-consent="banner"]');
          const view = await measureMobilePricing(page, banner);
          const version = (await page.locator("footer[data-business-footer] .release-version").innerText()).trim();
          await page.screenshot({ path: join(directory, `statistics-pricing-${label}.png`) });
          const { screen, prompt, price } = view;
          console.log(`${label} ${JSON.stringify({ version, screen, prompt, price })}`);
          assert.deepEqual(failures, [], `${label} loaded its public resources successfully`);
          assert.equal(await page.evaluate(key => localStorage.getItem(key), consentStorageKey), null, `${label} keeps the visitor's choice unset`);
          captures.push({ label, colorScheme, version, view });
        } finally {
          await context.close();
        }
      }
    }
  } finally {
    await browser.close();
  }
  checkLivePricingResults(captures);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  assert.ok(process.argv.length === 3 && process.argv[2], "Supply the directory for the four pricing screenshots");
  await captureLivePricing(process.argv[2]);
}
