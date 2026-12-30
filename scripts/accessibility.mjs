import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

export function launchBrowser() {
  const executablePath = process.env.CHROMIUM_PATH || process.env.PLAYWRIGHT_CHROMIUM ||
    ["/usr/bin/google-chrome", "/usr/bin/chromium"].find(existsSync);
  return chromium.launch({
    executablePath,
    args: ["--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1"],
  });
}

// Double each computed size once. Changing only the root misses px, vw and clamped text.
export function doubleText(page) {
  return page.evaluate(() => {
    const sizes = Array.from(document.querySelectorAll("body, body *"), element =>
      [element, parseFloat(getComputedStyle(element).fontSize)]);
    window.originalSizes = sizes.filter(([element]) => element.style).map(([element]) =>
      [element, element.style.fontSize, element.style.getPropertyPriority("font-size")]);
    for (const [element, size] of sizes) {
      if (size && element.style) element.style.setProperty("font-size", size * 2 + "px", "important");
    }
  });
}

export async function inspectPage(page, language, scan = true) {
  await page.evaluate(() => document.fonts.ready);
  const errors = await page.evaluate(expected => {
    const errors = new Set();
    if (document.documentElement.lang !== expected) errors.add("wrong page language");
    if (!document.title.trim() || !document.querySelector("main")) errors.add("missing title or main");
    if (document.documentElement.scrollWidth > innerWidth + 1) errors.add("horizontal overflow");
    for (const element of document.querySelectorAll("a[href], button, select, summary, textarea, input, [tabindex], [role=button]")) {
      if (!element.checkVisibility({ visibilityProperty: true }) || element.matches(":disabled, [type=hidden]")) continue;
      const name = element.localName + (element.id ? "#" + element.id : "") + (element.classList[0] ? "." + element.classList[0] : "");
      if (element.tabIndex > 0) errors.add("positive tabindex on " + name);
      if (element.matches("select:not([multiple], [size])") && element.scrollHeight > element.clientHeight + 1) {
        errors.add("clipped value in " + name);
      }
      for (const key of ["aria-describedby", "aria-labelledby", "aria-errormessage"]) {
        for (const id of element.getAttribute(key)?.match(/\S+/g) ?? []) {
          if (!document.getElementById(id)) errors.add("unresolved " + key + " on " + name);
        }
      }
      if (element.matches('[aria-invalid="true"]') && !element.matches("[aria-describedby], [aria-errormessage]")) {
        errors.add("unconnected error on " + name);
      }
      if (!element.matches("a, button, input, select, textarea, summary, [role=button]")) continue;
      // A label activates its field. Links embedded in sentences follow the inline exception of 2.5.8.
      const inline = element.matches("a") && getComputedStyle(element).display === "inline" &&
        [...element.parentElement.childNodes].some(node => node.nodeType === Node.TEXT_NODE && node.textContent.trim());
      const target = [element, ...element.labels || []].some(node => {
        const { width, height } = node.getBoundingClientRect();
        return width >= 24 && height >= 24;
      });
      if (!inline && !target) errors.add("small target " + name);
    }
    return [...errors];
  }, language);
  if (scan) {
    assert.ok(await page.evaluate(() => !!window.axe), "axe did not load");
    const violations = await page.evaluate(async () => {
      const results = await window.axe.run({
        runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"] },
        resultTypes: ["violations"],
      });
      return results.violations.flatMap(rule => rule.nodes.map(node => rule.id + " " + node.target.join(" ")));
    });
    errors.push(...violations);
  }
  return errors;
}

export async function checkPage(page, language) {
  assert.deepEqual(await inspectPage(page, language), []);
}

// Installed before navigation, including documents with a strict script policy.
export function preparePage(page) {
  return page.addInitScript({ path: fileURLToPath(import.meta.resolve("axe-core/axe.min.js")) });
}
