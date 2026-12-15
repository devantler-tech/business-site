import { error } from '@sveltejs/kit'
import type { Locale } from '../../../src/components/business/business-copy.ts'

interface LocaleRoute { params: { locale?: string } }

export function localizedPage <Data extends Record<string, unknown>> (read: (locale: Locale) => Data): (route: LocaleRoute) => Data {
  return ({ params }) => {
    if (params.locale !== undefined && params.locale !== 'da') error(404)
    return read(params.locale === 'da' ? 'da' : 'en')
  }
}
