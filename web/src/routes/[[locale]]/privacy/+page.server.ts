import { legalPageLoad } from '#lib/legal.server.ts'

export const load = ({ params }: { params: { locale?: string } }): ReturnType<typeof legalPageLoad> => legalPageLoad('privacy', params.locale)
