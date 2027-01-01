import { lowerFirst, type Locale } from './business-copy.ts';
import { serviceAreas } from './customer-scope.ts';
import type { FaqEntry } from './faq-copy.ts';
import company from '../../data/company.json' with { type: 'json' };

// schema.org data for the home page: the site, the business, its fixed VAT-inclusive prices and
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
  /** Public profiles for the founder's Person node. */
  founderSameAs: readonly string[];
};

const origin = 'https://devantler.tech';
const businessId = `${origin}/#business`;
const businessProfiles = ['https://github.com/devantler-tech'] as const;
const areas = {
  en: [{ '@type': 'Country', name: 'Denmark' }, { '@type': 'Place', name: 'European Union' }],
  da: [{ '@type': 'Country', name: 'Danmark' }, { '@type': 'Place', name: 'EU' }],
} as const;
const hostingName = { en: (title: string) => `Hosting for ${lowerFirst(title)}`, da: (title: string) => `Hosting af ${lowerFirst(title)}` };

const vatIncluded = (price: number) => ({ '@type': 'PriceSpecification', price, priceCurrency: 'DKK', valueAddedTaxIncluded: true });
const monthlyVatIncluded = (price: number) => ({
  ...vatIncluded(price),
  '@type': 'UnitPriceSpecification',
  referenceQuantity: { '@type': 'QuantitativeValue', value: 1, unitCode: 'MON' },
});

const homeUrl = (locale: Locale) => `${origin}/${locale === 'da' ? 'da/' : ''}`;

const jsonLd = (graph: readonly object[]) =>
  JSON.stringify({ '@context': 'https://schema.org', '@graph': graph }).replaceAll('<', '\\u003c');

/** The home page's JSON-LD, escaped for an inline data block. */
export function homeStructuredData(input: HomeStructuredInput): string {
  const url = homeUrl(input.locale);
  const absolute = (path: string) => new URL(path, origin).href;
  const website = { '@type': 'WebSite', name: company.name, url: `${origin}/` };
  const business = {
    '@type': 'Organization',
    '@id': businessId,
    name: company.name,
    url,
    sameAs: businessProfiles,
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
        },
        {
          '@type': 'Offer',
          '@id': `${url}#offer-${offer.id}-hosting`,
          name: hostingName[input.locale](offer.title),
          itemOffered: { '@type': 'Service', name: hostingName[input.locale](offer.title) },
          price: offer.monthly,
          priceCurrency: 'DKK',
          priceSpecification: monthlyVatIncluded(offer.monthly),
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
  return jsonLd([business, website, ...faq]);
}

export type ServicePage = {
  route: 'websites' | 'web-apps' | 'integrations';
  title: string;
  intro: string;
};

type ServiceStructuredInput = ServicePage & {
  locale: Locale;
  project: { name: string; price: number };
  hosting: { name: string; price: number };
  launch?: { name: string; price: number; description: string };
};

/** Public service-page copy and offers from the same data as the rendered prices. */
export function serviceStructuredData(input: ServiceStructuredInput): string {
  const home = homeUrl(input.locale);
  const url = `${home}${input.route}/`;
  const area = serviceAreas[input.locale];
  const provider = { '@id': businessId };
  const areaServed = [{ '@type': 'Country', name: area.country }, { '@type': 'Place', name: area.region }];
  function offer(fragment: string, price: number, name: string, priceSpecification = vatIncluded(price)) {
    return { '@type': 'Offer', '@id': `${url}#${fragment}`, name, price, priceCurrency: 'DKK', priceSpecification };
  }
  const launch = input.launch;
  const introductoryOffers = launch ? [{ ...offer('introductory-offer', launch.price, launch.name), description: launch.description }] : [];
  return jsonLd([
    { '@type': 'Organization', ...provider, name: company.name, url: home, sameAs: businessProfiles, location: { '@type': 'Place', name: area.base } },
    {
      '@type': 'Service', '@id': `${url}#service`, url, name: input.title, description: input.intro, provider, areaServed,
      offers: [offer('project-offer', input.project.price, input.project.name), ...introductoryOffers],
    },
    {
      '@type': 'Service', '@id': `${url}#hosting`, name: input.hosting.name, provider, areaServed,
      offers: offer('hosting-offer', input.hosting.price, input.hosting.name, monthlyVatIncluded(input.hosting.price)),
    },
    {
      '@type': 'BreadcrumbList', '@id': `${url}#breadcrumbs`, itemListElement: [
        { '@type': 'ListItem', position: 1, name: company.name, item: home },
        { '@type': 'ListItem', position: 2, name: input.title, item: url },
      ],
    },
  ]);
}
