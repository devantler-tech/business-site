// cspell:words forsiden
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { parse } from "parse5";
import { htmlAttribute as attr, htmlNodes as nodes } from "../../scripts/html-tree.mjs";
import { serviceNavigation } from "../../src/components/business/service-navigation.ts";
import company from "../../src/data/company.json" with { type: "json" };

const services = /** @type {const} */ (["websites", "web-apps", "integrations"]);

/** @param {URL} root @param {boolean} enabled @param {{websites: boolean, "web-apps": boolean, integrations: boolean}} offers */
export async function checkNotFoundOutput(root, enabled, offers) {
  for (const locale of /** @type {const} */ (["en", "da"])) {
    const home = locale === "da" ? "/da/" : "/";
    const path = `${home.slice(1)}404.html`;
    const file = new URL(path, root);
    if (!enabled) {
      await assert.rejects(readFile(file), { code: "ENOENT" });
      continue;
    }
    const document = nodes(parse(await readFile(file, "utf8")));
    const metadata = document.filter(node => node.tagName === "meta");
    assert.equal(attr(document.find(node => node.tagName === "html"), "lang"), locale, path);
    assert.equal(attr(metadata.find(node => attr(node, "name") === "robots"), "content"), "noindex", path);
    assert.ok(attr(metadata.find(node => attr(node, "name") === "description"), "content")?.trim(), path);
    assert.equal(text(document.find(node => node.tagName === "h1")), locale === "da" ? "Siden blev ikke fundet" : "Page not found", path);
    assert.ok(!document.some(node => node.tagName === "script" || attr(node, "http-equiv")?.toLowerCase() === "refresh"), `${path} is script-free and has no automatic redirect`);

    const menu = serviceNavigation[locale];
    const prices = `${home}#services`;
    const links = document.filter(node => node.tagName === "a").map(link => [attr(link, "href"), text(link)]);
    assert.deepEqual(links, [
      ...services.map(service => [offers[service] ? `${home}${service}/` : prices, menu.services[service].title]),
      [prices, menu.prices.title],
      [`mailto:${company.email}`, locale === "da" ? "Skriv til Nikolai" : "Email Nikolai"],
      ...(locale === "da" ? [["/da/", "Gå til forsiden"], ["/", "English homepage"]] : [["/", "English"], ["/da/", "Dansk"]]),
    ], `${path} links to the services, prices, contact and homepages`);

    for (const href of new Set(links.map(([href]) => href).filter(href => href.startsWith("/")))) {
      const [route, bookmark] = href.split("#");
      const target = nodes(parse(await readFile(new URL(`${route.slice(1)}index.html`, root), "utf8")));
      assert.equal(attr(target.find(node => node.tagName === "html"), "lang"), route.startsWith("/da/") ? "da" : "en", href);
      if (bookmark) assert.ok(target.some(node => attr(node, "id") === bookmark), `${href} has a bookmark target`);
    }
  }
}

/** @param {any} node */
function text(node) {
  return node ? nodes(node).filter(child => child.nodeName === "#text").map(child => child.value).join("").trim() : "";
}
