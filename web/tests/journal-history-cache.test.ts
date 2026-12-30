import assert from 'node:assert/strict'
import test from 'node:test'
import { execFileSync } from 'node:child_process'
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

test('fingerprinting asks Git for an article once per commit, and again after a new commit', () => {
  const temporary = mkdtempSync(join(tmpdir(), 'journal-history-'))
  try {
    const calls = join(temporary, 'calls')
    const head = join(temporary, 'head')
    // Git itself is replaced: the commit it names and the date it gives come from one file.
    writeFileSync(join(temporary, 'git'), `#!/bin/sh
echo "$2" >> '${calls}'
cat '${head}'
`)
    chmodSync(join(temporary, 'git'), 0o700)
    writeFileSync(head, 'first\n')
    const output = execFileSync(process.execPath, ['--input-type=module', '-e', `
      import { readFileSync, writeFileSync } from 'node:fs';
      const { readingFingerprint, readingPaths } = await import(process.argv[1]);
      const asked = () => readFileSync(${JSON.stringify(calls)}, 'utf8').trim().split('\\n').filter(call => call === 'log').length;
      const first = readingFingerprint();
      const once = asked();
      const same = readingFingerprint();
      const repeated = asked();
      writeFileSync(${JSON.stringify(head)}, 'second\\n');
      const moved = readingFingerprint();
      console.log(JSON.stringify({ articles: readingPaths().length, first, once, same, repeated, moved, all: asked() }));
    `, new URL('../../src/data/journal-reading.mjs', import.meta.url).href], {
      encoding: 'utf8',
      env: { ...process.env, PATH: `${temporary}:${process.env.PATH ?? ''}` }
    })
    const seen = JSON.parse(output) as { articles: number, first: string, once: number, same: string, repeated: number, moved: string, all: number }
    assert.ok(seen.articles > 0)
    assert.equal(seen.once, seen.articles, 'the first fingerprint reads the history of every article')
    assert.equal(seen.same, seen.first)
    assert.equal(seen.repeated, seen.once, 'the same commit is not read again')
    assert.notEqual(seen.moved, seen.first, 'a new commit changes the fingerprint')
    assert.equal(seen.all, 2 * seen.articles, 'a new commit is read in full')
    assert.match(readFileSync(calls, 'utf8'), /^rev-parse\nlog\n/)
  } finally { rmSync(temporary, { recursive: true }) }
})
