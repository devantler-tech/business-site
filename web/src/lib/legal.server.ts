import { error } from '@sveltejs/kit'
import { FEATURE_COMPANY_IDENTITY, FEATURE_OFFER_COPY, FEATURE_PORTAL_PRIVACY, FEATURE_PORTAL_SIGN_UP, FEATURE_STATISTICS_QUESTION, FEATURE_VISITOR_STATISTICS } from '$app/env/private'
import { legalPage, type LegalKind, type LegalPage } from '../../../src/components/business/legal-copy'

// The privacy notice and customer terms name the registered business, so they
// follow the company-identity release exactly like the company page. The
// portal's privacy text is unreleased until the portal is activated. The data
// processing agreement for hosting goes out with the revised offer (#912, #891),
// so it also needs FEATURE_OFFER_COPY; without it the page does not exist and
// hosted checkout stays closed.
interface LegalPageData {
  locale: 'en' | 'da'
  kind: LegalKind
  copy: LegalPage
  statistics: boolean
}

export function legalPageLoad (kind: LegalKind, locale: string | undefined): LegalPageData {
  if (!FEATURE_COMPANY_IDENTITY || (kind === 'processing-agreement' && !FEATURE_OFFER_COPY) || (locale !== undefined && locale !== 'da')) error(404)
  const selected: 'en' | 'da' = locale === 'da' ? 'da' : 'en'
  return {
    locale: selected,
    kind,
    copy: legalPage(kind, selected, FEATURE_PORTAL_PRIVACY, FEATURE_OFFER_COPY, FEATURE_VISITOR_STATISTICS, FEATURE_STATISTICS_QUESTION, FEATURE_PORTAL_SIGN_UP),
    statistics: kind === 'privacy' && FEATURE_VISITOR_STATISTICS
  }
}
