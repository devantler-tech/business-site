import type { Locale } from './business-copy.ts';

// The one list of other processors that hosted projects use (#912). The data
// processing agreement, the privacy notice and the per-offer processing
// schedules in server/processing-schedules/ all name exactly these providers;
// web/tests/processing-agreement.test.ts keeps the three in step. This list is
// section 6 of agreement version 2026-12-17 (processingAgreementVersion): a
// change here changes the agreement, so it needs a new version and digest, and
// the customers it concerns get 30 days' notice.
//
// Amazon Web Services EMEA SARL is the AWS contracting party for accounts in
// Europe, the Middle East and Africa under the AWS Customer Agreement.
//
// The maintainer decided on 17 December 2026 that AI services keep reading the
// platform's technical logs for operations, so Anthropic and OpenAI are listed,
// each by the Irish entity that contracts with customers in the EEA. Neither US
// parent is on the EU–US Data Privacy Framework list, and both name the EU
// standard contractual clauses for transfers. The privacy notice names the same
// two, because they can also read the technical logs of this website and the portal. Platform alerts carry no hosted
// project's personal data (devantler-tech/platform#4683), so no alerting service
// is listed.

/** How personal data reaches a provider outside the EU, if it does. */
export type TransferSafeguard = 'eu' | 'scc' | 'dpf-scc';

export type HostedProcessor = {
  /** The legal name, as the schedules write it. */
  name: string;
  /** Where the provider is based. */
  based: Record<Locale, string>;
  /** What it does for a hosted project, and where the data is when that matters. */
  role: Record<Locale, string>;
  safeguard: TransferSafeguard;
};

/** The AI services that help run the platform and can read its technical logs. */
export const aiServiceNames = ['Anthropic Ireland, Limited', 'OpenAI Ireland Limited'] as const;

export const hostedProcessors: readonly HostedProcessor[] = [
  {
    name: 'Hetzner Online GmbH',
    based: { en: 'Germany', da: 'Tyskland' },
    role: {
      en: 'the servers, storage and databases that run every hosted project, in data centres in Germany and Finland, in the EU',
      da: 'de servere, den lagerplads og de databaser, der driver alle hostede projekter, i datacentre i Tyskland og Finland, altså i EU',
    },
    safeguard: 'eu',
  },
  {
    name: 'Cloudflare, Inc.',
    based: { en: 'USA', da: 'USA' },
    role: {
      en: 'the backups of every hosted project, which may be stored outside the EU. For a site on a Devantler Tech domain, also DNS and the network that delivers the site, worldwide. A site on the customer’s own domain reaches the platform through the customer’s own DNS provider, without Cloudflare’s network',
      da: 'sikkerhedskopierne af alle hostede projekter, som kan blive opbevaret uden for EU. For en side på et Devantler Tech-domæne også DNS og det netværk, der leverer siden, globalt. En side på kundens eget domæne når platformen gennem kundens egen DNS-udbyder uden om Cloudflares netværk',
    },
    safeguard: 'dpf-scc',
  },
  {
    name: 'GitHub, Inc.',
    based: { en: 'USA', da: 'USA' },
    role: {
      en: 'the project’s code and build, including the content published on a website',
      da: 'projektets kode og bygning, herunder det indhold, der offentliggøres på en hjemmeside',
    },
    safeguard: 'dpf-scc',
  },
  {
    name: 'Amazon Web Services EMEA SARL',
    based: { en: 'Luxembourg', da: 'Luxembourg' },
    role: {
      en: 'the email a project sends, only for a project that sends email, through Amazon SES in Frankfurt, in the EU',
      da: 'de e-mails, et projekt sender, kun for et projekt, der sender e-mails, gennem Amazon SES i Frankfurt, i EU',
    },
    safeguard: 'scc',
  },
  ...aiServiceNames.map((name): HostedProcessor => ({
    name,
    based: { en: 'Ireland', da: 'Irland' },
    role: {
      en: 'AI services that help operate and maintain the platform. They can read technical logs, which may contain IP addresses, and the data may be processed in the USA',
      da: 'AI-tjenester, der hjælper med at drive og vedligeholde platformen. De kan læse tekniske logs, som kan indeholde IP-adresser, og oplysningerne kan blive behandlet i USA',
    },
    safeguard: 'scc',
  })),
];

const safeguards: Record<TransferSafeguard, Record<Locale, string>> = {
  eu: { en: 'No transfer outside the EU.', da: 'Ingen overførsel uden for EU.' },
  scc: {
    en: 'Transfers to the USA rely on the EU standard contractual clauses.',
    da: 'Overførsler til USA bygger på EU’s standardkontraktbestemmelser.',
  },
  'dpf-scc': {
    en: 'Transfers to the USA rely on the EU–US Data Privacy Framework and the EU standard contractual clauses.',
    da: 'Overførsler til USA bygger på EU-US Data Privacy Framework og EU’s standardkontraktbestemmelser.',
  },
};

/** One processor as a list item: who, where it is based, what it does and the transfer safeguard. */
export function processorLine(processor: HostedProcessor, locale: Locale): string {
  return `${processor.name} (${processor.based[locale]}): ${processor.role[locale]}. ${safeguards[processor.safeguard][locale]}`;
}

/** The complete list in one language, in the order the schedules use. */
export function hostedProcessorLines(locale: Locale): string[] {
  return hostedProcessors.map(processor => processorLine(processor, locale));
}
