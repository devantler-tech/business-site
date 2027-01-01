// cspell:words bingbot googlebot

/** @typedef {{ pattern: string, length: number, allow: boolean }} Rule */

/** @param {string} robots */
function readGroups(robots) {
  /** @type {Map<string, Rule[]>} */
  const groups = new Map();
  const agents = new Set();
  let hasRules = false;
  for (const line of robots.split(/\r?\n/u)) {
    const directive = /^([a-z-]+)\s*:\s*(.*)$/iu.exec(line.split("#", 1)[0].trim());
    if (!directive) continue;

    const field = directive[1].toLowerCase();
    const value = directive[2];
    if (field === "user-agent" && /^(?:\*|[a-z_-]+)$/iu.test(value)) {
      if (hasRules) agents.clear();
      hasRules = false;
      const agent = value.toLowerCase();
      if (!groups.has(agent)) groups.set(agent, []);
      agents.add(agent);
    } else if (agents.size && (field === "allow" || field === "disallow") && (!value || value.startsWith("/"))) {
      hasRules = true;
      if (!value) continue;

      // Offer routes are unescaped ASCII. Decode only unreserved characters in a rule.
      const pattern = value.replace(/%[\da-f]{2}/giu, encoded => {
        const character = String.fromCharCode(Number.parseInt(encoded.slice(1), 16));
        return /^[\w.~-]$/u.test(character) ? character : encoded;
      });
      const rule = { pattern, length: Buffer.byteLength(pattern), allow: field === "allow" };
      for (const agent of agents) groups.get(agent)?.push(rule);
    }
  }
  return groups;
}

/** @param {string} path @param {string} pattern */
function matchesPath(path, pattern) {
  const anchored = pattern.endsWith("$");
  const [prefix, ...parts] = (anchored ? pattern.slice(0, -1) : pattern).split("*");
  if (!path.startsWith(prefix)) return false;
  if (parts.length === 0) return !anchored || path === prefix;

  const suffix = anchored ? parts.pop() ?? "" : "";
  const limit = path.length - suffix.length;
  if (prefix.length > limit || !path.endsWith(suffix)) return false;
  let cursor = prefix.length;
  for (const part of parts) {
    const index = path.indexOf(part, cursor);
    if (index === -1 || index + part.length > limit) return false;
    cursor = index + part.length;
  }
  return true;
}

/** @param {string} path @param {Rule[]} rules */
function isBlocked(path, rules) {
  /** @type {Rule | undefined} */
  let winner;
  for (const rule of rules) {
    if (matchesPath(path, rule.pattern) &&
      (!winner || rule.length > winner.length || (rule.length === winner.length && rule.allow))) {
      winner = rule;
    }
  }
  return winner?.allow === false;
}

/** @param {string} robots @param {string[]} paths */
export function blockedOfferPaths(robots, paths) {
  const groups = readGroups(robots);
  // Check the fallback once, alongside the explicit groups that override it.
  return ["*", "googlebot", "bingbot"].flatMap(agent =>
    paths.filter(path => isBlocked(path, groups.get(agent) ?? [])).map(path => ({ agent, path })),
  );
}
