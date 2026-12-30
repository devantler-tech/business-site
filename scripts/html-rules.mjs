// Check HTML files with the pinned HTMLHint library and .htmlhintrc.
// HTMLHint's own command line needs an older glob, which has open security notices.
// The library does not load it.
// Usage: node scripts/html-rules.mjs <file>...
import { readFileSync } from 'node:fs';
import htmlhint from 'htmlhint';

const files = process.argv.slice(2);
if (files.length === 0) {
  console.error('html-rules: name at least one file.');
  process.exit(2);
}
const rules = JSON.parse(readFileSync(new URL('../.htmlhintrc', import.meta.url), 'utf8'));
let found = 0;
for (const file of files) {
  const hints = htmlhint.HTMLHint.verify(readFileSync(file, 'utf8'), rules);
  if (hints.length === 0) continue;
  found += hints.length;
  console.log(`${file}\n${htmlhint.HTMLHint.format(hints).join('\n')}`);
}
console.log(`Scanned ${files.length} files, found ${found} errors.`);
process.exitCode = found > 0 ? 1 : 0;
