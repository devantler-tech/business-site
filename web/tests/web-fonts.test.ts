import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fonts, unicodeRange, webFont } from '../build-fonts.mjs'

test('each small font is what its script makes from the installed Inter files', async () => {
  for (const { source, output } of fonts) {
    const committed = await readFile(output)
    assert.ok(committed.equals(await webFont(source)), `run node build-fonts.mjs to update ${output.pathname}`)
    assert.equal(committed.subarray(0, 4).toString(), 'wOF2')
    assert.ok(committed.length < 40_000, `${output.pathname} is too large for every page`)
  }
})

test('the stylesheet states exactly the letters that the small fonts hold', async () => {
  const theme = await readFile(new URL('../src/theme.css', import.meta.url), 'utf8')
  const faces = theme.match(/@font-face \{[^}]*\}/g) ?? []
  const small = faces.filter(face => face.includes('.woff2'))
  assert.equal(small.length, fonts.length)
  for (const face of small) assert.ok(face.includes(`unicode-range: ${unicodeRange};`))
  for (const face of faces) assert.match(face, /unicode-range: /, 'a face without a range loads on every page')
})
