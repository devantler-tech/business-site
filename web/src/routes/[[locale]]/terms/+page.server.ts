import { legalPageLoad } from '#lib/legal.server.ts'
import { guideOf } from '#lib/offer-page.server.ts'

export const load = ({ params }: { params: { locale?: string } }): ReturnType<typeof legalPageLoad> & { guide: ReturnType<typeof guideOf> } => {
  const page = legalPageLoad('terms', params.locale)
  return { ...page, guide: guideOf(page.locale, 'who-owns-the-website-you-pay-for') }
}
