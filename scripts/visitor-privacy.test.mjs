import assert from 'node:assert/strict';
import test from 'node:test';
import { assertVisitorPrivacy, statisticsReleased } from './visitor-privacy.mjs';
import { trackerAttributes } from '../src/components/business/visitor-statistics.ts';

for (const [name, html] of [
  ['double quotes', '<script src="https://example.invalid/stats.js"></script>'],
  ['single quotes', "<script src='https://example.invalid/stats.js'></script>"],
  ['unquoted attributes', '<script src=//example.invalid/stats.js></script>'],
  ['uppercase names', '<SCRIPT SRC="https://example.invalid/stats.js"></SCRIPT>'],
  ['HTML references', '<script src="https&#58;//example.invalid/stats.js"></script>'],
  ['statistics registration', '<script src="/stats.js" data-website-id="example"></script>'],
  ['event registration', '<a href="https://example.invalid/" DATA-UMAMI-EVENT="cta">Visit</a>'],
  ['event data', '<a href="https://example.invalid/" data-umami-event-location="header">Visit</a>'],
  ['iframe document scripts', '<iframe srcdoc="&lt;script src=&quot;https://example.invalid/stats.js&quot;&gt;&lt;/script&gt;"></iframe>'],
  ['iframe document statistics', '<iframe srcdoc="&lt;a data-umami-event=&quot;cta&quot;&gt;Visit&lt;/a&gt;"></iframe>'],
  ['nested iframe documents', '<iframe srcdoc="&lt;iframe srcdoc=&quot;&amp;lt;script src=&amp;quot;https://example.invalid/stats.js&amp;quot;&amp;gt;&amp;lt;/script&amp;gt;&quot;&gt;&lt;/iframe&gt;"></iframe>'],
  ['relative scripts with an external document base', '<base href="https://example.invalid/"><script src="stats.js"></script>'],
  ['iframe scripts inheriting an external base', '<base href="https://example.invalid/"><iframe srcdoc="&lt;script src=&quot;stats.js&quot;&gt;&lt;/script&gt;"></iframe>'],
  ['iframe scripts with their own external base', '<iframe srcdoc="&lt;base href=&quot;https://example.invalid/&quot;&gt;&lt;script src=&quot;stats.js&quot;&gt;&lt;/script&gt;"></iframe>'],
]) {
  test(`rejects ${name}`, () => assert.throws(() => assertVisitorPrivacy(html, 'fixture.html')));
}

for (const [name, html] of [
  ['local scripts', '<script src="/_astro/theme.js"></script>'],
  ['inline appearance script', '<script>document.documentElement.dataset.theme="light";</script>'],
  ['ordinary external links', '<a href="https://example.invalid/">Visit</a>'],
  ['inert example prose', '<pre>&lt;script src="https://example.invalid/stats.js"&gt;</pre>'],
  ['unrelated data attribute', '<script data-src="https://example.invalid/" src="/theme.js"></script>'],
  ['local iframe document scripts', '<iframe srcdoc="&lt;script src=&quot;/theme.js&quot;&gt;&lt;/script&gt;"></iframe>'],
  ['inert srcdoc on another element', '<div srcdoc="&lt;script src=&quot;https://example.invalid/stats.js&quot;&gt;&lt;/script&gt;"></div>'],
  ['local document base', '<base href="/assets/"><script src="theme.js"></script>'],
  ['only the first document base controls scripts', '<base href="/assets/"><base href="https://example.invalid/"><script src="theme.js"></script>'],
  ['absolute local scripts with an external base', '<base href="https://example.invalid/"><script src="https://devantler.tech/theme.js"></script>'],
]) {
  test(`preserves ${name}`, () => assert.doesNotThrow(() => assertVisitorPrivacy(html, 'fixture.html')));
}

// Released statistics admit exactly the reviewed tracker, inert in its consent template until a
// yes, and the contact/sign-in click events.
const trackerElement = (extra = '', attributes = trackerAttributes) =>
  `<script defer ${Object.entries(attributes).map(([name, value]) => `${name}="${value}"`).join(' ')}${extra}></script>`;
const trackerHtml = (extra = '', attributes = trackerAttributes) => `<template data-statistics-tracker>${trackerElement(extra, attributes)}</template>`;
const statistics = { statistics: true };

test('released statistics preserve the reviewed tracker and its click events', () => {
  const page = `${trackerHtml()}<a href="#contact" data-umami-event="contact-offer" data-umami-event-offer="website">Get in touch</a><a href="https://portal.devantler.tech/" data-umami-event="portal-login" data-umami-event-location="header">Login</a>`;
  assert.doesNotThrow(() => assertVisitorPrivacy(page, 'fixture.html', statistics));
  assert.throws(() => assertVisitorPrivacy(page, 'fixture.html'), /automatic scripts|statistics collection/, 'the same page is refused until statistics are released');
  assert.throws(() => assertVisitorPrivacy(page.replace(trackerHtml(), ''), 'fixture.html'), /statistics collection/, 'so are its click events');
});

for (const [name, html] of [
  ['a tracker that loads before a yes', trackerElement()],
  ['a tracker in an unmarked template', `<template>${trackerElement()}</template>`],
  ['a tracker nested deeper in its template', `<template data-statistics-tracker><div>${trackerElement()}</div></template>`],
  ['another script in the consent template', '<template data-statistics-tracker><script src="https://example.invalid/stats.js"></script></template>'],
  ['a second tracker', trackerHtml() + trackerHtml()],
  ['another website id', trackerHtml('', { ...trackerAttributes, 'data-website-id': 'example' })],
  ['another statistics host', trackerHtml('', { ...trackerAttributes, src: 'https://example.invalid/script.js' })],
  ['a tracker without Do Not Track', trackerHtml('', Object.fromEntries(Object.entries(trackerAttributes).filter(([attribute]) => attribute !== 'data-do-not-track')))],
  ['a tracker sending query strings', trackerHtml(' data-exclude-search="false"', Object.fromEntries(Object.entries(trackerAttributes).filter(([attribute]) => attribute !== 'data-exclude-search')))],
  ['a tracker with extra settings', trackerHtml(' data-performance="true"')],
  ['an unapproved event name', '<a href="/" data-umami-event="scroll-depth">Home</a>'],
  ['event data without an event', '<a href="/" data-umami-event-location="header">Home</a>'],
  ['unapproved event data', '<a href="/" data-umami-event="contact-start" data-umami-event-email="someone@example.invalid">Home</a>'],
  ['events on other elements', '<button data-umami-event="contact-start">Start</button>'],
  ['a tracker inside an iframe document', `<iframe srcdoc="${trackerHtml().replaceAll('"', '&quot;').replaceAll('<', '&lt;')}"></iframe>`],
  ['other external scripts', '<script src="https://example.invalid/stats.js"></script>'],
]) {
  test(`released statistics still reject ${name}`, () => assert.throws(() => assertVisitorPrivacy(html, 'fixture.html', statistics)));
}

test('template content meets the same rules as the page', () => {
  assert.throws(() => assertVisitorPrivacy('<template><script src="https://example.invalid/stats.js"></script></template>', 'fixture.html'), /automatic scripts/);
  assert.throws(() => assertVisitorPrivacy(trackerHtml(), 'fixture.html'), /automatic scripts|statistics collection/, 'an unreleased build refuses even the inert tracker');
  assert.doesNotThrow(() => assertVisitorPrivacy('<template><p>Local content</p></template>', 'fixture.html'));
});

test('statistics are released only with the privacy notice that describes them', () => {
  assert.equal(statisticsReleased({ FEATURE_VISITOR_STATISTICS: 'true', FEATURE_COMPANY_IDENTITY: 'true' }), true);
  assert.equal(statisticsReleased({ FEATURE_VISITOR_STATISTICS: 'true', FEATURE_COMPANY_IDENTITY: 'false' }), false);
  assert.equal(statisticsReleased({ FEATURE_VISITOR_STATISTICS: 'false', FEATURE_COMPANY_IDENTITY: 'true' }), false);
  assert.equal(statisticsReleased({}), false);
});
