/** Shared public Journal identity; article metadata stays in the authored collection. */
export const journalConfig = {
  title: 'Devantler Tech Journal',
  postCount: 5,
  recentPostCount: 10,
  authors: {
    devantler: {
      name: 'Nikolai Emil Damm',
      title: 'Founder & developer, Devantler Tech',
      danishTitle: 'Stifter og udvikler, Devantler Tech',
      picture: '/author-avatar.png',
      url: 'https://github.com/devantler'
    }
  }
}
export const journalFeedPath = /** @type {const} */ ({ en: '/blog/rss.xml', da: '/da/blog/rss.xml' })
/** The words around an article, in the language of the article. */
export const journalReading = {
  en: {
    navigation: 'Journal navigation',
    articles: 'All articles',
    feed: 'Subscribe via RSS',
    contents: 'On this page',
    updated: 'Last updated:',
    section: 'Section titled',
    maker: { intro: 'Devantler Tech is my one-person software business in Denmark. I build', websites: 'websites', webApps: 'web apps', and: 'and', integrations: 'integrations', end: 'at a fixed price.' }
  },
  da: {
    navigation: 'Navigation i journalen',
    articles: 'Alle danske artikler',
    others: 'Flere artikler på engelsk',
    feed: 'Følg med via RSS',
    contents: 'På denne side',
    updated: 'Sidst opdateret:',
    section: 'Afsnittet',
    maker: { intro: 'Devantler Tech er min enkeltmandsvirksomhed på Fyn. Jeg laver', websites: 'hjemmesider', webApps: 'webapps', and: 'og', integrations: 'integrationer', end: 'til fast pris.' }
  }
}
export const journalIntro = 'Notes from building useful software. Ideas, decisions and practical lessons from the work behind Devantler Tech.'
/** The list of Danish posts, which are for people who consider buying. */
export const danishJournal = {
  title: 'Artikler om hjemmesider og software til virksomheder',
  heading: 'Journal',
  intro: 'Korte artikler til dig, der overvejer en hjemmeside, en webapp eller en integration: hvad du skal have klar, hvad der er nok, og hvad det kræver af dig.',
  list: 'Artikler'
}
export const journalDescription = 'Devantler Tech — a one-person software business building websites, apps and tools with public source code.'
