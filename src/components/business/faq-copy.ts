import { formatDkk, launchDiscount, launchSetupOf, vatInclusiveOffers, vatPriceMarker, type Locale } from './business-copy.ts';
import { legalPage } from './legal-copy.ts';
import { publishedOffer } from './published-offer.ts';

// Buyer questions on the home page, answered only from the published offer and the
// published terms (#18 keeps the revised offer out). Every price, list and term below is
// read from its existing source, so the answers change with the offer and the terms.

export type FaqEntry = { id: string; question: string; answer: string };

const headings = {
  en: { title: 'Common questions' },
  da: { title: 'Ofte stillede spørgsmål' },
} as const satisfies Record<Locale, { title: string }>;

const termsTitles = {
  en: { proposal: 'Proposal and agreement', delivery: 'Payment and delivery', hosting: 'Hosting and ending it' },
  da: { proposal: 'Tilbud og aftale', delivery: 'Betaling og levering', hosting: 'Hosting og opsigelse' },
} as const satisfies Record<Locale, Record<'proposal' | 'delivery' | 'hosting', string>>;

/** A paragraph of the published terms; throws when the terms no longer have it. */
function termsParagraph(locale: Locale, section: keyof typeof termsTitles.en, index: number): string {
  const title = termsTitles[locale][section];
  const found = legalPage('terms', locale, false, false).sections.find(item => item.title === title);
  const paragraph = found?.blocks.at(index);
  if (typeof paragraph !== 'string') throw new Error(`The published terms have no paragraph ${index} in ${title}`);
  return paragraph;
}

const offerPrice = (id: 'website' | 'app' | 'service') => {
  const offer = vatInclusiveOffers.find(item => item.id === id);
  if (!offer) throw new Error(`No published price for ${id}`);
  return offer;
};

const lowerFirst = (text: string) => text.charAt(0).toLocaleLowerCase() + text.slice(1);

/** The published buyer questions and answers, or none while the revised offer is previewed. */
export function publishedFaq(locale: Locale, availability: string): { title: string; entries: FaqEntry[] } {
  const offers = publishedOffer.copy[locale].offerCopy;
  const website = offers[0];
  const vat = vatPriceMarker(locale);
  const price = (value: number) => formatDkk(locale, value);
  const list = new Intl.ListFormat(locale === 'da' ? 'da' : 'en-GB', { type: 'conjunction' });
  const monthly = list.format((['website', 'app', 'service'] as const).map((id, index) =>
    `${price(offerPrice(id).monthly)} for ${lowerFirst(offers[index].title)}`));
  const includes = website.includes.map(lowerFirst).join('; ');
  const setup = offerPrice('website').setup;
  const entries: FaqEntry[] = locale === 'da' ? [
    { id: 'website-price', question: 'Hvad koster en hjemmeside, og hvad er med i prisen?',
      answer: `En hjemmeside koster ${price(setup)} ${vat} som engangspris. De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, betaler ${price(launchSetupOf(setup))} ${vat}. Prisen omfatter: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'Hvad koster hosting, og hvad dækker den?',
      answer: `${termsParagraph(locale, 'hosting', 0)} Månedsprisen er ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'Hvordan opsiger jeg hosting, og får jeg min kode?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'timing', question: 'Hvor lang tid tager et projekt?',
      answer: `${termsParagraph(locale, 'delivery', 1)} ${availability}.` },
    { id: 'first-conversation', question: 'Hvordan foregår den første samtale, og er den gratis?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ] : [
    { id: 'website-price', question: 'What does a website cost, and what is included?',
      answer: `A website costs ${price(setup)} ${vat} as a one-time price. The first ${launchDiscount.limit} customers who order a project together with hosting pay ${price(launchSetupOf(setup))} ${vat}. The price includes: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'What does hosting cost, and what does it cover?',
      answer: `${termsParagraph(locale, 'hosting', 0)} The monthly price is ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'How do I end hosting, and do I get my code?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'timing', question: 'How long does a project take?',
      answer: `${termsParagraph(locale, 'delivery', 1)} ${availability}.` },
    { id: 'first-conversation', question: 'How does the first conversation work, and is it free?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ];
  return { title: headings[locale].title, entries };
}
