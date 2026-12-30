// The three service pages and the price overview, as the menu and the pages themselves name them.
export type Service = 'websites' | 'web-apps' | 'integrations'

export const serviceNavigation = {
  en: {
    menu: 'Services',
    label: 'Service pages',
    services: {
      websites: { title: 'Websites', text: 'Show what you do and how to reach you' },
      'web-apps': { title: 'Web apps', text: 'Collect sign-ups and requests in one place' },
      integrations: { title: 'Integrations', text: 'Let two systems pass information on by themselves' }
    },
    prices: { title: 'Compare prices', text: 'One-time prices and hosting, side by side' }
  },
  da: {
    menu: 'Ydelser',
    label: 'Sider om ydelser',
    services: {
      websites: { title: 'Hjemmesider', text: 'Vis, hvad du laver, og hvordan man får fat i dig' },
      'web-apps': { title: 'Webapps', text: 'Saml tilmeldinger og ønsker ét sted' },
      integrations: { title: 'Integrationer', text: 'Lad to systemer sende oplysninger videre af sig selv' }
    },
    prices: { title: 'Sammenlign priser', text: 'Engangspriser og hosting side om side' }
  }
} as const
