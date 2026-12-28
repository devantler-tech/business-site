import { businessFrame } from '#lib/business.server.ts'

export const load = (
  { params, route }: { params: { locale?: string }, route: { id: string | null } }
): { businessFrame: ReturnType<typeof businessFrame> } => ({
  businessFrame: businessFrame(params.locale === 'da' || (route.id?.startsWith('/da/') ?? false) ? 'da' : 'en')
})
