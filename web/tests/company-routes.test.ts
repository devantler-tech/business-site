import test from 'node:test'
import assert from 'node:assert/strict'
import { frontendEntries, checkUnseenRoutes, processingAgreementReleased } from '../src/public-routes.ts'

void test('enabled company identity admits both disclosure pages, never just one locale', () => {
  assert.deepEqual(frontendEntries('true').filter(path => path.endsWith('company/')), ['/company/', '/da/company/'])
})

void test('disabled company identity cannot emit disclosure routes', () => {
  for (const identity of [undefined, 'false']) {
    assert.deepEqual(frontendEntries(identity).filter(path => path.endsWith('company/')), [])
    assert.doesNotThrow(() => checkUnseenRoutes(['/[[locale]]/company'], identity))
  }
  assert.throws(() => checkUnseenRoutes(['/[[locale]]/company'], 'true'), /Unexpected/)
})

void test('privacy and terms pages follow the company identity release in both locales', () => {
  for (const kind of ['privacy', 'terms']) {
    assert.deepEqual(frontendEntries('true').filter(path => path.endsWith(`/${kind}/`)), [`/${kind}/`, `/da/${kind}/`])
    for (const identity of [undefined, 'false']) {
      assert.deepEqual(frontendEntries(identity).filter(path => path.endsWith(`/${kind}/`)), [])
      assert.doesNotThrow(() => checkUnseenRoutes([`/[[locale]]/${kind}`], identity))
    }
    assert.throws(() => checkUnseenRoutes([`/[[locale]]/${kind}`], 'true'), /Unexpected/)
  }
})

void test('the processing agreement for hosting exists only with company identity and the revised offer', () => {
  const route = '/[[locale]]/processing-agreement'
  const agreement = (identity?: string, offer?: string): string[] => frontendEntries(identity, offer).filter(path => path.endsWith('/processing-agreement/'))
  assert.deepEqual(agreement('true', 'true'), ['/processing-agreement/', '/da/processing-agreement/'])
  assert.equal(processingAgreementReleased('true', 'true'), true)
  assert.throws(() => checkUnseenRoutes([route], 'true', 'true'), /Unexpected/)
  for (const [identity, offer] of [[undefined, undefined], ['true', undefined], ['true', 'false'], [undefined, 'true'], ['false', 'true'], ['false', 'false']]) {
    assert.deepEqual(agreement(identity, offer), [], `identity ${String(identity)}, offer ${String(offer)} must not emit the agreement`)
    assert.equal(processingAgreementReleased(identity, offer), false)
    assert.doesNotThrow(() => checkUnseenRoutes([route], identity, offer))
  }
  // The company pages keep following company identity alone.
  assert.deepEqual(frontendEntries('true', 'false').filter(path => path.endsWith('/terms/')), ['/terms/', '/da/terms/'])
  for (const identity of [undefined, 'false', 'true']) {
    assert.throws(() => processingAgreementReleased(identity, 'ambiguous'), /true or false/, `identity ${String(identity)} still rejects an invalid offer flag`)
    assert.throws(() => processingAgreementReleased('ambiguous', identity), /true or false/, `offer ${String(identity)} still rejects an invalid identity flag`)
  }
})
