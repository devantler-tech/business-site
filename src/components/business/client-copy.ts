import { publishedOffer } from './published-offer.ts'

/**
 * Build shared bilingual quality/portfolio copy without framework configuration.
 * Use published offer wording unless the caller explicitly enables its revision.
 */
export function createClientCopy (revisedOffer: boolean) {
  const previewClientCopy = {
    en: {
      qualityEyebrow: 'Care built in',
      qualityTitle: 'Useful software. Built with care.',
      qualityIntro: 'Every project deserves careful attention to quality and security.',
      quality: [
        { title: 'Quality you can try', text: 'Important journeys are tested before delivery. You get to try the result, so we can check that it does the job you agreed to.' },
        { title: 'Security from the start', text: 'Automated checks help spot risky changes and outdated software. Access and data needs are considered as part of the project—not left until the end.' },
        { title: 'A responsible handover', text: 'Changes are reviewed before they ship. You know who built the work, how to use it and what ongoing care has been agreed.' }
      ],
      qualityScope: 'Checks are chosen for each project; they are not a certification or a promise of flawless software. Hosting includes backups, bug fixes, security updates and routine maintenance. Capacity and human support terms are specified in your proposal.',
      portfolioBridge: 'Websites, web apps and practical tools. Explore selected work by Devantler Tech.',
      productVisit: 'Explore KSail',
      journal: 'Stories behind the work (English)'
    },
    da: {
      qualityEyebrow: 'Omtanke fra starten',
      qualityTitle: 'Nyttig software. Bygget med omtanke.',
      qualityIntro: 'Hvert projekt fortjener omtanke for kvalitet og sikkerhed.',
      quality: [
        { title: 'Kvalitet, du kan afprøve', text: 'Vigtige brugerforløb testes før levering. Du får mulighed for at afprøve resultatet, så vi kan kontrollere, at det løser den aftalte opgave.' },
        { title: 'Sikkerhed fra starten', text: 'Automatiske kontroller hjælper med at opdage risikable ændringer og forældet software. Adgang og databehov tænkes ind i projektet—ikke først til sidst.' },
        { title: 'En ansvarlig overdragelse', text: 'Ændringer gennemgås før udgivelse. Du ved, hvem der har bygget løsningen, hvordan den bruges, og hvilken løbende vedligeholdelse der er aftalt.' }
      ],
      qualityScope: 'Kontrollen vælges til hvert projekt; den er ikke en certificering eller et løfte om fejlfri software. Hosting omfatter backup, fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse. Kapacitet og personlig support aftales i tilbuddet.',
      portfolioBridge: 'Hjemmesider, webapps og nyttige værktøjer. Se udvalgte projekter fra Devantler Tech.',
      productVisit: 'Se mere om KSail',
      journal: 'Historierne bag arbejdet (engelsk)'
    }
  } as const

  return revisedOffer
    ? previewClientCopy
    : {
        en: { ...previewClientCopy.en, ...publishedOffer.clientCopy.en },
        da: { ...previewClientCopy.da, ...publishedOffer.clientCopy.da }
      } as const
}
