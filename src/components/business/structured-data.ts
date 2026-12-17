import { lowerFirst, type Locale } from './business-copy.ts';
import type { FaqEntry } from './faq-copy.ts';
import company from '../../data/company.json' with { type: 'json' };

// schema.org data for the home page: the business, its fixed VAT-inclusive prices and
// the visible buyer questions. Callers pass the page's own offer data, so prices are
// never copied here. No postal address: the address belongs only on the company page,
// so the business is an Organization, not a LocalBusiness type, which expects one.

export type StructuredOffer = { id: string; title: string; description: string; setup: number; monthly: number };
export type HomeStructuredInput = {
  locale: Locale;
  description: string;
  catalogue: string;
  offers: readonly StructuredOffer[];
  faq?: readonly FaqEntry[];
  email?: string;
  logo: string;
  image: string;
  /** The founder's own profiles; they describe the person, so the business node has none. */
  founderSameAs: readonly string[];
};

const origin = 'https://devantler.tech';
const areas = {
  en: [{ '@type': 'Country', name: 'Denmark' }, { '@type': 'Place', name: 'European Union' }],
  da: [{ '@type': 'Country', name: 'Danmark' }, { '@type': 'Place', name: 'EU' }],
} as const;
const hostingName = { en: (title: string) => `Hosting for ${lowerFirst(title)}`, da: (title: string) => `Hosting af ${lowerFirst(title)}` };

const vatIncluded = (price: number) => ({ '@type': 'PriceSpecification', price, priceCurrency: 'DKK', valueAddedTaxIncluded: true });
// The prices include Danish VAT, which applies to buyers in Denmark; EU businesses
// outside Denmark are not charged it. The business still serves the EU (areaServed).
const vatRegion = 'DK';

/** The home page's JSON-LD, escaped for an inline data block. */
export function homeStructuredData(input: HomeStructuredInput): string {
  const url = `${origin}/${input.locale === 'da' ? 'da/' : ''}`;
  const absolute = (path: string) => new URL(path, origin).href;
  const business = {
    '@type': 'Organization',
    '@id': `${url}#business`,
    name: company.name,
    url,
    description: input.description,
    logo: absolute(input.logo),
    image: absolute(input.image),
    ...(input.email ? { email: input.email } : {}),
    founder: { '@type': 'Person', name: company.owner, sameAs: input.founderSameAs },
    areaServed: areas[input.locale],
    knowsLanguage: ['da', 'en'],
    hasOfferCatalog: {
      '@type': 'OfferCatalog',
      name: input.catalogue,
      itemListElement: input.offers.flatMap(offer => [
        {
          '@type': 'Offer',
          '@id': `${url}#offer-${offer.id}`,
          name: offer.title,
          itemOffered: { '@type': 'Service', name: offer.title, description: offer.description },
          price: offer.setup,
          priceCurrency: 'DKK',
          priceSpecification: vatIncluded(offer.setup),
          eligibleRegion: vatRegion,
        },
        {
          '@type': 'Offer',
          '@id': `${url}#offer-${offer.id}-hosting`,
          name: hostingName[input.locale](offer.title),
          itemOffered: { '@type': 'Service', name: hostingName[input.locale](offer.title) },
          price: offer.monthly,
          priceCurrency: 'DKK',
          priceSpecification: {
            ...vatIncluded(offer.monthly),
            '@type': 'UnitPriceSpecification',
            referenceQuantity: { '@type': 'QuantitativeValue', value: 1, unitCode: 'MON' },
          },
          eligibleRegion: vatRegion,
        },
      ]),
    },
  };
  const faq = input.faq?.length ? [{
    '@type': 'FAQPage',
    '@id': `${url}#faq`,
    inLanguage: input.locale,
    mainEntity: input.faq.map(entry => ({
      '@type': 'Question',
      name: entry.question,
      acceptedAnswer: { '@type': 'Answer', text: entry.answer },
    })),
  }] : [];
  const data = { '@context': 'https://schema.org', '@graph': [business, ...faq] };
  return JSON.stringify(data).replaceAll('<', '\\u003c');
}
