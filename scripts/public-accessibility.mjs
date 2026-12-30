import assert from "node:assert/strict";
import { consentStorageKey } from "../src/components/business/visitor-statistics.ts";

// The shared Chromium checks cover reflow, language, target sizes and axe rules.
// These assertions exercise the visitor frame and the generated Journal controls.
export async function checkPublic(page, route, keyboard = false) {
  if (keyboard && route.endsWith("/about/")) await checkAboutKeyboard(page);
  if (keyboard && route.endsWith("/404.html")) await press(page, "Tab", "nav a");
  return page.evaluate(({ path, keyboard }) => {
    const errors = new Set();
    for (const element of document.querySelectorAll("h1, .business-header nav a, .ksail-story li, .journal-pagination")) {
      if (element.scrollWidth > element.clientWidth + 1) errors.add("text overlaps its column in " + element.localName);
    }
    // At 320px with doubled text also enlarge rem gutters, as a larger browser default would.
    if (keyboard) {
      const columns = document.querySelectorAll(".ksail-story li, .journal-pagination, main:not(.container) h1");
      if (columns.length) {
        const root = document.documentElement;
        const initial = root.style.fontSize;
        root.style.fontSize = "200%";
        for (const column of columns) {
          if (column.scrollWidth > column.clientWidth + 1) errors.add("overflow with enlarged browser font");
        }
        root.style.fontSize = initial;
      }
    }
    for (const link of document.querySelectorAll(".business-header nav [aria-current]")) {
      const current = link.pathname === path ? "page" : "location";
      if (link.getAttribute("aria-current") !== current) errors.add("incorrect current navigation destination");
      if (!getComputedStyle(link).textDecorationLine.includes("underline")) errors.add("navigation relies on colour alone");
    }
    const fallback = document.querySelector('.languages a[href="/da/"][aria-label]');
    if (fallback && fallback.lang !== "en") errors.add("English language switch label announced in Danish");

    for (const link of document.querySelectorAll(".sl-anchor-link")) {
      if (!document.getElementById(decodeURIComponent(link.hash.slice(1)))) errors.add("missing heading bookmark");
      if (Number(getComputedStyle(link).opacity) < 1) errors.add("faded bookmark and focus outline");
    }
    for (const details of document.querySelectorAll(".reading-diagram details")) {
      const status = details.closest(".reading-diagram").querySelector('[role="status"]');
      if (!status || getComputedStyle(status).display === "none") errors.add("diagram failure announcement missing before first use");
      const open = details.open;
      details.open = true;
      const text = details.querySelector("pre");
      if (!text || text.scrollWidth > text.clientWidth + 1) errors.add("diagram text cannot be read with the keyboard");
      details.open = open;
    }
    for (const status of document.querySelectorAll(".expressive-code .copy [aria-live]")) {
      if (getComputedStyle(status).display === "none") errors.add("copy announcement missing before first use");
    }

    // Inspect the unanswered question without consenting, scrolling or changing storage.
    const banner = document.querySelector('[data-statistics-consent="banner"]');
    if (banner && ["/", "/da/", "/about/", "/da/about/"].includes(path)) {
      const hidden = banner.hidden;
      banner.hidden = false;
      const style = getComputedStyle(banner);
      if (banner.getBoundingClientRect().height > innerHeight / 2 ||
          (banner.scrollHeight > banner.clientHeight + 1 && !["auto", "scroll"].includes(style.overflowY))) {
        errors.add("statistics question obscures the page or clips its controls");
      }
      banner.hidden = hidden;
    }
    return [...errors];
  }, { path: route, keyboard });
}

// At phone width the theme control sits above the navigation. Follow the
// visible order, use the skip link and keep tabbing as the question opens.
async function checkAboutKeyboard(page) {
  await page.evaluate(key => localStorage.removeItem(key), consentStorageKey);
  await press(page, "Tab", ".skip");
  await press(page, "Tab", ".business-header .brand");
  await press(page, "Tab", "#theme-select");
  await press(page, "Shift+Tab", ".business-header .brand");
  await press(page, "Shift+Tab", ".skip");
  await page.keyboard.press("Enter");
  await page.locator("main:focus").waitFor();
  const opener = "[data-statistics-settings]";
  for (let step = 0; step < 25 && !await page.locator(opener + ":focus").count(); step++) {
    await press(page, "Tab", "main a, footer a");
  }
  assert.ok(await page.locator(opener + ":focus").count(), "reach the statistics settings");
  await page.keyboard.press("Enter");
  await page.locator('[data-statistics-consent="banner"]:focus').waitFor();
  await press(page, "Tab", "[data-statistics-close]");
  await press(page, "Tab", ".banner a");
  await press(page, "Tab", '[data-statistics-choice="yes"]');
  await press(page, "Tab", '[data-statistics-choice="no"]');
  await press(page, "Escape", opener);
}

async function press(page, key, selector) {
  await page.keyboard.press(key);
  const matches = await page.evaluate(async selector => {
    await new Promise(resolve => requestAnimationFrame(resolve));
    const active = document.activeElement;
    return active.matches(selector) && active.matches(":focus-visible") &&
      parseFloat(getComputedStyle(active).outlineWidth) >= 2 &&
      [...active.getClientRects()].some(rect =>
        active.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)));
  }, selector);
  assert.ok(matches, key + " should reach " + selector + " with visible focus");
}
