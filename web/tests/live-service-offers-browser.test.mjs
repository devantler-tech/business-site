import assert from "node:assert/strict";
import { mkdtemp, readFile, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { launchBrowser } from "../../scripts/browser.mjs";
import company from "../../src/data/company.json" with { type: "json" };
import { consentStorageKey } from "../../src/components/business/visitor-statistics.ts";
import { workshopCase } from "../../src/components/business/workshop-case.ts";
import { captureServiceOffers } from "./check-live-service-offers.mjs";

const version = "v4.5.6";
const otherVersion = "v4.5.7";

test("Chromium captures each localized offer and checks the workshop demo at both buyer walkthrough widths", async t => {
  const browser = await launchBrowser();
  t.after(() => browser.close());

  for (const { name, fault, error, expectedVisits, expectedVersion } of [
    { name: "all eight screenshots and four localized workshop journeys", expectedVersion: version },
    { name: "an unavailable homepage", fault: "response", error: /returned HTTP 503/, expectedVisits: ["/"] },
    { name: "a failed public asset", fault: "resource", error: /loaded its public resources successfully/, expectedVisits: ["/"] },
    { name: "a hidden homepage link", fault: "link", error: /locator.click.*Timeout/s, expectedVisits: ["/"] },
    { name: "a malformed first price", fault: "price", error: /shows a starting price/, expectedVisits: ["/", "/websites/"] },
    { name: "an invalid contact action", fault: "contact", error: /email contact action/, expectedVisits: ["/", "/websites/"] },
    { name: "a different release", fault: "version", error: /same live version/, expectedVisits: ["/", "/websites/", "/"] },
    { name: "a different Projects release", fault: "projects-version", error: /same live version/,
      expectedVisits: ["/", "/websites/", "/", "/web-apps/", "/projects/"] },
    { name: "an unexpected rollout version", expectedVersion: otherVersion,
      error: { message: /same live version/, actual: version, expected: otherVersion }, expectedVisits: ["/"] },
    { name: "a workshop demo that stays closed after the shortcut is clicked", fault: "reopen", error: /reopens the workshop demo/,
      expectedVisits: ["/", "/websites/", "/", "/web-apps/", "/projects/"] },
  ]) await t.test(name, async t => {
    const directory = await mkdtemp(join(tmpdir(), "service-offers-"));
    t.after(() => rm(directory, { recursive: true }));
    /** @type {string[]} */
    const visited = [];
    const capture = captureServiceOffers(browser, directory, async (browser, options, pages, failures) => {
      const context = await browser.newContext(options);
      context.setDefaultTimeout(fault === "link" || fault === "reopen" ? 1000 : 5000);
      await context.route("**/*", route => {
        const request = route.request();
        const url = new URL(request.url());
        if (request.method() !== "GET" || !request.isNavigationRequest() || !pages.includes(url.href)) return route.abort();
        const { pathname } = url;
        visited.push(pathname);
        if (fault === "response") return route.fulfill({ status: 503, body: "Unavailable" });
        if (fault === "resource") failures.push("/_app/immutable/example.css returned HTTP 404");
        const locale = pathname.startsWith("/da/") ? "da" : "en";
        const home = locale === "da" ? "/da/" : "/";
        const projects = `${home}projects/`;
        // An actual click on either link would set a choice and fail the capture.
        const onClick = `onclick="localStorage.setItem('${consentStorageKey}', 'yes')"`;
        const price = locale === "da" ? "6.000 kr." : "DKK 6,000";
        /** @param {string} card @param {string} offer */
        const link = (card, offer) => `<article data-offer="${card}"><a ${fault === "link" ? "hidden" : ""} ${onClick} href="${home}${offer}/">${offer}</a></article>`;
        const email = `mailto:${fault === "contact" ? "" : company.email}?subject=Offer`;
        const priceBlock = pathname.endsWith("/websites/") ? "data-website-price" : "data-offer-price";
        const demoLabel = workshopCase[locale].tryDemo;
        let body;
        if (pathname === home) {
          body = link("website", "websites") + link("app", "web-apps");
        } else if (pathname === projects) {
          body = `
            <a href="#workshop-demo">${demoLabel}</a>
            <details id="workshop-demo"><summary>${demoLabel}</summary><p>Workshop example</p></details>
            <script>
              const demo = document.querySelector('details#workshop-demo');
              const shortcut = document.querySelector('a[href="#workshop-demo"]');
              if (location.hash === shortcut.hash) demo.open = true;
              ${fault === "reopen" ? "" : "shortcut.addEventListener('click', () => { if (location.hash === shortcut.hash) demo.open = true; });"}
            </script>`;
        } else {
          const workshopLink = pathname.endsWith("/web-apps/") ? `<a href="${projects}#workshop-demo">${demoLabel}</a>` : "";
          body = `
            <div class="offer-hero"><a ${onClick} href="${email}" class="inquiry">Email</a>${workshopLink}</div>
            <div style="margin-top:110vh" ${priceBlock}><dl>
              <div><dt>First price</dt><dd>${fault === "price" ? "Get a quote in 2 days" : price}</dd></div>
              <div><dt>Second price</dt><dd>${price}</dd></div>
            </dl></div>`;
        }
        const stalePage = (fault === "version" && pages[1].endsWith("/web-apps/")) ||
          (fault === "projects-version" && pathname === projects);
        return route.fulfill({ contentType: "text/html", body: `
          <!doctype html><html lang="${locale}">
          <main>${body}</main>
          <footer data-business-footer style="height:100vh"><span class="release-version">${stalePage ? otherVersion : version}</span></footer>
          <aside data-statistics-consent="banner" style="position:fixed;inset:auto 0 0;height:35vh">Statistics question</aside></html>` });
      });
      return context;
    }, expectedVersion);

    if (error) {
      await assert.rejects(capture, error);
      assert.deepEqual(visited, expectedVisits);
      return;
    }

    await capture;
    const expectedFiles = [];
    const expectedPaths = [];
    for (const [locale, home] of [["en", "/"], ["da", "/da/"]]) {
      for (const [screen, width, height] of [["phone", 390, 844], ["desktop", 1440, 900]]) {
        for (const offer of ["websites", "web-apps"]) {
          expectedPaths.push(home, `${home}${offer}/`);
          if (offer === "web-apps") expectedPaths.push(`${home}projects/`);
          const file = `service-offer-${offer}-${locale}-${screen}.png`;
          const png = await readFile(join(directory, file));
          assert.deepEqual([png.readUInt32BE(16), png.readUInt32BE(20)], [width, height], file);
          expectedFiles.push(file);
        }
      }
    }
    assert.deepEqual(visited, expectedPaths);
    assert.deepEqual((await readdir(directory)).sort(), expectedFiles.sort());
  });
});
