import { error } from '@sveltejs/kit'
import { business } from '#lib/business.server.ts'
import { inquiryOf } from '#lib/offer-page.server.ts'
import { integrationCopy } from '../../../../../../src/components/business/integration-copy'
import { integrationExampleCopy } from '../../../../../../src/components/business/integration-example-copy'
import type { PageServerLoad } from './$types'

export const load: PageServerLoad = ({ params }) => {
  if (!business.integrationExampleEnabled || (params.locale !== undefined && params.locale !== 'da')) error(404)
  const locale: 'en' | 'da' = params.locale === 'da' ? 'da' : 'en'
  const copy = integrationExampleCopy[locale]
  const inquiry = inquiryOf(locale, { ...integrationCopy[locale], closingTitle: copy.realTitle })
  return {
    locale,
    copy,
    priceHref: `${locale === 'da' ? '/da' : ''}/integrations/#pricing-title`,
    inquiry: { ...inquiry, intro: copy.real }
  }
}
