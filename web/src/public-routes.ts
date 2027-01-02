import { danishListPaths, danishPosts, journalPaths } from '../../src/data/journal.mjs'
import { readingPaths } from '../../src/data/journal-reading.mjs'
import { coachPageFrom, isVisible, websiteCheckFrom } from '../../src/data/schedule.mjs'
import { retiredGuidePaths } from './retired-guides.ts'
import { journalFeedPath } from '../../src/components/business/journal-config.js'

/** Independent, default-off business release settings remain strict. */
export function parseBooleanRelease (value: string | undefined): boolean {
  if (value === undefined || value === 'false') return false
  if (value === 'true') return true
  throw new Error('Business release setting must be true or false')
}

/** Pages that name the registered business follow the company-identity release. */
export const identityEntries = ['/company/', '/da/company/', '/privacy/', '/da/privacy/', '/terms/', '/da/terms/'] as const
const identityRoutes = ['/[[locale]]/company', '/[[locale]]/privacy', '/[[locale]]/terms']

/** The data processing agreement for hosting names the business and goes out with the revised offer (#912). */
export const processingAgreementEntries = ['/processing-agreement/', '/da/processing-agreement/'] as const
const processingAgreementRoute = '/[[locale]]/processing-agreement'

/** Both release settings must be on before the processing agreement exists. Both are parsed first, so an invalid value fails the build whatever the other one says. */
export function processingAgreementReleased (identity?: string, offer?: string): boolean {
  const identityReleased = parseBooleanRelease(identity); const offerReleased = parseBooleanRelease(offer)
  return identityReleased && offerReleased
}

export const integrationOfferEntries = ['/integrations/', '/da/integrations/'] as const
const integrationOfferRoute = '/[[locale]]/integrations'

export function integrationOfferReleased (identity?: string, integration?: string): boolean {
  const identityReleased = parseBooleanRelease(identity)
  const integrationReleased = parseBooleanRelease(integration)
  return identityReleased && integrationReleased
}

export const integrationExampleEntries = ['/integrations/example/', '/da/integrations/example/'] as const
const integrationExampleRoute = '/[[locale]]/integrations/example'

/** The example belongs to the integrations page, so it needs that one released too (#2290). */
export function integrationExampleReleased (identity?: string, integration?: string, example?: string): boolean {
  const exampleReleased = parseBooleanRelease(example)
  return integrationOfferReleased(identity, integration) && exampleReleased
}

export const webAppOfferEntries = ['/web-apps/', '/da/web-apps/'] as const
const webAppOfferRoute = '/[[locale]]/web-apps'

export function webAppOfferReleased (identity?: string, webApp?: string): boolean {
  const identityReleased = parseBooleanRelease(identity)
  const webAppReleased = parseBooleanRelease(webApp)
  return identityReleased && webAppReleased
}

export const websiteOfferEntries = ['/websites/', '/da/websites/'] as const
const websiteOfferRoute = '/[[locale]]/websites'

/** The page answers from the revised offer and its terms, so it needs those released too. */
export function websiteOfferReleased (identity?: string, offer?: string, website?: string): boolean {
  const agreementReleased = processingAgreementReleased(identity, offer)
  const websiteReleased = parseBooleanRelease(website)
  return agreementReleased && websiteReleased
}

export const websiteCheckEntries = ['/website-check/', '/da/website-check/'] as const
const websiteCheckRoute = '/[[locale]]/website-check'

/** The free check is part of the website offer, from its own moment on (#1990). */
export function websiteCheckReleased (identity?: string, offer?: string, website?: string, at?: number): boolean {
  return websiteOfferReleased(identity, offer, website) && isVisible(websiteCheckFrom, at)
}

export const coachPageEntries = ['/websites/coaches-and-therapists/', '/da/websites/coaches-and-therapists/'] as const
const coachPageRoute = '/[[locale]]/websites/coaches-and-therapists'

/** The page for coaches and therapists shows a real website, so it needs that case released too (#2067). */
export function coachPageReleased (identity?: string, offer?: string, website?: string, coachingCase?: string, at?: number): boolean {
  const caseReleased = parseBooleanRelease(coachingCase)
  return websiteOfferReleased(identity, offer, website) && caseReleased && isVisible(coachPageFrom, at)
}

export const hostingOfferEntries = ['/hosting/', '/da/hosting/'] as const
const hostingOfferRoute = '/[[locale]]/hosting'

/** Hosting for what an owner already has. It links to the website page and answers with it, so it needs that one released too (#2260). */
export function hostingOfferReleased (identity?: string, offer?: string, website?: string, hosting?: string): boolean {
  const hostingReleased = parseBooleanRelease(hosting)
  return websiteOfferReleased(identity, offer, website) && hostingReleased
}

/** Public proof of site ownership for IndexNow, never a secret. */
export const indexNowKey = 'devantler-tech-indexnow'
const indexNowRoute = `/${indexNowKey}.txt` as const

/** The Danish Journal, its articles and its feed appear once there are public Danish posts. */
const danishPostRoutes = ['/da/blog', '/da/blog/[slug]', journalFeedPath.da]

/** Svelte owns every public route in every build. */
export function frontendEntries (identity?: string, offer?: string, integration?: string, webApp?: string, indexNow?: string, website?: string, coachingCase?: string, hosting?: string, example?: string): Array<`/${string}`> {
  return [
    '/', '/da/', '/about/', '/da/about/', '/projects/', '/da/projects/',
    ...(parseBooleanRelease(identity) ? identityEntries : []),
    ...(processingAgreementReleased(identity, offer) ? processingAgreementEntries : []),
    ...(integrationOfferReleased(identity, integration) ? integrationOfferEntries : []),
    ...(integrationExampleReleased(identity, integration, example) ? integrationExampleEntries : []),
    ...(webAppOfferReleased(identity, webApp) ? webAppOfferEntries : []),
    ...(websiteOfferReleased(identity, offer, website) ? websiteOfferEntries : []),
    ...(websiteCheckReleased(identity, offer, website) ? websiteCheckEntries : []),
    ...(coachPageReleased(identity, offer, website, coachingCase) ? coachPageEntries : []),
    ...(hostingOfferReleased(identity, offer, website, hosting) ? hostingOfferEntries : []),
    ...(parseBooleanRelease(indexNow) ? [indexNowRoute] : []),
    '/projects/active/', '/projects/completed/', ...retiredGuidePaths, journalFeedPath.en,
    ...(danishPosts().length ? [journalFeedPath.da] : []),
    '/pdfs/nikolai-emil-damm-cv.pdf', '/pdfs/thesis.pdf', '/favicon.png', '/robots.txt', '/schemas/devantler-tech.schema.json',
    ...journalPaths() as Array<`/${string}`>, ...danishListPaths() as Array<`/${string}`>, ...readingPaths() as Array<`/${string}`>
  ]
}

/** Every public handler must have an emitted route; only unreleased business pages and Danish posts that nobody may see yet may be absent. */
export function checkUnseenRoutes (routes: string[], identity?: string, offer?: string, integration?: string, webApp?: string, indexNow?: string, website?: string, coachingCase?: string, hosting?: string, example?: string): void {
  const remaining = routes.filter(route => {
    if (route === processingAgreementRoute) return processingAgreementReleased(identity, offer)
    if (route === integrationOfferRoute) return integrationOfferReleased(identity, integration)
    if (route === integrationExampleRoute) return integrationExampleReleased(identity, integration, example)
    if (route === webAppOfferRoute) return webAppOfferReleased(identity, webApp)
    if (route === websiteOfferRoute) return websiteOfferReleased(identity, offer, website)
    if (route === websiteCheckRoute) return websiteCheckReleased(identity, offer, website)
    if (route === coachPageRoute) return coachPageReleased(identity, offer, website, coachingCase)
    if (route === hostingOfferRoute) return hostingOfferReleased(identity, offer, website, hosting)
    if (danishPostRoutes.includes(route)) return danishPosts().length > 0
    if (route === indexNowRoute) return parseBooleanRelease(indexNow)
    return !identityRoutes.includes(route) || parseBooleanRelease(identity)
  })
  if (remaining.length > 0) throw new Error(`Unexpected unrendered Svelte routes: ${routes.join(', ')}`)
}
