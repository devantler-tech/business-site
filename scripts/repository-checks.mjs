// What the repository's own configuration tests share: its files and its command-line checkers.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { load } from 'js-yaml';

export const root = fileURLToPath(new URL('../', import.meta.url));

/** Parse one YAML file, named from the repository root. */
export const readYaml = path => load(readFileSync(join(root, path), 'utf8'));

/** Run a checker from the repository root; one that cannot start, or is stopped, is a failure. */
export function runChecker(command, args, input) {
  const result = spawnSync(command, args, { cwd: root, input, encoding: 'utf8', timeout: 30000 });
  assert.ifError(result.error);
  assert.equal(result.signal, null);
  return { status: result.status, output: result.stdout + result.stderr };
}
