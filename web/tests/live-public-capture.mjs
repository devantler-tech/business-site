export const liveSiteOrigin = "https://devantler.tech";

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
