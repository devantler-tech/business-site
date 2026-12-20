import { formatDkk, launchAvailability, launchDiscount, launchSetupOf, lowerFirst, vatInclusiveOffers, vatPriceMarker, type Locale } from './business-copy.ts';
import { legalPage } from './legal-copy.ts';
import { publishedOffer } from './published-offer.ts';

// Buyer questions on the home page, answered only from the published offer and the
// published terms (#18 keeps the revised offer out). Every price, list and term below is
// read from its existing source, so the answers change with the offer and the terms.
// No project-duration question until the hero's January wording changes (#1495): next to
// it, the terms' delivery window would read as conflicting pre-contract information.

export type FaqEntry = { id: string; question: string; answer: string };

const headings = {
  en: { title: 'Common questions' },
  da: { title: 'Ofte stillede spørgsmål' },
} as const satisfies Record<Locale, { title: string }>;

const termsTitles = {
  en: { proposal: 'Proposal and agreement', hosting: 'Hosting and ending it' },
  da: { proposal: 'Tilbud og aftale', hosting: 'Hosting og opsigelse' },
} as const satisfies Record<Locale, Record<'proposal' | 'hosting', string>>;

/** A paragraph of the published terms by position; throws when the terms no longer have it.
 * A test pins each quoted paragraph's opening words, so a reordered section fails it. */
function termsParagraph(locale: Locale, section: keyof typeof termsTitles.en, index: number): string {
  const title = termsTitles[locale][section];
  const found = legalPage('terms', locale, false, false).sections.find(item => item.title === title);
  const paragraph = found?.blocks.at(index);
  if (typeof paragraph !== 'string') throw new Error(`The published terms have no paragraph ${index} in ${title}`);
  return paragraph;
}

/** The published buyer questions and answers, or none while the revised offer is previewed. */
export function publishedFaq(locale: Locale): { title: string; entries: FaqEntry[] } {
  const offers = publishedOffer.copy[locale].offerCopy;
  const website = offers[0];
  const vat = vatPriceMarker(locale);
  const price = (value: number) => formatDkk(locale, value);
  const list = new Intl.ListFormat(locale === 'da' ? 'da' : 'en-GB', { type: 'conjunction' });
  // The offer copy and prices pair by position, as on the price cards; a test pins the order.
  const monthly = list.format(vatInclusiveOffers.map((offer, index) =>
    `${price(offer.monthly)} for ${lowerFirst(offers[index].title)}`));
  const includes = website.includes.map(lowerFirst).join('; ');
  const setup = vatInclusiveOffers[0].setup;
  const entries: FaqEntry[] = locale === 'da' ? [
    { id: 'website-price', question: 'Hvad koster en hjemmeside, og hvad er med i prisen?',
      answer: `En hjemmeside koster ${price(setup)} ${vat} som engangspris. De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, betaler ${price(launchSetupOf(setup))} ${vat} som projektets engangspris. Hosting koster derudover den normale månedspris. ${launchAvailability(locale)} Prisen omfatter: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'Hvad koster hosting, og hvad dækker den?',
      answer: `${termsParagraph(locale, 'hosting', 0)} Månedsprisen er ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'Hvordan opsiger jeg hosting, og får jeg min kode?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'first-conversation', question: 'Hvordan foregår den første samtale, og er den gratis?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ] : [
    { id: 'website-price', question: 'What does a website cost, and what is included?',
      answer: `A website costs ${price(setup)} ${vat} as a one-time price. The first ${launchDiscount.limit} customers who order a project together with hosting pay ${price(launchSetupOf(setup))} ${vat} as the one-time project price. Hosting is charged on top at the normal monthly price. ${launchAvailability(locale)} The price includes: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'What does hosting cost, and what does it cover?',
      answer: `${termsParagraph(locale, 'hosting', 0)} The monthly price is ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'How do I end hosting, and do I get my code?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'first-conversation', question: 'How does the first conversation work, and is it free?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ];
  return { title: headings[locale].title, entries };
}
