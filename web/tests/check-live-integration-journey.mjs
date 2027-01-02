import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { integrationExampleCopy } from "../../src/components/business/integration-example-copy.ts";
import { consentStorageKey } from "../../src/components/business/visitor-statistics.ts";
import { checkLiveCaptureView, liveCaptureDirectory, liveReleaseVersion, liveSiteOrigin, newLiveCaptureContext, openLinkedLiveCapturePage, openLiveCapturePage } from "./live-public-capture.mjs";
import { mobilePricingViewport } from "./mobile-pricing.mjs";

const journeys = {
  en: { home: "/", offer: "/integrations/", example: "/integrations/example/" },
  da: { home: "/da/", offer: "/da/integrations/", example: "/da/integrations/example/" },
};
const journeyScreens = { phone: mobilePricingViewport, desktop: { width: 1440, height: 900 } };

/** @typedef {{label: string, versions: string[], price: string, example: string}} JourneyCapture */

/** @param {JourneyCapture[]} captures */
export function checkIntegrationJourneys(captures) {
  const expected = Object.keys(journeys).flatMap(locale => Object.keys(journeyScreens).map(screen => `${locale}-${screen}`));
  assert.deepEqual(captures.map(({ label }) => label).sort(), expected.sort());
  const [{ versions: [liveVersion] }] = captures;
  assert.match(liveVersion, liveReleaseVersion, "the journey reports a published version");
  for (const { label, versions, price, example } of captures) {
    assert.deepEqual(versions, [liveVersion, liveVersion, liveVersion], `${label} serves one version throughout`);
    assert.match(price, /\p{Decimal_Number}/u, `${label} shows a starting price`);
    assert.ok(example.trim(), `${label} shows the worked example`);
  }
}

/** @param {import("playwright-core").Page} page @param {string} pathname @param {string} locale */
export async function followIntegrationLink(page, pathname, locale) {
  const link = page.locator(`main a[href="${pathname}"]`).first();
  await link.waitFor({ state: "visible" });
  return openLinkedLiveCapturePage(page, link, pathname, locale);
}

/** @param {import("playwright-core").Page} page @param {import("playwright-core").Locator} target @param {string} directory @param {string} label @param {string} stage */
async function saveView(page, target, directory, label, stage) {
  await checkLiveCaptureView(page, target, `${label} ${stage}`);
  await page.screenshot({ path: join(directory, `integration-${label}-${stage}.png`) });
}

/** @param {import("playwright-core").Locator} example @param {keyof typeof journeys} locale @param {string} label */
async function exerciseOrders(example, locale, label) {
  const copy = integrationExampleCopy[locale];
  const shop = example.getByRole("table", { name: copy.shop, exact: true });
  const invoices = example.getByRole("table", { name: copy.accounts, exact: true }).getByRole("rowheader");
  const orders = shop.locator("tbody tr");
  assert.equal(await orders.count(), 0, `${label} starts without orders`);
  assert.equal(await invoices.count(), 0, `${label} starts without invoices`);

  await example.getByRole("button", { name: copy.order, exact: true }).press("Enter");
  const ordinary = orders.first();
  await ordinary.getByText(copy.script.steps.done, { exact: true }).waitFor({ timeout: 5000 }).catch(error => {
    throw new Error(`${label} completes the ordinary order`, { cause: error });
  });
  const first = await ordinary.getByRole("rowheader").innerText();
  assert.deepEqual(await invoices.allTextContents(), [first], `${label} books the ordinary order once`);

  await example.getByRole("button", { name: copy.orderSilent, exact: true }).press("Enter");
  const retry = orders.nth(1);
  await retry.getByText(copy.script.steps.waiting, { exact: true }).waitFor({ timeout: 5000 });
  assert.deepEqual(await invoices.allTextContents(), [first], `${label} waits before issuing the second invoice`);
  await retry.getByText(copy.script.again.done, { exact: true }).waitFor({ timeout: 5000 });
  const second = await retry.getByRole("rowheader").innerText();
  assert.notEqual(second, first, `${label} creates a different order for the retry example`);
  assert.deepEqual(await invoices.allTextContents(), [first, second], `${label} books each order once`);
}

/** @param {import("playwright-core").Page} page @param {string} directory @param {keyof typeof journeys} locale @param {string} screen */
export async function captureIntegrationJourney(page, directory, locale, screen) {
  const label = `${locale}-${screen}`;
  const journey = journeys[locale];
  const homeVersion = await openLiveCapturePage(page, `${liveSiteOrigin}${journey.home}`, locale);
  const offerVersion = await followIntegrationLink(page, journey.offer, locale);
  const startingPrice = page.locator("main [data-offer-price] dl");
  await startingPrice.waitFor({ state: "visible" });
  const price = (await startingPrice.innerText()).trim();
  await saveView(page, startingPrice, directory, label, "offer");
  const exampleVersion = await followIntegrationLink(page, journey.example, locale);
  const demo = page.locator("main [data-integration-example]");
  const controls = demo.locator("[data-example-controls]");
  await controls.waitFor({ state: "visible" });
  const example = (await page.locator("main h1").innerText()).trim();
  await saveView(page, controls, directory, label, "example");
  await exerciseOrders(demo, locale, label);
  assert.equal(await page.evaluate(key => localStorage.getItem(key), consentStorageKey), null, `${label} keeps the visitor's choice unset`);
  console.log(`${label} ${offerVersion} ${journey.offer} ${journey.example} ${JSON.stringify(page.viewportSize())}`);
  return { label, versions: [homeVersion, offerVersion, exampleVersion], price, example };
}

/** @param {string} directory */
async function captureIntegrationJourneys(directory) {
  await mkdir(directory, { recursive: true });
  const { launchBrowser } = await import("../../scripts/browser.mjs");
  const browser = await launchBrowser();
  /** @type {JourneyCapture[]} */
  const captures = [];
  try {
    for (const locale of /** @type {const} */ (["en", "da"])) {
      const journey = journeys[locale];
      const pages = Object.values(journey).map(pathname => `${liveSiteOrigin}${pathname}`);
      for (const [screen, viewport] of Object.entries(journeyScreens)) {
        const label = `${locale}-${screen}`;
        /** @type {string[]} */
        const failures = [];
        const context = await newLiveCaptureContext(browser, { viewport, colorScheme: "light" }, pages, failures);
        try {
          const page = await context.newPage();
          captures.push(await captureIntegrationJourney(page, directory, locale, screen));
          assert.deepEqual(failures, [], `${label} loaded its public resources successfully`);
        } finally {
          await context.close();
        }
      }
    }
  } finally {
    await browser.close();
  }
  checkIntegrationJourneys(captures);
}

const directory = liveCaptureDirectory(import.meta.url, "Supply the directory for the integration screenshots");
if (directory) await captureIntegrationJourneys(directory);
