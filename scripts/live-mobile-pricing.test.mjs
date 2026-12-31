import assert from "node:assert/strict";
import test from "node:test";
import { checkLivePricingResults, handleLivePricingRequest } from "../web/tests/check-live-mobile-pricing.mjs";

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
async function routeRequest({ url = homepage, method = "GET", navigation = true, status = 200 } = {}) {
  const calls = [];
  const failures = [];
  const response = { status: () => status, ok: () => status >= 200 && status < 300 };
  const route = {
    request: () => ({ url: () => url, method: () => method, isNavigationRequest: () => navigation }),
    fetch: async options => { assert.equal(options.maxRedirects, 0); calls.push("fetch"); return response; },
    fulfill: async options => { assert.equal(options.response, response); calls.push("fulfill"); },
    abort: async () => { calls.push("abort"); },
  };
  await handleLivePricingRequest(route, homepage, failures);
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
});
