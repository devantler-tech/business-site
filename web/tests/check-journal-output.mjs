import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import { parse } from "parse5";
import { assertSameJournalCover } from "./journal-cover.mjs";
import { all, attr, hasClass } from "./markup.mjs";
import { withoutStatistics } from "./site-output-fixture.mjs";
import { danishListPaths, danishPosts, readJournal, journalArchives } from "../../src/data/journal.mjs";
import { danishJournal, journalConfig, journalReading } from "../../src/components/business/journal-config.js";
import { browseJournal } from "../../src/components/business/journal-pages.js";
import { parseFragment } from "parse5";
import { isDanish, readingPaths } from "../../src/data/journal-reading.mjs";

const enabled = process.argv[2] === "enabled";
assert.ok(enabled || process.argv[2] === "disabled");
const candidate = new URL("../build/", import.meta.url);
const posts = readJournal();
const archives = journalArchives(posts);
// Reading every article again for each page took longer than checking the pages.
const readings = readingPaths();
const danishList = danishListPaths().length > 0;
for (const locale of ["", "da/"]) {
  if (enabled) {
    const html = await readFile(new URL(`${locale}projects/index.html`, candidate), "utf8");
    assert.ok(!html.includes('href="https://devantler.tech/blog/"'), "Projects Journal action stays local");
  }
}
/** @typedef {import("./markup.mjs").MarkupNode} MarkupNode */
/** @param {MarkupNode} node @returns {MarkupNode[]} */
const children = node => node.childNodes ?? [];
/** @param {MarkupNode | undefined} node @returns {string} */
const text = node => { assert.ok(node); return (node.nodeName === "#text" ? node.value ?? "" : children(node).map(text).join(" ")).replace(/\s+/g, " ").trim(); };
/** @param {MarkupNode} node @param {string} name */
const find = (node, name) => all(node).find(item => hasClass(item, name));
/** @param {string | undefined} href */
const absolute = href => { assert.ok(href); return new URL(href, "https://devantler.tech").href; };
const paths = Array.from({length:Math.ceil(posts.length/journalConfig.postCount)},(_,index)=>index ? `blog/${index+1}/index.html` : "blog/index.html");
const archivePaths = archives.map(archive=>`${archive.path.slice(1)}index.html`);
assert.ok(archivePaths.length > 1, "the actual topic and author inventory must be read");
/** The Danish list shows exactly the visible Danish posts, newest first, and Danish pages lead to it. */
async function checkDanishList() {
  const danish = danishPosts();
  const home = await readFile(new URL("da/index.html", candidate), "utf8");
  assert.equal(home.includes('href="/da/blog/"'), danish.length > 0, "the Danish menu leads to the list only once it exists");
  if (!danish.length) return;
  const page = all(parse(await readFile(new URL("da/blog/index.html", candidate), "utf8")));
  assert.equal(attr(page.find(node => node.tagName === "html"), "lang"), "da");
  const cards = page.filter(node => hasClass(node, "sl-blog-preview"));
  assert.deepEqual(cards.map(card => [text(find(card, "sl-blog-preview-title")), absolute(attr(find(card, "sl-blog-preview-link"), "href")), text(find(card, "sl-blog-metadata-date")), text(find(card, "sl-blog-preview-excerpt"))]),
    danish.map(post => [post.title, post.href, post.dateLabel, post.description]), "the Danish list shows every visible Danish post, newest first");
  assert.equal(text(page.find(node => node.tagName === "title")), `${danishJournal.title} | Devantler Tech`);
  const languages = page.filter(node => node.tagName === "link" && attr(node, "hreflang")).map(node => [attr(node, "hreflang"), attr(node, "href")]);
  assert.deepEqual(languages, [["en", "https://devantler.tech/blog/"], ["da", "https://devantler.tech/da/blog/"], ["x-default", "https://devantler.tech/blog/"]], "the two lists name each other");
  assert.ok(page.some(node => node.tagName === "a" && attr(node, "href") === "/blog/" && text(node) === journalReading.da.others), "the Danish list leads on to the English posts");
  for (const post of danish) {
    const article = all(parse(await readFile(new URL(`${new URL(post.href).pathname.slice(1)}index.html`, candidate), "utf8")));
    assert.ok(article.some(node => node.tagName === "a" && attr(node, "href") === "/da/blog/" && text(node) === journalReading.da.articles), "a Danish post leads to the other Danish posts");
  }
}
const seen = new Set();
const covers = new Set();
const titles = new Set(), descriptions = new Set();
let count = 0;
for (const [index, path] of [...paths, ...archivePaths].entries()) {
  const mainArchive = index < paths.length;
  if (!enabled) {
    await assert.rejects(readFile(new URL(path, candidate)), { code: "ENOENT" });
    continue;
  }
  const archive = archives.find(archive=>`${archive.path.slice(1)}index.html`===path) ?? {posts:[],label:""};
  assert.ok(mainArchive || archive.posts.length, "authored filtered archive must not be empty");
  const expectedPosts = mainArchive ? posts.slice(index*journalConfig.postCount,(index+1)*journalConfig.postCount) : archive.posts;
  let html = "";
  await assert.doesNotReject(async () => { html = await readFile(new URL(path, candidate), "utf8"); }, `missing Journal candidate archive: ${path}`);
  const page = parse(html);
  const cards = all(page).filter(node => hasClass(node, "sl-blog-preview"));

  /** @param {MarkupNode} card */
  const metadata = card => ({
    title: text(find(card, "sl-blog-preview-title")),
    href: absolute(attr(find(card, "sl-blog-preview-link"), "href")),
    date: attr(find(card, "sl-blog-metadata-date"), "datetime"),
    dateLabel: text(find(card, "sl-blog-metadata-date")),
    excerpt: text(find(card, "sl-blog-preview-excerpt")),
    authors: all(card).filter(node => hasClass(node, "sl-blog-author")).map(node => [text(node), attr(node, "href")]),
    tags: all(card).filter(node => hasClass(node, "sl-blog-tag")).map(node => [text(node), absolute(attr(node, "href"))]),
  });
  assert.deepEqual(cards.map(metadata), expectedPosts.map(post=>({title:post.title,href:post.href,date:post.date,dateLabel:post.dateLabel,excerpt:text(parseFragment(post.excerpt)),authors:post.authors.map(author=>[author.name+" "+author.title,author.url]),tags:post.tags.map(tag=>[tag.label,tag.href])})), `complete authored archive metadata: ${path}`);
  assert.equal(attr(all(page).find(node => node.tagName === "html"), "lang"), "en");
  const canonical = `https://devantler.tech/${path.replace(/index\.html$/, "")}`;
  assert.equal(attr(all(page).find(node => node.tagName === "link" && attr(node, "rel") === "canonical"), "href"), canonical);
  const title = text(all(page).find(node => node.tagName === "title"));
  assert.ok(title.includes(mainArchive ? journalConfig.title : archive.label) && title.endsWith(" | Devantler Tech"), `the title names the list: ${path}`);
  const description = attr(all(page).find(node => node.tagName === "meta" && attr(node, "name") === "description"), "content") ?? "";
  if (!mainArchive) assert.ok(description.includes(archive.label), `the description says what is listed: ${path}`);
  assert.ok(!titles.has(title) && !descriptions.has(description), `another Journal list has the same title or description: ${path}`);
  titles.add(title); descriptions.add(description);
  const robots = all(page).filter(node => node.tagName === "meta" && attr(node, "name") === "robots").map(node => attr(node, "content"));
  assert.deepEqual(robots, path.startsWith("blog/tags/") && expectedPosts.length < 3 ? ["noindex"] : [], `only short tag lists stay out of search results: ${path}`);
  const socialDescriptions = all(page).filter(node => node.tagName === "meta" && attr(node, "property") === "og:description");
  assert.equal(socialDescriptions.length, 1, `exactly one social-sharing description required: ${path}`);
  assert.equal(attr(socialDescriptions[0], "content"), attr(all(page).find(node => node.tagName === "meta" && attr(node, "name") === "description"), "content"));
  assert.equal(html.includes("/da/blog/"), path === "blog/index.html" && danishList, "only the first page of the Journal names the list of Danish posts, and only once it exists");
  assert.ok(html.includes('href="/projects/"') && html.includes('href="/about/"') && html.includes(`href="${path === "blog/index.html" && danishList ? "/da/blog/" : "/da/"}"`));
  assert.ok(html.includes('href="/blog/rss.xml"'));
  assert.ok(html.includes('href="/blog/authors/nikolai-emil-damm/"'));
  for (const tag of all(page).filter(node => hasClass(node, "sl-blog-tag"))) {
    const href = attr(tag, "href");
    assert.ok(href);
    assert.ok(href.startsWith("/blog/tags/"), "topic choices stay inside the candidate");
    await readFile(new URL(`${href.slice(1)}index.html`, candidate));
  }
  const browse = browseJournal(posts);
  for (const section of all(page).filter(node=>hasClass(node,"browse-group"))) {
    const heading=text(children(section).find(node=>node.tagName==="h2"));
    const expected=heading==="Recent posts" ? browse.recent.map(post=>[post.title,post.href]) : browse.tags.map(tag=>[`${tag.label} (${tag.count})`,tag.href]);
    assert.deepEqual(all(section).filter(node=>node.tagName==="a").map(node=>[text(node),absolute(attr(node,"href"))]),expected.map(([label,href])=>[label,absolute(href)]),"complete native browse choices");
  }
  assert.equal(all(page).filter(node => hasClass(node, "browse-group")).length, 2);
  const pagination = find(page, "journal-pagination");
  if (mainArchive) {
    assert.ok(pagination, "native local pagination required, including first and last boundaries");
    const pageLinks = all(pagination).filter(node => node.tagName === "a").map(node => attr(node, "href"));
    if (index > 0) assert.ok(pageLinks.includes(index === 1 ? "/blog/" : `/blog/${index}/`));
    if (index < paths.length - 1) assert.ok(pageLinks.includes(`/blog/${index + 2}/`));
    assert.ok(pageLinks.every(href => href && /^\/blog\/(?:(?:[2-9]|[1-9]\d+)\/)?$/.test(href)));
  } else {
    assert.equal(pagination, undefined, "topic and author archives retain every matching post without truncation");
    assert.equal(text(all(page).find(node => node.tagName === "h1")), archive.label);
  }
  for (const [cardIndex, card] of cards.entries()) {
    assert.equal(attr(card, "role"), undefined);
    assert.equal(attr(card, "tabindex"), undefined);
    const destination = attr(find(card, "sl-blog-preview-link"), "href");
    assert.ok(destination);
    const articlePath = new URL(destination, "https://devantler.tech").pathname;
    assert.equal(destination, readings.includes(articlePath) ? articlePath : `https://devantler.tech${articlePath}`, "every admitted article stays local and each deferred article keeps its working published destination");
    if (mainArchive) {
      assert.ok(!seen.has(destination), "post omitted/duplicated across page boundaries");
      seen.add(destination);
    }
    const image = all(card).find(node => node.tagName === "img");
    const src = attr(image, "src");
    assert.ok(src);
    assertSameJournalCover(src, expectedPosts[cardIndex].cover);
    assert.match(src, /^\/_app\/immutable\/assets\//);
    if (mainArchive) {
      assert.ok(!covers.has(src), "each post retains a distinct optimized cover");
      covers.add(src);
    }
    await readFile(new URL(src.slice(1), candidate));
    assert.ok(all(card).some(node => node.tagName === "source" && attr(node, "type") === "image/avif"));
    for (const source of all(card).filter(node => node.tagName === "source")) {
      const srcset = attr(source, "srcset");
      assert.ok(srcset);
      for (const entry of srcset.split(",")) {
        const url = entry.trim().split(/\s+/)[0];
        assert.match(url, /^\/_app\/immutable\/assets\//);
        await readFile(new URL(url.slice(1), candidate));
      }
    }
    const titleLink = find(card, "sl-blog-preview-link");
    assert.ok(titleLink);
    for (let parent = titleLink.parentNode; parent; parent = parent.parentNode) {
      const tabIndex = attr(parent, "tabindex");
      const isSkipTarget = parent.tagName === "main" && attr(parent, "id") === "main" && tabIndex === "-1";
      assert.ok((tabIndex === undefined || isSkipTarget) && attr(parent, "role") !== "link", "native link cannot gain a duplicate focus/link ancestor");
    }
    if (mainArchive) count++;
  }
  const scripts = withoutStatistics(all(page).filter(node => node.tagName === "script"));
  const controllers = [
    /^\/_app\/immutable\/assets\/theme\.[A-Za-z0-9_-]+\.js$/,
    /^\/_app\/immutable\/assets\/journal-navigation\.[A-Za-z0-9_-]+\.js$/,
  ];
  assert.equal(scripts.length, controllers.length, "only the approved local controllers load");
  for (const controller of controllers) {
    const matches = scripts.filter(script => controller.test(attr(script, "src") ?? ""));
    assert.equal(matches.length, 1, "each approved controller loads once");
    const script = matches[0];
    const src = attr(script, "src");
    assert.ok(src);
    assert.equal(attr(script, "type"), src.endsWith(".mjs") ? "module" : undefined, "only the collector controller is a module");
    await readFile(new URL(src.slice(1), candidate));
  }
  assert.ok(!/sveltekit.start|PORTAL_|COMPANY_POSTAL_ADDRESS/.test(html));
}
if (enabled) {
  const dirs = await readdir(new URL("blog/", candidate), { withFileTypes: true });
  assert.deepEqual(dirs.filter(entry => entry.isDirectory()).map(entry => entry.name).sort(), [...paths.slice(1).map(path => path.split("/")[1]), "tags", "authors", ...readings.filter(path => !isDanish(path)).map(path => path.split("/")[2])].sort(), "only reviewed archives and every authored reading route enter the candidate");
  const danish = readings.filter(isDanish).map(path => path.split("/")[3]);
  if (danish.length) assert.deepEqual((await readdir(new URL("da/blog/", candidate))).sort(), [...danish, "__data.json", "index.html", "rss.xml"].sort(), "every visible Danish version enters the candidate, with its list and feed");
  else await assert.rejects(readdir(new URL("da/blog/", candidate)), { code: "ENOENT" }, "a Danish version stays out until its English post is visible");
  await checkDanishList();
  for (const kind of ["tags", "authors"]) {
    const actual = await readdir(new URL(`blog/${kind}/`, candidate));
    assert.deepEqual(actual.sort(), archivePaths.filter(path => path.startsWith(`blog/${kind}/`)).map(path => path.split("/")[2]).sort(), "the candidate may neither omit nor invent a filtered archive");
  }
  assert.ok(count > 0);
}
console.log(`Svelte Journal: ${enabled ? `${count} actual posts across ${paths.length} main and ${archivePaths.length} topic/author authored archives` : `${paths.length + archivePaths.length} archives absent`} verified`);
