import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';

const script = readFileSync(new URL('../src/components/business/theme.js', import.meta.url), 'utf8');

function luminance(hex) {
  const rgb = hex.length === 4 ? hex.slice(1).replace(/./g, digit => digit.repeat(2)) : hex.slice(1);
  const linear = rgb.match(/../g).map(pair => {
    const channel = parseInt(pair, 16) / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722;
}

test('light accent text and buttons have sufficient contrast on the public site', () => {
  const stylesheet = readFileSync(new URL('../web/src/theme.css', import.meta.url), 'utf8');
  const lightRules = [
    stylesheet.match(/:root\[data-theme="light"\]\s*\{([^}]+)\}/)?.[1],
    stylesheet.match(/@media \(prefers-color-scheme: light\)\s*\{\s*:root:not\(\[data-theme\]\)\s*\{([^}]+)\}/)?.[1],
  ];
  for (const [index, rule] of lightRules.entries()) {
    const mode = index === 0 ? 'selected Light' : 'System Light fallback';
    assert.ok(rule, mode + ' palette is present');
    const colors = Object.fromEntries([...rule.matchAll(/--([a-z-]+):\s*(#[0-9a-f]{6}|#[0-9a-f]{3})\s*;/gi)].map(([, token, value]) => [token, value]));
    for (const surface of ['canvas', 'paper', 'card', 'contact', 'accent-ink']) {
      assert.ok(colors.accent && colors[surface], mode + ' declares accent and ' + surface);
      const [darker, lighter] = [luminance(colors.accent), luminance(colors[surface])].sort((a, b) => a - b);
      assert.ok((lighter + 0.05) / (darker + 0.05) >= 4.5, mode + ' accent and ' + surface + ' need 4.5:1 contrast');
    }
  }
});

test('journal note titles and text have sufficient contrast on their tinted background in every palette', () => {
  const stylesheet = readFileSync(new URL('../web/src/theme.css', import.meta.url), 'utf8');
  const reading = readFileSync(new URL('../web/src/lib/JournalReading.svelte', import.meta.url), 'utf8');
  const tint = Number(reading.match(/color-mix\(in srgb, var\(--tone\) (\d+)%, var\(--paper\)\)/)?.[1]) / 100;
  assert.ok(tint > 0 && tint < 1, 'note background tint is declared');
  const palettes = {
    Dark: stylesheet.match(/:root\s*\{([^}]+)\}/)?.[1],
    'selected Light': stylesheet.match(/:root\[data-theme="light"\]\s*\{([^}]+)\}/)?.[1],
    'System Light fallback': stylesheet.match(/@media \(prefers-color-scheme: light\)\s*\{\s*:root:not\(\[data-theme\]\)\s*\{([^}]+)\}/)?.[1],
  };
  const rgb = hex => hex.slice(1).match(/../g).map(pair => parseInt(pair, 16));
  const ratio = (a, b) => { const [darker, lighter] = [luminance(a), luminance(b)].sort((x, y) => x - y); return (lighter + 0.05) / (darker + 0.05); };
  for (const [mode, rule] of Object.entries(palettes)) {
    assert.ok(rule, mode + ' palette is present');
    const colors = Object.fromEntries([...rule.matchAll(/--([a-z-]+):\s*(#[0-9a-f]{6})\s*;/gi)].map(([, token, value]) => [token, value]));
    for (const tone of ['accent', 'note-tip', 'note-important', 'note-warning', 'note-caution']) {
      assert.ok(colors[tone] && colors.paper && colors.ink, mode + ' declares ' + tone + ', paper and ink');
      const background = '#' + rgb(colors[tone]).map((channel, index) => Math.round(channel * tint + rgb(colors.paper)[index] * (1 - tint)).toString(16).padStart(2, '0')).join('');
      assert.ok(ratio(colors[tone], background) >= 4.5, mode + ' ' + tone + ' note title needs 4.5:1 contrast');
      assert.ok(ratio(colors.ink, background) >= 4.5, mode + ' ' + tone + ' note text needs 4.5:1 contrast');
    }
  }
});

// Only browser boundaries are simulated; every test executes the actual page script.
function page({ stored = null, light = false, blocked = false } = {}) {
  const values = new Map([['starlight-theme', stored]]);
  const root = { dataset: {}, style: {} };
  const listeners = new Map();
  const listen = (name, listener) => listeners.set(name, listener);
  const select = { value: 'auto', addEventListener: listen };
  const control = { hidden: true };
  const media = { matches: light, addEventListener(name, listener) {
    assert.equal(name, 'change');
    listeners.set('media-change', listener);
  } };
  const localStorage = {
    getItem(key) { if (blocked) throw new Error('Storage unavailable'); return values.get(key) ?? null; },
    setItem(key, value) { if (blocked) throw new Error('Storage unavailable'); values.set(key, value); },
  };
  const document = {
    documentElement: root, readyState: 'loading', addEventListener: listen,
    getElementById(id) { return { 'theme-select': select, 'theme-control': control }[id] ?? null; },
  };
  const window = {
    localStorage, addEventListener: listen,
    matchMedia(query) { assert.equal(query, '(prefers-color-scheme: light)'); return media; },
  };
  runInNewContext(script, { document, window });
  return {
    root, select, control, values,
    ready() { listeners.get('DOMContentLoaded')?.(); },
    choose(value) { select.value = value; listeners.get('change')?.({ currentTarget: select }); },
    system(value) { media.matches = value; listeners.get('media-change')?.(); },
    storage(value, key = 'starlight-theme') { values.set(key, value); listeners.get('storage')?.({ key, newValue: value }); },
    media,
  };
}

test('system preference is applied in the head, before controls exist', () => {
  const dark = page();
  assert.equal(dark.root.dataset.theme, 'dark');
  assert.equal(dark.root.style.colorScheme, 'dark');
  assert.equal(dark.control.hidden, true);
  dark.ready();
  assert.equal(dark.select.value, 'auto');
  assert.equal(dark.control.hidden, false);
  assert.equal(page({ light: true }).root.dataset.theme, 'light');
});

for (const choice of ['light', 'dark']) {
  test(`restores the documentation site's ${choice} preference`, () => {
    const view = page({ stored: choice, light: choice !== 'light' });
    assert.equal(view.root.dataset.theme, choice);
    view.ready();
    assert.equal(view.select.value, choice);
  });
}

for (const stored of ['', 'auto', 'unexpected', null]) {
  test(`treats ${JSON.stringify(stored)} as system mode`, () => {
    const view = page({ stored, light: true });
    assert.equal(view.root.dataset.theme, 'light');
    view.ready();
    assert.equal(view.select.value, 'auto');
  });
}

test('manual selection persists with the native documentation key and system representation', () => {
  const view = page();
  view.ready();
  view.choose('light');
  assert.equal(view.root.dataset.theme, 'light');
  assert.equal(view.root.style.colorScheme, 'light');
  assert.equal(view.values.get('starlight-theme'), 'light');
  view.choose('dark');
  assert.equal(view.root.dataset.theme, 'dark');
  assert.equal(view.values.get('starlight-theme'), 'dark');
  view.choose('auto');
  assert.equal(view.root.dataset.theme, 'dark');
  assert.equal(view.select.value, 'auto');
  assert.equal(view.values.get('starlight-theme'), '');
});

function assertChoiceOverridesSystem(view) {
  view.choose('dark');
  view.system(false);
  view.system(true);
  assert.equal(view.root.dataset.theme, 'dark');
  view.choose('auto');
  assert.equal(view.root.dataset.theme, 'light');
}

test('system changes are live but never override an explicit choice', () => {
  const view = page();
  view.ready();
  view.system(true);
  assert.equal(view.root.dataset.theme, 'light');
  assertChoiceOverridesSystem(view);
  view.system(false);
  assert.equal(view.root.dataset.theme, 'dark');
});

test('blocked storage still allows switching and retains the in-page explicit choice', () => {
  const view = page({ blocked: true, light: true });
  view.ready();
  assert.equal(view.root.dataset.theme, 'light');
  assertChoiceOverridesSystem(view);
});

test('a change from another tab synchronizes theme and control, unrelated storage does not', () => {
  const view = page();
  view.ready();
  view.storage('light');
  assert.equal(view.root.dataset.theme, 'light');
  assert.equal(view.select.value, 'light');
  view.storage('dark', 'unrelated');
  assert.equal(view.root.dataset.theme, 'light');
  view.storage('');
  assert.equal(view.root.dataset.theme, 'dark');
  assert.equal(view.select.value, 'auto');
});
