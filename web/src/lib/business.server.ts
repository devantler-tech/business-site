import danish from 'virtual:journal-danish'
import { FEATURE_BOOKKEEPER_CASE_STUDY, FEATURE_COACHING_CASE_STUDY, FEATURE_COMPANY_IDENTITY, FEATURE_HOSTING_OFFER_PAGE, FEATURE_INTEGRATION_EXAMPLE, FEATURE_INTEGRATION_OFFER_PAGE, FEATURE_OFFER_COPY, FEATURE_PROJECT_PRICE_CLARITY, FEATURE_STATISTICS_QUESTION, FEATURE_VISITOR_STATISTICS, FEATURE_WEB_APP_OFFER_PAGE, FEATURE_WEBSITE_OFFER_PAGE, FEATURE_WORKSHOP_CASE_STUDY } from '$app/env/private'
import { companyFacts } from '../../../src/components/business/company-copy'
import {
  createBusinessCopy,
  guideOffers,
  launchSetupOf,
  linkedInUrl,
  netPrice,
  vatPriceMarker // betterleaks:allow -- a price label, read as a LinkedIn ID beside linkedInUrl
} from '../../../src/components/business/business-copy'
import { createClientCopy } from '../../../src/components/business/client-copy'
import type { Service } from '../../../src/components/business/service-navigation'
import { createSupportingCopy } from '../../../src/components/business/supporting-copy'
import { isVisible, launchOffered, netPricesFrom } from '../../../src/data/schedule.mjs'

const company = companyFacts()
const copy = createBusinessCopy(FEATURE_COMPANY_IDENTITY, FEATURE_OFFER_COPY)

export const business = {
  companyEnabled: FEATURE_COMPANY_IDENTITY,
  danishJournal: danish.length > 0,
  coachingCaseEnabled: FEATURE_COACHING_CASE_STUDY && FEATURE_COMPANY_IDENTITY,
  // Statistics run only beside the privacy notice that describes them, which follows company identity.
  statisticsEnabled: FEATURE_VISITOR_STATISTICS && FEATURE_COMPANY_IDENTITY,
  statisticsQuestion: FEATURE_STATISTICS_QUESTION && FEATURE_VISITOR_STATISTICS && FEATURE_COMPANY_IDENTITY,
  bookkeeperCaseEnabled: FEATURE_BOOKKEEPER_CASE_STUDY && FEATURE_COMPANY_IDENTITY,
  workshopCaseEnabled: FEATURE_WORKSHOP_CASE_STUDY && FEATURE_COMPANY_IDENTITY,
  integrationOfferEnabled: FEATURE_INTEGRATION_OFFER_PAGE && FEATURE_COMPANY_IDENTITY,
  integrationExampleEnabled: FEATURE_INTEGRATION_EXAMPLE && FEATURE_INTEGRATION_OFFER_PAGE && FEATURE_COMPANY_IDENTITY,
  webAppOfferEnabled: FEATURE_WEB_APP_OFFER_PAGE && FEATURE_COMPANY_IDENTITY,
  websiteOfferEnabled: FEATURE_WEBSITE_OFFER_PAGE && FEATURE_OFFER_COPY && FEATURE_COMPANY_IDENTITY,
  hostingOfferEnabled: FEATURE_HOSTING_OFFER_PAGE && FEATURE_WEBSITE_OFFER_PAGE && FEATURE_OFFER_COPY && FEATURE_COMPANY_IDENTITY,
  inquiryUrl: FEATURE_COMPANY_IDENTITY ? `mailto:${company.email}` : linkedInUrl,
  copy,
  client: createClientCopy(FEATURE_OFFER_COPY),
  supporting: createSupportingCopy(FEATURE_OFFER_COPY),
  offers: guideOffers(),
  vatMarker: (locale: 'en' | 'da') => vatPriceMarker(locale),
  /** What an offer's prices are without VAT, or nothing before their time. */
  netPrices: (locale: 'en' | 'da', { setup, monthly }: { setup: number, monthly: number }) => !isVisible(netPricesFrom) ? null : {
    setup: netPrice(locale, setup),
    launch: netPrice(locale, launchSetupOf(setup)),
    monthly: netPrice(locale, monthly, copy[locale].perMonth)
  },
  launchOffered: launchOffered(),
  normalPriceLabel: (locale: 'en' | 'da') => !launchOffered() ? copy[locale].fixedPriceLabel : FEATURE_PROJECT_PRICE_CLARITY ? copy[locale].regularPriceLabel : copy[locale].normalLabel,
  launchNote: (locale: 'en' | 'da') => FEATURE_PROJECT_PRICE_CLARITY ? `${copy[locale].noHostingPriceNote} ${copy[locale].launchNote}` : copy[locale].launchNote
}

// Only public, rendered footer data crosses the server boundary: the CVR and email.
// The phone number belongs only on the company page and terms. In particular,
// the postal address is read exclusively by the two company-page loaders.
interface BusinessFrame {
  identity: { cvr: typeof company.cvr, email: string } | null
  inquiryUrl: string
  statistics: boolean
  statisticsQuestion: boolean
  services: readonly Service[]
  allOffers: boolean
  danishJournal: boolean
  footer: { identity: string, note: string, registration: string, about: string, projects: string, contact: string }
}

export function businessFrame (locale: 'en' | 'da'): BusinessFrame {
  const t = business.copy[locale]
  return {
    identity: FEATURE_COMPANY_IDENTITY ? { cvr: company.cvr, email: company.email } : null,
    inquiryUrl: business.inquiryUrl,
    statistics: business.statisticsEnabled,
    statisticsQuestion: business.statisticsQuestion,
    services: [
      ...(business.websiteOfferEnabled ? ['websites' as const] : []),
      ...(business.webAppOfferEnabled ? ['web-apps' as const] : []),
      ...(business.integrationOfferEnabled ? ['integrations' as const] : []),
      ...(business.hostingOfferEnabled ? ['hosting' as const] : [])
    ],
    allOffers: business.websiteOfferEnabled && business.webAppOfferEnabled && business.integrationOfferEnabled,
    danishJournal: business.danishJournal,
    footer: {
      identity: t.footerIdentity,
      note: t.footer,
      registration: t.registrationType,
      about: t.aboutNav,
      projects: t.projectsNav,
      contact: t.contact
    }
  }
}
