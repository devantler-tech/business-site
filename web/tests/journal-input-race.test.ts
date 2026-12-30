import assert from 'node:assert/strict'
import test from 'node:test'
import { execFileSync } from 'node:child_process'
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

test('fingerprinting reads the opened file, never a replacement after its inspection', () => {
  // Patch only this child's filesystem seam. Both implementations reach a real
  // path replacement: the old one after lstat, the repaired one after open.
  execFileSync(process.execPath, ['--input-type=module', '-e', String.raw`
    import assert from 'node:assert/strict';
    import fs from 'node:fs';
    import { tmpdir } from 'node:os';
    import { join } from 'node:path';
    import { syncBuiltinESMExports } from 'node:module';
    import { fileURLToPath } from 'node:url';
    const {readingFingerprint} = await import(process.argv[1]);
    const file = fileURLToPath(new URL('./.journal-race-' + process.pid + '.txt', process.argv[1]));
    const temporary = fs.mkdtempSync(join(tmpdir(), 'journal-race-'));
    const replacement = join(temporary, 'replacement.txt');
    let created = false;
    try {
      fs.writeFileSync(file, 'reviewed source bytes', {flag:'wx'});
      created = true;
      fs.writeFileSync(replacement, 'unreviewed replacement bytes');
      const before = readingFingerprint();
      let replaced = false;
      const replace = path => {
        if (path !== file || replaced) return;
        fs.unlinkSync(file);
        fs.symlinkSync(replacement, file);
        replaced = true;
      };
      const lstat = fs.lstatSync;
      const open = fs.openSync;
      fs.lstatSync = (...args) => { const result = lstat(...args); replace(args[0]); return result; };
      fs.openSync = (...args) => { const result = open(...args); replace(args[0]); return result; };
      syncBuiltinESMExports();
      const after = readingFingerprint();
      assert.ok(replaced, 'the race control must actually replace the input path');
      assert.equal(after, before, 'read the inspected file descriptor, not replacement bytes');
      assert.throws(() => readingFingerprint(), /ELOOP|Journal/, 'an already substituted symlink must be rejected');
    } finally {
      if (created) fs.unlinkSync(file);
      fs.rmSync(temporary, {recursive:true});
    }
  `, new URL('../../src/data/journal-reading.mjs', import.meta.url).href], { stdio: 'pipe' })
})

for (const swap of ['directory', 'symlink']) test(`fingerprinting fails closed when a read directory is replaced by a ${swap}`, () => {
  // Node lists directories by path, so the replacement happens while the opened
  // directory is being listed. The fingerprint must notice it rather than hash
  // entries from a tree it never opened.
  execFileSync(process.execPath, ['--input-type=module', '-e', String.raw`
    import assert from 'node:assert/strict';
    import fs from 'node:fs';
    import { join } from 'node:path';
    import { syncBuiltinESMExports } from 'node:module';
    import { fileURLToPath } from 'node:url';
    const [, module, swap] = process.argv;
    const {readingFingerprint} = await import(module);
    const directory = fileURLToPath(new URL('./.journal-race-dir-' + process.pid, module));
    const moved = directory + '.moved';
    const replacement = directory + '.replacement';
    try {
      fs.mkdirSync(directory);
      fs.writeFileSync(join(directory, 'reviewed.txt'), 'reviewed source bytes');
      fs.mkdirSync(replacement);
      fs.writeFileSync(join(replacement, 'unreviewed.txt'), 'unreviewed replacement bytes');
      readingFingerprint();
      let replaced = false;
      const readdir = fs.readdirSync;
      fs.readdirSync = (...args) => {
        if (args[0] === directory && !replaced) {
          fs.renameSync(directory, moved);
          if (swap === 'symlink') fs.symlinkSync(replacement, directory);
          else fs.renameSync(replacement, directory);
          replaced = true;
        }
        return readdir(...args);
      };
      syncBuiltinESMExports();
      assert.throws(() => readingFingerprint(), /Journal renderer input directory changed while it was read/);
      assert.ok(replaced, 'the race control must actually replace the input directory');
    } finally {
      for (const path of [directory, moved, replacement]) fs.rmSync(path, {recursive:true, force:true});
    }
  `, new URL('../../src/data/journal-reading.mjs', import.meta.url).href, swap], { stdio: 'pipe' })
})

// Kept in this file on purpose: the tests above change the source folder for a moment, and only the
// tests of one file wait for each other.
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
