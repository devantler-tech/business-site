import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

// Run the actual served asset. Unrelated DOM/theme setup is inert here;
// assertions exercise the production character counter, not mock callbacks.
const context = vm.createContext({ document: { querySelector: () => null, querySelectorAll: () => [] } });
vm.runInContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), context);
for (const [name, value, limit, lang, want] of [
  ['title ASCII at boundary', 'a'.repeat(120), 120, 'en', ''],
  ['title supplementary characters at boundary', '🚀'.repeat(120), 120, 'en', ''],
  ['title one over boundary', '🚀'.repeat(121), 120, 'en', 'Use up to 120 characters.'],
  ['brief supplementary characters at boundary', '🚀'.repeat(1200), 1200, 'en', ''],
  ['brief one over boundary', '🚀'.repeat(1201), 1200, 'en', 'Use up to 1200 characters.'],
  ['Danish error', 'ø'.repeat(121), 120, 'da', 'Brug højst 120 tegn.'],
]) {
  test(name, () => {
    assert.equal(typeof context.requestCharacterError, 'function', 'The served asset must supply the real Unicode limit check');
    assert.equal(context.requestCharacterError(value, limit, lang), want);
  });
}

test('changing projects suggests their work type and preserves subsequent edits', () => {
  const listeners = {};
  const field = name => ({
    value: '',
    addEventListener: (type, listener) => { listeners[name + '.' + type] = listener; },
    removeAttribute: () => {},
  });
  const product = field('product');
  const project = field('project');
  const hosting = field('hosting');
  const pace = { closest: () => ({}) };
  const form = {
    elements: { product, project_order: project, request_hosting: hosting, request_pace: pace },
    querySelector: () => ({}),
  };
  const options = { closest: () => form, querySelector: () => ({ querySelectorAll: () => [] }) };
  const page = vm.createContext({
    document: {
      querySelector: selector => selector === '[data-request-options]' ? options : null,
      querySelectorAll: () => [],
      getElementById: () => null,
    },
    window: { addEventListener: (type, listener) => { listeners[type] = listener; } },
  });
  vm.runInContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), page);
  for (const type of ['app', 'website']) {
    project.value = 'fictional-' + type;
    project.selectedOptions = [{ dataset: { projectProduct: type } }];
    listeners['project.change']();
    assert.equal(product.value, type);
    assert.equal(options.hidden, true);
    product.value = 'service';
    listeners['product.change']();
    listeners.pageshow();
    assert.equal(product.value, 'service');
  }
  project.value = '';
  project.selectedOptions = [{ dataset: {} }];
  listeners['project.change']();
  assert.equal(options.hidden, false);
  assert.equal(product.value, 'service');
});

test('the order button stays disabled until every required consent is checked', () => {
  const listeners = {};
  const consents = [{ checked: false }, { checked: false }];
  const button = { disabled: false };
  const hint = { hidden: true };
  const parts = { 'button[type="submit"]': button, '[data-order-hint]': hint };
  const form = {
    querySelector: (selector) => parts[selector] ?? null,
    querySelectorAll: (selector) => selector === 'input[type="checkbox"][required]' ? consents : [],
    addEventListener: (type, listener) => { listeners[type] = listener; },
  };
  const page = vm.createContext({
    document: { querySelector: () => null, querySelectorAll: (selector) => selector === '[data-order-consent]' ? [form] : [] },
    window: { addEventListener: (type, listener) => { listeners[type] = listener; } },
  });
  vm.runInContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), page);
  assert.equal(button.disabled, true, 'the button starts disabled');
  assert.equal(hint.hidden, false, 'the page says why the button is disabled');
  consents[0].checked = true;
  listeners.change();
  assert.equal(button.disabled, true, 'one consent is not enough');
  consents[1].checked = true;
  listeners.change();
  assert.equal(button.disabled, false, 'both consents enable the button');
  assert.equal(hint.hidden, true, 'the reason goes away');
  consents[0].checked = false;
  listeners.pageshow();
  assert.equal(button.disabled, true, 'a restored page is checked again');
});
