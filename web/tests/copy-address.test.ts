import test from 'node:test'
import assert from 'node:assert/strict'
import { copyAddress } from '../src/lib/copy-address.js'

const control = (address?: string) => ({ dataset: { address, copied: 'Copied', failed: 'Select the address' }, disabled: false })

test('the address is copied and success is reported only afterwards', async () => {
  const button = control('someone@example.com')
  const status = { textContent: 'old' }
  let written = ''
  await copyAddress(button, status, { writeText: async value => { assert.equal(status.textContent, ''); assert.equal(button.disabled, true); written = value } })
  assert.equal(written, 'someone@example.com')
  assert.equal(status.textContent, 'Copied')
  assert.equal(button.disabled, false)
})

test('a refused copy tells the visitor what to do and never reports success', async () => {
  const button = control('someone@example.com')
  const status = { textContent: '' }
  await copyAddress(button, status, { writeText: async () => { throw new Error('denied') } })
  assert.equal(status.textContent, 'Select the address')
  assert.equal(button.disabled, false)
})

test('a missing address never clears the clipboard', async () => {
  const status = { textContent: '' }
  let writes = 0
  await copyAddress(control(), status, { writeText: async () => { writes++ } })
  assert.equal(writes, 0)
  assert.equal(status.textContent, 'Select the address')
})
