import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { parse } from "parse5";
import { statisticsReleased } from "../../scripts/visitor-privacy.mjs";
import { trackerAttributes } from "../../src/components/business/visitor-statistics.ts";

export const outputRoot = new URL("../build/", import.meta.url);

/** @param {string | undefined} mode */
export function outputEnabled(mode) {
  assert.ok(mode === "enabled" || mode === "disabled", "declare enabled or disabled output");
  return mode === "enabled";
}

/** @param {string} path @param {boolean} enabled @param {string} missingMessage */
export async function readOutputPage(path, enabled, missingMessage) {
  const file = new URL(path, outputRoot);
  if (!enabled) {
    await assert.rejects(readFile(file), { code: "ENOENT" });
    return null;
  }
  let html = "";
  await assert.doesNotReject(async () => { html = await readFile(file, "utf8"); }, missingMessage);
  return html;
}

/**
 * @param {import("parse5").DefaultTreeAdapterTypes.Node} node
 * @returns {import("parse5").DefaultTreeAdapterTypes.Element[]}
 */
function scriptsIn(node) {
  if ("tagName" in node && node.tagName === "script") return [node];
  return "childNodes" in node ? node.childNodes.flatMap(scriptsIn) : [];
}

/**
 * A business page's scripts without the statistics tracker, which loads exactly once when
 * statistics are released and never otherwise. scripts/visitor-privacy.mjs checks its attributes.
 * @template {{attrs?: {name: string, value: string}[]}} T @param {T[]} scripts
 */
export function withoutTracker(scripts) {
  const trackers = scripts.filter(script => (script.attrs ?? []).some(attribute => attribute.name === "src" && attribute.value === trackerAttributes.src));
  assert.equal(trackers.length, statisticsReleased() ? 1 : 0, "the statistics tracker loads once when statistics are released, never otherwise");
  return scripts.filter(script => !trackers.includes(script));
}

/** @param {string} html */
export function outputScripts(html) {
  return withoutTracker(scriptsIn(parse(html)));
}
