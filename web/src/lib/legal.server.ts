import { error } from '@sveltejs/kit'
import { FEATURE_COMPANY_IDENTITY, FEATURE_OFFER_COPY, FEATURE_PORTAL_PRIVACY } from '$app/env/private'
import type { Locale } from '../../../src/components/business/business-copy'
import { legalPage, type LegalKind, type LegalPage } from '../../../src/components/business/legal-copy'

// The privacy notice and customer terms name the registered business, so they
// follow the company-identity release exactly like the company page. The
// portal's privacy text is unreleased until the portal is activated.
interface LegalPageData { locale: Locale, kind: LegalKind, copy: LegalPage }

export function legalPageLoad (kind: LegalKind, locale: string | undefined): LegalPageData {
  if (!FEATURE_COMPANY_IDENTITY || (locale !== undefined && locale !== 'da')) error(404)
  const selected: 'en' | 'da' = locale === 'da' ? 'da' : 'en'
  return { locale: selected, kind, copy: legalPage(kind, selected, FEATURE_PORTAL_PRIVACY, FEATURE_OFFER_COPY) }
}
