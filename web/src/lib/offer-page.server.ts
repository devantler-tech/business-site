import readings from 'virtual:journal-reading'
import { business } from '#lib/business.server.ts'
import { formatDkk, launchSetupOf } from '../../../src/components/business/business-copy'

export interface PublishedPrice {
  starting: string
  vatMarker: string
  normalLabel: string
  normal: string
  launchOffered: boolean
  launchLabel: string
  launch: string
  hostingLabel: string
  hosting: string
  hostingExcluded: string
  launchNote: string
}

/** Everything an offer page says about price and scope, read from the same offer as its homepage card. */
export function publishedOfferOf (locale: 'en' | 'da', id: 'website' | 'app'): { includes: readonly string[], boundary: string, price: PublishedPrice } {
  const t = business.copy[locale]
  const index = business.offers.findIndex(offer => offer.id === id)
  const { setup, monthly } = business.offers[index]
  const { includes, boundary } = t.offerCopy[index]
  return {
    includes,
    boundary,
    price: {
      starting: t.starting,
      vatMarker: business.vatMarker(locale),
      normalLabel: business.normalPriceLabel(locale),
      normal: formatDkk(locale, setup),
      launchOffered: business.launchOffered,
      launchLabel: t.launchLabel,
      launch: formatDkk(locale, launchSetupOf(setup)),
      hostingLabel: t.monthly,
      hosting: `${formatDkk(locale, monthly)} ${t.perMonth}`,
      hostingExcluded: t.hostingExcluded,
      launchNote: business.launchNote(locale)
    }
  }
}

/** The post that helps a buyer decide, in the page's language. It is missing until its time. */
export function guideOf (locale: 'en' | 'da', id: string): { href: string, title: string } | null {
  const path = `${locale === 'da' ? '/da' : ''}/blog/${id}/`
  const guide = readings?.find(reading => reading.path === path)
  return guide ? { href: guide.path, title: guide.title } : null
}

/** An email draft with its own subject, so enquiries from each page can be told apart. */
export function inquiryDraft (subject: string, questions: readonly string[]): string {
  return `${business.inquiryUrl}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(questions.join('\r\n\r\n'))}`
}
