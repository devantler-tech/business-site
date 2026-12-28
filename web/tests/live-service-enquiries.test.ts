// cspell:words bingbot googlebot
import assert from 'node:assert/strict'
import test from 'node:test'
import { checkLiveServiceEnquiries } from './check-live-service-enquiries.mjs'
import { serviceEnquiries } from './service-enquiries.mjs'

const expectedImage = `ghcr.io/devantler-tech/business-site@sha256:${'a'.repeat(64)}`
const olderImage = `ghcr.io/devantler-tech/business-site@sha256:${'b'.repeat(64)}`

const liveDeployment = {
  metadata: { generation: 4 },
  spec: { replicas: 2, template: { spec: { containers: [{ name: 'business-site', image: expectedImage }] } } },
  status: { observedGeneration: 4, replicas: 2, readyReplicas: 2, updatedReplicas: 2, availableReplicas: 2 }
}

function deployment (image = expectedImage): { items: [typeof liveDeployment] } {
  const item = structuredClone(liveDeployment)
  item.spec.template.spec.containers = [{ name: 'business-site', image }]
  return { items: [item] }
}

const pages = Object.entries(serviceEnquiries).flatMap(([service, languages]) =>
  Object.entries(languages).map(([locale, offer]) => {
    const url = `https://devantler.tech/${locale === 'da' ? 'da/' : ''}${service}/`
    const markup = `<html lang="${locale}"><head><link rel="canonical" href="${url}">` +
      `<link rel="alternate" hreflang="en" href="https://devantler.tech/${service}/">` +
      `<link rel="alternate" hreflang="da" href="https://devantler.tech/da/${service}/">` +
      `</head><body><h1>${offer.title}</h1>` +
      `<a href="mailto:ned@devantler.tech?subject=${encodeURIComponent(offer.subject)}">Ask</a></body></html>`
    return [url, markup] as const
  })
)
const pageIndex = new Map(pages)
const sitemapURL = 'https://devantler.tech/sitemap-0.xml'
const sitemap = (urls = [...pageIndex.keys()]): string =>
  `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">${urls.map(url => `<url><loc>${url}</loc></url>`).join('')}</urlset>`
const pageResponse = (url: string): Response => new Response(pageIndex.get(url))
const publicResponse = (url: string): Response => url === sitemapURL ? new Response(sitemap()) : pageResponse(url)

void test('checks only the public sitemap and six service routes for a complete rollout', async () => {
  const visited: string[] = []
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async (url, options) => {
    assert.equal(options.method, 'GET')
    assert.equal(options.redirect, 'manual')
    visited.push(url)
    if (url === 'https://devantler.tech/websites/') {
      return new Response(pageIndex.get(url), { headers: { 'X-Robots-Tag': 'max-image-preview: none' } })
    }
    return publicResponse(url)
  })
  assert.deepEqual(result, { status: 'passed', failures: [] })
  assert.deepEqual(visited, [sitemapURL, ...pageIndex.keys()])
})

void test('an older or incomplete rollout leaves the visitor check pending', async () => {
  const incomplete = deployment()
  incomplete.items[0].status.updatedReplicas = 1
  for (const getDeployment of [
    () => deployment(olderImage),
    () => incomplete,
    () => { throw new Error('Unavailable observer') }
  ]) {
    const result = await checkLiveServiceEnquiries(expectedImage, getDeployment, async () => {
      assert.fail('A pending release must not open the public pages')
    })
    assert.deepEqual(result, { status: 'pending', failures: [] })
  }
})

void test('reports a broken enquiry or failed offer by its public route', async () => {
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
    if (url === sitemapURL) return publicResponse(url)
    if (url.endsWith('/da/integrations/')) return new Response(null, { status: 404 })
    const html = pageIndex.get(url) ?? ''
    return new Response(url.endsWith('/da/websites/') ? html.replace(/subject=[^"]+/, 'subject=Wrong') : html)
  })
  assert.equal(result.status, 'failed')
  assert.equal(result.failures.length, 2)
  assert.ok(result.failures.some(failure => failure.startsWith('/da/websites/') && failure.includes('enquiry subject')))
  assert.ok(result.failures.some(failure => failure === '/da/integrations/ HTTP 404'))
})

void test('reports live search regressions even when all enquiry links work', async () => {
  const missingURL = 'https://devantler.tech/web-apps/'
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
    if (url === sitemapURL) {
      return new Response(sitemap([...pageIndex.keys()].filter(page => page !== missingURL)))
    }
    const html = pageIndex.get(url) ?? ''
    if (url.endsWith('/da/websites/')) {
      return new Response(html.replace('hreflang="en" href="https://devantler.tech/websites/"',
        'hreflang="en" href="https://devantler.tech/web-apps/"'))
    }
    if (url === 'https://devantler.tech/integrations/') {
      return new Response(html.replace('</head>', '<meta name="Googlebot" content="index, NOINDEX"></head>'))
    }
    if (url === 'https://devantler.tech/da/integrations/') {
      return new Response(html, { headers: { 'X-Robots-Tag': 'bingbot: none' } })
    }
    return pageResponse(url)
  })
  assert.equal(result.status, 'failed')
  assert.equal(result.failures.length, 4)
  assert.ok(result.failures.includes('/web-apps/ is missing from the sitemap'))
  assert.ok(result.failures.some(failure => failure.startsWith('/da/websites/ ') && failure.includes('language version')))
  assert.ok(result.failures.some(failure => failure.startsWith('/integrations/ ') && failure.includes('robots metadata')))
  assert.ok(result.failures.some(failure => failure.startsWith('/da/integrations/ ') && failure.includes('X-Robots-Tag')))
})

void test('fails when the public sitemap is malformed', async () => {
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url =>
    url === sitemapURL ? new Response('<urlset><url>') : pageResponse(url)
  )
  assert.deepEqual(result, { status: 'failed', failures: ['/sitemap-0.xml the sitemap must be valid XML'] })
})

void test('cannot claim success when the serving image changes during the public checks', async () => {
  let observations = 0
  const result = await checkLiveServiceEnquiries(expectedImage, () => deployment(observations++ === 0 ? expectedImage : olderImage),
    async url => publicResponse(url))
  assert.deepEqual(result, { status: 'pending', failures: [] })
  assert.equal(observations, 2)
})
