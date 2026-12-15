import { localizedPage } from '#lib/localized-page.ts'
import { error } from '@sveltejs/kit'
import { FEATURE_COMPANY_IDENTITY } from '$app/env/private'
import { companyCopyFor, companyFacts } from '../../../../../src/components/business/company-copy'

export const load = localizedPage(locale => {
  if (!FEATURE_COMPANY_IDENTITY) error(404)
  return {
    locale, company: companyFacts(), copy: companyCopyFor()[locale]
  }
})
