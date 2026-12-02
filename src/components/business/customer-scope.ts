// cspell:words afklarer afprøve behøver bygger Funen gjort hjælper hjemmesider hvem hvilket
// cspell:words lettere linjer momsbehandling mulighed omtrentligt opgavens opnå også privatkunder
// cspell:words projekter resultatet samarbejder SDaaS specifikation teknisk tekniske tilbyder
// cspell:words tjeneste understøtte valg virksomheder vurdering vælge webapps ønskede

// Confirmed public invitation only (#149), not server-side order authorization.
// Outside-EU obligations and portal enforcement remain open under #147 and #146.
export const customerScope = {
  en: {
    title: 'Who I work with',
    audience: 'Private customers and businesses in Denmark and the rest of the EU.',
    boundary: 'We confirm the scope, price and applicable VAT before agreeing a project. Projects outside the EU need a separate assessment before I can make an offer.',
  },
  da: {
    title: 'Hvem jeg samarbejder med',
    audience: 'Privatkunder og virksomheder i Danmark og resten af EU.',
    boundary: 'Vi afklarer opgavens omfang, pris og momsbehandling, før vi aftaler et projekt. Projekter uden for EU kræver en særskilt vurdering, før jeg kan give et tilbud.',
  },
} as const;

// Permanent invitation after verified source-owned publication (#149).
export const customerScopeCopy = {
  en: {
    title: 'Software development as a service | Devantler Tech',
    description: 'Software development for private customers and businesses in Denmark and the EU. Websites, web apps and integrations with optional hosting.',
    intro: 'I offer Software Development as a Service (SDaaS) from Funen, Denmark. I build websites, web apps and integrations for private customers and businesses across the EU, with optional hosting.',
    contactText: 'Send me a few lines about your project and what you’d like to make easier. A rough budget and timing help, but you don’t need to arrive with a technical specification.',
    footer: 'Websites and software for private customers and businesses in Denmark and the EU.',
    websiteDescription: 'Present what you do with a clear, professional website.',
    firstStep: 'Share what you want to achieve, the problem you want solved, your budget and your preferred timing.',
    principle: 'You get a chance to try the result and a practical handover. The technical choices serve what you need to get done.',
  },
  da: {
    title: 'Softwareudvikling som en tjeneste | Devantler Tech',
    description: 'Softwareudvikling til privatkunder og virksomheder i Danmark og EU. Hjemmesider, webapps og integrationer med mulighed for hosting.',
    intro: 'Jeg tilbyder softwareudvikling som en tjeneste (SDaaS) fra Fyn. Jeg bygger hjemmesider, webapps og integrationer til privatkunder og virksomheder i Danmark og resten af EU. Du kan også vælge hosting.',
    contactText: 'Send mig et par linjer om dit projekt og det, du gerne vil gøre lettere. Et omtrentligt budget og en tidsplan hjælper, men du behøver ikke en teknisk specifikation.',
    footer: 'Hjemmesider og software til privatkunder og virksomheder i Danmark og EU.',
    websiteDescription: 'Præsenter det, du laver, med en klar og professionel hjemmeside.',
    firstStep: 'Fortæl, hvad du vil opnå, hvilket problem du vil løse, dit budget og din ønskede tidsplan.',
    principle: 'Du får mulighed for at afprøve resultatet og en praktisk overdragelse. De tekniske valg skal understøtte det, du har brug for at få gjort.',
  },
} as const;
