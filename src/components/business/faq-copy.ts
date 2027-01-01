import { formatDkk, launchAvailability, launchDiscount, launchSetupOf, lowerFirst, vatInclusiveOffers, vatPriceMarker, type Locale } from './business-copy.ts';
import { legalPage } from './legal-copy.ts';
import { publishedOffer } from './published-offer.ts';

// Buyer questions on the home page. publishedFaq answers only from the published offer and
// terms (#18 keeps the revised offer out); websiteFaq answers from the revised ones (#1717). Every price, list and term below is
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

/** The published buyer questions and answers, or none while the revised offer is previewed.
 * The introductory price is left out once it is no longer offered. */
export function publishedFaq(locale: Locale, launchOffered = true): { title: string; entries: FaqEntry[] } {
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
      answer: `En hjemmeside koster ${price(setup)} ${vat} som engangspris.${launchOffered ? ` De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, betaler ${price(launchSetupOf(setup))} ${vat} som projektets engangspris. Hosting koster derudover den normale månedspris. ${launchAvailability(locale)}` : ''} Prisen omfatter: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'Hvad koster hosting, og hvad dækker den?',
      answer: `${termsParagraph(locale, 'hosting', 0)} Månedsprisen er ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'Hvordan opsiger jeg hosting, og får jeg min kode?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'first-conversation', question: 'Hvordan foregår den første samtale, og er den gratis?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ] : [
    { id: 'website-price', question: 'What does a website cost, and what is included?',
      answer: `A website costs ${price(setup)} ${vat} as a one-time price.${launchOffered ? ` The first ${launchDiscount.limit} customers who order a project together with hosting pay ${price(launchSetupOf(setup))} ${vat} as the one-time project price. Hosting is charged on top at the normal monthly price. ${launchAvailability(locale)}` : ''} The price includes: ${includes}. ${website.boundary}` },
    { id: 'hosting', question: 'What does hosting cost, and what does it cover?',
      answer: `${termsParagraph(locale, 'hosting', 0)} The monthly price is ${monthly}, ${vat}.` },
    { id: 'ending-hosting', question: 'How do I end hosting, and do I get my code?',
      answer: [1, 2, -1].map(index => termsParagraph(locale, 'hosting', index)).join(' ') },
    { id: 'first-conversation', question: 'How does the first conversation work, and is it free?',
      answer: termsParagraph(locale, 'proposal', 0) },
  ];
  return { title: headings[locale].title, entries };
}

/** What each service is called in the answers about its cost, and what a buyer without hosting gets. */
const costWords = {
  en: {
    website: { title: 'Questions about websites', a: 'a website', the: 'the website', what: 'the website',
      handover: 'You get the finished website as files, with its content and code, and a short guide to putting it online with a provider you choose.' },
    app: { title: 'Questions about web apps', a: 'a web app', the: 'the web app', what: 'the first version of the web app',
      handover: 'You get the finished web app with its code and a practical handover. It needs a provider that can run a web app, and you choose which one.' },
    service: { title: 'Questions about integrations', a: 'an integration', the: 'the integration', what: 'the integration',
      handover: 'You get the finished integration with its code and basic operating documentation. It needs somewhere to run, such as a server or a cloud provider that you choose.' },
  },
  da: {
    website: { title: 'Spørgsmål om hjemmesider', a: 'en hjemmeside', the: 'hjemmesiden', what: 'hjemmesiden',
      handover: 'Du får den færdige hjemmeside som filer, med indhold og kode, og en kort vejledning til at lægge den op hos en udbyder, du selv vælger.' },
    app: { title: 'Spørgsmål om webapps', a: 'en webapp', the: 'webappen', what: 'den første version af webappen',
      handover: 'Du får den færdige webapp med kode og en praktisk overdragelse. Den skal køre hos en udbyder, der kan drive en webapp, og du vælger selv hvilken.' },
    service: { title: 'Spørgsmål om integrationer', a: 'en integration', the: 'integrationen', what: 'integrationen',
      handover: 'Du får den færdige integration med kode og grundlæggende driftsdokumentation. Den skal have et sted at køre, for eksempel på en server eller hos en udbyder, du selv vælger.' },
  },
} as const;

/** What a buyer of any of the three services asks about the cost, in the order an offer page shows it (#2309).
 * The home page's website answers and the pages about web apps and integrations share these texts. */
export function costFaq(locale: Locale, id: (typeof vatInclusiveOffers)[number]['id'], launchOffered = true): { title: string; entries: [FaqEntry, FaqEntry, FaqEntry] } {
  const offer = vatInclusiveOffers.find(item => item.id === id);
  if (!offer) throw new Error(`The price list has no offer ${id}`);
  const { setup, monthly } = offer;
  const vat = vatPriceMarker(locale);
  const price = (value: number) => formatDkk(locale, value);
  const launch = launchSetupOf(setup);
  const year = 12 * monthly;
  const { title, a, the, what, handover } = costWords[locale][id];
  const What = what.charAt(0).toUpperCase() + what.slice(1);
  return { title, entries: locale === 'da' ? [
    { id: 'first-year', question: `Hvad koster ${a} det første år?`,
      answer: `${What} koster ${price(setup)} én gang, og hosting koster ${price(monthly)} om måneden. Med 12 måneders hosting til den viste pris bliver det ${price(setup + year)}${launchOffered ? ` De første ${launchDiscount.limit} kunder, der bestiller sammen med hosting, betaler introduktionsprisen på ${price(launch)} for ${the}, og så bliver det ${price(launch + year)} ${launchAvailability(locale)}` : ''} Alle beløb er ${vat}. Domæner, eksterne tjenester og forbrugsafhængige gebyrer er ikke med.` },
    { id: 'without-hosting', question: `Kan jeg få ${a} uden hosting?`,
      answer: `Ja. ${handover} Så står du selv for drift og backup, og løbende vedligeholdelse er ikke med. Er du privatkunde, gælder dine lovbestemte rettigheder til opdateringer stadig. ${launchOffered ? 'Introduktionsprisen gælder kun sammen med hosting, så uden hosting' : 'Uden hosting'} koster ${the} ${price(setup)} ${vat}.` },
    { id: 'hosting-end', question: 'Er jeg bundet til hosting?',
      answer: 'Nej. Du kan opsige hosting i kundeportalen, når du vil. Betalingen ophører efter den faktureringsmåned, hvor du opsiger. Når hostingen ophører, overdrager jeg dit indhold og din kode som beskrevet i dit tilbud.' },
  ] : [
    { id: 'first-year', question: `What does ${a} cost in the first year?`,
      answer: `${What} costs ${price(setup)} once, and hosting costs ${price(monthly)} a month. With 12 months of hosting at the listed price, that is ${price(setup + year)}.${launchOffered ? ` The first ${launchDiscount.limit} customers who order together with hosting pay the introductory price of ${price(launch)} for ${the}, which makes it ${price(launch + year)}. ${launchAvailability(locale)}` : ''} All amounts are ${vat}. Domains, external services and usage-based charges are not included.` },
    { id: 'without-hosting', question: `Can I get ${a} without hosting?`,
      answer: `Yes. ${handover} Running it and backing it up are then up to you, and ongoing maintenance is not included. If you are a private customer, your statutory rights to updates still apply. ${launchOffered ? 'The introductory price only applies together with hosting, so without hosting' : 'Without hosting,'} ${the} costs ${price(setup)} ${vat}.` },
    { id: 'hosting-end', question: 'Am I tied to hosting?',
      answer: 'No. You can end hosting in the client portal whenever you like. Payment ends after the billing month in which you cancel. When hosting ends, I hand over your content and code as described in your proposal.' },
  ] };
}

/** What a website buyer asks before writing, answered from the revised offer and its terms (#1717).
 * Every amount is calculated from the offer data; tests pin the terms each answer restates.
 * The introductory price is left out once it is no longer offered. */
export function websiteFaq(locale: Locale, launchOffered = true): { title: string; cardLink: string; entries: FaqEntry[] } {
  const [firstYear, withoutHosting, hostingEnd] = costFaq(locale, 'website', launchOffered).entries;
  return locale === 'da' ? {
    title: costWords.da.website.title,
    cardLink: 'Læs svar om hjemmesider',
    entries: [
      firstYear,
      { id: 'project-payment', question: 'Hvornår betaler jeg for selve hjemmesiden?',
        answer: 'Når du bestiller. Kunder i Danmark kan få en faktura på hele projektets pris med 14 dages betalingsfrist. Du kan betale online, hvis dit tilbud giver mulighed for det. Arbejdet kan begynde, når en eventuel påkrævet betaling er bekræftet.' },
      { id: 'hosting-start', question: 'Hvornår begynder jeg at betale for hosting?',
        answer: 'Du betaler for hosting fra den 1. i måneden efter din bestilling, også hvis hjemmesiden ikke er færdig endnu. Indtil da er hosting gratis. Du betaler forud for hver kalendermåned og aldrig for en del af en måned.' },
      hostingEnd,
      withoutHosting,
      { id: 'domain', question: 'Hvem køber domænet, og hvem ejer det?',
        answer: 'Det gør du. Du køber domænet i dit eget navn, og det er dit, også hvis du skifter leverandør. Domænet er ikke med i den faste pris. Dit tilbud oplyser udgiften, eller hvordan den beregnes, før du accepterer. Har du allerede et domæne, bruger vi det. Jeg hjælper dig med at koble det til hjemmesiden.' },
      { id: 'hosting-stops', question: 'Hvad sker der, hvis du holder op med at tilbyde hosting?',
        answer: 'Så opsiger jeg din hosting med det varsel, der står i dit tilbud. Jeg overdrager dit indhold og din kode som beskrevet i tilbuddet. Har du betalt for en periode efter ophøret, får du straks de penge tilbage.' },
      { id: 'prepare', question: 'Hvad skal jeg have klar?',
        answer: 'Dit logo, dine tekster og dine billeder. Tekstforfatning, ekstra sprog, kontaktformular, booking og onlinebetaling er ikke med i den faste pris. Skriv det i din første besked, hvis du har brug for det, så står prisen i dit tilbud.' },
    ],
  } : {
    title: costWords.en.website.title,
    cardLink: 'Read answers about websites',
    entries: [
      firstYear,
      { id: 'project-payment', question: 'When do I pay for the website itself?',
        answer: 'When you order. Customers in Denmark can get an invoice for the full project price with 14 days to pay. You can pay online if your proposal offers it. Work can begin once any required payment is confirmed.' },
      { id: 'hosting-start', question: 'When do I start paying for hosting?',
        answer: 'You pay for hosting from the 1st of the month after you order, even if the website isn’t finished yet. Hosting is free until then. You pay in advance for each calendar month, and never for part of a month.' },
      hostingEnd,
      withoutHosting,
      { id: 'domain', question: 'Who buys the domain, and who owns it?',
        answer: 'You do. You buy the domain in your own name, and it stays yours, even if you change supplier. The domain is not part of the fixed price. Your proposal states the cost, or how it is calculated, before you accept. If you already have a domain, we use that one. I help you connect it to the website.' },
      { id: 'hosting-stops', question: 'What happens if you stop offering hosting?',
        answer: 'I end your hosting with the notice stated in your proposal, and hand over your content and code as it describes. If you have paid for a period after the end date, I refund that amount immediately.' },
      { id: 'prepare', question: 'What do I need to have ready?',
        answer: 'Your logo, text and images. Copywriting, extra languages, a contact form, booking and online payments are not part of the fixed price. If you need any of them, say so in your first message, and your proposal states the price.' },
    ],
  };
}
