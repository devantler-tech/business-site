/** Read a packaged public site the way the server shows it at a given moment. No dependencies. */
import { existsSync, readdirSync } from "node:fs";
import path from "node:path";

/** The scheduled versions, oldest first, as [folder, moment]. @param {string} site @returns {[string, number][]} */
function versions(site) {
  const root = path.join(site, ".scheduled");
  if (!existsSync(root)) return [];
  return readdirSync(root).sort().map(name => {
    const parts = /^(\d{4})(\d\d)(\d\d)T(\d\d)(\d\d)(\d\d)Z$/.exec(name);
    if (!parts) throw new Error(`Unreadable scheduled version: ${name}`);
    const [year, month, day, hour, minute, second] = parts.slice(1).map(Number);
    return [path.join(root, name), Date.UTC(year, month - 1, day, hour, minute, second)];
  });
}

/** The packaged file behind an address right now. @param {string} site @param {string} name */
export function visibleFile(site, name, now = Date.now()) {
  // Every version lies directly over the ordinary site, so only the newest visible one counts.
  const current = versions(site).findLast(([, from]) => from <= now);
  const changed = current && path.join(current[0], name);
  return changed && existsSync(changed) ? changed : path.join(site, name);
}

/** Addresses that only a version nobody may see yet has. @param {string} site */
export function hiddenPages(site, now = Date.now()) {
  const current = versions(site).findLast(([, from]) => from <= now);
  return [...new Set(versions(site).filter(([, from]) => from > now).flatMap(([folder]) => readdirSync(folder, { recursive: true, encoding: "utf8" })
    .filter(name => name.endsWith("index.html") && !existsSync(path.join(site, name)) && !(current && existsSync(path.join(current[0], name))))
    .map(name => `/${name.slice(0, -"index.html".length)}`)))];
}
