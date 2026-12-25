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
    founderNote: 'There is no account manager or large team behind the scenes. You talk directly to the person building your project. I use AI tools to develop and review software, and I am responsible for what I deliver. We plan manageable iterations so each gets proper attention alongside my other commitments.',
    approachTitle: 'What working together looks like',
    principles: [
      { title: 'A clear first version, with room to grow', text: 'We agree what the software needs to do first, what it costs and what can wait. Larger applications grow through further iterations with agreed scope and prices.' },
      { title: 'Included maintenance, agreed development', text: 'Hosting includes bug fixes, security updates and routine maintenance. Optional Pace subscriptions cover ongoing feature development. I am not personally available 24/7; human support terms are agreed for each project.' },
      { title: 'Something you can understand and use', text: 'You get a chance to try the result and a practical handover. The technical choices serve the work your business needs to get done.' }
    ],
    backgroundTitle: 'Background & public work',
    backgroundText: 'My background spans software development, developer tools and running applications. The CV contains the professional detail; the public projects and journal show the work itself.',
    cv: 'Download Nikolai’s CV (English PDF)',
    github: 'Explore Nikolai’s public code',
    projectsTitle: 'Projects by Devantler Tech',
    projectsIntro: 'Tools, libraries and ideas to build on, alongside websites and web apps made here.',
    openTitle: 'Built in the open',
    openIntro: 'A collection of tools, libraries, templates and a game in development. Some are building blocks you can use; others offer ideas to learn from. None requires a paid subscription.',
    starSnapshot: 'Ordered by GitHub stars, checked',
    reuseNote: 'Check each repository’s licence before reusing its code.',
    moreProducts: 'More tools, libraries & templates',
    engineeringTitle: 'The checks behind the work',
    engineeringIntro: 'Examples from the public portfolio: KSail runs Go tests and linting, plus CodeQL analysis. GitHub’s advanced security tooling also includes secret scanning and dependency alerts. The Wedding App has browser and accessibility tests. Agents help with review and updates under documented merge rules; I remain responsible for delivery.',
    engineeringScope: 'These are working practices, not a certification or a promise of flawless software. Checks are selected for each project. Routine maintenance is included with hosting.',
    engineeringSources: ['KSail: tests & linting', 'KSail: CodeQL security analysis', 'Wedding App: accessibility tests', 'Portfolio: maintenance & review rules'],
    pluginsTitle: 'Agent Plugins',
    platformText: 'The GitOps hosting project behind my own apps. Its public repository shows how I manage Kubernetes workloads; the reusable starting point is the separate Platform template above.',
    platformScope: 'A project example, not a hosting guarantee. Availability, support and running costs are agreed for each client project.',
    active: 'Active technical projects',
    completed: 'Completed projects & research',
    english: 'Technical details and journal articles are in English.',
    contact: 'Discuss your project',
    projectIndex: 'Project sections',
    currentLabel: 'Public software',
    realScreenshot: 'The actual KSail terminal interface.',
    researchLabel: 'Earlier work · not a current offering',
    researchTitle: 'Research & completed work',
    researchProject: 'Data products & data spaces',
    researchText: 'My master’s research explored how independent data products could work together in a data space, with a prototype built in .NET. It is background research, not a service you can buy.',
    thesis: 'Read the thesis (English PDF)',
    researchExpand: 'Research background & diagrams (English)'
  },
  da: {
    aboutTitle: 'Om Devantler Tech',
    aboutDescription: 'Mød Nikolai Emil Damm, stifteren og udvikleren bag Devantler Techs enkeltmandsvirksomhed på Fyn.',
    aboutIntro: 'Én person, fra den første samtale til den færdige software.',
    founderRole: 'Stifter og udvikler',
    founderText: 'Jeg hedder Nikolai. Devantler Tech er min uafhængige softwarevirksomhed på Fyn. Jeg bygger hjemmesider, webapps og services og vedligeholder en række udviklerværktøjer med offentlig kildekode.',
    founderNote: 'Der er ingen kundekonsulent eller stort team bag kulisserne. Du taler direkte med den, der bygger dit projekt. Jeg bruger AI-værktøjer, når jeg udvikler og gennemgår software, og jeg har selv ansvaret for det, jeg leverer. Vi planlægger overskuelige etaper, så hver etape får ordentlig opmærksomhed ved siden af mine øvrige forpligtelser.',
    approachTitle: 'Sådan samarbejder vi',
    principles: [
      { title: 'En klar første version med plads til at vokse', text: 'Vi aftaler, hvad softwaren skal kunne først, hvad det koster, og hvad der kan vente. Større applikationer vokser gennem nye etaper med aftalt omfang og pris.' },
      { title: 'Inkluderet vedligeholdelse, aftalt udvikling', text: 'Hosting omfatter fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse. Valgfrie Pace-abonnementer dækker løbende udvikling af nye funktioner. Jeg er ikke personligt til rådighed døgnet rundt; personlig support aftales for hvert projekt.' },
      { title: 'Noget, du kan forstå og bruge', text: 'Du får mulighed for at afprøve resultatet og en praktisk overdragelse. De tekniske valg skal understøtte det arbejde, din virksomhed har brug for at få gjort.' }
    ],
    backgroundTitle: 'Baggrund og offentlige projekter',
    backgroundText: 'Min baggrund omfatter softwareudvikling, udviklerværktøjer og drift af applikationer. CV’et indeholder de faglige detaljer; de offentlige projekter og journalen viser selve arbejdet.',
    cv: 'Hent Nikolais CV (engelsk PDF)',
    github: 'Se Nikolais offentlige kode',
    projectsTitle: 'Projekter fra Devantler Tech',
    projectsIntro: 'Værktøjer, biblioteker og idéer at bygge videre på samt hjemmesider og webapps lavet her.',
    openTitle: 'Udviklet i det åbne',
    openIntro: 'En samling af værktøjer, biblioteker, skabeloner og et spil under udvikling. Nogle er byggesten, du kan bruge; andre giver idéer at lære af. Ingen kræver et betalt abonnement.',
    starSnapshot: 'Sorteret efter GitHub-stjerner, kontrolleret',
    reuseNote: 'Se licensen i hvert repositorium, før du genbruger koden.',
    moreProducts: 'Flere værktøjer, biblioteker og skabeloner',
    engineeringTitle: 'Kontrollen bag arbejdet',
    engineeringIntro: 'Eksempler fra den offentlige portefølje: KSail kører Go-tests og kodekontrol samt CodeQL-analyse. GitHubs avancerede sikkerhedsværktøjer omfatter også scanning efter hemmeligheder og advarsler om afhængigheder. Wedding App har browser- og tilgængelighedstests. Agenter hjælper med gennemgang og opdateringer efter dokumenterede mergeregler; jeg har stadig ansvaret for leveringen.',
    engineeringScope: 'Det er arbejdsmetoder, ikke en certificering eller et løfte om fejlfri software. Kontrollen vælges til hvert projekt. Løbende vedligeholdelse er inkluderet i hosting.',
    engineeringSources: ['KSail: tests og kodekontrol', 'KSail: CodeQL-sikkerhedsanalyse', 'Wedding App: tilgængelighedstests', 'Porteføljen: vedligeholdelse og reviewregler'],
    pluginsTitle: 'Agent Plugins',
    platformText: 'GitOps-hostingprojektet bag mine egne apps. Det offentlige repositorium viser, hvordan jeg håndterer Kubernetes-workloads; den genbrugelige startpakke er den separate Platform-skabelon ovenfor.',
    platformScope: 'Et projekteksempel, ikke en hostinggaranti. Tilgængelighed, support og driftsudgifter aftales for hvert kundeprojekt.',
    active: 'Aktive tekniske projekter (engelsk)',
    completed: 'Afsluttede projekter og forskning (engelsk)',
    english: 'Tekniske detaljer og journalartikler er på engelsk.',
    contact: 'Tal om dit projekt',
    projectIndex: 'Projektsektioner',
    currentLabel: 'Offentlig software',
    realScreenshot: 'Den faktiske KSail-brugerflade i terminalen.',
    researchLabel: 'Tidligere arbejde · ikke et aktuelt tilbud',
    researchTitle: 'Forskning og afsluttede projekter',
    researchProject: 'Dataprodukter og datarum',
    researchText: 'Mit speciale undersøgte, hvordan selvstændige dataprodukter kunne samarbejde i et datarum, med en prototype bygget i .NET. Det er baggrundsforskning, ikke en ydelse, du kan købe.',
    thesis: 'Læs specialet (engelsk PDF)',
    researchExpand: 'Forskningsbaggrund og diagrammer (engelsk)'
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
