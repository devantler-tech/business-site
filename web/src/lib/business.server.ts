import { FEATURE_COACHING_CASE_STUDY, FEATURE_COMPANY_IDENTITY, FEATURE_OFFER_COPY } from '$app/env/private'
import { companyFacts } from '../../../src/components/business/company-copy'
import { type Locale, createBusinessCopy, guideOffers, linkedInUrl, vatPriceMarker } from '../../../src/components/business/business-copy'
import { createClientCopy } from '../../../src/components/business/client-copy'
import { createSupportingCopy } from '../../../src/components/business/supporting-copy'

const company = companyFacts()

export const business = {
  companyEnabled: FEATURE_COMPANY_IDENTITY,
  coachingCaseEnabled: FEATURE_COACHING_CASE_STUDY && FEATURE_COMPANY_IDENTITY,
  inquiryUrl: FEATURE_COMPANY_IDENTITY ? `mailto:${company.email}` : linkedInUrl,
  copy: createBusinessCopy(FEATURE_COMPANY_IDENTITY, FEATURE_OFFER_COPY),
  client: createClientCopy(FEATURE_OFFER_COPY),
  supporting: createSupportingCopy(FEATURE_OFFER_COPY),
  offers: guideOffers(),
  vatMarker: (locale: 'en' | 'da') => vatPriceMarker(locale)
}

// Only public, rendered footer data crosses the server boundary: the CVR and email.
// The phone number belongs only on the company page and terms. In particular,
// the postal address is read exclusively by the two company-page loaders.
interface BusinessFrame {
  identity: { cvr: typeof company.cvr, email: string } | null
  inquiryUrl: string
  footer: { identity: string, note: string, registration: string, about: string, projects: string, contact: string }
}

export function businessFrame (locale: Locale): BusinessFrame {
  const t = business.copy[locale]
  return {
    identity: FEATURE_COMPANY_IDENTITY ? { cvr: company.cvr, email: company.email } : null,
    inquiryUrl: business.inquiryUrl,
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
