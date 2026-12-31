import test from 'node:test'
import assert from 'node:assert/strict'
import { parseBooleanRelease, frontendEntries, checkUnseenRoutes, coachPageReleased, websiteCheckReleased } from '../src/public-routes.ts'
import { coachPageFrom, websiteCheckFrom } from '../../src/data/schedule.mjs'

void test('the integration offer follows its independent switch and company identity', () => {
  const route = '/[[locale]]/integrations'
  for (const [identity, integration] of [[undefined, undefined], ['true', undefined], ['true', 'false'], ['false', 'true']]) {
    assert.ok(!frontendEntries(identity, undefined, integration).some(path => path.endsWith('/integrations/')))
    assert.doesNotThrow(() => checkUnseenRoutes([route], identity, undefined, integration))
  }
  assert.deepEqual(frontendEntries('true', undefined, 'true').filter(path => path.endsWith('/integrations/')), ['/integrations/', '/da/integrations/'])
  assert.throws(() => checkUnseenRoutes([route], 'true', undefined, 'true'), /Unexpected/)
  assert.throws(() => frontendEntries('false', undefined, 'invalid'), /true or false/)
})

void test('the IndexNow ownership file follows only its own switch', () => {
  const route = '/devantler-tech-indexnow.txt'
  for (const value of [undefined, 'false']) {
    assert.ok(!frontendEntries('true', 'true', 'true', 'true', value).includes(route))
    assert.doesNotThrow(() => checkUnseenRoutes([route], 'true', 'true', 'true', 'true', value))
  }
  assert.ok(frontendEntries(undefined, undefined, undefined, undefined, 'true').includes(route))
  assert.throws(() => checkUnseenRoutes([route], undefined, undefined, undefined, undefined, 'true'), /Unexpected/)
  assert.throws(() => frontendEntries(undefined, undefined, undefined, undefined, 'invalid'), /true or false/)
})

void test('the web-app offer follows its independent switch and company identity', () => {
  const route = '/[[locale]]/web-apps'
  // Compare whole paths: a Journal tag page such as /blog/tags/web-apps/ is not the offer.
  const offers = ['/web-apps/', '/da/web-apps/', '/integrations/', '/da/integrations/']
  for (const [identity, webApp] of [[undefined, undefined], ['true', undefined], ['true', 'false'], ['false', 'true']]) {
    assert.ok(!frontendEntries(identity, undefined, 'true', webApp).some(path => path === '/web-apps/' || path === '/da/web-apps/'))
    assert.doesNotThrow(() => checkUnseenRoutes([route], identity, undefined, 'true', webApp))
  }
  assert.deepEqual(frontendEntries('true', undefined, undefined, 'true').filter(path => offers.includes(path)), ['/web-apps/', '/da/web-apps/'])
  assert.throws(() => checkUnseenRoutes([route], 'true', undefined, undefined, 'true'), /Unexpected/)
  assert.throws(() => frontendEntries('false', undefined, undefined, 'invalid'), /true or false/)
})

void test('the website offer needs its own switch, company identity and the revised offer it answers from', () => {
  const route = '/[[locale]]/websites'
  const pages = (identity?: string, offer?: string, website?: string): string[] =>
    frontendEntries(identity, offer, undefined, undefined, undefined, website).filter(path => path.endsWith('/websites/'))
  for (const [identity, offer, website] of [['true', 'true', undefined], ['true', 'true', 'false'], ['false', 'true', 'true'], ['true', 'false', 'true']]) {
    assert.deepEqual(pages(identity, offer, website), [])
    assert.doesNotThrow(() => { checkUnseenRoutes([route], identity, offer, undefined, undefined, undefined, website) })
  }
  assert.deepEqual(pages('true', 'true', 'true'), ['/websites/', '/da/websites/'])
  assert.throws(() => { checkUnseenRoutes([route], 'true', 'true', undefined, undefined, undefined, 'true') }, /Unexpected/)
  assert.throws(() => pages('false', undefined, 'invalid'), /true or false/)
})

void test('the page about the free check follows the website offer and its own moment', () => {
  const from = Date.parse(websiteCheckFrom)
  assert.equal(websiteCheckReleased('true', 'true', 'true', from - 1), false)
  assert.equal(websiteCheckReleased('true', 'true', 'true', from), true)
  assert.equal(websiteCheckReleased('true', 'true', 'false', from), false)
  assert.equal(websiteCheckReleased('false', 'true', 'true', from), false)
  assert.doesNotThrow(() => { checkUnseenRoutes(['/[[locale]]/website-check']) })
})

void test('the page for coaches follows the website offer, the example it shows and its own moment', () => {
  const from = Date.parse(coachPageFrom)
  assert.equal(coachPageReleased('true', 'true', 'true', 'true', from - 1), false)
  assert.equal(coachPageReleased('true', 'true', 'true', 'true', from), true)
  assert.equal(coachPageReleased('true', 'true', 'true', 'false', from), false)
  assert.equal(coachPageReleased('true', 'true', 'true', undefined, from), false)
  assert.equal(coachPageReleased('true', 'true', 'false', 'true', from), false)
  assert.equal(coachPageReleased('false', 'true', 'true', 'true', from), false)
  assert.throws(() => coachPageReleased('true', 'true', 'true', 'invalid', from), /true or false/)
  assert.doesNotThrow(() => { checkUnseenRoutes(['/[[locale]]/websites/coaches-and-therapists']) })
})

void test('the page about moving to our hosting is off by default and follows the website offer', () => {
  const route = '/[[locale]]/hosting'
  const pages = (identity?: string, offer?: string, website?: string, hosting?: string): string[] =>
    frontendEntries(identity, offer, undefined, undefined, undefined, website, undefined, hosting).filter(path => path.endsWith('/hosting/'))
  for (const [identity, offer, website, hosting] of [['true', 'true', 'true', undefined], ['true', 'true', 'true', 'false'], ['true', 'true', 'false', 'true'], ['true', 'false', 'true', 'true'], ['false', 'true', 'true', 'true']]) {
    assert.deepEqual(pages(identity, offer, website, hosting), [])
    assert.doesNotThrow(() => { checkUnseenRoutes([route], identity, offer, undefined, undefined, undefined, website, undefined, hosting) })
  }
  assert.deepEqual(pages('true', 'true', 'true', 'true'), ['/hosting/', '/da/hosting/'])
  assert.throws(() => { checkUnseenRoutes([route], 'true', 'true', undefined, undefined, undefined, 'true', undefined, 'true') }, /Unexpected/)
  assert.throws(() => pages('false', undefined, undefined, 'invalid'), /true or false/)
})

void test('the integration example is off by default and follows the integrations page', () => {
  const route = '/[[locale]]/integrations/example'
  const pages = (identity?: string, integration?: string, example?: string): string[] =>
    frontendEntries(identity, undefined, integration, undefined, undefined, undefined, undefined, undefined, example).filter(path => path.endsWith('/example/'))
  for (const [identity, integration, example] of [['true', 'true', undefined], ['true', 'true', 'false'], ['true', 'false', 'true'], ['false', 'true', 'true']]) {
    assert.deepEqual(pages(identity, integration, example), [])
    assert.doesNotThrow(() => { checkUnseenRoutes([route], identity, undefined, integration, undefined, undefined, undefined, undefined, undefined, example) })
  }
  assert.deepEqual(pages('true', 'true', 'true'), ['/integrations/example/', '/da/integrations/example/'])
  assert.throws(() => { checkUnseenRoutes([route], 'true', undefined, 'true', undefined, undefined, undefined, undefined, undefined, 'true') }, /Unexpected/)
  assert.throws(() => pages('false', undefined, 'invalid'), /true or false/)
})

void test('ordinary builds admit the complete public site with company identity separately controlled', () => {
  const routes = frontendEntries()
  for (const path of ['/', '/da/', '/about/', '/da/about/', '/projects/', '/da/projects/', '/blog/', '/blog/rss.xml', '/blog/welcome/', '/blog/authors/nikolai-emil-damm/', '/blog/tags/kubernetes/', '/agentic-engineering/', '/templates/', '/templates/gitops-tenant-template/', '/pdfs/nikolai-emil-damm-cv.pdf', '/pdfs/thesis.pdf', '/favicon.png', '/robots.txt']) assert.ok(routes.includes(path as `/${string}`))
  assert.ok(!routes.includes('/company/'))
  assert.ok(frontendEntries('true').includes('/company/'))
  assert.ok(frontendEntries('true').includes('/da/company/'))
  assert.ok(routes.includes('/schemas/devantler-tech.schema.json'))
  assert.equal(new Set(routes).size, routes.length)
})

void test('a missing public route fails the build while disabled company pages may remain absent', () => {
  assert.doesNotThrow(() => checkUnseenRoutes(['/[[locale]]/company']))
  for (const route of ['/[[locale]]', '/[[locale]]/about', '/[[locale]]/projects', '/blog/[[page]]', '/agentic-engineering', '/schemas/devantler-tech.schema.json', '/unreviewed']) assert.throws(() => checkUnseenRoutes([route]), /Unexpected/)
  assert.throws(() => checkUnseenRoutes(['/[[locale]]/company'], 'true'), /Unexpected/)
})

void test('business release flags reject ambiguous values', () => {
  assert.equal(parseBooleanRelease(undefined), false)
  assert.equal(parseBooleanRelease('false'), false)
  assert.equal(parseBooleanRelease('true'), true)
  for (const value of ['', '1', 'TRUE', ' true', 'false ']) assert.throws(() => parseBooleanRelease(value), /true or false/)
})
