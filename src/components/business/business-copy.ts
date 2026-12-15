import { publishedOffer } from './published-offer.ts'
import { paceHostingCopy, pacePriceSummary } from './addons.ts'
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

/** The one-time launch price; throws when it is not whole kroner. */
export function launchSetupOf (setup: number): number {
  const price = (setup * (100 - launchDiscount.percent)) / 100
  if (!Number.isInteger(price)) throw new Error(`Launch price of ${setup} is not whole kroner`)
  return price
}

/** The whole-krone net amount inside a VAT-inclusive total; throws when it is not exact. */
export function netOf (total: number): number {
  const net = (total * 100) / (100 + vatRatePercent)
  if (!Number.isInteger(net)) throw new Error(`VAT-inclusive total ${total} has no whole-krone net amount`)
  return net
}

/** Approved VAT-inclusive guide prices, independent of presentation releases. */
export function guideOffers (): typeof vatInclusiveOffers {
  return vatInclusiveOffers
}

/** Every setup and monthly price carries its localized VAT marker. */
export function vatPriceMarker (locale: Locale): string {
  return locale === 'da' ? 'inkl. moms' : 'incl. VAT'
}

export const linkedInUrl = 'https://www.linkedin.com/in/nikolai-emil-damm-14a786150/'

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
    eyebrow: 'Hi, I’m Nikolai.',
    headline: 'I build websites\nand useful software.',
    intro: 'Devantler Tech is my independent software business on Funen, Denmark. I build websites, web apps and services for businesses—and I’m the person you’ll talk to about your project.',
    primary: 'Tell me what you need',
    secondary: 'Explore services',
    availability: 'Planning projects from January 2027',
    promise: ['Clear scope, room to grow', 'Build + optional hosting', 'Direct contact with the developer'],
    developerRole: 'Developer behind Devantler Tech · Funen, Denmark',
    developerNote: 'You’ll work directly with me, from our first conversation to the handover.',
    publicCode: 'My code on GitHub',
    servicesTitle: 'What I can help you with',
    servicesIntro: 'Your first project has a fixed-price proposal with an agreed scope and schedule. The first consultation is free.',
    // The price pair on each offer card: the normal one-time price (struck through, as it
    // applies only after the launch offer) beside the launch price, then hosting on its own
    // line, which the one-time price never includes.
    starting: 'One-time project price',
    monthly: 'Optional hosting:',
    perMonth: '/ month',
    currency: 'DKK',
    normalLabel: `Normal price after the first ${launchDiscount.limit} customers`,
    launchLabel: `Launch price: first ${launchDiscount.limit} customers who choose hosting`,
    hostingExcluded: ', not included in the one-time price',
    launchNote: `Launch offer: the first ${launchDiscount.limit} customers who order a project together with hosting get ${launchDiscount.percent}% off its one-time price. Hosting is charged at the normal monthly price. The offer ends when the ${launchDiscount.limit}th customer has ordered, and the normal one-time prices apply after that. Your proposal confirms whether a launch place is still available.`,
    offerCopy: [
      { title: 'A website', description: 'Make your business easy to find, understand and contact.', includes: ['Up to 5 straightforward pages', 'Mobile-friendly design', 'Your content, services and contact details', 'Basic search and sharing metadata'], boundary: 'You supply your logo, text and images. Your initial proposal sets the scope for copywriting, extra languages, booking and online payments.' },
      { title: 'A web app', description: 'Build a tool around the way you work, from a focused first version to a larger application.', includes: ['A clearly defined first workflow', 'A focused browser-based interface', 'Agreed data inputs and outputs', 'Testing and a practical handover'], boundary: 'The fixed price covers an agreed first version. Your initial proposal sets the scope for workflows, permissions, payments, sensitive data and integrations.' },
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
    priceNote: 'Prices are indicative and in DKK. Domains, external tools and usage-based charges are additional unless included in your quote. Hosted projects include routine maintenance in the agreed monthly price; capacity, backups and human support terms are specified in your quote. Prices include 25% Danish VAT.',
    hostingTitle: 'Hosting that fits the project—not the other way around.',
    hostingLocation: 'Optional hosting runs in the EU, on Hetzner servers. This covers where your project runs; domains, email, backups and other connected services can use other providers and locations.',
    hostingText: [paceHostingCopy.en.hosting, `${paceHostingCopy.en.pace} ${pacePriceSummary('en')}`, paceHostingCopy.en.priceApproval],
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
    qualityScope: 'Checks fit the project. Capacity, backups and human support terms are specified in your quote.',
    qualityLink: 'See the checks in practice',
    processTitle: 'A clear agreement before a line of code.',
    steps: [
      { title: 'Describe the need', text: 'Share what your business does, the problem you want solved, your budget and your preferred timing.' },
      { title: 'Agree the first iteration', text: 'Review the initial project quote in the portal. It covers deliverables, price, hosting needs, ownership, support and the expected schedule.' },
      { title: 'Review, launch, grow', text: 'Try the result before launch. With a Pace subscription, you can use the portal to prioritize new features after launch.' }
    ],
    profile: 'About Devantler Tech',
    blog: 'Read the journal',
    technical: 'Technical projects',
    contactTitle: 'What would make your working day easier?',
    contactText: 'Send me a few lines about your business and what you’d like to make easier. A rough budget and timing help, but you don’t need to arrive with a technical specification.',
    contactAction: 'Message me on LinkedIn',
    contactAlternative: 'Or find me on LinkedIn',
    contactNote: 'The link opens Nikolai’s public LinkedIn profile. There is no automatic booking or instant-support service.',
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
    eyebrow: 'Hej, jeg hedder Nikolai.',
    headline: 'Jeg bygger hjemmesider\nog nyttig software.',
    intro: 'Devantler Tech er min uafhængige softwarevirksomhed på Fyn. Jeg bygger hjemmesider, webapps og services til virksomheder—og det er mig, du taler med om dit projekt.',
    primary: 'Fortæl om dit behov',
    secondary: 'Se ydelserne',
    availability: 'Planlægger projekter fra januar 2027',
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
    normalLabel: `Normalpris efter de første ${launchDiscount.limit} kunder`,
    launchLabel: `Introduktionspris: de første ${launchDiscount.limit} kunder, der vælger hosting`,
    hostingExcluded: ', ikke inkluderet i engangsprisen',
    launchNote: `Introduktionstilbud: De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, får ${launchDiscount.percent} % rabat på projektets engangspris. Hosting koster den normale månedspris. Tilbuddet ophører, når den ${launchDiscount.limit}. kunde har bestilt, og derefter gælder de normale engangspriser. Dit skriftlige tilbud bekræfter, om der stadig er en plads til introduktionsprisen.`,
    offerCopy: [
      { title: 'En hjemmeside', description: 'Gør det nemt at finde, forstå og kontakte din virksomhed.', includes: ['Op til 5 enkle sider', 'Mobilvenligt design', 'Dit indhold, dine ydelser og kontaktoplysninger', 'Grundlæggende metadata til søgning og deling'], boundary: 'Du leverer logo, tekst og billeder. Dit første tilbud beskriver omfanget af tekstforfatning, ekstra sprog, booking og onlinebetaling.' },
      { title: 'En webapp', description: 'Byg et værktøj til din måde at arbejde på, fra en afgrænset første version til en større applikation.', includes: ['En klart afgrænset første arbejdsgang', 'En fokuseret brugerflade i browseren', 'Aftalte data ind og ud', 'Test og en praktisk overdragelse'], boundary: 'Den faste pris dækker en aftalt første version. Dit første tilbud beskriver omfanget af arbejdsgange, adgangsrettigheder, betaling, følsomme data og integrationer.' },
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
    priceNote: 'Priserne er vejledende og i danske kroner. Domæner, eksterne værktøjer og forbrugsafhængige gebyrer kommer oveni, medmindre de er med i tilbuddet. Hostede projekter har løbende vedligeholdelse med i den aftalte månedspris; kapacitet, backup og menneskelig support beskrives i tilbuddet. Priserne er inkl. 25 % moms.',
    hostingTitle: 'Hosting, der passer til projektet—ikke omvendt.',
    hostingLocation: 'Den valgfrie hosting kører i EU på servere hos Hetzner. Det gælder, hvor dit projekt kører; domæner, e-mail, backup og andre tilknyttede tjenester kan bruge andre leverandører og placeringer.',
    hostingText: [paceHostingCopy.da.hosting, `${paceHostingCopy.da.pace} ${pacePriceSummary('da')}`, paceHostingCopy.da.priceApproval],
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
    qualityScope: 'Kontrollen tilpasses projektet. Kapacitet, backup og personlig support beskrives i tilbuddet.',
    qualityLink: 'Se kontrollen i praksis',
    processTitle: 'En klar aftale før den første linje kode.',
    steps: [
      { title: 'Beskriv dit behov', text: 'Fortæl, hvad din virksomhed laver, hvilket problem du vil løse, dit budget og din ønskede tidsplan.' },
      { title: 'Aftal den første etape', text: 'Gennemgå projektets første tilbud i kundeportalen. Her står leverancer, pris, hostingbehov, ejerskab, support og den forventede tidsplan.' },
      { title: 'Afprøv, lancér, udbyg', text: 'Afprøv resultatet før lancering. Med et Pace-abonnement kan du bruge kundeportalen til at prioritere nye funktioner efter lancering.' }
    ],
    profile: 'Om Devantler Tech',
    blog: 'Læs journalen (engelsk)',
    technical: 'Tekniske projekter (engelsk)',
    contactTitle: 'Hvad ville gøre din arbejdsdag lettere?',
    contactText: 'Send mig et par linjer om din virksomhed og det, du gerne vil gøre lettere. Et omtrentligt budget og en tidsplan hjælper, men du behøver ikke en teknisk specifikation.',
    contactAction: 'Skriv til mig på LinkedIn',
    contactAlternative: 'Eller find mig på LinkedIn',
    contactNote: 'Linket åbner Nikolais offentlige LinkedIn-profil. Der er ingen automatisk booking eller øjeblikkelig support.',
    registrationType: companyCopy.da.type,
    footer: 'Hjemmesider, software og hosting til virksomheder.',
    englishNote: 'Journal og teknisk dokumentation er foreløbig på engelsk.'
  }
} as const

const emailContact = {
  en: { contactAction: 'Email me', contactNote: 'The email link opens your email app. There is no automatic booking or instant-support service.' },
  da: { contactAction: 'Skriv en email til mig', contactNote: 'Emaillinket åbner dit emailprogram. Der er ingen automatisk booking eller øjeblikkelig support.' }
} as const

type PreviewBusinessCopy = typeof previewCopy
type PublishedBusinessCopy = typeof publishedOffer.copy
type PublishedBusinessLocale<Language extends Locale> =
  Omit<PreviewBusinessCopy[Language], keyof PublishedBusinessCopy[Language]> & PublishedBusinessCopy[Language]
interface BusinessOffer { title: string, description: string, includes: readonly string[], boundary: string }
interface BusinessStep { title: string, text: string }
type BusinessCopy = {
  [Language in Locale]: Omit<PreviewBusinessCopy[Language] | PublishedBusinessLocale<Language>,
  keyof typeof customerScopeCopy[Language] | 'contactAction' | 'contactNote' | 'hostingText' | 'offerCopy' | 'steps'
  >
  & typeof customerScopeCopy[Language]
  & {
    contactAction: string
    contactNote: string
    offerCopy: BusinessOffer[]
    steps: BusinessStep[]
    hostingText: readonly string[]
  }
}

/** Permanent customer invitation with independent identity and offer choices. */
export function createBusinessCopy (companyIdentityEnabled: boolean, revisedOffer: boolean): BusinessCopy {
  const preview = companyIdentityEnabled
    ? {
        en: { ...previewCopy.en, ...emailContact.en },
        da: { ...previewCopy.da, ...emailContact.da }
      }
    : previewCopy
  const selected = revisedOffer
    ? preview
    : {
        en: { ...preview.en, ...publishedOffer.copy.en, hostingText: [publishedOffer.copy.en.hostingText] },
        da: { ...preview.da, ...publishedOffer.copy.da, hostingText: [publishedOffer.copy.da.hostingText] }
      } as const

  return {
    en: {
      ...selected.en,
      ...customerScopeCopy.en,
      offerCopy: selected.en.offerCopy.map((offer, index) => index === 0 ? { ...offer, description: customerScopeCopy.en.websiteDescription } : offer),
      steps: selected.en.steps.map((step, index) => index === 0 ? { ...step, text: customerScopeCopy.en.firstStep } : step)
    },
    da: {
      ...selected.da,
      ...customerScopeCopy.da,
      offerCopy: selected.da.offerCopy.map((offer, index) => index === 0 ? { ...offer, description: customerScopeCopy.da.websiteDescription } : offer),
      steps: selected.da.steps.map((step, index) => index === 0 ? { ...step, text: customerScopeCopy.da.firstStep } : step)
    }
  }
}
