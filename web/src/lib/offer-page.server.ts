import { FEATURE_OFFER_COPY } from '$app/env/private'
import { paceHostingCopy } from '../../../src/components/business/addons'
import readings from 'virtual:journal-reading'
import { business } from '#lib/business.server.ts'
import { offerInquiryCopy } from '../../../src/components/business/offer-inquiry-copy'
import { formatDkk, launchSetupOf } from '../../../src/components/business/business-copy'
import { costFaq } from '../../../src/components/business/faq-copy'
import { isVisible, serviceAnswersFrom } from '../../../src/data/schedule.mjs'
import { serviceStructuredData, type ServicePage } from '../../../src/components/business/structured-data'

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
  hostingBasis?: string
  launchNote: string
  /** The same prices without VAT, once they are shown. */
  net: ReturnType<typeof business.netPrices>
}

/** Everything an offer page says about price and scope, read from the same offer as its homepage card. */
export function publishedOfferOf (locale: 'en' | 'da', id: 'website' | 'app' | 'service', page?: ServicePage) {
  const t = business.copy[locale]
  const index = business.offers.findIndex(offer => offer.id === id)
  const offer = business.offers[index]
  const { setup, monthly } = offer
  const { includes, boundary } = t.offerCopy[index]
  const launch = launchSetupOf(setup)
  const price: PublishedPrice = {
    starting: t.starting,
    vatMarker: business.vatMarker(locale),
    normalLabel: business.normalPriceLabel(locale),
    normal: formatDkk(locale, setup),
    launchOffered: business.launchOffered,
    launchLabel: t.launchLabel,
    launch: formatDkk(locale, launch),
    hostingLabel: t.monthly,
    hosting: `${formatDkk(locale, monthly)} ${t.perMonth}`,
    hostingExcluded: t.hostingExcluded,
    ...(FEATURE_OFFER_COPY && { hostingBasis: paceHostingCopy[locale].basis }),
    launchNote: business.launchNote(locale),
    net: business.netPrices(locale, offer)
  }
  return {
    includes,
    boundary,
    price,
    ...(page && { structuredData: serviceStructuredData({
      ...page,
      locale,
      project: { name: price.normalLabel, price: setup },
      hosting: { name: price.hostingLabel.replace(/:$/, ''), price: monthly },
      launch: price.launchOffered ? { name: price.launchLabel, price: launch, description: price.launchNote } : undefined
    }) })
  }
}

/** The answers about cost on the pages about web apps and integrations, or nothing before their time. */
export function costAnswersOf (locale: 'en' | 'da', id: 'app' | 'service'): ReturnType<typeof costFaq> | null {
  return isVisible(serviceAnswersFrom) ? costFaq(locale, id, business.launchOffered) : null
}

/** The post that helps a buyer decide, in the page's language. It is missing until its time. */
export function guideOf (locale: 'en' | 'da', id: string): { href: string, title: string } | null {
  const path = `${locale === 'da' ? '/da' : ''}/blog/${id}/`
  const guide = readings?.find(reading => reading.path === path)
  return guide ? { href: guide.path, title: guide.title } : null
}

export interface OfferInquiry {
  title: string
  intro: string
  questions: readonly string[]
  label: string
  href: string
  withoutApp: string
}

/** An email to me with a subject and questions in it. */
export function draftOf (subject: string, questions: readonly string[]): string {
  return `${business.inquiryUrl}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(questions.join('\r\n\r\n'))}`
}

/** The end of an offer page. The email draft has its own subject, so enquiries from each page can be told apart. */
export function inquiryOf (locale: 'en' | 'da', copy: { closingTitle: string, inquiryLabel: string, subject: string, questions: readonly string[] }): OfferInquiry {
  const { closingTitle: title, inquiryLabel: label, subject, questions } = copy
  const { intro, withoutApp } = offerInquiryCopy[locale]
  return {
    title,
    intro,
    questions,
    label,
    href: draftOf(subject, questions),
    withoutApp: withoutApp(business.inquiryUrl.replace('mailto:', ''))
  }
}
