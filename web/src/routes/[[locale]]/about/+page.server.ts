import { localizedPage } from '#lib/localized-page.ts'
import { business } from '#lib/business.server.ts'

export const load = localizedPage(locale => {
  const t = business.supporting[locale]
  return {
    locale,
    about: {
      title: t.aboutTitle,
      description: t.aboutDescription,
      intro: t.aboutIntro,
      founderRole: t.founderRole,
      founderText: t.founderText,
      founderNote: t.founderNote,
      approachTitle: t.approachTitle,
      principles: t.principles,
      backgroundTitle: t.backgroundTitle,
      backgroundText: t.backgroundText,
      cv: t.cv,
      contact: t.contact
    }
  }
})
