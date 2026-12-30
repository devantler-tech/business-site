// Driven by TestPortalKeyboardJourney. The browser uses only the loopback
// gateway and the two checkout links issued by the in-memory card fixture.
import assert from 'node:assert/strict';
import { createInterface } from 'node:readline';
import { checkPage, launchBrowser, preparePage } from './accessibility.mjs';

const [, , origin, language, request] = process.argv;
assert.match(origin, /^http:\/\/localhost:\d+$/);
assert.ok(['en', 'da'].includes(language));
const da = language === 'da';
const browser = await launchBrowser();
const returns = createInterface({ input: process.stdin });
const lines = returns[Symbol.asyncIterator]();

try {
  const page = await browser.newPage({
    locale: da ? 'da-DK' : 'en-GB',
    colorScheme: da ? 'dark' : 'light',
    viewport: { width: da ? 320 : 1280, height: 800 },
    serviceWorkers: 'block',
  });
  page.setDefaultTimeout(8000);
  await preparePage(page);
  await page.context().route('**/*', async route => {
    const url = new URL(route.request().url());
    if (url.origin === origin) return route.continue();
    if (url.origin !== 'https://checkout.stripe.invalid' || !/^\/c\/pay\/cs_test_[12]$/.test(url.pathname)) {
      return route.abort();
    }
    // The test provider receives no network request. It confirms the charge
    // or subscription through the portal's existing signed event fixture.
    process.stdout.write(url.pathname.split('/').at(-1) + '\n');
    const { value } = await lines.next();
    assert.equal(new URL(value, origin).origin, origin);
    await route.fulfill({ status: 303, headers: { location: origin + value } });
  });

  // A wrapped link can be visible even when the centre of its bounding box
  // falls between lines. Check each line for obstruction.
  async function focusedOn(selector) {
    const focused = await page.evaluate(selector => {
      const element = document.activeElement;
      const { outlineStyle, outlineWidth, outlineColor, visibility } = getComputedStyle(element);
      const exposed = [...element.getClientRects()].some(box => {
        const x = (Math.max(0, box.left) + Math.min(innerWidth, box.right)) / 2;
        const y = (Math.max(0, box.top) + Math.min(innerHeight, box.bottom)) / 2;
        return element.contains(document.elementFromPoint(x, y));
      });
      const visible = element.matches(':focus-visible') && visibility === 'visible' &&
        outlineStyle !== 'none' && parseFloat(outlineWidth) > 0 && outlineColor !== 'rgba(0, 0, 0, 0)' &&
        exposed;
      return { visible, name: element.id || element.localName, reached: element.matches(selector), skip: element.matches('a.skip') };
    }, selector);
    assert.ok(focused.visible, `Focus on ${focused.name} is hidden or lost on the way to ${selector}`);
    if (focused.skip) {
      await page.keyboard.press('Enter');
      assert.equal(await page.locator('main:focus').count(), 1, 'the skip link must move focus to main');
    }
    return focused.reached;
  }

  // A wrap to the document body fails the focus check. A trap cannot loop forever.
  async function tabTo(selector, key = 'Tab') {
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press(key);
      if (await focusedOn(selector)) return;
    }
    assert.fail(`Tab could not reach ${selector}`);
  }

  async function openSection(id, key) {
    await tabTo('a[href="#' + id + '"]', key);
    await page.keyboard.press('Enter');
    await page.locator('#' + id + ':target').waitFor();
  }

  async function enter(selector) {
    await tabTo(selector);
    await Promise.all([page.waitForEvent('load'), page.keyboard.press('Enter')]);
    await checkPage(page, language);
  }

  async function consent(selector) {
    await tabTo(selector);
    const field = page.locator(selector);
    assert.ok(!await field.isChecked(), `${selector} must start unchecked`);
    await page.keyboard.press('Space');
    assert.ok(await field.isChecked(), `${selector} must accept Space`);
  }

  await page.goto(origin + '/fixture/client');
  await page.goto(`${origin}/portal/requests/${request}?lang=${language}`);
  await checkPage(page, language);
  await enter('form[action$="/proposal-review"] button');
  await consent('#confirm-proposal');
  await enter('form[action$="/proposal-acceptance"] button');

  await tabTo('#collection-invoice');
  await page.keyboard.press('ArrowDown');
  assert.ok(await focusedOn('#collection-card:checked'));
  await consent('#terms-accepted');
  await consent('#early-start');
  await enter('.project-order-form button[type=submit]');

  await enter('a[aria-describedby="checkout-amount-one-time"]');
  assert.match(await page.locator('.order-charges').innerText(), da ? /betalt/ : /paid/);
  await enter('a[aria-describedby="checkout-amount-monthly"]');

  // Check the real customer menu without the theme or form enhancements.
  const native = await browser.newPage({
    javaScriptEnabled: false,
    viewport: { width: 390, height: 844 },
    storageState: await page.context().storageState(),
    serviceWorkers: 'block',
  });
  await native.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
  await native.goto(page.url());
  const toggle = native.locator('.workspace-toggle summary');
  const menu = native.locator('#workspace-menu');
  assert.equal(await menu.isVisible(), false);
  await toggle.press('Enter');
  assert.ok(await menu.isVisible());
  await menu.locator('a[href*="view=payments"]').press('Enter');
  const receipt = native.locator('main a[href$="#order-payment"]').first();
  assert.ok((await receipt.getAttribute('href')).includes(request));
  await receipt.press('Enter');
  await native.locator('#order-payment:target').waitFor();
  await native.setViewportSize({ width: 1440, height: 900 });
  assert.equal(await toggle.isVisible(), false);
  assert.ok(await menu.isVisible());
  await native.close();
  assert.match(await page.locator('.order-checkouts').innerText(), da ? /Aktiv/ : /Active/);

  await openSection('project');
  await openSection('billing-end');
  assert.equal(await page.locator('.recorded-order').isVisible(), false);
  await enter('#billing-end a[href*="end=hosting"]');
  await tabTo('form[action$="/order-end"] [name=confirmation]');
  assert.ok(await focusedOn('form[action$="/order-end"] [name=confirmation]'));
  await page.keyboard.press('Shift+Tab');
  assert.ok(await focusedOn('.billing-end-review .back'));
  await consent('form[action$="/order-end"] [name=confirmation]');
  await enter('form[action$="/order-end"] button');
  await openSection('order-payment');
  assert.match(await page.locator('.order-checkouts').innerText(), da ? /Opsagt/ : /Cancelled/);

  await openSection('project-feedback', 'Shift+Tab');
  assert.equal(await page.locator('.recorded-order').isVisible(), false);
  await tabTo('#feedback-outcome');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  assert.equal(await page.locator('#feedback-outcome').inputValue(), 'problem');
  await tabTo('#feedback-details');
  await tabTo('#project-feedback button');
  await page.keyboard.press('Enter');
  const error = page.locator('#feedback-details:focus:invalid[aria-invalid=true][aria-describedby~="feedback-help"]');
  assert.equal(await error.evaluate(field => field.validationMessage), await page.locator('#feedback-help').innerText());
  assert.ok(await focusedOn('#feedback-details'));

  await page.keyboard.type(da ? 'Det virker ikke.' : 'It does not work.');
  assert.ok(await focusedOn('#feedback-details:valid:not([aria-invalid=true])'));
  await enter('#project-feedback button');
  assert.equal(await page.locator('#project-feedback h3').innerText(), da ? 'Din feedback er modtaget' : 'Your feedback was received');
  process.stdout.write('finished\n');
} finally {
  returns.close();
  await browser.close();
}
