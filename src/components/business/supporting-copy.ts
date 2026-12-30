import { publishedOffer } from './published-offer.ts'
import type { Locale } from './business-copy.ts'
import { customerScopeCopy } from './customer-scope.ts'

export const previewSupporting = {
  en: {
    aboutTitle: 'About Devantler Tech',
    aboutDescription: 'Meet Nikolai Emil Damm, the founder and developer behind Devantler Tech’s one-person software business on Funen, Denmark.',
    aboutIntro: 'One person, from the first conversation to the finished software.',
    founderRole: 'Founder & developer',
    founderText: 'I’m Nikolai. Devantler Tech is my independent software business on Funen, Denmark. I build websites, web apps and services, and maintain a collection of developer tools with public source code.',
    founderNote: 'There is no account manager or large team behind the scenes. You talk directly to the person building your project. I use AI agents to write much of the code. I plan the work and review it before you get it, and I am responsible for it. We plan manageable iterations so each gets proper attention alongside my other commitments.',
    approachTitle: 'What working together looks like',
    principles: [
      { title: 'A clear first version, with room to grow', text: 'We agree what the software needs to do first, what it costs and what can wait. Larger applications grow through further iterations with agreed scope and prices.' },
      { title: 'Included maintenance, agreed development', text: 'Hosting includes bug fixes, security updates and routine maintenance. Optional Pace subscriptions cover ongoing feature development. For now, only customers in Denmark can order Pace. I am not personally available 24/7; human support terms are agreed for each project.' },
      { title: 'Something you can understand and use', text: 'You get a chance to try the result and a practical handover. The technical choices serve the work your business needs to get done.' }
    ],
    backgroundTitle: 'Background & public work',
    backgroundBeforeProjects: 'My background spans software development, developer tools and running applications. The CV contains the professional detail; the ',
    backgroundProjects: 'public projects',
    backgroundAfterProjects: ' and journal show the work itself.',
    cv: 'Download Nikolai’s CV (English PDF)',
    github: 'Explore Nikolai’s public code',
    projectsTitle: 'Projects by Devantler Tech',
    contact: 'Discuss your project',
    engineeringTitle: 'The checks behind the work',
    engineeringIntro: 'Examples from the public portfolio: KSail runs Go tests and linting, plus CodeQL analysis. GitHub’s advanced security tooling also includes secret scanning and dependency alerts. The Wedding App has browser and accessibility tests. Agents help with review and updates under documented merge rules; I remain responsible for delivery.',
    engineeringScope: 'These are working practices, not a certification or a promise of flawless software. Checks are selected for each project. Routine maintenance is included with hosting.',
    engineeringSources: ['KSail: tests & linting', 'KSail: CodeQL security analysis', 'Wedding App: accessibility tests', 'Portfolio: maintenance & review rules'],
  },
  da: {
    aboutTitle: 'Om Devantler Tech',
    aboutDescription: 'Mød Nikolai Emil Damm, stifteren og udvikleren bag Devantler Techs enkeltmandsvirksomhed på Fyn.',
    aboutIntro: 'Én person, fra den første samtale til den færdige software.',
    founderRole: 'Stifter og udvikler',
    founderText: 'Jeg hedder Nikolai. Devantler Tech er min uafhængige softwarevirksomhed på Fyn. Jeg bygger hjemmesider, webapps og services og vedligeholder en række udviklerværktøjer med offentlig kildekode.',
    founderNote: 'Der er ingen kundekonsulent eller stort team bag kulisserne. Du taler direkte med den, der bygger dit projekt. Jeg bruger AI-agenter til at skrive en stor del af koden. Jeg planlægger arbejdet og gennemgår det, før du får det, og det er mig, der har ansvaret for det. Vi planlægger overskuelige etaper, så hver etape får ordentlig opmærksomhed ved siden af mine øvrige forpligtelser.',
    approachTitle: 'Sådan samarbejder vi',
    principles: [
      { title: 'En klar første version med plads til at vokse', text: 'Vi aftaler, hvad softwaren skal kunne først, hvad det koster, og hvad der kan vente. Større applikationer vokser gennem nye etaper med aftalt omfang og pris.' },
      { title: 'Inkluderet vedligeholdelse, aftalt udvikling', text: 'Hosting omfatter fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse. Valgfrie Pace-abonnementer dækker løbende udvikling af nye funktioner. Pace kan indtil videre kun bestilles af kunder i Danmark. Jeg er ikke personligt til rådighed døgnet rundt; personlig support aftales for hvert projekt.' },
      { title: 'Noget, du kan forstå og bruge', text: 'Du får mulighed for at afprøve resultatet og en praktisk overdragelse. De tekniske valg skal understøtte det arbejde, din virksomhed har brug for at få gjort.' }
    ],
    backgroundTitle: 'Baggrund og offentlige projekter',
    backgroundBeforeProjects: 'Min baggrund omfatter softwareudvikling, udviklerværktøjer og drift af applikationer. CV’et indeholder de faglige detaljer; de ',
    backgroundProjects: 'offentlige projekter',
    backgroundAfterProjects: ' og journalen viser selve arbejdet.',
    cv: 'Hent Nikolais CV (engelsk PDF)',
    github: 'Se Nikolais offentlige kode',
    projectsTitle: 'Projekter fra Devantler Tech',
    contact: 'Tal om dit projekt',
    engineeringTitle: 'Kontrollen bag arbejdet',
    engineeringIntro: 'Eksempler fra den offentlige portefølje: KSail kører Go-tests og kodekontrol samt CodeQL-analyse. GitHubs avancerede sikkerhedsværktøjer omfatter også scanning efter hemmeligheder og advarsler om afhængigheder. Wedding App har browser- og tilgængelighedstests. Agenter hjælper med gennemgang og opdateringer efter dokumenterede mergeregler; jeg har stadig ansvaret for leveringen.',
    engineeringScope: 'Det er arbejdsmetoder, ikke en certificering eller et løfte om fejlfri software. Kontrollen vælges til hvert projekt. Løbende vedligeholdelse er inkluderet i hosting.',
    engineeringSources: ['KSail: tests og kodekontrol', 'KSail: CodeQL-sikkerhedsanalyse', 'Wedding App: tilgængelighedstests', 'Porteføljen: vedligeholdelse og reviewregler'],
  }
} as const

type SupportingCopy = {
  [Language in Locale]: Omit<typeof previewSupporting[Language], keyof typeof publishedOffer.supporting[Language]>
  & Record<Exclude<keyof typeof publishedOffer.supporting[Language], 'principles'>, string>
  & { principles: Array<{ title: string, text: string }> }
}

/** Select public supporting copy without reading framework or private environment. */
export function createSupportingCopy (revisedOffer: boolean): SupportingCopy {
  const selected = revisedOffer
    ? previewSupporting
    : {
        en: { ...previewSupporting.en, ...publishedOffer.supporting.en },
        da: { ...previewSupporting.da, ...publishedOffer.supporting.da }
      }
  return {
    en: { ...selected.en, principles: selected.en.principles.map((item, index) => index === 2 ? { ...item, text: customerScopeCopy.en.principle } : item) },
    da: { ...selected.da, principles: selected.da.principles.map((item, index) => index === 2 ? { ...item, text: customerScopeCopy.da.principle } : item) }
  }
}
