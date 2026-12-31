// The heading in the picture that apps show for a link to a service page. It is the heading of that
// page, and `src/assets/brand/share-card.html` draws it. No price or date: apps keep a picture for long.
export const shareCards = {
  en: {
    websites: 'Fixed-price website development',
    'web-apps': 'Fixed-price web app development',
    integrations: 'Fixed-price systems integration'
  },
  da: {
    websites: 'Få lavet en hjemmeside til fast pris',
    'web-apps': 'Få lavet en webapp til fast pris',
    integrations: 'Systemintegration til fast pris'
  }
} as const

export type ShareCard = keyof typeof shareCards.en
