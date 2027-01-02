import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdir, readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { extname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";
import { launchBrowser } from "../../scripts/browser.mjs";
import { statisticsReleased } from "../../scripts/visitor-privacy.mjs";
import { consentStorageKey, statisticsConsentCopy, statisticsRetentionMonths, trackerAttributes } from "../../src/components/business/visitor-statistics.ts";
import { workshopCase } from "../../src/components/business/workshop-case.ts";
import { checkMobilePricing, measureMobilePricing, mobilePricingViewport, scrollOneScreen } from "./mobile-pricing.mjs";
import { outputRoot } from "./site-output-fixture.mjs";

// The consent behaviour of a built statistics page, in a real browser. Every request to the
// statistics host is recorded and answered locally; nothing leaves this machine.
//
//   FEATURE_COMPANY_IDENTITY=true FEATURE_VISITOR_STATISTICS=true FEATURE_STATISTICS_QUESTION=true npm --prefix web run build
//   FEATURE_COMPANY_IDENTITY=true FEATURE_VISITOR_STATISTICS=true FEATURE_STATISTICS_QUESTION=true \
//     node web/tests/check-statistics-consent-browser.mjs
// Enable FEATURE_WEB_APP_OFFER_PAGE and FEATURE_WORKSHOP_CASE_STUDY in both commands to check the workshop demo.
// Set PLAYWRIGHT_CHROMIUM when Chromium is at a different path, or PLAYWRIGHT_MODULE for a custom Playwright installation.
// Set STATISTICS_CONSENT_SCREENSHOT_DIR to capture the four mobile pricing views.
assert.ok(statisticsReleased() && process.env.FEATURE_STATISTICS_QUESTION === "true", "run against a statistics build that asks: FEATURE_COMPANY_IDENTITY=true FEATURE_VISITOR_STATISTICS=true FEATURE_STATISTICS_QUESTION=true");

const root = fileURLToPath(outputRoot);
/** @type {Record<string, string>} */
const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png",
  ".webp": "image/webp", ".jpg": "image/jpeg", ".avif": "image/avif", ".woff2": "font/woff2", ".json": "application/json", ".xml": "application/xml" };
const server = createServer(async (request, response) => {
  const path = normalize(decodeURIComponent(new URL(request.url ?? "/", "http://localhost").pathname)).replace(/^\/+/, "");
  const file = root + (path === "" || path.endsWith("/") ? `${path}index.html` : path);
  try {
    const body = await readFile(file);
    response.writeHead(200, { "content-type": types[extname(file)] ?? "application/octet-stream" }).end(body);
  } catch { response.writeHead(404).end(); }
});
await new Promise(resolve => server.listen(0, "127.0.0.1", () => resolve(undefined)));
const address = server.address();
assert.ok(address && typeof address === "object");
const origin = `http://127.0.0.1:${address.port}`;
const statisticsHost = new URL(trackerAttributes.src).host;
const browser = process.env.PLAYWRIGHT_MODULE
  ? await createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE).chromium.launch({ executablePath: process.env.PLAYWRIGHT_CHROMIUM || undefined })
  : await launchBrowser();
const today = new Date().toISOString().slice(0, 10);

/** A fresh visitor whose statistics requests are recorded and answered with a stand-in tracker. */
async function visitor() {
  const context = await browser.newContext();
  /** @type {string[]} */
  const requests = [];
  await context.route("**/*", (/** @type {any} */ route) => {
    const url = new URL(route.request().url());
    if (url.origin === origin) return route.continue();
    if (url.host === statisticsHost) {
      requests.push(url.href);
      if (url.href !== trackerAttributes.src) return route.fulfill({ status: 204 });
      return route.fulfill({ contentType: "text/javascript", body: `
        window.statisticsRuns = (window.statisticsRuns ?? 0) + 1;
        const beforeSend = document.currentScript.dataset.beforeSend;
        window.statisticsCanSend = () => !beforeSend || Boolean(window[beforeSend]("event", {}));
      ` });
    }
    return route.abort();
  });
  const page = await context.newPage();
  /** @param {string} path */
  const open = async path => { await page.goto(origin + path); await page.waitForLoadState("networkidle"); };
  const runs = () => page.evaluate(() => /** @type {any} */ (window).statisticsRuns ?? 0);
  // An inserted script runs after it loads, so wait for the stand-in tracker to report.
  const started = () => page.waitForFunction(() => /** @type {any} */ (window).statisticsRuns === 1, null, { timeout: 5000 });
  const stored = () => page.evaluate((/** @type {string} */ key) => JSON.parse(localStorage.getItem(key) ?? "null"), consentStorageKey);
  const banner = page.locator('[data-statistics-consent="banner"]');
  /** Open the question from the footer link and choose the named button. @param {string} name */
  const answer = async name => {
    await page.locator("[data-statistics-settings]").click();
    await banner.getByRole("button", { name }).click();
  };
  /** Scroll one screen and let the page answer the scroll event. */
  const scrollDown = () => scrollOneScreen(page);
  return { context, page, requests, open, runs, started, stored, banner, answer, scrollDown };
}

async function checkMobilePriceVisibility() {
  const screenshotDirectory = process.env.STATISTICS_CONSENT_SCREENSHOT_DIR;
  if (screenshotDirectory) await mkdir(screenshotDirectory, { recursive: true });
  const views = [];

  for (const locale of ["en", "da"]) {
    for (const colorScheme of ["light", "dark"]) {
      const { context, page, requests, open, stored, banner } = await visitor();
      const label = `${locale}-${colorScheme}`;
      try {
        await page.setViewportSize(mobilePricingViewport);
        await page.emulateMedia({ colorScheme });
        await open(locale === "da" ? "/da/" : "/");
        const view = await measureMobilePricing(page, banner);
        const { screen, prompt, price } = view;
        console.log(`${label} ${JSON.stringify({ screen, prompt, price })}`);
        if (screenshotDirectory) await page.screenshot({ path: join(screenshotDirectory, `statistics-pricing-${label}.png`) });
        views.push({ label, colorScheme, view });
        assert.deepEqual(requests, [], `${label}: reading prices sends no statistics request`);
        assert.equal(await stored(), null, `${label}: nobody made a choice`);
      } finally {
        await context.close();
      }
    }
  }

  // Capture all four views before checking the geometry, so a baseline can be compared too.
  for (const { label, colorScheme, view } of views) checkMobilePricing(view, colorScheme, label);
}

/** @param {"en" | "da"} locale */
async function checkWorkshopDemo(locale) {
  const { context, page, open } = await visitor();
  const home = locale === "da" ? "/da/" : "/";
  const projects = `${home}projects/`;
  const fragment = "#workshop-demo";
  const demoUrl = origin + projects + fragment;
  const demo = page.locator(`details${fragment}`);
  const expanded = page.locator(`details${fragment}[open]`);
  const shortcut = page.locator(`a[href="${fragment}"]`);
  const copy = workshopCase[locale];

  try {
    await context.addInitScript(() => Object.defineProperty(navigator, "doNotTrack", { get: () => "1" }));
    await open(projects);
    assert.equal(await demo.getAttribute("open"), null, `${locale}: a plain Projects visit leaves the demo closed`);

    await shortcut.click();
    await page.waitForURL(demoUrl);
    await expanded.waitFor({ timeout: 5000 });
    await demo.locator("summary").press("Enter");
    assert.equal(await demo.getAttribute("open"), null, `${locale}: the native summary closes the demo`);
    assert.equal(page.url(), demoUrl, `${locale}: the fragment remains after closing the demo`);
    await shortcut.click();
    await expanded.waitFor({ timeout: 5000 });

    await open(`${home}web-apps/`);
    await page.locator(`.offer-hero a[href="${projects}${fragment}"]`).click();
    await page.waitForURL(demoUrl);
    await expanded.waitFor({ timeout: 5000 });

    await demo.getByRole("radio", { name: copy.attend, exact: true }).check();
    await demo.getByRole("checkbox", { name: copy.requestRoom, exact: true }).check();
    await demo.getByRole("button", { name: copy.save, exact: true }).click();
    assert.equal(await demo.getByRole("status").innerText(), copy.savedWithRoom, `${locale}: the demo saves the attendee's response`);
  } finally {
    await context.close();
  }
}

let checks = 0;
const check = async (/** @type {string} */ name, /** @type {() => Promise<void>} */ run) => { await run(); checks++; console.log(`PASS ${name}`); };

try {
  await check("no statistics script or request before a yes", async () => {
    const { context, requests, open, runs, page, banner, scrollDown } = await visitor();
    for (const path of ["/", "/about/", "/da/", "/da/projects/", "/privacy/"]) {
      await open(path);
      assert.deepEqual(requests, [], `${path}: no request to the statistics host`);
      assert.equal(await runs(), 0, `${path}: no tracker runs`);
      assert.equal(await page.locator(`script[src="${trackerAttributes.src}"]`).count(), 0, `${path}: no tracker element in the page`);
      assert.equal(await banner.isVisible(), false, `${path}: nothing covers the page on arrival`);
      await scrollDown();
      assert.equal(await banner.isVisible(), path !== "/privacy/", `${path}: asked one screen down; the privacy page asks in its own section`);
      assert.deepEqual(requests, [], `${path}: asking sends nothing`);
      assert.equal(await page.evaluate(() => document.activeElement === document.body), true, `${path}: the question does not take focus`);
    }
    assert.equal(await page.locator('[data-statistics-status="none"]').isVisible(), true, "the privacy settings show that nothing was answered");
    await context.close();
  });

  await check("mobile prices remain visible with the prompt open in both languages and themes", checkMobilePriceVisibility);

  if (process.env.FEATURE_WEB_APP_OFFER_PAGE === "true" && process.env.FEATURE_WORKSHOP_CASE_STUDY === "true") {
    for (const locale of /** @type {const} */ (["en", "da"])) {
      await check(`${locale}: workshop links open the demo and its attendee controls work`, () => checkWorkshopDemo(locale));
    }
  }

  await check("the banner is reachable by keyboard, with equal answers, and a yes loads the tracker", async () => {
    const { context, page, requests, open, started, stored, banner, scrollDown } = await visitor();
    await open("/");
    await scrollDown();
    await banner.getByRole("button", { name: statisticsConsentCopy.en.close }).click();
    assert.deepEqual(await stored(), { answer: "no", answeredOn: today }, "closing the first question counts as a no");
    await open("/");
    await scrollDown();
    assert.equal(await banner.isVisible(), false, "a closed question is not asked again");
    const settings = page.locator("[data-statistics-settings]");
    await settings.focus();
    await page.keyboard.press("Enter");
    assert.ok(await banner.isVisible());
    await page.keyboard.press("Escape");
    assert.equal(await banner.isVisible(), false, "Escape dismisses the question");
    assert.ok(await page.evaluate(() => document.activeElement?.hasAttribute("data-statistics-settings")));
    await settings.click();
    await banner.getByRole("button", { name: statisticsConsentCopy.en.close }).click();
    assert.equal(await banner.isVisible(), false, "Close dismisses without making a choice");
    assert.equal((await stored()).answer, "no", "the earlier answer stays");
    await page.keyboard.press("Enter");
    const yes = banner.locator('[data-statistics-choice="yes"]'), no = banner.locator('[data-statistics-choice="no"]');
    assert.deepEqual([await yes.innerText(), await no.innerText()], [statisticsConsentCopy.en.yes, statisticsConsentCopy.en.no]);
    /** @param {any} button A Playwright locator. */
    const look = button => button.evaluate((/** @type {HTMLElement} */ element) => {
      const style = getComputedStyle(element), box = element.getBoundingClientRect();
      return { font: style.font, color: style.color, background: style.backgroundColor, border: style.border, padding: style.padding, width: Math.round(box.width), height: Math.round(box.height) };
    });
    assert.deepEqual(await look(yes), await look(no), "Yes and No look the same");
    /** @type {(string | undefined)[]} */
    const order = [];
    for (let presses = 0; presses < 40 && !order.includes("no"); presses++) {
      await page.keyboard.press("Tab");
      order.push(await page.evaluate(() => /** @type {HTMLElement | null} */ (document.activeElement)?.dataset.statisticsChoice));
    }
    const at = order.indexOf("yes");
    assert.ok(at >= 0 && order[at + 1] === "no", "Tab reaches Yes and then No");
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Enter");
    await page.waitForLoadState("networkidle");
    await started();
    assert.deepEqual(requests, [trackerAttributes.src], "a yes requests the reviewed tracker once");
    assert.deepEqual(await stored(), { answer: "yes", answeredOn: today }, "only the answer and its day are stored");
    assert.equal(await banner.isVisible(), false, "the question closes");
    await open("/about/");
    await started();
    assert.equal(requests.length, 2, "the next page counts without asking");
    assert.equal(await banner.isVisible(), false);
    await context.close();
  });

  await check("a no loads nothing, on this page or the next", async () => {
    const { context, page, requests, open, runs, stored, banner, answer } = await visitor();
    await open("/da/");
    await answer(statisticsConsentCopy.da.no);
    await page.waitForLoadState("networkidle");
    assert.deepEqual(await stored(), { answer: "no", answeredOn: today });
    assert.equal(await banner.isVisible(), false);
    for (const path of ["/da/", "/da/about/", "/"]) {
      await open(path);
      assert.equal(await banner.isVisible(), false, `${path}: a no is not asked again`);
    }
    assert.deepEqual(requests, []);
    assert.equal(await runs(), 0);
    await context.close();
  });

  await check("withdrawing from the footer link stops the tracker at once", async () => {
    const { context, page, requests, open, runs, started, stored, banner, answer } = await visitor();
    await open("/");
    await answer(statisticsConsentCopy.en.yes);
    await open("/about/");
    await started();
    const before = requests.length;
    await page.locator("[data-statistics-settings]").click();
    assert.ok(await banner.isVisible(), "the footer link reopens the question");
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("data-statistics-consent")), "banner", "focus moves to the question");
    await Promise.all([page.waitForEvent("load"), banner.getByRole("button", { name: statisticsConsentCopy.en.no }).click()]);
    await page.waitForLoadState("networkidle");
    assert.equal(requests.length, before, "no statistics request after withdrawing");
    assert.equal(await runs(), 0, "the reloaded page runs no tracker");
    assert.equal((await stored()).answer, "no");
    await context.close();
  });

  await check("withdrawing on the privacy page stops the tracker at once", async () => {
    const { context, page, requests, open, runs, started, stored, answer } = await visitor();
    await open("/");
    await answer(statisticsConsentCopy.en.yes);
    await open("/privacy/#statistics");
    await started();
    const settings = page.locator('[data-statistics-consent="settings"]');
    assert.ok(await settings.locator('[data-statistics-status="yes"]').isVisible(), "the privacy page shows the current answer");
    const before = requests.length;
    await Promise.all([page.waitForEvent("load"), settings.getByRole("button", { name: statisticsConsentCopy.en.no }).click()]);
    await page.waitForLoadState("networkidle");
    assert.equal(requests.length, before);
    assert.equal(await runs(), 0);
    assert.equal((await stored()).answer, "no");
    assert.ok(await settings.locator('[data-statistics-status="no"]').isVisible());
    await context.close();
  });

  await check("Do Not Track keeps the tracker unloaded after a yes", async () => {
    const { context, page, requests, open, answer } = await visitor();
    await context.addInitScript(() => Object.defineProperty(navigator, "doNotTrack", { get: () => "1" }));
    await open("/");
    await answer(statisticsConsentCopy.en.yes);
    await open("/privacy/#statistics");
    assert.deepEqual(requests, [], "the browser never contacted the statistics host");
    assert.ok(await page.locator('[data-statistics-status="dnt"]').isVisible());
    await context.close();
  });

  await check("read-only storage cannot restore an earlier yes after withdrawal", async () => {
    const { context, page, requests, open, started, stored, banner, answer } = await visitor();
    await context.addInitScript((/** @type {string} */ key) => {
      const restriction = "fixture-reject-consent-writes";
      const set = Storage.prototype.setItem, remove = Storage.prototype.removeItem;
      Storage.prototype.setItem = function (name, value) {
        if (this === localStorage && name === key && sessionStorage.getItem(restriction)) throw new Error("Write refused");
        set.call(this, name, value);
      };
      Storage.prototype.removeItem = function (name) {
        if (this === localStorage && name === key && sessionStorage.getItem(restriction)) throw new Error("Removal refused");
        remove.call(this, name);
      };
    }, consentStorageKey);
    await open("/da/");
    await answer(statisticsConsentCopy.da.yes);
    await started();
    await page.evaluate(() => sessionStorage.setItem("fixture-reject-consent-writes", "yes"));
    await answer(statisticsConsentCopy.da.no);
    assert.equal(await page.evaluate(() => /** @type {any} */ (window).statisticsCanSend()), false, "the running tracker is stopped immediately");
    assert.equal((await stored()).answer, "yes", "the fixture still has the old opt-in");

    await open("/da/about/");
    assert.equal(requests.length, 1, "the tracker was never loaded again");
    assert.equal(await banner.isVisible(), false, "the page does not prompt again");
    await page.evaluate(() => sessionStorage.removeItem("fixture-reject-consent-writes"));
    await open("/da/");
    assert.equal(requests.length, 1, "restoring browser storage does not restart the tracker");
    assert.equal((await stored()).answer, "no");
    await context.close();
  });

  await check(`an answer older than ${statisticsRetentionMonths} months starts no tracker and is asked for again`, async () => {
    const { context, page, requests, open, runs, banner, scrollDown } = await visitor();
    await open("/");
    const old = new Date();
    old.setUTCMonth(old.getUTCMonth() - statisticsRetentionMonths);
    await page.evaluate((/** @type {[string, string]} */ [key, answeredOn]) => localStorage.setItem(key, JSON.stringify({ answer: "yes", answeredOn })), [consentStorageKey, old.toISOString().slice(0, 10)]);
    await open("/");
    assert.deepEqual(requests, []);
    assert.equal(await runs(), 0);
    await scrollDown();
    assert.equal(await banner.isVisible(), true);
    await context.close();
  });
} finally {
  await browser.close();
  server.close();
}
console.log(`Statistics consent in a browser: ${checks} checks passed`);
