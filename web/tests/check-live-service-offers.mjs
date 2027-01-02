import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import company from "../../src/data/company.json" with { type: "json" };
import { consentStorageKey } from "../../src/components/business/visitor-statistics.ts";
import { checkLiveCaptureView, liveCaptureDirectory, liveReleaseVersion, liveSiteOrigin, newLiveCaptureContext, openLinkedLiveCapturePage, openLiveCapturePage } from "./live-public-capture.mjs";
import { mobilePricingViewport } from "./mobile-pricing.mjs";

const homes = { en: "/", da: "/da/" };
const screens = { phone: mobilePricingViewport, desktop: { width: 1440, height: 900 } };
const offers = {
  websites: { card: "website", price: "[data-website-price]" },
  "web-apps": { card: "app", price: "[data-offer-price]" },
};
const prices = {
  en: /^DKK\s+[1-9]\d{0,2}(?:,\d{3})*$/,
  da: /^[1-9]\d{0,2}(?:\.\d{3})*\s+kr\.$/,
};
const workshopFragment = "#workshop-demo";

/** @param {import("playwright-core").Page} page @param {string} projects @param {string} locale @param {(version: string) => void} checkVersion */
async function checkWorkshopDemo(page, projects, locale, checkVersion) {
  const destination = projects + workshopFragment;
  const link = page.locator(`main .offer-hero a[href="${destination}"]`);
  await link.click({ trial: true });
  checkVersion(await openLinkedLiveCapturePage(page, link, destination, locale));

  const demo = page.locator(`main details${workshopFragment}`);
  const expanded = page.locator(`main details${workshopFragment}[open]`);
  await expanded.waitFor({ state: "visible", timeout: 5000 });
  await demo.locator("summary").press("Enter");
  assert.equal(await demo.getAttribute("open"), null, `${locale} closes the workshop demo`);
  assert.equal(page.url(), liveSiteOrigin + destination, `${locale} keeps the workshop fragment after closing`);
  await page.locator(`main a[href="${workshopFragment}"]`).click();
  await expanded.waitFor({ state: "visible", timeout: 5000 }).catch(error => {
    throw new Error(`${locale} reopens the workshop demo from the same fragment`, { cause: error });
  });
}

/**
 * @param {import("playwright-core").Browser} browser
 * @param {string} directory
 * @param {typeof newLiveCaptureContext} createContext
 * @param {string} [expectedVersion]
 */
export async function captureServiceOffers(browser, directory, createContext = newLiveCaptureContext, expectedVersion) {
  if (expectedVersion !== undefined) assert.match(expectedVersion, liveReleaseVersion, "Supply the expected published version");
  await mkdir(directory, { recursive: true });
  let liveVersion = expectedVersion;
  for (const locale of /** @type {const} */ (["en", "da"])) {
    const homepage = `${liveSiteOrigin}${homes[locale]}`;
    const projects = `${homes[locale]}projects/`;
    for (const [screen, viewport] of Object.entries(screens)) {
      for (const [offer, { card, price }] of Object.entries(offers)) {
        const label = `${offer}-${locale}-${screen}`;
        const pathname = `${homes[locale]}${offer}/`;
        const pages = [homepage, liveSiteOrigin + pathname];
        if (offer === "web-apps") pages.push(liveSiteOrigin + projects);
        /** @type {string[]} */
        const failures = [];
        const context = await createContext(browser, { viewport, colorScheme: "light" }, pages, failures);
        try {
          const page = await context.newPage();
          const checkResources = () => assert.deepEqual(failures, [], `${label} loaded its public resources successfully`);
          /** @param {string} version */
          const checkVersion = version => {
            checkResources();
            assert.match(version, liveReleaseVersion, `${label} reports a published version`);
            liveVersion ??= version;
            assert.equal(version, liveVersion, `${label} serves the same live version throughout`);
          };
          checkVersion(await openLiveCapturePage(page, homepage, locale));
          const link = page.locator(`main [data-offer="${card}"] a[href="${pathname}"]`).and(page.getByRole("link", { name: /\S/ }));
          // A trial checks whether the visitor can use the link without activating it.
          await link.click({ trial: true });
          checkResources();
          checkVersion(await openLinkedLiveCapturePage(page, link, pathname, locale));

          const contact = page.locator("main .offer-hero a.inquiry").and(page.getByRole("link", { name: /\S/ }));
          await contact.click({ trial: true });
          const href = await contact.getAttribute("href");
          const enquiry = new URL(href ?? "", page.url());
          assert.ok(enquiry.protocol === "mailto:" && enquiry.pathname === company.email && enquiry.searchParams.get("subject")?.trim(),
            `${label} has an email contact action for the company`);

          const startingPrice = page.locator(`main ${price} dl > div:first-child > dd:first-of-type`);
          await startingPrice.waitFor({ state: "visible" });
          assert.match((await startingPrice.innerText()).trim(), prices[locale], `${label} shows a starting price`);
          await checkLiveCaptureView(page, startingPrice, `${label} starting price`);
          const checkConsent = async () => assert.equal(
            await page.evaluate(key => localStorage.getItem(key), consentStorageKey), null, `${label} keeps the visitor's choice unset`);
          await checkConsent();
          checkResources();
          await page.screenshot({ path: join(directory, `service-offer-${label}.png`) });
          if (offer === "web-apps") {
            await checkWorkshopDemo(page, projects, locale, checkVersion);
            await checkConsent();
          }
          checkResources();
          console.log(`${label} ${liveVersion} ${pathname} ${JSON.stringify(viewport)}`);
        } finally {
          await context.close();
        }
      }
    }
  }
}

const directory = liveCaptureDirectory(import.meta.url, "Supply the directory for the eight service offer screenshots");
if (directory) {
  const { launchBrowser } = await import("../../scripts/browser.mjs");
  const browser = await launchBrowser();
  try {
    await captureServiceOffers(browser, directory, newLiveCaptureContext, process.env.EXPECTED_WEBSITE_VERSION || undefined);
  } finally {
    await browser.close();
  }
}
