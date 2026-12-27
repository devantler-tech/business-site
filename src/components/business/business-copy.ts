import { publishedOffer } from './published-offer.ts'
import { paceAvailability, paceHostingCopy, pacePriceSummary } from './addons.ts'
import { customerScopeCopy } from './customer-scope.ts'
import { companyCopy } from './company-copy.ts'
export type Locale = 'en' | 'da'

// Fixed VAT-inclusive prices for the scope each offer describes, not a checkout
// catalogue. Work beyond that scope gets its own fixed-price quote; no hourly rates.
/** Danish VAT rate, in percent, included in the VAT-inclusive guide prices. */
export const vatRatePercent = 25

// VAT-inclusive fixed prices the maintainer approved on 15 November 2026: a one-time
// project price plus an optional monthly hosting price. Each has a whole-krone net amount.
export const vatInclusiveOffers = [
  { id: 'website', setup: 6000, monthly: 300 },
  { id: 'app', setup: 15000, monthly: 800 },
  { id: 'service', setup: 9500, monthly: 500 }
] as const

/** Launch offer: the first `limit` customers who order a project with hosting get
 * `percent` off its one-time price. Hosting stays at the normal monthly price. */
export const launchDiscount = { percent: 25, limit: 50 } as const

/** The last day of the launch offer, even when fewer than `limit` customers have ordered. */
export const launchEnds = { en: '31 March 2027', da: '31. marts 2027' } as const

/** The line by the prices about the right of withdrawal, and the section of the terms it links to. */
export const withdrawalCopy = {
  en: { text: 'Private customers have a 14-day right of withdrawal.', link: 'See how it works', section: 'Your right of withdrawal (private customers)' },
  da: { text: 'Er du privatkunde, har du 14 dages fortrydelsesret.', link: 'Se, hvordan den virker', section: 'Din fortrydelsesret (privatkunder)' }
} as const

/** The one-time launch price; throws when it is not whole kroner. */
export function launchSetupOf (setup: number): number {
  const price = (setup * (100 - launchDiscount.percent)) / 100
  if (!Number.isInteger(price)) throw new Error(`Launch price of ${setup} is not whole kroner`)
  return price
}

/** When the launch offer ends and who confirms a place: the launch note's closing
 * sentences, which the buyer answers repeat wherever they name the launch price. */
export function launchAvailability (locale: Locale): string {
  return locale === 'da'
    ? `Tilbuddet ophører, når den ${launchDiscount.limit}. kunde har bestilt, dog senest den ${launchEnds.da}, og derefter gælder de normale engangspriser. Dit skriftlige tilbud bekræfter, om der stadig er en plads til introduktionsprisen.`
    : `The offer ends when the ${launchDiscount.limit}th customer has ordered, or after ${launchEnds.en} at the latest, and the normal one-time prices apply after that. Your proposal confirms whether the introductory price is still available.`
}

/** The whole-krone net amount inside a VAT-inclusive total; throws when it is not exact. */
export function netOf (total: number): number {
  const net = (total * 100) / (100 + vatRatePercent)
  if (!Number.isInteger(net)) throw new Error(`VAT-inclusive total ${total} has no whole-krone net amount`)
  return net
}

/** Approved VAT-inclusive guide prices, independent of presentation releases. */
export function guideOffers (): typeof vatInclusiveOffers { return vatInclusiveOffers }

/** Every setup and monthly price carries its localized VAT marker. */
export function vatPriceMarker (locale: Locale): string {
  return locale === 'da' ? 'inkl. moms' : 'incl. VAT'
}

/** A whole-krone price as the price cards show it: "DKK 6,000" in English, "6.000 kr." in Danish. */
export function formatDkk (locale: Locale, value: number): string {
  const amount = new Intl.NumberFormat(locale === 'da' ? 'da-DK' : 'en-GB').format(value)
  return locale === 'da' ? `${amount} kr.` : `DKK ${amount}`
}

/** Lower-cases only the first letter, so "A web API" reads "a web API" mid-sentence. */
export const lowerFirst = (text: string): string => text.charAt(0).toLocaleLowerCase() + text.slice(1)

/** Home search title and description in the words buyers search with. The website
 * price is the offer data's normal one-time price, never a second copy of it. It includes
 * Danish VAT, which every private customer pays, in Denmark and elsewhere in the EU, and so
 * do businesses in Denmark. EU businesses outside Denmark are charged without Danish VAT
 * (reverse charge), so the description never offers them this price. */
export function searchCopy (locale: Locale): { title: string, description: string } {
  const website = vatInclusiveOffers.find(offer => offer.id === 'website')
  if (website == null) throw new Error('The website offer has no price')
  const price = `${formatDkk(locale, website.setup)} ${vatPriceMarker(locale)}`
  return locale === 'da'
    ? {
        title: 'Få lavet hjemmeside til fast pris – Fyn | Devantler Tech',
        description: `Hjemmeside til fast pris: ${price} for privatkunder i Danmark og EU samt virksomheder i Danmark. Også webapps og webservices. Gratis første samtale.`
      }
    : {
        title: 'Fixed-price websites and web apps | Devantler Tech',
        description: `Fixed-price website: ${price} for private customers in Denmark and the EU and businesses in Denmark. Web apps too. Free first consultation.`
      }
}

export const linkedInUrl = 'https://www.linkedin.com/in/nikolai-emil-damm-14a786150/'
/** Permanent customer invitation with independent identity and offer choices. */
export function createBusinessCopy (companyIdentityEnabled: boolean, revisedOffer: boolean) {
  const previewCopy = {
    en: {
      title: 'Websites & software for businesses | Devantler Tech',
      description: 'Websites, web apps and web services for Danish businesses. Agreed prices, step-by-step development and optional hosting from Devantler Tech.',
      skip: 'Skip to content',
      navigation: 'Main navigation',
      language: 'Choose language',
      appearance: 'Appearance',
      system: 'System',
      light: 'Light',
      dark: 'Dark',
      projectsNav: 'Projects',
      aboutNav: 'About',
      journalNav: 'Journal',
      footerIdentity: 'Nikolai Emil Damm’s one-person software business on Funen, Denmark.',
      services: 'Services & prices',
      work: 'Selected work',
      products: 'Products',
      process: 'How it works',
      contact: 'Get in touch',
      contactAbout: 'Get in touch about',
      eyebrow: 'Hi, I’m Nikolai.',
      headline: 'I build websites\nand useful software.',
      intro: 'Devantler Tech is my independent software business on Funen, Denmark. I build websites, web apps and services for businesses—and I’m the person you’ll talk to about your project.',
      primary: 'Tell me what you need',
      secondary: 'Explore services',
      availability: 'Booking projects now – work starts January 2027',
      availabilityOpen: 'Open for new projects',
      promise: ['Clear scope, room to grow', 'Build + optional hosting', 'Direct contact with the developer'],
      developerRole: 'Developer behind Devantler Tech · Funen, Denmark',
      developerNote: 'You’ll work directly with me, from our first conversation to the handover.',
      publicCode: 'My code on GitHub',
      servicesTitle: 'What I can help you with',
      servicesIntro: 'Your first project has a fixed-price proposal with an agreed scope and schedule. The first consultation is free.',
      // Each offer card compares the normal and launch one-time prices, with hosting on its own line.
      starting: 'One-time project price',
      monthly: 'Optional hosting:',
      perMonth: '/ month',
      currency: 'DKK',
      fixedPriceLabel: 'Fixed price',
      normalLabel: 'Normal price after the introductory offer',
      regularPriceLabel: 'Normal price without the introductory discount',
      noHostingPriceNote: 'The normal one-time price applies to projects ordered without hosting.',
      launchLabel: `Introductory price for the first ${launchDiscount.limit} customers who choose hosting, until ${launchEnds.en} at the latest`,
      launchAfter: 'After that,',
      hostingExcluded: ', not included in the one-time price',
      launchNote: `Introductory offer: the first ${launchDiscount.limit} customers who order a project together with hosting get ${launchDiscount.percent}% off its one-time price. Hosting is charged at the normal monthly price. ${launchAvailability('en')}`,
      offerCopy: [
        { title: 'A website', description: 'Make your business easy to find, understand and contact.', includes: ['Up to 5 straightforward pages', 'Mobile-friendly design', 'Your content, services and contact details', 'Basic search and sharing metadata'], boundary: 'You supply your logo, text and images. Copywriting, extra languages, a contact form, booking and online payments are not included in the price. If you need any of them, your proposal states the price before you accept.' },
        { title: 'A web app', description: 'Build a tool around the way you work, from a focused first version to a larger application.', includes: ['A clearly defined first workflow', 'A focused browser-based interface', 'Agreed data inputs and outputs', 'Testing and a practical handover'], boundary: 'The fixed price covers an agreed first version with one workflow. More workflows, complex permissions, payments, sensitive data and integrations are not included in the price. If you need any of them, your proposal states the price before you accept.' },
        { title: 'A web service', description: 'Connect a process or let two systems exchange useful information.', includes: ['One bounded automation or connection', 'Agreed inputs, outputs and limits', 'Basic operating documentation', 'Testing against the agreed use case'], boundary: 'Your initial proposal sets the scope of integrations and processing and describes charges for external subscriptions and APIs.' }
      ],
      otherRequest: {
        title: 'Other requests',
        description: 'Have a project that doesn’t fit a website, web app or web service? Tell me what you have in mind.',
        assessment: 'Assessed individually',
        includes: ['A conversation about your needs', 'An honest assessment of whether I can help', 'A proposal if the project is a good fit'],
        boundary: 'I assess each request individually. If I can help, we agree the scope, timing and price before work begins.',
        action: 'Discuss your request'
      },
      priceNote: 'Prices are fixed prices in DKK for the scope each offer describes. Domains, external tools and usage-based charges are additional unless included in your proposal. Hosted projects include backups and routine maintenance in the agreed monthly price; capacity and human support terms are specified in your proposal. Prices include 25% Danish VAT.',
      hostingTitle: 'Hosting that fits the project—not the other way around.',
      hostingLocation: 'Optional hosting runs in the EU, on Hetzner servers. This covers where your project runs; domains, email, backups and other connected services can use other providers and locations.',
      hostingText: [paceHostingCopy.en.hosting, `${paceHostingCopy.en.pace} ${paceAvailability.en} ${pacePriceSummary('en')}`, paceHostingCopy.en.priceApproval],
      fitTitle: 'A good fit for planned, manageable work.',
      fitText: 'Self-healing software and tailored agents help handle supported incidents. Problems needing human judgment are escalated; automatic recovery is not guaranteed for every incident. I am not personally available 24/7. Human support hours and response expectations are agreed for each project.',
      workTitle: 'A couple of things I’ve worked on',
      workIntro: 'These started as projects for my family. They give you an idea of the websites and web apps I work with; they aren’t paid client commissions.',
      workPreviewAlt: 'Screenshot of AS Coaching og Vaner’s homepage.',
      workPreviewAction: 'View larger (opens in a new tab)',
      workVisitAction: 'Visit website',
      weddingPreviewAlt: 'Anonymized preview of the Wedding App guest homepage.',
      weddingPreviewNote: 'Anonymized guest-view demo. Names, date, location and countdown are hidden.',
      workItems: [
        { id: 'coaching', title: 'AS Coaching og Vaner', kind: 'Family project · Business website', text: 'A website hosted for a family member: an example of a focused online presence.' },
        { id: 'wedding', title: 'Wedding App', kind: 'Family project · Web app', text: 'A self-hosted service created around a family wedding.' }
      ],
      portfolioLink: 'Explore the project portfolio',
      portfolioBridge: 'Beyond websites, I build KSail for creating and operating Kubernetes clusters, and reusable tools for AI coding assistants. The public portfolio shows that work in depth.',
      subscriptionNote: 'No paid product subscriptions are available yet. Open-source offerings are not being replaced by paid-only versions.',
      qualityTitle: 'Clear scope. Serious engineering.',
      qualityItems: [
        { title: 'Checks before delivery', text: 'Automated tests, linters and browser checks help catch regressions and keep changes maintainable.' },
        { title: 'Security as a routine', text: 'GitHub security scans and dependency checks help flag risky code, exposed secrets and outdated packages.' },
        { title: 'Maintained with care', text: 'Agents help review changes and keep dependencies current. I remain responsible for what ships.' }
      ],
      qualityScope: 'Checks fit the project. Hosting includes backups. Capacity and human support terms are specified in your proposal.',
      qualityLink: 'See the checks in practice',
      profile: 'About Devantler Tech',
      blog: 'Read the journal',
      technical: 'Technical projects',
      contactTitle: 'What would make your working day easier?',
      contactText: 'Send me a few lines about your business and what you’d like to make easier. A rough budget and timing help, but you don’t need to arrive with a technical specification.',
      contactAction: companyIdentityEnabled ? 'Email me' : 'Message me on LinkedIn',
      contactAlternative: 'Or find me on LinkedIn',
      copyAddress: 'Copy the email address',
      addressCopied: 'Copied. Paste it into your email.',
      addressCopyFailed: 'Copying failed. Select the address instead.',
      inquirySubject: 'Project inquiry – Devantler Tech',
      inquiryPrompts: ['Hi Nikolai,', 'What I’d like to build or make easier', 'My timing and budget, if known'],
      contactNote: companyIdentityEnabled
        ? 'The email link opens your email app. There is no instant-support service.'
        : 'The link opens Nikolai’s public LinkedIn profile. There is no instant-support service.',
      registrationType: companyCopy.en.type,
      footer: 'Websites, software and hosting for businesses.',
      englishNote: 'The journal and technical documentation are currently in English.'
    },
    da: {
      title: 'Hjemmesider og software til virksomheder | Devantler Tech',
      description: 'Hjemmesider, webapps og webservices til danske virksomheder. Aftalte priser, udvikling i etaper og valgfri hosting hos Devantler Tech.',
      skip: 'Spring til indhold',
      navigation: 'Hovednavigation',
      language: 'Vælg sprog',
      appearance: 'Udseende',
      system: 'System',
      light: 'Lys',
      dark: 'Mørk',
      projectsNav: 'Projekter',
      aboutNav: 'Om virksomheden',
      journalNav: 'Journal (engelsk)',
      footerIdentity: 'En softwarevirksomhed på Fyn, drevet af Nikolai Emil Damm.',
      services: 'Ydelser og priser',
      work: 'Udvalgte projekter',
      products: 'Produkter',
      process: 'Sådan foregår det',
      contact: 'Kontakt',
      contactAbout: 'Kontakt mig om',
      eyebrow: 'Hej, jeg hedder Nikolai.',
      headline: 'Jeg bygger hjemmesider\nog nyttig software.',
      intro: 'Devantler Tech er min uafhængige softwarevirksomhed på Fyn. Jeg bygger hjemmesider, webapps og services til virksomheder—og det er mig, du taler med om dit projekt.',
      primary: 'Fortæl om dit behov',
      secondary: 'Se ydelserne',
      availability: 'Tager imod bestillinger nu – arbejdet starter i januar 2027',
      availabilityOpen: 'Åben for nye projekter',
      promise: ['Klart omfang, plads til at vokse', 'Udvikling og valgfri hosting', 'Direkte kontakt med udvikleren'],
      developerRole: 'Udvikleren bag Devantler Tech · Fyn, Danmark',
      developerNote: 'Du samarbejder direkte med mig, fra vores første samtale til overdragelsen.',
      publicCode: 'Min kode på GitHub',
      servicesTitle: 'Det kan jeg hjælpe dig med',
      servicesIntro: 'Dit første projekt får et fastpristilbud med aftalt omfang og tidsplan. Den første samtale er gratis.',
      starting: 'Engangspris for projektet',
      monthly: 'Valgfri hosting:',
      perMonth: '/ måned',
      currency: 'kr.',
      fixedPriceLabel: 'Fast pris',
      normalLabel: 'Normalpris efter introduktionstilbuddet',
      regularPriceLabel: 'Normalpris uden introduktionsrabat',
      noHostingPriceNote: 'Bestiller du uden hosting, gælder den normale engangspris.',
      launchLabel: `Introduktionspris for de første ${launchDiscount.limit} kunder, der vælger hosting, dog senest til og med ${launchEnds.da}`,
      launchAfter: 'Derefter',
      hostingExcluded: ', ikke inkluderet i engangsprisen',
      launchNote: `Introduktionstilbud: De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, får ${launchDiscount.percent} % rabat på projektets engangspris. Hosting koster den normale månedspris. ${launchAvailability('da')}`,
      offerCopy: [
        { title: 'En hjemmeside', description: 'Gør det nemt at finde, forstå og kontakte din virksomhed.', includes: ['Op til 5 enkle sider', 'Mobilvenligt design', 'Dit indhold, dine ydelser og kontaktoplysninger', 'Grundlæggende metadata til søgning og deling'], boundary: 'Du leverer logo, tekst og billeder. Tekstforfatning, ekstra sprog, kontaktformular, booking og onlinebetaling er ikke med i prisen. Har du brug for noget af det, står prisen i dit tilbud, før du siger ja.' },
        { title: 'En webapp', description: 'Byg et værktøj til din måde at arbejde på, fra en afgrænset første version til en større applikation.', includes: ['En klart afgrænset første arbejdsgang', 'En fokuseret brugerflade i browseren', 'Aftalte data ind og ud', 'Test og en praktisk overdragelse'], boundary: 'Den faste pris dækker en aftalt første version med én arbejdsgang. Flere arbejdsgange, komplekse adgangsrettigheder, betaling, følsomme data og integrationer er ikke med i prisen. Har du brug for noget af det, står prisen i dit tilbud, før du siger ja.' },
        { title: 'En webservice', description: 'Forbind en proces, eller lad to systemer udveksle nyttig information.', includes: ['Én afgrænset automatisering eller forbindelse', 'Aftalte input, output og begrænsninger', 'Grundlæggende driftsdokumentation', 'Test af den aftalte anvendelse'], boundary: 'Dit første tilbud beskriver omfanget af integrationer og databehandling og oplyser udgifter til eksterne abonnementer og API’er.' }
      ],
      otherRequest: {
        title: 'Andre opgaver',
        description: 'Passer dit projekt ikke til en hjemmeside, webapp eller webservice? Fortæl mig, hvad du har i tankerne.',
        assessment: 'Vurderes individuelt',
        includes: ['En samtale om dit behov', 'En ærlig vurdering af, om jeg kan hjælpe', 'Et forslag, hvis projektet er et godt match'],
        boundary: 'Jeg vurderer hver opgave individuelt. Hvis jeg kan hjælpe, aftaler vi omfang, tidsplan og pris, før arbejdet begynder.',
        action: 'Lad os tale om din opgave'
      },
      priceNote: 'Priserne er faste priser i danske kroner for det omfang, hver ydelse beskriver. Domæner, eksterne værktøjer og forbrugsafhængige gebyrer kommer oveni, medmindre de er med i tilbuddet. Hostede projekter har backup og løbende vedligeholdelse med i den aftalte månedspris; kapacitet og personlig support beskrives i tilbuddet. Priserne er inkl. 25 % moms.',
      hostingTitle: 'Hosting, der passer til projektet—ikke omvendt.',
      hostingLocation: 'Den valgfrie hosting kører i EU på servere hos Hetzner. Det gælder, hvor dit projekt kører; domæner, e-mail, backup og andre tilknyttede tjenester kan bruge andre leverandører og placeringer.',
      hostingText: [paceHostingCopy.da.hosting, `${paceHostingCopy.da.pace} ${paceAvailability.da} ${pacePriceSummary('da')}`, paceHostingCopy.da.priceApproval],
      fitTitle: 'Til planlagt og overskueligt arbejde.',
      fitText: 'Selvhelende software og specialtilpassede agenter hjælper ved understøttede driftshændelser. Problemer, der kræver menneskelig vurdering, eskaleres; automatisk genopretning er ikke garanteret ved alle hændelser. Jeg er ikke personligt til rådighed døgnet rundt. Menneskelig support og forventninger til svartid aftales for hvert projekt.',
      workTitle: 'Et par ting, jeg har arbejdet på',
      workIntro: 'De begyndte som projekter for min familie. De giver et indtryk af de hjemmesider og webapps, jeg arbejder med; de er ikke betalte kundeopgaver.',
      workPreviewAlt: 'Skærmbillede af AS Coaching og Vaners forside.',
      workPreviewAction: 'Se større billede (åbner i en ny fane)',
      workVisitAction: 'Besøg hjemmesiden',
      weddingPreviewAlt: 'Anonymiseret forhåndsvisning af Wedding Apps gæsteforside.',
      weddingPreviewNote: 'Anonymiseret demo af gæstevisningen. Navne, dato, sted og nedtælling er skjult.',
      workItems: [
        { id: 'coaching', title: 'AS Coaching og Vaner', kind: 'Familieprojekt · Hjemmeside', text: 'En hjemmeside hostet for et familiemedlem: et eksempel på en fokuseret tilstedeværelse online.' },
        { id: 'wedding', title: 'Wedding App', kind: 'Familieprojekt · Webapp', text: 'En selvhostet tjeneste bygget i forbindelse med et bryllup i familien.' }
      ],
      portfolioLink: 'Se projektporteføljen',
      portfolioBridge: 'Ud over hjemmesider bygger jeg KSail til at oprette og drive Kubernetes-klynger og genbrugelige værktøjer til AI-kodeassistenter. Den offentlige portefølje viser arbejdet i dybden.',
      subscriptionNote: 'Der tilbydes endnu ingen betalte produktabonnementer. Open source-tilbud erstattes ikke af udgaver, der kun kan købes.',
      qualityTitle: 'Klart omfang. Solidt håndværk.',
      qualityItems: [
        { title: 'Kontrol før levering', text: 'Automatiske tests, kodekontrol og browsertests hjælper med at fange fejl og gøre ændringer nemmere at vedligeholde.' },
        { title: 'Sikkerhed som en rutine', text: 'GitHubs sikkerhedsscanning og kontrol af afhængigheder hjælper med at opdage risikabel kode, lækkede hemmeligheder og forældede pakker.' },
        { title: 'Vedligeholdt med omtanke', text: 'Agenter hjælper med at gennemgå ændringer og holde afhængigheder opdateret. Jeg har stadig ansvaret for det, der leveres.' }
      ],
      qualityScope: 'Kontrollen tilpasses projektet. Hosting omfatter backup. Kapacitet og personlig support beskrives i tilbuddet.',
      qualityLink: 'Se kontrollen i praksis',
      profile: 'Om Devantler Tech',
      blog: 'Læs journalen (engelsk)',
      technical: 'Tekniske projekter (engelsk)',
      contactTitle: 'Hvad ville gøre din arbejdsdag lettere?',
      contactText: 'Send mig et par linjer om din virksomhed og det, du gerne vil gøre lettere. Et omtrentligt budget og en tidsplan hjælper, men du behøver ikke en teknisk specifikation.',
      contactAction: companyIdentityEnabled ? 'Skriv en e-mail til mig' : 'Skriv til mig på LinkedIn',
      contactAlternative: 'Eller find mig på LinkedIn',
      copyAddress: 'Kopiér e-mailadressen',
      addressCopied: 'Kopieret. Sæt den ind i din e-mail.',
      addressCopyFailed: 'Adressen blev ikke kopieret. Markér den i stedet.',
      inquirySubject: 'Projektforespørgsel – Devantler Tech',
      inquiryPrompts: ['Hej Nikolai,', 'Det vil jeg gerne bygge eller gøre lettere', 'Min tidsplan og mit budget, hvis jeg kender dem'],
      contactNote: companyIdentityEnabled
        ? 'E-maillinket åbner dit e-mailprogram. Der er ingen øjeblikkelig support.'
        : 'Linket åbner Nikolais offentlige LinkedIn-profil. Der er ingen øjeblikkelig support.',
      registrationType: companyCopy.da.type,
      footer: 'Hjemmesider, software og hosting til virksomheder.',
      englishNote: 'Journal og teknisk dokumentation er foreløbig på engelsk.'
    }
  } as const

  const selected = revisedOffer
    ? previewCopy
    : {
        en: { ...previewCopy.en, ...publishedOffer.copy.en, hostingText: [publishedOffer.copy.en.hostingText] },
        da: { ...previewCopy.da, ...publishedOffer.copy.da, hostingText: [publishedOffer.copy.da.hostingText] }
      } as const

  return {
    en: {
      ...selected.en,
      ...customerScopeCopy.en,
      ...searchCopy('en'),
      offerCopy: selected.en.offerCopy.map((offer, index) => index === 0 ? { ...offer, description: customerScopeCopy.en.websiteDescription } : offer)
    },
    da: {
      ...selected.da,
      ...customerScopeCopy.da,
      ...searchCopy('da'),
      offerCopy: selected.da.offerCopy.map((offer, index) => index === 0 ? { ...offer, description: customerScopeCopy.da.websiteDescription } : offer)
    }
  }
}
