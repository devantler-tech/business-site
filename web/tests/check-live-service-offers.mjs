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

/** @param {import("playwright-core").Browser} browser @param {string} directory @param {typeof newLiveCaptureContext} createContext */
export async function captureServiceOffers(browser, directory, createContext = newLiveCaptureContext) {
  await mkdir(directory, { recursive: true });
  let liveVersion;
  for (const locale of /** @type {const} */ (["en", "da"])) {
    const homepage = `${liveSiteOrigin}${homes[locale]}`;
    for (const [screen, viewport] of Object.entries(screens)) {
      for (const [offer, { card, price }] of Object.entries(offers)) {
        const label = `${offer}-${locale}-${screen}`;
        const pathname = `${homes[locale]}${offer}/`;
        /** @type {string[]} */
        const failures = [];
        const context = await createContext(browser, { viewport, colorScheme: "light" }, [homepage, `${liveSiteOrigin}${pathname}`], failures);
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
          assert.equal(await page.evaluate(key => localStorage.getItem(key), consentStorageKey), null, `${label} keeps the visitor's choice unset`);
          checkResources();
          await page.screenshot({ path: join(directory, `service-offer-${label}.png`) });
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
    await captureServiceOffers(browser, directory);
  } finally {
    await browser.close();
  }
}
