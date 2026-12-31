import assert from "node:assert/strict";

export const mobilePricingViewport = { width: 390, height: 844 };

/** @param {import("playwright-core").Page} page */
export function scrollOneScreen(page) {
  return page.evaluate(() => new Promise(resolve => {
    window.scrollTo({ top: window.innerHeight, behavior: "instant" });
    requestAnimationFrame(() => requestAnimationFrame(resolve));
  }));
}

/** @param {import("playwright-core").Page} page @param {import("playwright-core").Locator} banner */
export async function measureMobilePricing(page, banner) {
  await page.evaluate(async () => { await document.fonts.ready; });
  await scrollOneScreen(page);
  await banner.waitFor({ state: "visible" });
  await page.locator("#services-title").evaluate(title => {
    title.scrollIntoView({ block: "start", behavior: "instant" });
  });

  const price = page.locator('[data-offer="website"] .price');
  const amount = price.locator(".normal-price b");
  await amount.waitFor({ state: "visible" });
  assert.match(await amount.innerText(), /\d/, "the first website price shows an amount");
  const [prompt, priceBox, close, yes, no] = await Promise.all([
    banner.boundingBox(),
    price.boundingBox(),
    banner.locator("[data-statistics-close]").boundingBox(),
    banner.locator('[data-statistics-choice="yes"]').boundingBox(),
    banner.locator('[data-statistics-choice="no"]').boundingBox(),
  ]);
  const screen = await page.evaluate(() => ({ width: window.innerWidth, height: window.innerHeight, theme: document.documentElement.dataset.theme }));
  const fits = await banner.evaluate(element => element.scrollHeight <= element.clientHeight);
  return { screen, prompt, price: priceBox, close, yes, no, fits };
}

/** @param {Awaited<ReturnType<typeof measureMobilePricing>>} view @param {string} colorScheme @param {string} label */
export function checkMobilePricing(view, colorScheme, label) {
  const { screen, prompt, price, close, yes, no, fits } = view;
  assert.ok(prompt && price && close && yes && no, `${label} has visible price and consent controls`);
  assert.deepEqual(screen, { ...mobilePricingViewport, theme: colorScheme }, label);
  assert.ok(prompt.y >= 0 && Math.abs(prompt.y + prompt.height - screen.height) <= 1, `${label} seats the prompt at the bottom of the viewport`);
  assert.ok(prompt.height <= screen.height * .28, `${label} limits the prompt to 28% of the viewport`);
  assert.ok(fits, `${label} fits the prompt contents without scrolling`);
  assert.ok(price.y >= 0 && price.y + price.height <= prompt.y, `${label} keeps the website price clear of the prompt`);
  assert.ok(price.x >= 0 && price.x + price.width <= screen.width, `${label} fits the website price across the viewport`);
  assert.ok(close.width >= 44 && close.height >= 44, `${label} gives close a 44px touch target`);
  assert.deepEqual([yes.width, yes.height], [no.width, no.height], `${label} shows equal choices`);
  assert.ok(yes.width >= 48 && yes.height >= 48, `${label} gives both choices 48px touch targets`);
  assert.ok(yes.x < no.x && yes.y === no.y, `${label} shows both choices on one row in the original order`);
}
