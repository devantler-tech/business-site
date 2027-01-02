import assert from "node:assert/strict";
import test from "node:test";
import { checkLivePricingResults, handleLivePricingRequest } from "../web/tests/check-live-mobile-pricing.mjs";
import { handleLiveCaptureRequest, liveSiteOrigin } from "../web/tests/live-public-capture.mjs";

function pricingCaptures() {
  return ["en", "da"].flatMap(locale => ["light", "dark"].map(colorScheme => ({
    label: `${locale}-${colorScheme}`,
    colorScheme,
    version: "v4.5.6",
    view: {
      screen: { width: 390, height: 844, theme: colorScheme },
      prompt: { x: 0, y: 644, width: 390, height: 200 },
      price: { x: 24, y: 570, width: 342, height: 65 },
      close: { x: 322, y: 654, width: 44, height: 44 },
      yes: { x: 24, y: 780, width: 166, height: 48 },
      no: { x: 200, y: 780, width: 166, height: 48 },
      fits: true,
    },
  })));
}

test("the live result needs four matching versioned views with a readable first price", () => {
  checkLivePricingResults(pricingCaptures());
  assert.throws(() => checkLivePricingResults(pricingCaptures().slice(1)), /en-light/);
  for (const [version, message] of [["", /stable runtime version/], ["v4.5.7", /same live version/]]) {
    const captures = pricingCaptures();
    captures[3].version = version;
    assert.throws(() => checkLivePricingResults(captures), message);
  }
  for (const element of ["prompt", "price"]) {
    const captures = pricingCaptures();
    captures[0].view[element] = null;
    assert.throws(() => checkLivePricingResults(captures), /visible price and consent controls/);
  }
  const obscured = pricingCaptures();
  Object.assign(obscured[3].view.prompt, { y: 620, height: 224 });
  assert.throws(() => checkLivePricingResults(obscured), /da-dark keeps the website price clear of the prompt/);
});

const homepage = "https://devantler.tech/da/";
async function routeRequest({ url = homepage, method = "GET", navigation = true, status = 200, fetchError = false } = {}, pages) {
  const calls = [];
  const failures = [];
  const response = { status: () => status, ok: () => status >= 200 && status < 300 };
  const route = {
    request: () => ({ url: () => url, method: () => method, isNavigationRequest: () => navigation }),
    fetch: async options => {
      assert.deepEqual(options, { maxRedirects: 0, timeout: 15000 });
      calls.push("fetch");
      if (fetchError) throw new Error("fixture fetch failed");
      return response;
    },
    fulfill: async options => { assert.equal(options.response, response); calls.push("fulfill"); },
    abort: async () => { calls.push("abort"); },
  };
  if (pages === undefined) await handleLivePricingRequest(route, homepage, failures);
  else await handleLiveCaptureRequest(route, pages, failures);
  return { calls, failures };
}

test("live routing only fetches the fixed homepage and public assets with read-only methods", async () => {
  assert.deepEqual(await routeRequest(), { calls: ["fetch", "fulfill"], failures: [] });
  assert.deepEqual(await routeRequest({ url: "https://devantler.tech/_app/immutable/theme.js", method: "HEAD", navigation: false }),
    { calls: ["fetch", "fulfill"], failures: [] });
  for (const input of [
    { url: "https://example.invalid/da/" },
    { url: "https://example.invalid/_app/immutable/theme.js", navigation: false },
    { url: "https://name:password@devantler.tech/_app/immutable/theme.js", navigation: false },
    { url: "https://devantler.tech/portal/", navigation: false },
    { url: "https://devantler.tech/" },
    { method: "POST" },
  ]) assert.deepEqual(await routeRequest(input), { calls: ["abort"], failures: [] }, JSON.stringify(input));
});

test("live routing refuses redirects and reports unsuccessful responses", async () => {
  assert.deepEqual(await routeRequest({ status: 302 }), { calls: ["fetch", "abort"], failures: ["/da/ returned HTTP 302"] });
  assert.deepEqual(await routeRequest({ status: 404 }), { calls: ["fetch", "fulfill"], failures: ["/da/ returned HTTP 404"] });
  assert.deepEqual(await routeRequest({ fetchError: true }), { calls: ["fetch", "abort"], failures: ["/da/ could not be fetched"] });
});

test("shared live routing allows only the exact supplied navigation URLs and public assets", async () => {
  const pages = ["/da/", "/da/integrations/", "/da/integrations/example/"].map(path => `${liveSiteOrigin}${path}`);
  const offer = pages[1];
  const example = pages[2];
  const allowed = { calls: ["fetch", "fulfill"], failures: [] };
  const denied = { calls: ["abort"], failures: [] };
  assert.equal(liveSiteOrigin, "https://devantler.tech");
  for (const url of pages) assert.deepEqual(await routeRequest({ url }, pages), allowed, url);
  for (const path of ["/_app/immutable/theme.js", "/_astro/font.woff2", "/favicon.png"])
    assert.deepEqual(await routeRequest({ url: `${liveSiteOrigin}${path}`, navigation: false, method: "HEAD" }, pages), allowed, path);
  for (const input of [
    { url: `${liveSiteOrigin}/integrations/` },
    { url: offer.slice(0, -1) },
    { url: `${example}other/` },
    { url: `${example}?preview=1` },
    { url: `${example}#worked-example` },
    { url: example, navigation: false },
    { url: `${offer}__data.json`, navigation: false },
    { url: `${liveSiteOrigin}/favicon.png` },
    { url: offer, method: "POST" },
    { url: `${liveSiteOrigin}/_app/immutable/theme.js`, navigation: false, method: "DELETE" },
    { url: "https://example.invalid/_astro/font.woff2", navigation: false },
  ]) assert.deepEqual(await routeRequest(input, pages), denied, JSON.stringify(input));

  const external = "https://example.invalid/da/integrations/";
  assert.deepEqual(await routeRequest({ url: external }, [...pages, external]), denied);
  assert.deepEqual(await routeRequest({ url: example, status: 307 }, pages),
    { calls: ["fetch", "abort"], failures: ["/da/integrations/example/ returned HTTP 307"] });
});
