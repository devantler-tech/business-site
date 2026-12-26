import type { Locale } from './business-copy.ts';

// Visitor statistics through the platform's self-hosted Umami, counted only after a visitor
// says yes. The production template enables FEATURE_VISITOR_STATISTICS, which defaults to off.
//
// Before a yes the page loads no tracker and sends nothing: the tracker element sits inert in
// a <template>, and statistics-consent.js copies it into the page only after a yes.

/**
 * The tracker element, attribute for attribute. The platform declares the website
 * (k8s/bases/infrastructure/umami/configuration/website-devantler-tech.yaml). Only
 * devantler.tech is counted, Do Not Track is honoured, and query strings and fragments
 * are never sent.
 */
export const trackerAttributes = {
  src: 'https://analytics.platform.devantler.tech/script.js',
  'data-website-id': '2f8d150e-c6f0-4a90-ab77-431c9ef9dc59',
  'data-domains': 'devantler.tech',
  'data-do-not-track': 'true',
  'data-exclude-search': 'true',
  'data-exclude-hash': 'true',
  'data-before-send': 'devantlerStatisticsBeforeSend',
} as const;

/** Click events, one per way a visitor can start a conversation or sign in. The tracker sends them only after a yes. */
export const statisticsEvents = {
  email: 'contact-email',
  contact: 'contact-start',
  linkedIn: 'contact-linkedin',
  offer: 'contact-offer',
  otherRequest: 'contact-other-request',
  login: 'portal-login',
} as const;

export type StatisticsEvent = (typeof statisticsEvents)[keyof typeof statisticsEvents];

/** A link's click-event attributes, or none while statistics are off. */
export function statisticsEvent(enabled: boolean, name: StatisticsEvent, data: Record<string, string> = {}): Record<string, string> {
  if (!enabled) return {};
  return { 'data-umami-event': name, ...Object.fromEntries(Object.entries(data).map(([key, value]) => [`data-umami-event-${key}`, value])) };
}

/** How long extended statistics are kept and how long the site's answer remains valid. */
export const statisticsRetentionMonths = 12;

/**
 * The one browser-storage entry: the answer ("yes" or "no") and the day it was given. The
 * answer expires after statisticsRetentionMonths. statistics-consent.js repeats both
 * values, and a test keeps them equal.
 */
export const consentStorageKey = 'devantler-statistics-consent';

/** The question, its two equal answers and the footer link that reopens it. */
export const statisticsConsentCopy = {
  en: {
    title: 'Extended visitor statistics',
    text: 'Allow Umami to use your IP address and browser details to measure page views and clicks on contact and sign-in links? You can change your choice at any time.',
    more: 'Read more in the privacy notice',
    yes: 'Yes',
    no: 'No',
    close: 'Close',
    settings: 'Visitor statistics',
    status: { yes: 'Extended visitor statistics are on.', no: 'Extended visitor statistics are off.', none: 'Extended visitor statistics are off until you opt in.', dnt: 'Do Not Track is on. Extended visitor statistics are off.' },
  },
  da: {
    title: 'Udvidet besøgsstatistik',
    text: 'Må Umami bruge din IP-adresse og dine browseroplysninger til at måle sidevisninger og klik på kontakt- og loginlinks? Du kan altid ændre dit valg.',
    more: 'Læs mere i privatlivspolitikken',
    yes: 'Ja',
    no: 'Nej',
    close: 'Luk',
    settings: 'Besøgsstatistik',
    status: { yes: 'Udvidet besøgsstatistik er slået til.', no: 'Udvidet besøgsstatistik er slået fra.', none: 'Udvidet besøgsstatistik er slået fra, indtil du vælger det til.', dnt: 'Do Not Track er slået til. Udvidet besøgsstatistik er slået fra.' },
  },
} as const satisfies Record<Locale, { title: string; text: string; more: string; yes: string; no: string; close: string; settings: string; status: Record<'yes' | 'no' | 'none' | 'dnt', string> }>;

/**
 * The privacy notice's account of the statistics: a storage paragraph and a section of their own.
 * storageWhenAsked replaces storage once FEATURE_STATISTICS_QUESTION (default off) asks visitors on the page.
 */
export const visitorStatisticsNotice = {
  en: {
    storage: `If you make a choice about extended visitor statistics, your browser saves the choice and its date under the name ${consentStorageKey} for ${statisticsRetentionMonths} months. If the browser cannot update the choice when you withdraw consent, the open tab tries to remember that refusal until it can save the new answer. Your answer stays in your browser. The statistics set no cookies. If you say yes, the script reads Do Not Track and an opt-out setting named umami.disabled before counting a page.`,
    storageWhenAsked: `When you scroll down a page, the website asks about extended visitor statistics until you answer, unless your browser sends Do Not Track. If you close the question without choosing, that counts as a no. Your browser saves the answer and its date under the name ${consentStorageKey} for ${statisticsRetentionMonths} months. If the browser cannot update the choice when you withdraw consent, the open tab tries to remember that refusal until it can save the new answer. Your answer stays in your browser. The statistics set no cookies. If you say yes, the script reads Do Not Track and an opt-out setting named umami.disabled before counting a page.`,
    section: {
      title: statisticsConsentCopy.en.title,
      blocks: [
        'I use Umami for extended visitor statistics only if you say yes. I run Umami on the same platform as the website. When a page opens, and when you click a link to contact me or to sign in, your browser sends analytics.platform.devantler.tech the page address without any query, the page title, the page you came from, your screen size and your browser language. If your browser sends Do Not Track, it sends nothing to Umami.',
        'From your IP address and browser details the statistics server works out your approximate location (country, region and city), your browser, operating system and type of device. It also calculates a visit identifier from your IP address and browser details with a secret value that changes every month, so visits cannot be linked across months. Your IP address itself is not stored in the statistics.',
        'I use the statistics only to see which pages and contact routes visitors use, so I can improve the website. The legal basis is your consent (GDPR Article 6(1)(a)). Statistics requests pass through Cloudflare’s network. I do not use the statistics for advertising or combine them with other data.',
        `I remove statistics older than ${statisticsRetentionMonths} months from the live database each day. Database recovery backups stored with Cloudflare follow a 30-day retention policy and may contain those records until the backups expire.`,
        `You can withdraw your consent at any time, as easily as you gave it: choose ${statisticsConsentCopy.en.no} here, or under ${statisticsConsentCopy.en.settings} at the bottom of every page. Counting stops at once. Withdrawing does not affect visits counted before.`,
      ],
    },
  },
  da: {
    storage: `Hvis du vælger til eller fra for udvidet besøgsstatistik, gemmer din browser dit valg og datoen under navnet ${consentStorageKey} i ${statisticsRetentionMonths} måneder. Hvis browseren ikke kan gemme dit valg, når du trækker samtykket tilbage, forsøger den åbne fane at huske dit fravalg, indtil svaret kan gemmes. Dit svar bliver i browseren. Statistikken sætter ingen cookies. Hvis du siger ja, læser scriptet Do Not Track og en fravalgsindstilling med navnet umami.disabled, før det tæller en side.`,
    storageWhenAsked: `Når du ruller ned på en side, spørger hjemmesiden om udvidet besøgsstatistik, indtil du svarer, medmindre din browser sender Do Not Track. Lukker du spørgsmålet uden at vælge, tæller det som et nej. Din browser gemmer dit svar og datoen under navnet ${consentStorageKey} i ${statisticsRetentionMonths} måneder. Hvis browseren ikke kan gemme dit valg, når du trækker samtykket tilbage, forsøger den åbne fane at huske dit fravalg, indtil svaret kan gemmes. Dit svar bliver i browseren. Statistikken sætter ingen cookies. Hvis du siger ja, læser scriptet Do Not Track og en fravalgsindstilling med navnet umami.disabled, før det tæller en side.`,
    section: {
      title: statisticsConsentCopy.da.title,
      blocks: [
        'Jeg bruger kun Umami til udvidet besøgsstatistik, hvis du siger ja. Jeg driver Umami på samme platform som hjemmesiden. Når en side åbner, og når du klikker på et link for at kontakte mig eller logge ind, sender din browser sidens adresse uden forespørgsel, sidens titel, den side, du kom fra, din skærmstørrelse og din browsers sprog til analytics.platform.devantler.tech. Hvis din browser sender Do Not Track, sender den intet til Umami.',
        'Ud fra din IP-adresse og dine browseroplysninger finder statistikserveren din omtrentlige placering (land, region og by), din browser, dit styresystem og din type enhed. Den beregner også et besøgs-id ud fra din IP-adresse og dine browseroplysninger med en hemmelig værdi, der skifter hver måned, så besøg ikke kan kobles sammen på tværs af måneder. Selve din IP-adresse gemmes ikke i statistikken.',
        'Jeg bruger kun statistikken til at se, hvilke sider og kontaktveje de besøgende bruger, så jeg kan forbedre hjemmesiden. Behandlingsgrundlaget er dit samtykke (databeskyttelsesforordningens artikel 6, stk. 1, litra a). Forespørgsler til statistiktjenesten går gennem Cloudflares netværk. Jeg bruger ikke statistikken til annoncering og kobler den ikke med andre oplysninger.',
        `Jeg sletter statistik, der er ældre end ${statisticsRetentionMonths} måneder, fra den aktive database hver dag. Databasens sikkerhedskopier til gendannelse opbevares hos Cloudflare efter en 30-dages opbevaringspolitik og kan indeholde oplysningerne, indtil kopierne udløber.`,
        `Du kan til enhver tid trække dit samtykke tilbage lige så let, som du gav det: vælg ${statisticsConsentCopy.da.no} her eller under ${statisticsConsentCopy.da.settings} nederst på hver side. Tællingen stopper med det samme. Tilbagetrækningen påvirker ikke besøg, der er talt før.`,
      ],
    },
  },
} as const satisfies Record<Locale, { storage: string; storageWhenAsked: string; section: { title: string; blocks: readonly string[] } }>;
