import assert from 'node:assert/strict'
import test from 'node:test'
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { validatePublicPresentation } from '../public-selection.ts'

void test('the public build ignores retired switches and rejects unsupported presentation settings', () => {
  const directory = mkdtempSync(join(tmpdir(), 'public-profile-'))
  const retired = ['FEATURE_SVELTE_FRONTEND', 'FEATURE_CLIENT_PORTFOLIO', 'FEATURE_FEATURED_PORTFOLIO']
  const keys = [...retired, 'FEATURE_PREVIEW_BANNER']
  const previous = Object.fromEntries(keys.map(key => [key, process.env[key]]))
  try {
    for (const key of keys) Reflect.deleteProperty(process.env, key)
    assert.doesNotThrow(() => validatePublicPresentation(directory))
    writeFileSync(join(directory, '.env.production'), retired.map(key => `${key}=false\n`).join(''))
    assert.doesNotThrow(() => validatePublicPresentation(directory))
    for (const value of ['false', 'true', 'obsolete']) {
      for (const key of retired) process.env[key] = value
      assert.doesNotThrow(() => validatePublicPresentation(directory))
    }
    process.env.FEATURE_PREVIEW_BANNER = 'true'
    assert.throws(() => validatePublicPresentation(directory), /unsupported/)
  } finally {
    for (const key of keys) {
      if (previous[key] === undefined) Reflect.deleteProperty(process.env, key)
      else process.env[key] = previous[key]
    }
    rmSync(directory, { recursive: true })
  }
})
