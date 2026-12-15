import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { parse } from "parse5";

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

/** @param {string} html */
export function outputScripts(html) {
  return scriptsIn(parse(html));
}
