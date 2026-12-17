import assert from 'node:assert/strict';
import { parse } from 'parse5';
import { statisticsEvents, trackerAttributes } from '../src/components/business/visitor-statistics.ts';

// This is the published content policy, not a general script sandbox or a
// legal assessment. Inspect parsed attributes rather than source spelling.
/** @typedef {{nodeName?:string,tagName?:string,namespaceURI?:string,attrs?:{name:string,value:string}[],childNodes?:PrivacyNode[]}} PrivacyNode */

/** Whether a build releases visitor statistics: the flag, and the company identity that publishes the privacy notice. */
export function statisticsReleased(env = process.env) {
  return env.FEATURE_VISITOR_STATISTICS === 'true' && env.FEATURE_COMPANY_IDENTITY === 'true';
}

const approvedTracker = [['defer', ''], ...Object.entries(trackerAttributes)].map(pair => pair.join('=')).sort();
const approvedEvents = new Set(Object.values(statisticsEvents));
const approvedDetails = new Set(['data-umami-event-location', 'data-umami-event-offer']);

/** @param {string} html @param {string} path @param {{statistics?: boolean}} [options] */
export function assertVisitorPrivacy(html, path, { statistics = false } = {}) {
  /** @param {string} source @param {string|URL} fallbackBase @param {boolean} top */
  const inspectDocument = (source, fallbackBase, top) => {
    const document = parse(source);
    /** @param {PrivacyNode} node @returns {string|undefined} */
    const findBase = (node) => {
      if (node.tagName === 'base' && node.namespaceURI === 'http://www.w3.org/1999/xhtml') {
        const href = (node.attrs ?? []).find((attribute) => attribute.name === 'href');
        if (href) return href.value;
      }
      for (const child of node.childNodes ?? []) {
        const href = findBase(child);
        if (href !== undefined) return href;
      }
    };
    const documentBase = new URL(findBase(document) ?? '', fallbackBase);
    let trackers = 0;
    /** The released statistics tracker, attribute for attribute, once in the page itself. @param {PrivacyNode} node */
    const isTracker = (node) => statistics && top && node.tagName === 'script' &&
      (node.attrs ?? []).map(attribute => `${attribute.name}=${attribute.value}`).sort().join('\n') === approvedTracker.join('\n');
    /** @param {PrivacyNode} node */
    const inspect = (node) => {
      const tracker = isTracker(node);
      if (tracker) trackers++;
      for (const attribute of node.attrs ?? []) {
        if (attribute.name.startsWith('data-umami-') || attribute.name === 'data-website-id') {
          const event = statistics && top && node.tagName === 'a' &&
            (attribute.name === 'data-umami-event' ? approvedEvents.has(/** @type {any} */ (attribute.value)) : approvedDetails.has(attribute.name)) &&
            (node.attrs ?? []).some(other => other.name === 'data-umami-event');
          assert.ok(tracker || event, `${path}: visitor statistics collection remains inactive pending the privacy assessment`);
        }
        if (node.tagName === 'script' && attribute.name === 'src' && !tracker) {
          assert.equal(new URL(attribute.value, documentBase).origin, 'https://devantler.tech',
            `${path}: automatic scripts stay on the website until external processing is assessed`);
        }
        if (node.tagName === 'iframe' && attribute.name === 'srcdoc') {
          inspectDocument(attribute.value, documentBase, false);
        }
      }
      for (const child of node.childNodes ?? []) inspect(child);
    };
    inspect(document);
    assert.ok(trackers <= 1, `${path}: the statistics tracker loads at most once`);
  };
  inspectDocument(html, 'https://devantler.tech/', true);
}
