/** The example page for integrations (#2290). The shop, the accounts and the orders are made up. */
export const integrationExampleCopy = {
  en: {
    title: 'See an order reach the accounts',
    description: 'Try a made-up connection between a webshop and an accounting system: place an order, watch the draft invoice appear, and see what happens when a system fails.',
    intro: 'Place an order in the webshop and watch it become a draft invoice in the accounts, without anyone typing it again.',
    note: 'This is an example with a made-up shop and made-up orders. It runs in your browser, and nothing is sent or saved.',
    link: 'Try an example connection',
    fallback: 'Turn on JavaScript to try the example.',
    order: 'New order',
    orderSilent: 'New order while the accounts are down',
    shop: 'Webshop',
    accounts: 'Accounts: draft invoices',
    columns: { order: 'Order', item: 'Item', state: 'Status', net: 'Excl. VAT, DKK', vat: 'VAT, DKK' },
    script: {
      items: [{ item: 'Desk lamp', total: 450 }, { item: '2 coffee cups', total: 240 }, { item: '3 notebooks', total: 135 }],
      steps: { sending: 'Sending', waiting: 'No answer. Waiting', done: 'In the accounts' },
      again: { sending: 'Trying again', waiting: 'No answer. Waiting', done: 'In the accounts, second try' },
      told: { waiting: 'The accounts don’t answer. Order {order} waits and is tried again by itself.', done: 'Order {order} is in the accounts as a draft invoice.' },
      arrivedLate: 'The accounts answer again. Order {order} arrived on the second try, and there is one draft invoice, not two.'
    },
    realTitle: 'In a real connection',
    real: 'We agree which information moves, who approves it, and who is told if it still fails after several tries. You try it with your own examples before you take it over.',
    price: 'See what an integration costs'
  },
  da: {
    title: 'Se en ordre lande i regnskabet',
    description: 'Prøv en opdigtet forbindelse mellem en webshop og et regnskab: Læg en ordre, se fakturakladden dukke op, og se, hvad der sker, når et system svigter.',
    intro: 'Læg en ordre i webshoppen, og se den blive til en fakturakladde i regnskabet, uden at nogen taster den ind igen.',
    note: 'Det er et eksempel med en opdigtet butik og opdigtede ordrer. Det kører i din browser, og intet bliver sendt eller gemt.',
    link: 'Prøv et eksempel på en forbindelse',
    fallback: 'Slå JavaScript til for at prøve eksemplet.',
    order: 'Ny ordre',
    orderSilent: 'Ny ordre, mens regnskabet er nede',
    shop: 'Webshop',
    accounts: 'Regnskab: fakturakladder',
    columns: { order: 'Ordre', item: 'Vare', state: 'Status', net: 'Ekskl. moms, kr.', vat: 'Moms, kr.' },
    script: {
      items: [{ item: 'Bordlampe', total: 450 }, { item: '2 kaffekopper', total: 240 }, { item: '3 notesbøger', total: 135 }],
      steps: { sending: 'Sendes', waiting: 'Intet svar. Venter', done: 'I regnskabet' },
      again: { sending: 'Prøver igen', waiting: 'Intet svar. Venter', done: 'I regnskabet, andet forsøg' },
      told: { waiting: 'Regnskabet svarer ikke. Ordre {order} venter og bliver prøvet igen af sig selv.', done: 'Ordre {order} ligger i regnskabet som en fakturakladde.' },
      arrivedLate: 'Regnskabet svarer igen. Ordre {order} kom frem i andet forsøg, og der er én fakturakladde, ikke to.'
    },
    realTitle: 'I en rigtig forbindelse',
    real: 'Vi aftaler, hvilke oplysninger der flyttes, hvem der godkender dem, og hvem der får besked, hvis det stadig fejler efter flere forsøg. I prøver den med jeres egne eksempler, før I overtager den.',
    price: 'Se, hvad en integration koster'
  }
} as const
