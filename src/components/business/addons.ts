// The standard add-ons, at fixed VAT-inclusive prices in whole kroner. The
// portal sells exactly these (server/internal/identity/offerings.json `addons`);
// scripts/proposal-offerings.test.mjs fails when the two differ. Anything else
// gets a fixed-price quote. The launch discount never applies to an add-on.
export interface AddOnText { title: string, description: string }
export interface AddOn {
  id: string
  kind: 'one-time' | 'monthly'
  price: number
  offerings: readonly string[]
  max?: number
  tier?: 'slow' | 'medium' | 'fast'
  text: { en: AddOnText, da: AddOnText }
}

const paceWait = {
  en: 'After seven days without a turn, your request takes priority if you have some of your monthly share left. No fixed delivery date.',
  da: 'Har dit ønske ventet syv dage på sin næste tur, kommer det foran, hvis du har noget af månedens andel tilbage. Ingen fast leveringsdato.'
}

export const standardAddons: readonly AddOn[] = [
  {
    id: 'pace-slow',
    kind: 'monthly',
    price: 500,
    offerings: ['website', 'app', 'service'],
    tier: 'slow',
    text: {
      en: { title: 'Slow Pace', description: `New features of any size, one at a time. Medium and Fast Pace usually come first. ${paceWait.en}` },
      da: { title: 'Slow Pace', description: `Nye funktioner af enhver størrelse, én ad gangen. Medium Pace og Fast Pace kommer normalt først. ${paceWait.da}` }
    }
  },
  {
    id: 'pace-medium',
    kind: 'monthly',
    price: 1500,
    offerings: ['website', 'app', 'service'],
    tier: 'medium',
    text: {
      en: { title: 'Medium Pace', description: `New features of any size, one at a time. Medium Pace usually comes before Slow Pace and after Fast Pace. ${paceWait.en}` },
      da: { title: 'Medium Pace', description: `Nye funktioner af enhver størrelse, én ad gangen. Medium Pace kommer normalt før Slow Pace og efter Fast Pace. ${paceWait.da}` }
    }
  },
  {
    id: 'pace-fast',
    kind: 'monthly',
    price: 3000,
    offerings: ['website', 'app', 'service'],
    tier: 'fast',
    text: {
      en: { title: 'Fast Pace', description: `New features of any size, one at a time. Fast Pace usually comes first. ${paceWait.en}` },
      da: { title: 'Fast Pace', description: `Nye funktioner af enhver størrelse, én ad gangen. Fast Pace kommer normalt først. ${paceWait.da}` }
    }
  },
  {
    id: 'statistics',
    kind: 'monthly',
    price: 75,
    offerings: ['website', 'app'],
    text: {
      en: { title: 'Visitor statistics', description: 'Privacy-friendly visitor statistics without cookies, on the Devantler Tech platform.' },
      da: { title: 'Besøgsstatistik', description: 'Privatlivsvenlig besøgsstatistik uden cookies på Devantler Tech-platformen.' }
    }
  },
  {
    id: 'email',
    kind: 'monthly',
    price: 100,
    offerings: ['website', 'app', 'service'],
    text: {
      en: { title: 'Email sending', description: "Your project sends email, such as receipts and notifications, through the platform's mail sender." },
      da: { title: 'Afsendelse af e-mail', description: 'Dit projekt sender e-mail, fx kvitteringer og beskeder, gennem platformens afsender.' }
    }
  },
  {
    id: 'language',
    kind: 'one-time',
    price: 1500,
    offerings: ['website', 'app'],
    max: 5,
    text: {
      en: { title: 'Extra language', description: 'Your project in one more language, per language. You supply the translated text.' },
      da: { title: 'Ekstra sprog', description: 'Dit projekt på ét sprog mere, pr. sprog. Du leverer den oversatte tekst.' }
    }
  },
  {
    id: 'contact-form',
    kind: 'one-time',
    price: 1500,
    offerings: ['website', 'app'],
    text: {
      en: { title: 'Contact form', description: "A form that sends your visitors' messages to your email." },
      da: { title: 'Kontaktformular', description: 'En formular, der sender dine besøgendes beskeder til din e-mail.' }
    }
  },
  {
    id: 'payments',
    kind: 'one-time',
    price: 3000,
    offerings: ['website', 'app'],
    text: {
      en: { title: 'Online payments', description: "Card and MobilePay payments through Stripe. Stripe's own fees come on top." },
      da: { title: 'Onlinebetaling', description: 'Betaling med kort og MobilePay via Stripe. Stripes egne gebyrer kommer oveni.' }
    }
  },
  {
    id: 'news',
    kind: 'one-time',
    price: 2500,
    offerings: ['website'],
    text: {
      en: { title: 'News section', description: 'A news section and opening hours you can update yourself.' },
      da: { title: 'Nyhedssektion', description: 'En nyhedssektion og åbningstider, du selv kan opdatere.' }
    }
  },
  {
    id: 'accounts',
    kind: 'one-time',
    price: 4000,
    offerings: ['app'],
    text: {
      en: { title: 'User accounts and sign-in', description: 'Your users sign in to your app with their own accounts.' },
      da: { title: 'Brugerkonti og login', description: 'Dine brugere logger ind i din app med deres egne konti.' }
    }
  },
  {
    id: 'migration',
    kind: 'one-time',
    price: 1500,
    offerings: ['website'],
    text: {
      en: { title: 'Content move', description: 'The content of your old site is moved to the new one.' },
      da: { title: 'Flytning af indhold', description: 'Indholdet fra din gamle side flyttes til den nye.' }
    }
  },
  {
    id: 'seo',
    kind: 'one-time',
    price: 1000,
    offerings: ['website', 'app'],
    text: {
      en: { title: 'Search engine setup', description: 'Your project is registered with Google and Bing, with a sitemap and basic search settings.' },
      da: { title: 'Opsætning til søgemaskiner', description: 'Dit projekt registreres hos Google og Bing med sitemap og grundlæggende indstillinger til søgning.' }
    }
  }
]

export const addonsCopy = {
  en: {
    title: 'Add-ons',
    intro: (launchOffered: boolean): string => `Choose standard add-ons at fixed prices when you order. Monthly add-ons require hosting${launchOffered ? ', and the introductory discount applies only to the project price' : ''}. You can choose one Pace plan per project. It starts, and you start paying, no earlier than the 1st of the month after the project is marked complete. You pay separately for each Pace plan. Your highest paid level sets the priority across all projects in the workspace. We work on one feature at a time.`,
    perMonth: 'a month',
    each: 'each'
  },
  da: {
    title: 'Tilvalg',
    intro: (launchOffered: boolean): string => `Vælg standardtilvalg til faste priser, når du bestiller. Månedlige tilvalg kræver hosting${launchOffered ? ', og introduktionsrabatten gælder kun projektprisen' : ''}. Du kan vælge ét Pace-abonnement pr. projekt. Det begynder og betales tidligst fra den 1. i måneden efter, at projektet er markeret som færdigt. Du betaler for hvert Pace-abonnement for sig. Dit højeste betalte niveau afgør rækkefølgen på tværs af alle projekter i arbejdsområdet. Vi arbejder på én funktion ad gangen.`,
    perMonth: 'om måneden',
    each: 'pr. stk.'
  }
} as const

/** Who can order Pace: the portal refuses it for customers outside Denmark. */
export const paceAvailability = {
  en: 'For now, only customers in Denmark can order Pace.',
  da: 'Pace kan indtil videre kun bestilles af kunder i Danmark.'
} as const

export const paceHostingCopy = {
  en: {
    hosting: 'Optional hosting covers operation, monitoring, backups, bug fixes, security updates and routine maintenance at a fixed monthly price.',
    pace: 'Pace is a separate monthly add-on for developing new features of any size for a hosted project. Your tier helps determine priority. Individual features have no fixed delivery date.',
    priceApproval: 'If a request would raise your hosting price, I’ll show you the new monthly total. I’ll wait for your approval before starting work on the change or charging the higher price.'
  },
  da: {
    hosting: 'Valgfri hosting dækker drift, overvågning, backup, fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse til en fast månedspris.',
    pace: 'Pace er et særskilt månedligt tilvalg til udvikling af nye funktioner i alle størrelser til et hostet projekt. Dit tempo har betydning for prioriteringen. Der er ingen fast leveringsdato for den enkelte funktion.',
    priceApproval: 'Hvis et ønske øger din hostingpris, får du oplyst den nye samlede månedspris. Jeg venter på din godkendelse, før jeg går i gang med ændringen eller opkræver den højere pris.'
  }
} as const

export function pacePriceSummary (locale: 'en' | 'da'): string {
  const format = new Intl.NumberFormat(locale === 'da' ? 'da-DK' : 'en-GB')
  const prices = standardAddons.filter(addon => addon.tier).map(addon => {
    const price = format.format(addon.price)
    return locale === 'da' ? `${addon.text.da.title} til ${price} kr.` : `${addon.text.en.title} at DKK ${price}`
  }).join(', ')
  return locale === 'da' ? `${prices} om måneden inkl. moms.` : `${prices} per month, including VAT.`
}
