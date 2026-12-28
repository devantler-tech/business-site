import assert from 'node:assert/strict';
import { globSync, readFileSync } from 'node:fs';
import { basename } from 'node:path';
import { test } from 'node:test';

// Twelve tests had not run for two months, and nothing said so (#1816).
test('a workflow, a package script or another script starts every test in scripts/', () => {
  const callers = globSync(['.github/workflows/*.yaml', 'package.json', 'web/package.json', 'scripts/*.sh'])
    // A mention in a comment starts nothing.
    .map(path => ({ path, text: readFileSync(path, 'utf8').replace(/^\s*#.*$/gm, '') }));
  const tests = globSync('scripts/*.test.*');
  assert.ok(tests.length > 0, 'The tests in scripts/ were not found');
  assert.deepEqual(tests.filter(file => !callers.some(({ path, text }) => path !== file && text.includes(basename(file)))), []);
});
