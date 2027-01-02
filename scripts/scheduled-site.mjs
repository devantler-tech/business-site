/** Package the versions of the public site that become visible at a set moment. */
import assert from "node:assert/strict";
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parse } from "parse5";
import { danishPosts, scheduledMoments, scheduledPosts } from "../src/data/journal.mjs";
import { parseMoment, siteMoment } from "../src/data/schedule.mjs";
import { all, attr } from "../web/tests/markup.mjs";

/** @param {string} root */
const files = root => readdirSync(root, { recursive: true, encoding: "utf8" }).filter(name => statSync(join(root, name)).isFile());

/** The folder name the server reads the moment from, such as 20270101T080000Z. @param {string} moment */
export const folderOf = moment => new Date(parseMoment(moment, "Scheduled moment")).toISOString().replace(/\.000Z$/, "Z").replaceAll(/[-:]/g, "");

/** Keep only what a later version adds or changes. The server lays it over the ordinary site.
 * @param {string} later @param {string} site @param {string} moment */
export function addScheduled(later, site, moment) {
  const target = join(site, ".scheduled", folderOf(moment));
  assert.ok(!existsSync(target), "A scheduled version is packaged once");
  const next = files(later);
  // The server can only add and change pages, so a page may never disappear at a set moment.
  for (const name of files(site)) if (name.endsWith(".html") && !name.startsWith(".scheduled/")) assert.ok(next.includes(name), `The scheduled version lacks ${name}`);
  const changed = next.filter(name => !existsSync(join(site, name)) || !readFileSync(join(site, name)).equals(readFileSync(join(later, name))));
  assert.ok(changed.length, "A scheduled version must change the site");
  for (const name of changed) {
    mkdirSync(dirname(join(target, name)), { recursive: true });
    cpSync(join(later, name), join(target, name));
  }
  return changed;
}

/** Every later version in the package with the pages it adds or changes, oldest first. @param {string} site */
const versions = site => {
  const root = join(site, ".scheduled");
  return (existsSync(root) ? readdirSync(root).sort() : []).map(folder => ({ folder, root: join(root, folder) }));
};

/** Every post with a schedule, with the title of its Danish version if it has one. */
const scheduledVersions = () => {
  const danish = new Map(danishPosts(Infinity).map(post => [new URL(post.href).pathname, post.title]));
  return scheduledPosts().map(post => ({ ...post, danishTitle: danish.get(`/da/blog/${post.id}/`) }));
};

/** Journal links and their targets must be available together in each packaged version.
 * @param {string} site @param {string} root @param {string[]} base @param {string[]} own @param {string} label */
function checkWebsiteCheckLinks(site, root, base, own, label) {
  const siteOrigin = "https://devantler.tech";
  const checkTarget = new Set(["/websites/", "/da/websites/"]);
  const shown = new Map(base.map(name => [name, join(site, name)]));
  for (const name of own) shown.set(name, join(root, name));
  const checked = new Set();
  for (const [page, file] of shown) {
    if (!/^(?:da\/)?blog\/[^/]+\/index\.html$/.test(page)) continue;
    const nodes = all(parse(readFileSync(file, "utf8")));
    const articleUrl = `${siteOrigin}/${page.slice(0, -"index.html".length)}`;
    const expected = page.startsWith("da/") ? "/da/websites/" : "/websites/";
    for (const node of nodes) {
      if (node.tagName !== "a") continue;
      const destination = URL.parse(attr(node, "href") ?? "", articleUrl);
      if (destination?.hash !== "#check-title") continue;
      const path = destination.pathname.replace(/\/?$/, "/");
      if (!checkTarget.has(path)) continue;
      assert.equal(destination.origin + path, siteOrigin + expected, `${label}: ${page} links to the wrong website check`);
      if (checked.has(path)) continue;
      const target = shown.get(`${path.slice(1)}index.html`);
      assert.ok(target && all(parse(readFileSync(target, "utf8"))).some(node => attr(node, "id") === "check-title"),
        `${label}: ${page} links to a website check that is missing from ${path}`);
      checked.add(path);
    }
  }
}

/** Stop a package that shows a post before its time, or does not show it from then on.
 * @param {string} site @param {{id:string,title:string,cover:string,from:string,danishTitle?:string}[]} posts @param {number} at */
export function checkScheduled(site, posts, at) {
  const waiting = posts.filter(({ from }) => Date.parse(from) > at);
  const later = versions(site);
  const base = files(site).filter(name => !name.startsWith(".scheduled/"));
  for (const { id, from } of waiting) assert.ok(later.some(({ folder }) => folder === folderOf(from)), `No version for ${folderOf(from)}, when the post ${id} appears`);
  for (const { root, folder } of [{ folder: "", root: site }, ...later]) {
    const own = folder ? files(root) : base;
    const label = folder || "The ordinary site";
    checkWebsiteCheckLinks(site, root, base, own, label);
    for (const { id, title, cover, from, danishTitle } of waiting) {
      const pages = [`blog/${id}/index.html`, ...(danishTitle ? [`da/blog/${id}/index.html`] : [])];
      if (folder >= folderOf(from)) {
        for (const page of pages) assert.ok(own.includes(page), `${label} lacks the ${page.startsWith("da/") ? "Danish version of the " : ""}post ${id}`);
        if (danishTitle && folder === folderOf(from)) for (const name of ["sitemap-0.xml", "da/blog/index.html", "da/blog/rss.xml"]) {
          assert.ok(own.includes(name) && readFileSync(join(root, name)).includes(`/da/blog/${id}/`), `${label}: ${name} does not name the Danish version of the post ${id}`);
        }
        if (folder === folderOf(from)) for (const name of ["blog/index.html", "blog/rss.xml", "sitemap-0.xml"]) {
          assert.ok(own.includes(name) && readFileSync(join(root, name)).includes(id), `${label}: ${name} does not name the post ${id}`);
        }
        continue;
      }
      for (const name of own) {
        const body = readFileSync(join(root, name));
        for (const sign of [id, title, cover, ...(danishTitle ? [danishTitle] : [])]) assert.ok(!name.includes(sign) && !body.includes(sign), `${label} shows the post ${id} before its time: ${name} contains "${sign}"`);
      }
    }
  }
  return waiting.length;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [action, later, site, moment] = process.argv.slice(2);
  if (action === "moments") for (const value of scheduledMoments()) console.log(value);
  else if (action === "add" && later && site && moment) console.log(`Scheduled for ${moment}: ${addScheduled(later, site, moment).length} files`);
  else if (action === "check" && later && !site) console.log(`Hidden until their time: ${checkScheduled(later, scheduledVersions(), siteMoment())} posts`);
  else throw new Error("Use: moments | add <later build> <packaged site> <moment> | check <packaged site>");
}
