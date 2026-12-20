export const professionalWork = {
  en: {
    heading: 'Selected work',
    intro: 'A public website you can visit, and tools you can explore.',
    kind: 'A public website',
    text: 'A website for AS Coaching og Vaner that brings coaching programmes, prices and contact options together in a calm, clear design.',
  },
  da: {
    heading: 'Udvalgt arbejde',
    intro: 'En offentlig hjemmeside, du kan besøge, og værktøjer, du kan udforske.',
    kind: 'En offentlig hjemmeside',
    text: 'En hjemmeside for AS Coaching og Vaner, der præsenterer coachingforløb, priser og kontaktmuligheder i et roligt og overskueligt design.',
  },
} as const;

export const coachingCaseId = 'as-coaching-og-vaner';

export const coachingCase = {
  en: {
    link: 'Read the case study',
    detail: 'A new client can compare coaching programmes and prices on one page, then book a free introductory conversation from the programme they are considering.',
    inquiryLabel: 'Email me about your website',
    subject: 'Website enquiry from the AS Coaching case study',
  },
  da: {
    link: 'Læs om projektet',
    detail: 'En ny klient kan sammenligne coachingforløb og priser på én side og booke en gratis startsamtale direkte fra det forløb, de overvejer.',
    inquiryLabel: 'Skriv om din hjemmeside',
    subject: 'Hjemmeside på Fyn',
    projectInquirySubject: 'Hjemmeside – AS Coaching og Vaner',
  },
} as const;

export const bookkeeperCase = {
  url: 'https://github.com/devantler-tech/bookkeeper',
  en: {
    kind: 'Open-source integration',
    title: 'From invoice email to accounting voucher',
    detail: 'Devantler Tech built Bookkeeper to pick up supplier invoice attachments from a connected mailbox and send them to Numina as vouchers. It retries interrupted transfers so invoices can move into the usual review workflow.',
    sourceLabel: 'Explore Bookkeeper on GitHub',
    serviceLabel: 'See integration services and prices',
    inquiryLabel: 'Email me about your integration',
    subject: 'Integration enquiry from Bookkeeper',
    inquiryQuestions: [
      'What would you like to automate?',
      'Which systems are involved?',
      'When would you like it ready? (Optional)',
    ],
  },
  da: {
    kind: 'Integration med åben kildekode',
    title: 'Fra faktura i indbakken til bilag i regnskabet',
    detail: 'Devantler Tech har bygget Bookkeeper til at hente vedhæftede leverandørfakturaer fra en tilsluttet mailboks og sende dem til Numina som bilag. Værktøjet prøver igen ved afbrudte overførsler, så fakturaerne kan komme videre til den sædvanlige gennemgang.',
    sourceLabel: 'Se Bookkeeper på GitHub',
    serviceLabel: 'Se integrationsydelser og priser',
    inquiryLabel: 'Skriv om din integration',
    subject: 'Integrationsprojekt via Bookkeeper',
    inquiryQuestions: [
      'Hvad vil du gerne automatisere?',
      'Hvilke systemer drejer det sig om?',
      'Hvornår skal det være klar? (Valgfrit)',
    ],
  },
} as const;
