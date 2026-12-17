import test from "node:test";
import assert from "node:assert/strict";
import { legalPage, type LegalPage } from "../../src/components/business/legal-copy.ts";
import { statisticsEvent, statisticsEvents, statisticsRetentionMonths, trackerAttributes, visitorStatisticsNotice } from "../../src/components/business/visitor-statistics.ts";

const paragraphs = (page: LegalPage) => page.sections.flatMap(section => section.blocks.filter(block => typeof block === "string"));

test("click events add no attributes while statistics are off", () => {
  assert.deepEqual(statisticsEvent(false, statisticsEvents.offer, { offer: "website" }), {});
  assert.deepEqual(statisticsEvent(true, statisticsEvents.offer, { offer: "website" }),
    { "data-umami-event": "contact-offer", "data-umami-event-offer": "website" });
});

test("the tracker counts only devantler.tech, honours Do Not Track and sends no query or fragment", () => {
  assert.equal(new URL(trackerAttributes.src).origin, "https://analytics.platform.devantler.tech");
  assert.equal(trackerAttributes["data-domains"], "devantler.tech");
  for (const setting of ["data-do-not-track", "data-exclude-search", "data-exclude-hash"] as const) assert.equal(trackerAttributes[setting], "true");
});

test("the privacy notice describes statistics exactly when they run", () => {
  for (const locale of ["en", "da"] as const) {
    const notice = visitorStatisticsNotice[locale];
    const expected: string[] = [notice.storage, ...notice.visiting];
    for (const portal of [false, true]) {
      const off = paragraphs(legalPage("privacy", locale, portal, false, false));
      const on = paragraphs(legalPage("privacy", locale, portal, false, true));
      for (const paragraph of expected) {
        assert.ok(!off.includes(paragraph), `${locale}: unreleased statistics text leaked`);
        assert.ok(on.includes(paragraph), `${locale}: released statistics are described`);
      }
      assert.deepEqual(on.filter(paragraph => !expected.includes(paragraph)), off, `${locale}: statistics only add to the notice`);
    }
    const cookies = legalPage("privacy", locale, false, false, true).sections.find(section => section.blocks.includes(notice.storage));
    assert.equal(cookies?.title, locale === "da" ? "Cookies og lagring på din enhed" : "Cookies and storage on your device");
    const visiting = legalPage("privacy", locale, false, false, true).sections.find(section => section.blocks.includes(notice.visiting[0]));
    assert.equal(visiting?.title, locale === "da" ? "Når du besøger hjemmesiden" : "Visiting the website");
    assert.match(notice.visiting.join(" "), new RegExp(`${statisticsRetentionMonths} (?:months|måneder)`));
    assert.match(notice.storage, locale === "da" ? /ingen cookies/ : /no cookies/);
  }
});
