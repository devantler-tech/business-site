import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { addScheduled, folderOf } from "./scheduled-site.mjs";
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
