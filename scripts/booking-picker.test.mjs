import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

const script = readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8');

test('reserve action follows the chosen start time and a restored form', () => {
  const handlers = new Map();
  const summary = { textContent: '', hidden: true };
  let chosen = '';
  const form = {
    querySelector(selector) {
      if (selector === '#booking-selected-time') return summary;
      assert.equal(selector, 'input[name="start"]:checked');
      return chosen ? { getAttribute: () => chosen } : null;
    },
    addEventListener(name, callback) { handlers.set(name, callback); },
  };
  vm.runInNewContext(script, {
    document: {
      querySelector: selector => selector === '.booking-action' ? { closest: () => form } : null,
      querySelectorAll: () => [],
    },
    window: { addEventListener(name, callback) { handlers.set(name, callback); } },
  });

  assert.equal(summary.hidden, true);
  chosen = 'Friday 11 December, 16:30';
  handlers.get('change')();
  assert.equal(summary.textContent, chosen);
  assert.equal(summary.hidden, false);

  chosen = 'Friday 11 December, 16:45';
  handlers.get('pageshow')();
  assert.equal(summary.textContent, chosen);
  chosen = '';
  handlers.get('pageshow')();
  assert.equal(summary.textContent, '');
  assert.equal(summary.hidden, true);
});
