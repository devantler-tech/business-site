import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { artifact, assertDownloads, assertServiceIndex, assertServiceSharing, assertSitemap, assertSharing } from "./discovery-output.mjs";

// cspell:words llms
const enabled = process.argv[2] === "enabled";
assert.ok(enabled || process.argv[2] === "disabled","Declare discovery enabled or disabled");
const candidate = artifact("web/build");
if (!enabled) {
  for (const path of candidate.keys()) assert.ok(!/^(?:pdfs\/|_astro\/|favicon\.png$|robots\.txt$|llms\.txt$|sitemap[^/]*\.xml$)/.test(path),`Disabled public discovery leaked ${path}`);
  console.log("Public discovery disabled: downloads, XML, robots, service index, favicon and sharing assets absent");
} else {
  const baseline = artifact(".generated/content");
  test("actual candidate independently retains the authoritative downloads", () => assertDownloads(candidate,baseline));
  test("actual candidate publishes the generated application schema at its public address", () => {
    const schema = readFileSync(new URL("../../server/internal/identity/application-file.schema.json", import.meta.url));
    assert.ok(candidate.get("schemas/devantler-tech.schema.json")?.equals(schema), "Published schema must match its generated source");
  });
  test("actual candidate discovers exactly its admitted canonical pages", () => { assertSitemap(candidate,baseline); });
  test("actual candidate provides a plain-text index of the admitted service pages", () => assertServiceIndex(candidate));
  test("actual candidate publishes the IndexNow ownership file only when enabled", () => {
    const published = candidate.get("devantler-tech-indexnow.txt")?.toString();
    assert.equal(published, process.env.FEATURE_INDEXNOW === "true" ? "devantler-tech-indexnow" : undefined);
  });
  test("actual candidate retains complete bilingual business sharing", () => assertSharing(candidate,baseline));
  test("actual candidate shows each service in the preview of its own pages", () => assertServiceSharing(candidate));
}
