import { defineConfig, loadEnv } from 'vite'
import { sveltekit } from '@sveltejs/kit/vite'
import adapter from '@sveltejs/adapter-static'
import { enhancedImages } from '@sveltejs/enhanced-img'
import { writeFileSync, mkdirSync } from 'node:fs'
import { dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { capturePublicArtifact } from '../scripts/public-build.mjs'
import { frontendEntries, checkUnseenRoutes } from './src/public-routes.ts'
import { danishPosts, readJournal, journalArchives } from '../src/data/journal.mjs'
import { readingPaths, readReadingReference } from '../src/data/journal-reading.mjs'
import { readJournalFeedReference } from '../src/data/journal-feed-reference.mjs'
import { danishJournalFeed } from '../src/data/danish-journal-feed.mjs'
import { readPublicDiscoveryReference } from '../src/data/public-discovery-reference.mjs'
import { writeDiscovery } from './discovery.mjs'
import { writeNotFoundPages } from './not-found.ts'

interface JournalAsset { filename: string, source: string }

function releaseSettings (mode: string): readonly [string | undefined, string | undefined, string | undefined, string | undefined, string | undefined, string | undefined, string | undefined, string | undefined, string | undefined] {
  const features = loadEnv(mode, process.cwd(), 'FEATURE_')
  return [features.FEATURE_COMPANY_IDENTITY, features.FEATURE_OFFER_COPY, features.FEATURE_INTEGRATION_OFFER_PAGE, features.FEATURE_WEB_APP_OFFER_PAGE, features.FEATURE_INDEXNOW, features.FEATURE_WEBSITE_OFFER_PAGE, features.FEATURE_COACHING_CASE_STUDY, features.FEATURE_HOSTING_OFFER_PAGE, features.FEATURE_INTEGRATION_EXAMPLE] as const
}

export default defineConfig(({ mode }) => ({
  build: { assetsInlineLimit: 0 },
  plugins: [
    {
      name: 'authored-journal',
      configureServer (server) {
        // The same closed asset inventory serves local development; never expose
        // the generated working directory or arbitrary repository files.
        const inventory = readReadingReference().assets as JournalAsset[]
        const assets = new Map(inventory.map(asset => [`/${asset.filename}`, asset]))
        server.middlewares.use((request, response, next) => {
          const asset = assets.get(new URL(request.url ?? '/', 'http://localhost').pathname)
          if (asset == null) return next()
          const type = asset.filename.endsWith('.css') ? 'text/css' : asset.filename.endsWith('.js') ? 'text/javascript' : asset.filename.endsWith('.png') ? 'image/png' : asset.filename.endsWith('.jpg') ? 'image/jpeg' : 'image/webp'
          response.setHeader('Content-Type', type)
          response.setHeader('Cache-Control', 'no-store')
          response.end(Buffer.from(asset.source, 'base64'))
        })
      },
      resolveId (id) { if (['virtual:journal', 'virtual:journal-archives', 'virtual:journal-danish', 'virtual:journal-covers', 'virtual:journal-reading', 'virtual:journal-feed', 'virtual:danish-journal-feed', 'virtual:business-sharing', 'virtual:public-discovery'].includes(id)) return `\0${id}` },
      load (id) {
        if (id === '\0virtual:business-sharing') return `export default ${JSON.stringify(readPublicDiscoveryReference().sharingImage)};`
        if (id === '\0virtual:public-discovery') return `export default ${JSON.stringify(readPublicDiscoveryReference().assets)};`
        if (id === '\0virtual:journal-feed') {
          const reference = readJournalFeedReference() as { xml: string, assets: unknown } | null
          return `export default ${JSON.stringify(reference === null ? null : { xml: reference.xml, assets: reference.assets })};`
        }
        if (id === '\0virtual:danish-journal-feed') return `export default ${JSON.stringify(danishJournalFeed(danishPosts()))};`
        if (id === '\0virtual:journal-covers') {
          // Only covers of posts in this build: a scheduled post's cover must not be published early.
          const covers = [...new Set(readJournal().map(post => post.cover))]
          const file = (name: string): string => fileURLToPath(new URL(`../src/assets/editorial/${name}`, import.meta.url))
          return `${covers.map((name, i) => `import cover${i} from ${JSON.stringify(`${file(name)}?enhanced&w=480;800;1200`)};`).join('\n')}\nexport default {${covers.map((name, i) => `${JSON.stringify(name)}: cover${i}`).join(', ')}};`
        }
        if (id === '\0virtual:journal-reading') {
          return `export default ${JSON.stringify(readReadingReference().readings)};`
        }
        if (id === '\0virtual:journal-danish') return `export default ${JSON.stringify(danishPosts().map(post => ({ ...post, href: new URL(post.href).pathname })))};`
        if (['\0virtual:journal', '\0virtual:journal-archives'].includes(id)) {
          const admitted = new Set(readingPaths())
          const posts = readJournal().map(post => ({
            ...post,
            href: admitted.has(new URL(post.href).pathname) ? new URL(post.href).pathname : post.href,
            tags: post.tags.map(tag => ({ ...tag, href: new URL(tag.href).pathname }))
          }))
          return `export default ${JSON.stringify(id === '\0virtual:journal' ? posts : journalArchives(posts))};`
        }
      }
    },
    enhancedImages(),
    sveltekit({
      adapter: {
        ...adapter(),
        async adapt (builder) {
          // These literal HTML/module dependencies are content assets, not
          // application imports. Populate the client directory before adaptation
          // so both framework preview and static publication serve the same closure.
          for (const asset of readReadingReference().assets as JournalAsset[]) {
            const file = `${builder.getClientDirectory()}/${asset.filename}`
            mkdirSync(dirname(file), { recursive: true })
            writeFileSync(file, Buffer.from(asset.source, 'base64'))
          }
          await adapter().adapt(builder)
          writeDiscovery('build')
          writeNotFoundPages('build')
          capturePublicArtifact('build', '../.generated/selected-public-artifact.json', process.env.SVELTE_PUBLIC_BUILD_NONCE)
        }
      },
      prerender: {
        entries: frontendEntries(...releaseSettings(mode)),
        crawl: false,
        handleUnseenRoutes: ({ routes }) =>
          checkUnseenRoutes(routes, ...releaseSettings(mode))
      }
    })
  ]
}))
