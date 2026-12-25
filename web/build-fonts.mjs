// Writes the small Inter files that every page loads. The complete files in
// `@expo-google-fonts/inter` are about 340 kB each; these hold Western European
// letters, punctuation and arrows. `src/theme.css` states the same ranges and
// loads a complete file only when a page needs another letter.
//
// Run `node build-fonts.mjs` in `web/` after changing the ranges or the package.
import { readFile, writeFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import subsetFont from 'subset-font'

const ranges = [[0x20, 0x7e], [0xa0, 0xff], [0x152, 0x153], [0x2010, 0x2027], [0x2030, 0x203a], [0x20ac, 0x20ac], [0x2122, 0x2122], [0x2190, 0x2199], [0x2212, 0x2212]]

export const unicodeRange = ranges.map(([from, to]) => {
  const [first, last] = [from, to].map(point => point.toString(16).toUpperCase().padStart(4, '0'))
  return first === last ? `U+${first}` : `U+${first}-${last}`
}).join(', ')

export const fonts = ['400Regular', '600SemiBold'].map(name => ({
  source: new URL(`node_modules/@expo-google-fonts/inter/${name}/Inter_${name}.ttf`, import.meta.url),
  output: new URL(`src/fonts/inter-${name.slice(0, 3)}.woff2`, import.meta.url)
}))

/** @param {URL} source */
export async function webFont (source) {
  const text = ranges.flatMap(([from, to]) => Array.from({ length: to - from + 1 }, (_, i) => String.fromCodePoint(from + i))).join('')
  return await subsetFont(await readFile(source), text, { targetFormat: 'woff2' })
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  for (const { source, output } of fonts) await writeFile(output, await webFont(source))
}
