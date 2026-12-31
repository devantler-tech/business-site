import assert from "node:assert/strict";
import { pathToFileURL } from "node:url";

export const liveSiteOrigin = "https://devantler.tech";
export const liveReleaseVersion = /^v(?:0|[1-9]\d{0,14})(?:\.(?:0|[1-9]\d{0,14})){2}$/;

/** @param {string} moduleUrl @param {string} message */
export function liveCaptureDirectory(moduleUrl, message) {
  const [, script, directory] = process.argv;
  if (!script || moduleUrl !== pathToFileURL(script).href) return;
  assert.ok(process.argv.length === 3 && directory, message);
  return directory;
}

/** @param {import("playwright-core").Page} page @param {string} url @param {string} locale */
export async function openLiveCapturePage(page, url, locale) {
  const response = await page.goto(url);
  assert.ok(response?.ok(), `${url} returned HTTP ${response?.status() ?? "unknown"}`);
  assert.equal(page.url(), url);
  assert.equal(await page.locator("html").getAttribute("lang"), locale);
  return (await page.locator("footer[data-business-footer] .release-version").innerText()).trim();
}

/** @param {import("playwright-core").Page} page @param {import("playwright-core").Locator} link @param {string} pathname @param {string} locale */
export async function openLinkedLiveCapturePage(page, link, pathname, locale) {
  const href = await link.getAttribute("href");
  assert.ok(href, `${pathname} has a destination`);
  const url = new URL(href, page.url());
  assert.equal(url.href, `${liveSiteOrigin}${pathname}`);
  // Use document navigation so only the exact public route needs to be fetched.
  return openLiveCapturePage(page, url.href, locale);
}

/** @param {import("playwright-core").Page} page @param {import("playwright-core").Locator} target @param {string} label */
export async function checkLiveCaptureView(page, target, label) {
  await target.evaluate(element => element.scrollIntoView({ block: "center", behavior: "instant" }));
  const box = await target.boundingBox();
  const viewport = page.viewportSize();
  assert.ok(box && viewport && box.x >= 0 && box.y >= 0 && box.x + box.width <= viewport.width && box.y + box.height <= viewport.height,
    `${label} fits in the screenshot`);
  const banner = page.locator('[data-statistics-consent="banner"]');
  if (await banner.isVisible()) {
    const prompt = await banner.boundingBox();
    const overlaps = prompt && box.x < prompt.x + prompt.width && box.x + box.width > prompt.x &&
      box.y < prompt.y + prompt.height && box.y + box.height > prompt.y;
    assert.ok(!overlaps, `${label} stays clear of the statistics prompt`);
  }
}

/** @param {import("playwright-core").Browser} browser @param {import("playwright-core").BrowserContextOptions} options @param {readonly string[]} pages @param {string[]} failures */
export async function newLiveCaptureContext(browser, options, pages, failures) {
  const context = await browser.newContext({ ...options, serviceWorkers: "block" });
  try {
    context.setDefaultTimeout(10000);
    await context.route("**/*", route => handleLiveCaptureRequest(route, pages, failures));
    await context.routeWebSocket("**/*", socket => socket.close());
    return context;
  } catch (error) {
    await context.close();
    throw error;
  }
}

/** @param {import("playwright-core").Route} route @param {readonly string[]} pages @param {string[]} failures */
export async function handleLiveCaptureRequest(route, pages, failures) {
  const request = route.request();
  const requestUrl = request.url();
  const url = new URL(requestUrl);
  const asset = url.pathname.startsWith("/_app/immutable/") || url.pathname.startsWith("/_astro/") || url.pathname === "/favicon.png";
  const allowed = request.isNavigationRequest() ? pages.some(page => page === requestUrl) : asset;
  if (url.origin !== liveSiteOrigin || url.username || url.password || !["GET", "HEAD"].includes(request.method()) || !allowed) return route.abort();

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
