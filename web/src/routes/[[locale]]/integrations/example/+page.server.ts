import { error } from '@sveltejs/kit'
import { business } from '#lib/business.server.ts'
import { draftOf } from '#lib/offer-page.server.ts'
import { integrationCopy } from '../../../../../../src/components/business/integration-copy'
import { integrationExampleCopy } from '../../../../../../src/components/business/integration-example-copy'
import type { PageServerLoad } from './$types'

export const load: PageServerLoad = ({ params }) => {
  if (!business.integrationExampleEnabled || (params.locale !== undefined && params.locale !== 'da')) error(404)
  const locale: 'en' | 'da' = params.locale === 'da' ? 'da' : 'en'
  const { inquiryLabel, subject, questions } = integrationCopy[locale]
  return {
    locale,
    copy: integrationExampleCopy[locale],
    priceHref: `${locale === 'da' ? '/da' : ''}/integrations/#pricing-title`,
    inquiry: { href: draftOf(subject, questions), label: inquiryLabel }
  }
}
