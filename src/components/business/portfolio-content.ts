export const projectInquiryFallback = {
  da: (address: string) => `Du kan også skrive til ${address} og nævne det eksempel, du har i tankerne.`,
  en: (address: string) => `You can also write to ${address} and mention the example you have in mind.`,
}

export const portfolioText = {
  da: {
    pageIntro: 'Hjemmesider, webapps og værktøjer, jeg har bygget. Besøg dem, prøv dem, og få idéer til dit eget projekt.',
    reuse: 'Hvert projekt har sin egen licens. Se projektets vilkår før genbrug.',
    work: 'Udvalgt arbejde',
    intro: 'En hjemmeside, en webapp og en integration. Du kan åbne eller prøve dem alle tre.',
    services: { websites: 'Hjemmesider til fast pris', 'web-apps': 'Webapps til fast pris', integrations: 'Integrationer til fast pris' },
    tools: 'Værktøjer med offentlig kildekode',
    toolsIntro: 'Jeg bygger og vedligeholder også værktøjer til andre udviklere. Alle kan læse koden.',
    wider: 'Udforsk resten af mit offentlige arbejde',
    project: 'Se koden',
    khoistDocs: 'Læs vejledningen (engelsk)',
    agentPluginsGuide: 'Læs installationsvejledningen',
    sponsor: 'Støt vores arbejde på GitHub'
  },
  en: {
    pageIntro: 'Websites, web apps and tools I have built. Visit them, try them, and get ideas for a project of your own.',
    reuse: 'Each project has its own licence. Check its terms before reuse.',
    work: 'Selected work',
    intro: 'A website, a web app and an integration. You can open or try all three.',
    services: { websites: 'Fixed-price websites', 'web-apps': 'Fixed-price web apps', integrations: 'Fixed-price integrations' },
    tools: 'Tools with public source',
    toolsIntro: 'I also build and maintain tools for other developers. Anyone can read the code.',
    wider: 'Explore the rest of my public work',
    project: 'See the code',
    khoistDocs: 'Read the guides',
    agentPluginsGuide: 'Read the installation guide',
    sponsor: 'Sponsor our work on GitHub'
  }
} as const

export const ksailStories = {
  da: {
    lead: 'Fra den første opsætning til den daglige drift.',
    steps: [
      { title: 'Opret', body: 'Skab et ensartet fundament til dine applikationer.' },
      { title: 'Udgiv', body: 'Flyt ændringer i applikationerne ud i miljøet.' },
      { title: 'Driv', body: 'Se dine applikationer og administrer miljøet.' }
    ],
    detail: 'Se desktopprogrammet',
    newTab: 'åbner i en ny fane',
    privacy: 'Klyngeoversigt med private oplysninger skjult.'
  },
  en: {
    lead: 'From first setup to everyday operation.',
    steps: [
      { title: 'Set up', body: 'Create a consistent foundation for your applications.' },
      { title: 'Deploy', body: 'Move application changes into the environment.' },
      { title: 'Operate', body: 'Inspect your applications and manage the environment.' }
    ],
    detail: 'View the desktop interface',
    newTab: 'opens in a new tab',
    privacy: 'Cluster overview with private details masked.'
  }
} as const

export const legacyAnchors: Record<string, string[]> = {
  ksail: ['️-ksail---'],
  khoist: ['data-product-controller', '-data-product-controller--'],
  'world-at-ruin': ['️-world-at-ruin--'],
  '.github': ['-reusable-workflows-', '-actions-'],
  'agent-plugins': ['-agent-plugins---'],
  'provider-upjet-unifi': ['-unifi-provider---'],
  'kyverno-policies': ['️-kyverno-policies--']
}
