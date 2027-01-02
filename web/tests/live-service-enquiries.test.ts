// cspell:words bingbot googlebot
import assert from 'node:assert/strict'
import test from 'node:test'
import { checkLiveServiceEnquiries, checkLiveServiceSharePreviews } from './check-live-service-enquiries.mjs'
import { serviceEnquiries } from './service-enquiries.mjs'

const expectedImage = `ghcr.io/devantler-tech/business-site@sha256:${'a'.repeat(64)}`
const olderImage = `ghcr.io/devantler-tech/business-site@sha256:${'b'.repeat(64)}`
const expectedWebsiteVersion = 'v4.5.6'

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

const englishHome = 'https://devantler.tech/'
const danishHome = `${englishHome}da/`
const site = { '@type': 'WebSite', name: 'Devantler Tech', url: englishHome }
const organization = { '@type': 'Organization', name: 'Devantler Tech' }
const schema = { '@context': 'https://schema.org' }
const jsonLd = (data: unknown): string => `<script type="application/ld+json">${JSON.stringify(data)}</script>`
const homepage = (url: string, ...scripts: string[]): string => {
  const links = url === danishHome
    ? '<a href="/da/websites/">Hjemmesider</a><a href="/da/web-apps/">Webapps</a><a href="/da/integrations/">Integrationer</a>'
    : '<a href="/websites/">Websites</a><a href="/web-apps/">Web apps</a><a href="/integrations/">Integrations</a>'
  return `<html><head><link rel="canonical" href="${url}">${scripts.join('')}</head>` +
    `<body><main><h1>Devantler Tech</h1><section>${links}</section></main></body></html>`
}
const directSite = jsonLd({ ...schema, ...site })
const siteGraph = jsonLd({ ...schema, '@graph': [organization, site] })
const meta = (property: string, content: string): string => `<meta property="${property}" content="${content}">`

const servicePages = Object.entries(serviceEnquiries).flatMap(([service, languages]) =>
  Object.entries(languages).map(([locale, offer]) => {
    const url = `https://devantler.tech/${locale === 'da' ? 'da/' : ''}${service}/`
    const image = `${englishHome}_app/immutable/assets/share-${service}-${locale}.D2e-x_Gy.jpeg`
    const languageSwitch = `<div class="languages" role="group" aria-label="${locale === 'da' ? 'Vælg sprog' : 'Choose language'}">` +
      `<a href="/${service}/" lang="en"${locale === 'en' ? ' aria-current="page"' : ''}>EN</a>` +
      '<span aria-hidden="true">/</span>' +
      `<a href="/da/${service}/" lang="da"${locale === 'da' ? ' aria-current="page"' : ''}>DA</a></div>`
    const markup = `<html lang="${locale}"><head><link rel="canonical" href="${url}">` +
      `<link rel="alternate" hreflang="en" href="https://devantler.tech/${service}/">` +
      `<link rel="alternate" hreflang="da" href="https://devantler.tech/da/${service}/">` +
      meta('og:title', `${offer.title} | Devantler Tech`) + meta('og:url', url) + meta('og:image', image) +
      `</head><body><div><header><div class="business-header container">${languageSwitch}</div></header><h1>${offer.title}</h1>` +
      `<a href="mailto:ned@devantler.tech?subject=${encodeURIComponent(offer.subject)}">Ask</a></div></body></html>`
    return { url, image, languageSwitch, markup }
  })
)
const pageIndex = new Map<string, string>([
  [englishHome, homepage(englishHome, directSite)],
  [danishHome, homepage(danishHome, siteGraph)],
  ...servicePages.map(({ url, markup }) => [url, markup] as const)
])
const imageURLs = new Set(servicePages.map(({ image }) => image))
const releaseMarker = (version: string): string => `<span class="release-version">${version}</span>`
const businessFooter = (...versions: string[]): string =>
  `<footer data-business-footer>${versions.map(releaseMarker).join('')}</footer>`
function offerResponse (url: string, footer = businessFooter(expectedWebsiteVersion)): Response {
  const page = servicePages.find(page => page.url === url)
  assert.ok(page, `Unexpected offer URL ${url}`)
  return new Response(page.markup.replace('</body>', `${footer}</body>`))
}
const robotsURL = `${englishHome}robots.txt`
const sitemapIndexURL = `${englishHome}sitemap-index.xml`
const sitemapURL = `${englishHome}sitemap-0.xml`
const discoveryURLs = [robotsURL, sitemapIndexURL, sitemapURL]
const robots = (rules = 'User-agent: *\r\nAllow: /'): string =>
  `${rules}\r\nSitemap: ${sitemapIndexURL} # public site\r\n`
const sitemapIndex = (url = sitemapURL): string =>
  `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>${url}</loc></sitemap></sitemapindex>`
const sitemap = (urls = [...pageIndex.keys()]): string =>
  `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">${urls.map(url => `<url><loc>${url}</loc></url>`).join('')}</urlset>`
const pageResponse = (url: string): Response => new Response(pageIndex.get(url))
const imageResponse = (body: BodyInit | null = null): Response => new Response(body, { headers: { 'Content-Type': 'image/jpeg' } })
function publicResponse (url: string): Response {
  switch (url) {
    case robotsURL: return new Response(robots())
    case sitemapIndexURL: return new Response(sitemapIndex())
    case sitemapURL: return new Response(sitemap())
    default: return imageURLs.has(url) ? imageResponse() : pageResponse(url)
  }
}

function assertDanishWebsiteFailure (result: Awaited<ReturnType<typeof checkLiveServiceEnquiries>>, error: string): void {
  assert.equal(result.status, 'failed')
  assert.equal(result.failures.length, 1)
  const [failure] = result.failures
  assert.ok(failure.startsWith('/da/websites/ ') && failure.includes(error), failure)
}

void test('checks sitemap discovery, both homepages, all six service routes and their share images for a complete rollout', async () => {
  const visited: string[] = []
  const discarded: string[] = []
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async (url, options) => {
    assert.equal(options.method, 'GET')
    assert.equal(options.redirect, 'manual')
    visited.push(url)
    if (imageURLs.has(url)) {
      return imageResponse(new ReadableStream({
        pull: controller => controller.close(),
        cancel: () => { discarded.push(url) }
      }, { highWaterMark: 0 }))
    }
    if (url === 'https://devantler.tech/websites/') {
      return new Response(pageIndex.get(url), { headers: { 'X-Robots-Tag': 'max-image-preview: none' } })
    }
    return publicResponse(url)
  })
  assert.deepEqual(result, { status: 'passed', failures: [] })
  assert.deepEqual(visited.filter(url => !imageURLs.has(url)), [...discoveryURLs, ...pageIndex.keys()])
  assert.equal(imageURLs.size, 6)
  assert.deepEqual(visited.filter(url => imageURLs.has(url)).sort(), [...imageURLs].sort())
  assert.deepEqual(discarded.sort(), [...imageURLs].sort())
})

void test('checks the share preview and image for all six offers on the expected hosted release', async () => {
  const visited: string[] = []
  const result = await checkLiveServiceSharePreviews(expectedWebsiteVersion, async (url, options) => {
    assert.equal(options.method, 'GET')
    assert.equal(options.redirect, 'manual')
    visited.push(url)
    return imageURLs.has(url) ? imageResponse() : offerResponse(url)
  })
  const paths = ['/websites/', '/da/websites/', '/web-apps/', '/da/web-apps/', '/integrations/', '/da/integrations/']
  assert.equal(result.status, 'passed')
  assert.deepEqual(result.failures, [])
  assert.deepEqual(result.checked.toSorted(), paths.toSorted())
  assert.deepEqual(visited.toSorted(), [...paths.map(path => new URL(path, englishHome).href), ...imageURLs].sort())
})

void test('rejects a prerelease tag before opening hosted offers', async () => {
  await assert.rejects(checkLiveServiceSharePreviews(`${expectedWebsiteVersion}-rc.1`, async () => {
    assert.fail('A prerelease tag must not open the public pages')
  }), /published website version/)
})

void test('requires one matching business-footer release before fetching an offer image', async t => {
  const staleOffer = servicePages.find(page => page.url === `${danishHome}websites/`)
  assert.ok(staleOffer)
  const expectedPaths = servicePages.filter(page => page !== staleOffer).map(({ url }) => new URL(url).pathname).sort()
  const expectedImages = [...imageURLs].filter(image => image !== staleOffer.image).sort()
  const cases = [
    { name: 'stale footer with a matching version outside it', footer: businessFooter('v4.5.5') + releaseMarker(expectedWebsiteVersion) },
    { name: 'no version in the business footer', footer: businessFooter() + releaseMarker(expectedWebsiteVersion) },
    { name: 'two matching versions in the business footer', footer: businessFooter(expectedWebsiteVersion, expectedWebsiteVersion) }
  ]
  for (const { name, footer } of cases) {
    await t.test(name, async () => {
      const visited: string[] = []
      const result = await checkLiveServiceSharePreviews(expectedWebsiteVersion, async url => {
        visited.push(url)
        return imageURLs.has(url) ? imageResponse() : offerResponse(url, url === staleOffer.url ? footer : undefined)
      })
      assertDanishWebsiteFailure(result, 'release')
      assert.deepEqual(result.checked.toSorted(), expectedPaths)
      assert.deepEqual(visited.filter(url => imageURLs.has(url)).sort(), expectedImages)
    })
  }
})

void test('checks robots.txt crawl rules with a valid offer sitemap', async t => {
  const cases = [
    {
      name: 'blocked offer',
      rules: 'User-agent: *\nAllow: /\nDisallow: /websites/',
      failures: ['/robots.txt blocks /websites/ for *']
    },
    {
      name: 'unrelated disallow',
      rules: 'User-agent: *\nDisallow: /private/',
      failures: []
    },
    {
      name: 'more specific allow',
      rules: 'User-agent: *\nAllow: /da/websites/\nDisallow: /da/websites',
      failures: []
    },
    {
      name: 'encoded unreserved characters and equivalent allow rules',
      rules: 'User-agent: *\nDisallow: /website%73/\nDisallow: /web-app%73/\nAllow: /web-apps/',
      failures: ['/robots.txt blocks /websites/ for *']
    },
    {
      name: 'case-insensitive bot groups with wildcard fallback',
      rules: 'User-agent: *\nDisallow: /websites/\n' +
        'User-agent: GOOGLEBOT\nDisallow: /da/websites/\n' +
        'User-agent: BiNgBoT\nDisallow: /web-apps/',
      failures: [
        '/robots.txt blocks /websites/ for *',
        '/robots.txt blocks /da/websites/ for googlebot',
        '/robots.txt blocks /web-apps/ for bingbot'
      ]
    },
    {
      name: 'repeated groups combine their rules',
      rules: 'User-agent: Googlebot\nDisallow: /da/integrations/\n\nUser-agent: googlebot\nDisallow: /web-apps/',
      failures: ['/robots.txt blocks /da/integrations/ for googlebot', '/robots.txt blocks /web-apps/ for googlebot']
    },
    {
      name: 'wildcard and end-of-path matches',
      rules: 'User-agent: *\nDisallow: /*/integrations/$\nDisallow: /websites$',
      failures: ['/robots.txt blocks /da/integrations/ for *']
    },
    {
      name: 'carriage returns delimit both groups and the sitemap declaration',
      rules: 'User-agent: *\rDisallow: /websites/',
      ending: '\r',
      failures: ['/robots.txt blocks /websites/ for *']
    }
  ]
  for (const { name, rules, failures, ending } of cases) {
    await t.test(name, async () => {
      const visited: string[] = []
      const content = ending === undefined ? robots(rules) : robots(rules).replace(/\r?\n/gu, ending)
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
        visited.push(url)
        return url === robotsURL ? new Response(content) : publicResponse(url)
      })
      assert.equal(result.status, failures.length > 0 ? 'failed' : 'passed')
      assert.deepEqual(result.failures.toSorted(), failures.toSorted())
      assert.deepEqual(visited.filter(url => !imageURLs.has(url)), [...discoveryURLs, ...pageIndex.keys()])
      assert.deepEqual(visited.filter(url => imageURLs.has(url)).sort(), [...imageURLs].sort())
    })
  }
})

void test('rejects broken sitemap discovery without fetching an unlisted or off-site sitemap', async t => {
  const cases = [
    { name: 'missing declaration', url: robotsURL, body: 'User-agent: *', failures: ['/robots.txt must advertise the public sitemap index'] },
    { name: 'off-site declaration', url: robotsURL, body: 'Sitemap: https://example.com/sitemap-index.xml', failures: ['/robots.txt must advertise the public sitemap index'] },
    { name: 'missing child', url: sitemapIndexURL, body: sitemapIndex(`${englishHome}other.xml`), failures: ['/sitemap-index.xml must list the public offer sitemap'] },
    { name: 'off-site child', url: sitemapIndexURL, body: sitemapIndex('https://example.com/sitemap-0.xml'), failures: ['/sitemap-index.xml must list the public offer sitemap'] }
  ]
  for (const { name, url, body, failures } of cases) {
    await t.test(name, async () => {
      const visited: string[] = []
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async page => {
        visited.push(page)
        return page === url ? new Response(body) : publicResponse(page)
      })
      assert.deepEqual(result, { status: 'failed', failures })
      const expectedDiscovery = url === robotsURL ? [robotsURL] : [robotsURL, sitemapIndexURL]
      assert.deepEqual(visited.filter(page => !imageURLs.has(page)), [...expectedDiscovery, ...pageIndex.keys()])
      assert.deepEqual(visited.filter(page => imageURLs.has(page)).sort(), [...imageURLs].sort())
    })
  }
})

void test('reports broken offer language controls even when alternate metadata is valid', async t => {
  const page = servicePages.find(page => page.url === `${danishHome}websites/`)
  assert.ok(page)
  const { languageSwitch } = page
  const englishLink = '<a href="/websites/" lang="en">EN</a>'
  const homepageLink = languageSwitch.replace('href="/websites/"', 'href="/"')
  const cases = [
    { name: 'missing control', replacement: '', error: 'header language control' },
    { name: 'other language homepage', replacement: homepageLink, error: 'en language link' },
    { name: 'off-site counterpart', replacement: languageSwitch.replace('href="/websites/"', 'href="https://example.org/websites/"'), error: 'en language link' },
    { name: 'invalid current marker', replacement: languageSwitch.replace('aria-current="page"', 'aria-current="false"'), error: 'current language' },
    { name: 'both languages marked current', replacement: languageSwitch.replace('lang="en"', 'lang="en" aria-current="page"'), error: 'current language' },
    { name: 'correct link outside the control', replacement: `${homepageLink}${englishLink}`, error: 'en language link' }
  ]
  for (const { name, replacement, error } of cases) {
    await t.test(name, async () => {
      const visited: string[] = []
      const markup = page.markup.replace(languageSwitch, replacement)
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
        visited.push(url)
        return url === page.url ? new Response(markup) : publicResponse(url)
      })
      assertDanishWebsiteFailure(result, error)
      assert.deepEqual(visited.filter(url => !imageURLs.has(url)), [...discoveryURLs, ...pageIndex.keys()])
    })
  }
})

void test('reports missing, duplicate and incorrect offer share metadata', async t => {
  const danishWebsite = servicePages.find(page => page.url === `${danishHome}websites/`)
  const englishWebsite = servicePages.find(page => page.url === `${englishHome}websites/`)
  const danishIntegration = servicePages.find(page => page.url === `${danishHome}integrations/`)
  assert.ok(danishWebsite !== undefined && englishWebsite !== undefined && danishIntegration !== undefined)
  const offOrigin = danishWebsite.image.replace(englishHome, 'https://example.org/')
  const otherImages = servicePages.filter(page => page !== danishWebsite).map(page => page.image).sort()
  const cases = [
    { name: 'missing title', property: 'og:title', replacement: '' },
    { name: 'duplicate title', property: 'og:title', replacement: '$&$&' },
    { name: 'different language title', property: 'og:title', replacement: meta('og:title', `${serviceEnquiries.websites.en.title} | Devantler Tech`) },
    { name: 'missing URL', property: 'og:url', replacement: '' },
    { name: 'duplicate URL', property: 'og:url', replacement: '$&$&' },
    { name: 'different canonical URL', property: 'og:url', replacement: meta('og:url', englishWebsite.url) },
    { name: 'missing image', property: 'og:image', replacement: '' },
    { name: 'duplicate image', property: 'og:image', replacement: '$&$&' },
    { name: 'different language image', property: 'og:image', replacement: meta('og:image', englishWebsite.image) },
    { name: 'different service image', property: 'og:image', replacement: meta('og:image', danishIntegration.image) },
    { name: 'off-origin image', property: 'og:image', replacement: meta('og:image', offOrigin) },
    { name: 'image with a query', property: 'og:image', replacement: meta('og:image', `${danishWebsite.image}?size=small`) }
  ]
  for (const { name, property, replacement } of cases) {
    await t.test(name, async () => {
      const visited: string[] = []
      const markup = danishWebsite.markup.replace(new RegExp(`<meta property="${property}" content="[^"]*">`, 'u'), replacement)
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
        visited.push(url)
        return url === danishWebsite.url ? new Response(markup) : publicResponse(url)
      })
      assertDanishWebsiteFailure(result, property)
      assert.deepEqual(visited.filter(url => !imageURLs.has(url)), [...discoveryURLs, ...pageIndex.keys()])
      assert.deepEqual(visited.filter(url => imageURLs.has(url)).sort(), otherImages)
    })
  }
})

void test('reports incorrect share image responses on the offer route', async t => {
  const page = servicePages.find(page => page.url === `${danishHome}websites/`)
  assert.ok(page)
  const cases = [
    { name: 'wrong media type', status: 200, type: 'text/html', error: 'image/jpeg' },
    { name: 'missing asset', status: 404, type: 'image/jpeg', error: 'HTTP 404' }
  ]
  for (const { name, status, type, error } of cases) {
    await t.test(name, async () => {
      let requested = false
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
        if (url !== page.image) return publicResponse(url)
        requested = true
        return new Response(null, { status, headers: { 'Content-Type': type } })
      })
      assert.ok(requested)
      assertDanishWebsiteFailure(result, error)
    })
  }
})

void test('reports live site-name regressions on their homepage', async t => {
  const cases = [
    { name: 'missing WebSite', url: englishHome, html: homepage(englishHome, jsonLd({ ...schema, ...organization })), error: 'one WebSite' },
    { name: 'invalid JSON-LD', url: danishHome, html: homepage(danishHome, siteGraph, '<script type="application/ld+json">{</script>'), error: 'valid JSON-LD' },
    { name: 'duplicate within a graph', url: danishHome, html: homepage(danishHome, jsonLd({ ...schema, '@graph': [site, site] })), error: 'one WebSite' },
    { name: 'duplicate across scripts', url: englishHome, html: homepage(englishHome, directSite, siteGraph), error: 'one WebSite' },
    { name: 'wrong name', url: danishHome, html: homepage(danishHome, jsonLd({ ...schema, '@graph': [{ ...site, name: 'Another site' }] })), error: 'site name' },
    { name: 'localized site root', url: danishHome, html: homepage(danishHome, jsonLd({ ...schema, ...site, url: danishHome })), error: 'site root URL' },
    { name: 'wrong canonical', url: danishHome, html: homepage(danishHome, siteGraph).replace(`href="${danishHome}"`, `href="${englishHome}"`), error: 'self-canonical URL' }
  ]
  for (const { name, url, html, error } of cases) {
    await t.test(name, async () => {
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async page =>
        page === url ? new Response(html) : publicResponse(page))
      assert.equal(result.status, 'failed')
      assert.equal(result.failures.length, 1)
      assert.ok(result.failures[0].startsWith(`${new URL(url).pathname} `), result.failures[0])
      assert.ok(result.failures[0].includes(error), result.failures[0])
    })
  }
})

void test('requires localized offer links in the homepage main content', async t => {
  const cases = [
    { name: 'missing link', home: englishHome, path: '/integrations/', replacement: '' },
    { name: 'wrong language', home: danishHome, path: '/da/websites/', replacement: '<a href="/websites/">Hjemmesider</a>' },
    {
      name: 'footer link only',
      home: englishHome,
      path: '/web-apps/',
      replacement: '',
      footer: '<footer><a href="/web-apps/">Web apps</a></footer>'
    },
    {
      name: 'off-origin link with the same path',
      home: danishHome,
      path: '/da/integrations/',
      replacement: '<a href="https://example.org/da/integrations/">Integrationer</a>'
    }
  ]
  for (const { name, home, path, replacement, footer = '' } of cases) {
    await t.test(name, async () => {
      const fixture = pageIndex.get(home)
      assert.ok(fixture !== undefined)
      const link = new RegExp(`<a href="${path}">[^<]+</a>`, 'u')
      assert.match(fixture, link)
      const html = fixture.replace(link, replacement).replace('</body>', `${footer}</body>`)
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
        if (url !== home) return publicResponse(url)
        return new Response(html)
      })
      assert.deepEqual(result, {
        status: 'failed',
        failures: [`${new URL(home).pathname} the homepage main content links to ${path}`]
      })
    })
  }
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
    if (!pageIndex.has(url)) return publicResponse(url)
    if (url.endsWith('/da/integrations/')) return new Response(null, { status: 404 })
    const html = pageIndex.get(url) ?? ''
    return new Response(url.endsWith('/da/websites/') ? html.replace(/subject=[^"]+/, 'subject=Wrong') : html)
  })
  assert.equal(result.status, 'failed')
  assert.equal(result.failures.length, 2)
  assert.ok(result.failures.some(failure => failure.startsWith('/da/websites/') && failure.includes('enquiry subject')))
  assert.ok(result.failures.some(failure => failure === '/da/integrations/ HTTP 404'))
})

void test('reports live homepage indexing regressions', async t => {
  const cases = [
    {
      name: 'Danish homepage blocked by robots.txt',
      url: robotsURL,
      body: robots('User-agent: Googlebot\nDisallow: /da/$'),
      failure: '/robots.txt blocks /da/ for googlebot'
    },
    {
      name: 'Danish homepage missing from the sitemap',
      url: sitemapURL,
      body: sitemap([...pageIndex.keys()].filter(page => page !== danishHome)),
      failure: '/da/ is missing from the sitemap'
    },
    {
      name: 'English homepage blocked by robots metadata',
      url: englishHome,
      body: homepage(englishHome, directSite).replace('</head>', '<meta name="Googlebot" content="index, NOINDEX"></head>'),
      failure: "/ the homepage's robots metadata allows indexing"
    },
    {
      name: 'Danish homepage blocked by X-Robots-Tag',
      url: danishHome,
      body: pageIndex.get(danishHome),
      init: { headers: { 'X-Robots-Tag': 'bingbot: none' } },
      failure: "/da/ the homepage's X-Robots-Tag allows indexing"
    }
  ]
  for (const { name, url, body, init, failure } of cases) {
    await t.test(name, async () => {
      const result = await checkLiveServiceEnquiries(expectedImage, deployment, async page =>
        page === url ? new Response(body, init) : publicResponse(page))
      assert.deepEqual(result, { status: 'failed', failures: [failure] })
    })
  }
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
    return publicResponse(url)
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
    url === sitemapURL ? new Response('<urlset><url>') : publicResponse(url)
  )
  assert.deepEqual(result, { status: 'failed', failures: ['/sitemap-0.xml the sitemap must be valid XML'] })
})

void test('returns pending when the serving image changes during the public checks', async () => {
  for (const home of [homepage(danishHome, siteGraph), homepage(danishHome)]) {
    let observations = 0
    const result = await checkLiveServiceEnquiries(expectedImage, () => deployment(observations++ === 0 ? expectedImage : olderImage),
      async url => url === danishHome ? new Response(home) : publicResponse(url))
    assert.deepEqual(result, { status: 'pending', failures: [] })
    assert.equal(observations, 2)
  }
})
