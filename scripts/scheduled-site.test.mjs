import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { addScheduled, checkScheduled, folderOf } from "./scheduled-site.mjs";
import { hiddenPages, visibleFile } from "./site-versions.mjs";

/** Build two small sites and run one check. */
function sites(before, after, check) {
  const root = mkdtempSync(join(tmpdir(), "scheduled-site-"));
  try {
    for (const [folder, files] of [["site", before], ["later", after]]) for (const [name, body] of Object.entries(files)) {
      mkdirSync(dirname(join(root, folder, name)), { recursive: true });
      writeFileSync(join(root, folder, name), body);
    }
    check(join(root, "site"), join(root, "later"));
  } finally { rmSync(root, { recursive: true }); }
}
const moment = "2027-01-01T09:00:00+01:00";

test("a scheduled version holds only what changes", () => {
  sites({ "index.html": "old", "same.css": "same" }, { "index.html": "new", "same.css": "same", "blog/post/index.html": "post" }, (site, later) => {
    assert.deepEqual(addScheduled(later, site, moment).sort(), ["blog/post/index.html", "index.html"]);
    assert.equal(folderOf(moment), "20270101T080000Z");
    assert.equal(readFileSync(join(site, ".scheduled/20270101T080000Z/index.html"), "utf8"), "new");
    assert.equal(readFileSync(join(site, "index.html"), "utf8"), "old", "the ordinary site stays as it was");
    assert.equal(existsSync(join(site, ".scheduled/20270101T080000Z/same.css")), false);
    // The next version is compared with the ordinary site, never with the one before.
    writeFileSync(join(later, "index.html"), "newest");
    assert.deepEqual(addScheduled(later, site, "2027-01-05T07:00:00+01:00").sort(), ["blog/post/index.html", "index.html"]);
    assert.throws(() => addScheduled(later, site, moment), /once/);
  });
});
test("the runtime tests follow the version that is visible", () => {
  sites({ "index.html": "old", "about/index.html": "x" }, { "index.html": "new", "about/index.html": "x", "blog/post/index.html": "post" }, (site, later) => {
    addScheduled(later, site, moment);
    const at = Date.parse(moment);
    const shown = (name, now) => readFileSync(visibleFile(site, name, now), "utf8");
    assert.deepEqual([shown("index.html", at - 1), shown("index.html", at), shown("about/index.html", at)], ["old", "new", "x"]);
    assert.deepEqual(hiddenPages(site, at - 1), ["/blog/post/"]);
    assert.deepEqual(hiddenPages(site, at), []);
  });
});
test("a scheduled version must change the site and may not drop a page", () => {
  sites({ "index.html": "old" }, { "index.html": "old" }, (site, later) => assert.throws(() => addScheduled(later, site, moment), /must change/));
  sites({ "index.html": "old", "about/index.html": "x" }, { "index.html": "new" }, (site, later) => assert.throws(() => addScheduled(later, site, moment), /lacks about/));
  sites({ "index.html": "old" }, { "index.html": "new" }, (site, later) => assert.throws(() => addScheduled(later, site, "tomorrow"), /Scheduled moment/));
});

const post = { id: "open-now", title: "We are open", cover: "journal-open", from: moment };
const before = Date.parse(moment) - 1;
const listed = { "blog/index.html": "open-now", "blog/rss.xml": "open-now", "sitemap-0.xml": "open-now" };
/** Pack one small site with a hidden post and check it. */
const packed = (check, ordinary = {}, later = {}) => sites({ "index.html": "old", ...ordinary }, { "index.html": "old", ...ordinary, ...listed, "blog/open-now/index.html": "We are open", "_astro/journal-open.webp": "x", ...later }, (site, next) => {
  addScheduled(next, site, moment);
  check(site);
});

test("a hidden post appears at its time and never before", () => {
  packed(site => {
    assert.equal(checkScheduled(site, [post], before), 1);
    assert.equal(checkScheduled(site, [post], before + 1), 0, "a post whose time has passed is an ordinary page");
  });
});
for (const [name, file, body] of [["its address", "sitemap-0.xml", "/blog/open-now/"], ["its title", "index.html", "<p>We are open</p>"], ["its cover", "_astro/journal-open.webp", "x"], ["its page", "blog/open-now/index.html", "x"]]) {
  test(`a package that shows ${name} too early is refused`, () => {
    packed(site => assert.throws(() => checkScheduled(site, [post], before), new RegExp(`The ordinary site shows the post open-now before its time: ${file}`)), { [file]: body });
  });
}
const danish = { ...post, danishTitle: "Bestille bagefter" };
const danishFiles = { "da/blog/open-now/index.html": "Bestille bagefter", "sitemap-0.xml": "/blog/open-now/ /da/blog/open-now/", "da/blog/index.html": "/da/blog/open-now/", "da/blog/rss.xml": "/da/blog/open-now/" };
const websiteCheck = '<h2 id="check-title">Website check</h2>';
const englishCheckLink = '<a href="https://devantler.tech/websites/#check-title">Website check</a>';
const danishCheckLink = '<a href="/da/websites/#check-title">Website check</a>';

test("each Journal link reaches the website check visible in its language", () => {
  packed(site => assert.equal(checkScheduled(site, [danish], before), 1),
    { "websites/index.html": websiteCheck, "da/websites/index.html": "Coming later" },
    { ...danishFiles, "blog/open-now/index.html": `We are open ${englishCheckLink}`,
      "da/blog/open-now/index.html": `Bestille bagefter ${danishCheckLink}`, "da/websites/index.html": websiteCheck });
});

test("a link to a website check that has not opened yet is refused", () => {
  packed(site => assert.throws(() => checkScheduled(site, [post], before), /links to a website check that is missing/),
    { "websites/index.html": "Coming later" }, { "blog/open-now/index.html": `We are open ${englishCheckLink}` });
});

test("a Danish post cannot send readers to the English website check", () => {
  packed(site => assert.throws(() => checkScheduled(site, [danish], before), /links to the wrong website check/),
    { "websites/index.html": websiteCheck, "da/websites/index.html": websiteCheck },
    { ...danishFiles, "da/blog/open-now/index.html": `Bestille bagefter ${englishCheckLink}` });
});

test("a Danish version follows the schedule of its English post", () => {
  packed(site => assert.equal(checkScheduled(site, [danish], before), 1), {}, danishFiles);
  packed(site => assert.throws(() => checkScheduled(site, [danish], before), /lacks the Danish version of the post open-now/));
  packed(site => assert.throws(() => checkScheduled(site, [danish], before), /sitemap-0\.xml does not name the Danish version/), {}, { ...danishFiles, "sitemap-0.xml": "/blog/open-now/" });
  packed(site => assert.throws(() => checkScheduled(site, [danish], before), /da\/blog\/rss\.xml does not name the Danish version/), {}, { ...danishFiles, "da/blog/rss.xml": "/blog/open-now/" });
  packed(site => assert.throws(() => checkScheduled(site, [danish], before), /The ordinary site shows the post open-now before its time: da\/index\.html/), { "da/index.html": "<p>Bestille bagefter</p>" }, danishFiles);
});
test("a version between now and the post may not show it either", () => {
  packed(site => {
    mkdirSync(join(site, ".scheduled/20261231T080000Z"), { recursive: true });
    writeFileSync(join(site, ".scheduled/20261231T080000Z/index.html"), "We are open");
    assert.throws(() => checkScheduled(site, [post], before - 1e9), /20261231T080000Z shows the post open-now before its time: index\.html/);
  });
});
for (const [name, file] of [["the Journal", "blog/index.html"], ["the feed", "blog/rss.xml"], ["the sitemap", "sitemap-0.xml"]]) {
  test(`a post that ${name} does not name at its time is refused`, () => {
    packed(site => assert.throws(() => checkScheduled(site, [post], before), new RegExp(`20270101T080000Z: ${file} does not name the post open-now`)), {}, { [file]: "nothing new" });
  });
}
test("a package without a version for the time of a post is refused", () => {
  packed(site => {
    rmSync(join(site, ".scheduled"), { recursive: true });
    assert.throws(() => checkScheduled(site, [post], before), /No version for 20270101T080000Z, when the post open-now appears/);
  });
  packed(site => {
    renameSync(join(site, ".scheduled/20270101T080000Z"), join(site, ".scheduled/20270105T060000Z"));
    assert.throws(() => checkScheduled(site, [post], before), /No version for 20270101T080000Z, when the post open-now appears/);
  });
});
test("a post without a page is refused, at its time and in every later version", () => {
  packed(site => {
    rmSync(join(site, ".scheduled/20270101T080000Z/blog/open-now"), { recursive: true });
    assert.throws(() => checkScheduled(site, [post], before), /20270101T080000Z lacks the post open-now/);
  });
  packed(site => {
    mkdirSync(join(site, ".scheduled/20270105T060000Z"));
    writeFileSync(join(site, ".scheduled/20270105T060000Z/index.html"), "next");
    assert.throws(() => checkScheduled(site, [post], before), /20270105T060000Z lacks the post open-now/);
  });
  sites({ "index.html": "old" }, {}, site => assert.equal(checkScheduled(site, [], before), 0));
});
