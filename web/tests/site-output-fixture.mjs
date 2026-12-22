import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { parse } from "parse5";
import { statisticsReleased } from "../../scripts/visitor-privacy.mjs";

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
 * @param {string} tagName
 * @returns {import("parse5").DefaultTreeAdapterTypes.Element[]}
 */
export function elementsIn(node, tagName) {
  if ("tagName" in node && node.tagName === tagName) return [node];
  return "childNodes" in node ? node.childNodes.flatMap(child => elementsIn(child, tagName)) : [];
}

/** The local consent controller's emitted asset. */
export const consentController = /^\/_app\/immutable\/assets\/statistics-consent\.[A-Za-z0-9_-]+\.js$/;

/**
 * A business page's scripts without the statistics consent controller, which a business page
 * loads exactly once when statistics are released and never otherwise. The tracker itself is
 * never a page script: it waits inert in a <template> (scripts/visitor-privacy.mjs, check-statistics-output.mjs).
 * @template {{attrs?: {name: string, value: string}[]}} T @param {T[]} scripts
 */
export function withoutStatistics(scripts) {
  const controllers = scripts.filter(script => (script.attrs ?? []).some(attribute => attribute.name === "src" && consentController.test(attribute.value)));
  assert.equal(controllers.length, statisticsReleased() ? 1 : 0, "the consent controller loads once when statistics are released, never otherwise");
  return scripts.filter(script => !controllers.includes(script));
}

/** @param {string} html */
export function outputScripts(html) {
  return withoutStatistics(elementsIn(parse(html), "script"));
}
