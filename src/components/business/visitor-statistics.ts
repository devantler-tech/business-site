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

/** How long statistics are kept, and how long an answer is remembered before the visitor is asked again. */
export const statisticsRetentionMonths = 12;

/**
 * The one browser-storage entry: the answer ("yes" or "no") and the day it was given, so the
 * question is asked again after statisticsRetentionMonths. statistics-consent.js repeats both
 * values, and a test keeps them equal.
 */
export const consentStorageKey = 'devantler-statistics-consent';

/** The question, its two equal answers and the footer link that reopens it. */
export const statisticsConsentCopy = {
  en: {
    title: 'Visitor statistics',
    text: 'May I use visitor statistics to improve the website? If you say yes, my own statistics service counts page views and clicks on contact and sign-in links. It uses your IP address and browser details and sets no cookies. You can change your answer at any time.',
    more: 'Read more in the privacy notice',
    yes: 'Yes',
    no: 'No',
    settings: 'Visitor statistics',
    status: { yes: 'Your answer: yes, visits are counted.', no: 'Your answer: no, visits are not counted.', none: 'You have not answered, so visits are not counted.' },
  },
  da: {
    title: 'Besøgsstatistik',
    text: 'Må jeg bruge besøgsstatistik til at forbedre hjemmesiden? Hvis du siger ja, tæller min egen statistiktjeneste sidevisninger og klik på kontakt- og loginlinks. Den bruger din IP-adresse og dine browseroplysninger og sætter ingen cookies. Du kan altid ændre dit svar.',
    more: 'Læs mere i privatlivspolitikken',
    yes: 'Ja',
    no: 'Nej',
    settings: 'Besøgsstatistik',
    status: { yes: 'Dit svar: ja, besøg bliver talt.', no: 'Dit svar: nej, besøg bliver ikke talt.', none: 'Du har ikke svaret, så besøg bliver ikke talt.' },
  },
} as const satisfies Record<Locale, { title: string; text: string; more: string; yes: string; no: string; settings: string; status: Record<'yes' | 'no' | 'none', string> }>;

/** The privacy notice's account of the statistics: a storage paragraph and a section of their own. */
export const visitorStatisticsNotice = {
  en: {
    storage: `If you answer the question about visitor statistics, your browser saves your answer (yes or no) and the date you gave it under the name ${consentStorageKey}, so you are not asked on every page. The answer is never sent to me, and you are asked again after ${statisticsRetentionMonths} months. The statistics themselves set no cookies. After a yes, the statistics script reads two settings in your browser before counting a page: Do Not Track, and an opt-out setting named umami.disabled. It never writes either.`,
    section: {
      title: statisticsConsentCopy.en.title,
      blocks: [
        'I count visits only if you say yes. Until then no statistics script is loaded and nothing is sent. After a yes, I count visits with Umami, a statistics tool I run myself on the same platform. When a page opens, and when you click a link to contact me or to sign in, your browser sends analytics.platform.devantler.tech the page address without any query, the page title, the page you came from, your screen size and your browser language. If your browser sends Do Not Track, nothing is sent.',
        'From your IP address and browser details the statistics server works out your approximate location (country, region and city), your browser, operating system and type of device. It also calculates a visit identifier from your IP address and browser details with a secret value that changes every month, so visits cannot be linked across months. Your IP address itself is not stored in the statistics.',
        'I use the statistics only to see which pages and contact routes visitors use, so I can improve the website. The legal basis is your consent (GDPR Article 6(1)(a)). Statistics requests pass through Cloudflare’s network. I do not use the statistics for advertising or combine them with other data.',
        `I remove statistics older than ${statisticsRetentionMonths} months from the live database each day. Database recovery backups stored with Cloudflare follow a 30-day retention policy and may contain those records until the backups expire.`,
        `You can withdraw your consent at any time, as easily as you gave it: choose ${statisticsConsentCopy.en.no} here, or under ${statisticsConsentCopy.en.settings} at the bottom of every page. Counting stops at once. Withdrawing does not affect visits counted before.`,
      ],
    },
  },
  da: {
    storage: `Hvis du svarer på spørgsmålet om besøgsstatistik, gemmer din browser dit svar (ja eller nej) og datoen for det under navnet ${consentStorageKey}, så du ikke bliver spurgt på hver side. Svaret sendes aldrig til mig, og du bliver spurgt igen efter ${statisticsRetentionMonths} måneder. Selve statistikken sætter ingen cookies. Efter et ja læser statistikscriptet to indstillinger i din browser, før det tæller en side: Do Not Track og en fravalgsindstilling ved navn umami.disabled. Det skriver aldrig til nogen af dem.`,
    section: {
      title: statisticsConsentCopy.da.title,
      blocks: [
        'Jeg tæller kun besøg, hvis du siger ja. Indtil da indlæses intet statistikscript, og intet bliver sendt. Efter et ja tæller jeg besøg med Umami, et statistikværktøj, som jeg selv driver på den samme platform. Når en side åbner, og når du klikker på et link for at kontakte mig eller logge ind, sender din browser sidens adresse uden forespørgsel, sidens titel, den side, du kom fra, din skærmstørrelse og din browsers sprog til analytics.platform.devantler.tech. Hvis din browser sender Do Not Track, sendes intet.',
        'Ud fra din IP-adresse og dine browseroplysninger finder statistikserveren din omtrentlige placering (land, region og by), din browser, dit styresystem og din type enhed. Den beregner også et besøgs-id ud fra din IP-adresse og dine browseroplysninger med en hemmelig værdi, der skifter hver måned, så besøg ikke kan kobles sammen på tværs af måneder. Selve din IP-adresse gemmes ikke i statistikken.',
        'Jeg bruger kun statistikken til at se, hvilke sider og kontaktveje de besøgende bruger, så jeg kan forbedre hjemmesiden. Behandlingsgrundlaget er dit samtykke (databeskyttelsesforordningens artikel 6, stk. 1, litra a). Forespørgsler til statistiktjenesten går gennem Cloudflares netværk. Jeg bruger ikke statistikken til annoncering og kobler den ikke med andre oplysninger.',
        `Jeg sletter statistik, der er ældre end ${statisticsRetentionMonths} måneder, fra den aktive database hver dag. Databasens sikkerhedskopier til gendannelse opbevares hos Cloudflare efter en 30-dages opbevaringspolitik og kan indeholde oplysningerne, indtil kopierne udløber.`,
        `Du kan til enhver tid trække dit samtykke tilbage lige så let, som du gav det: vælg ${statisticsConsentCopy.da.no} her eller under ${statisticsConsentCopy.da.settings} nederst på hver side. Tællingen stopper med det samme. Tilbagetrækningen påvirker ikke besøg, der er talt før.`,
      ],
    },
  },
} as const satisfies Record<Locale, { storage: string; section: { title: string; blocks: readonly string[] } }>;
