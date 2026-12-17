import type { Locale } from './business-copy.ts';

// Cookie-free visitor statistics through the platform's self-hosted Umami. Unreleased:
// everything here renders only with FEATURE_VISITOR_STATISTICS (default off), because the
// consent, retention and deletion questions in docs/README.md are still open (#19).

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
} as const;

/** Click events, one per way a visitor can start a conversation or sign in. */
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

/** How long statistics are kept. A proposal until the maintainer confirms it (see the PR). */
export const statisticsRetentionMonths = 12;

/** The privacy notice's account of the statistics, in the sections it belongs to. */
export const visitorStatisticsNotice = {
  en: {
    storage: 'The visitor statistics described under Visiting the website set no cookies and save nothing on your device. Before counting a page, the statistics script reads two settings in your browser: Do Not Track, and an opt-out setting named umami.disabled. It never writes either.',
    visiting: [
      'I count visits with Umami, a statistics tool I run myself on the same platform. When a page opens, and when you click a link to contact me or to sign in, your browser sends analytics.platform.devantler.tech the page address without any query, the page title, the page you came from, your screen size and your browser language. If your browser sends Do Not Track, nothing is sent.',
      'From your IP address and browser details the statistics server works out your approximate location (country, region and city), your browser, operating system and type of device. It also calculates a visit identifier from your IP address and browser details with a secret value that changes every month, so visits cannot be linked across months. Your IP address itself is not stored in the statistics.',
      `I use the statistics only to see which pages and contact routes visitors use, so I can improve the website. They are not used for advertising, not combined with other data and not shared with anyone. The legal basis is my legitimate interest in understanding how the website is used (GDPR Article 6(1)(f)). Statistics are deleted after ${statisticsRetentionMonths} months. You can object using the contact details under Your rights below.`,
    ],
  },
  da: {
    storage: 'Besøgsstatistikken, der er beskrevet under Når du besøger hjemmesiden, sætter ingen cookies og gemmer intet på din enhed. Før statistikscriptet tæller en side, læser det to indstillinger i din browser: Do Not Track og en fravalgsindstilling ved navn umami.disabled. Det skriver aldrig til nogen af dem.',
    visiting: [
      'Jeg tæller besøg med Umami, et statistikværktøj, som jeg selv driver på den samme platform. Når en side åbner, og når du klikker på et link for at kontakte mig eller logge ind, sender din browser sidens adresse uden forespørgsel, sidens titel, den side, du kom fra, din skærmstørrelse og din browsers sprog til analytics.platform.devantler.tech. Hvis din browser sender Do Not Track, sendes intet.',
      'Ud fra din IP-adresse og dine browseroplysninger finder statistikserveren din omtrentlige placering (land, region og by), din browser, dit styresystem og din type enhed. Den beregner også et besøgs-id ud fra din IP-adresse og dine browseroplysninger med en hemmelig værdi, der skifter hver måned, så besøg ikke kan kobles sammen på tværs af måneder. Selve din IP-adresse gemmes ikke i statistikken.',
      `Jeg bruger kun statistikken til at se, hvilke sider og kontaktveje de besøgende bruger, så jeg kan forbedre hjemmesiden. Den bruges ikke til annoncering, kobles ikke med andre oplysninger og deles ikke med nogen. Behandlingsgrundlaget er min legitime interesse i at forstå, hvordan hjemmesiden bliver brugt (databeskyttelsesforordningens artikel 6, stk. 1, litra f). Statistikken slettes efter ${statisticsRetentionMonths} måneder. Du kan gøre indsigelse som beskrevet under Dine rettigheder nedenfor.`,
    ],
  },
} as const satisfies Record<Locale, { storage: string; visiting: readonly string[] }>;
