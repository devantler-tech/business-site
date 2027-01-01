import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

const reveal = readFileSync(new URL('../../src/components/business/project-reveal.js', import.meta.url), 'utf8')
const redirect = readFileSync(new URL('../src/lib/project-redirect.js', import.meta.url), 'utf8')

test('the actual bookmark controller opens disclosures on initial, changed and repeated fragments', () => {
  const details = { open: false }
  let scrolled = 0
  let changed = () => {}
  type LinkClick = { button: number; ctrlKey?: boolean; target: { closest: (selector: string) => { hash: string } } }
  let clicked: ((event: LinkClick) => void) | undefined
  const location = { hash: '#research%20detail' }
  runInNewContext(reveal, {
    location,
    document: { querySelectorAll: () => [], getElementById: (id: string) => id === 'research detail' ? { closest: (selector: string) => selector === 'details' ? details : null, scrollIntoView: () => { scrolled++ } } : null },
    window: {
      addEventListener: (name: string, action: (() => void) | ((event: LinkClick) => void)) => {
        if (name === 'hashchange') changed = action as () => void
        if (name === 'click') clicked = action
      }
    }
  })
  assert.equal(details.open, true)
  assert.equal(scrolled, 1)
  details.open = false
  location.hash = '#missing'
  changed()
  assert.equal(details.open, false)
  location.hash = '#%ZZ'
  assert.doesNotThrow(changed)
  location.hash = '#research%20detail'
  changed()
  assert.equal(details.open, true)
  assert.equal(scrolled, 2)

  details.open = false
  assert.ok(clicked)
  const target = { closest: (selector: string) => {
    assert.equal(selector, 'a[href^="#"]')
    return { hash: location.hash }
  } }
  clicked({ button: 0, ctrlKey: true, target })
  assert.equal(details.open, false, 'opening a new tab leaves this disclosure closed')
  clicked({ button: 0, target })
  assert.equal(details.open, true)
  assert.equal(scrolled, 3)
})

test('the language links keep an open case and drop every other fragment', () => {
  const links = [{ hash: '' }, { hash: '' }]
  const location = { hash: '#bookkeeper-integration' }
  let changed = () => {}
  const cases = ['as-coaching-og-vaner', 'bookkeeper-integration', 'workshop-web-app']
  runInNewContext(reveal, {
    location,
    document: {
      querySelectorAll: (selector: string) => { assert.equal(selector, '.languages a'); return links },
      getElementById: (id: string) => ['open-title', ...cases].includes(id) ? { closest: (selector: string) => selector === '[data-case]' && cases.includes(id) ? { id } : null } : null
    },
    window: { addEventListener: (name: string, action: () => void) => { if (name === 'hashchange') changed = action } }
  })
  assert.deepEqual(links.map(link => link.hash), ['bookkeeper-integration', 'bookkeeper-integration'], 'a shared case link sets both languages at once')
  for (const id of cases) {
    location.hash = `#${id}`
    changed()
    assert.deepEqual(links.map(link => link.hash), [id, id])
    for (const other of ['', '#open-title', '#missing', '#%ZZ']) {
      location.hash = other
      changed()
      assert.deepEqual(links.map(link => link.hash), ['', ''], `${other || 'no fragment'} opens the page itself`)
      location.hash = `#${id}`
      changed()
    }
  }
})

test('the actual legacy redirect retains incoming fragments and uses localized-page-independent fallbacks', () => {
  for (const fallback of ['#open-title', '#family-title']) {
    for (const hash of ['', '#-actions-', '#%EF%B8%8F-platform---']) {
      let destination = ''
      runInNewContext(redirect, {
        document: { currentScript: { dataset: { destination: '/projects/', fallback } } },
        location: { hash, replace: (value: string) => { destination = value } }
      })
      assert.equal(destination, '/projects/' + (hash || fallback))
    }
  }
})
