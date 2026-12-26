/** Package the versions of the public site that become visible at a set moment. */
import assert from "node:assert/strict";
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { scheduledMoments } from "../src/data/journal.mjs";
import { parseMoment } from "../src/data/schedule.mjs";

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

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [action, later, site, moment] = process.argv.slice(2);
  if (action === "moments") for (const value of scheduledMoments()) console.log(value);
  else if (action === "add" && later && site && moment) console.log(`Scheduled for ${moment}: ${addScheduled(later, site, moment).length} files`);
  else throw new Error("Use: moments | add <later build> <packaged site> <moment>");
}
