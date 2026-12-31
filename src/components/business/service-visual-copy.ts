// The words inside the pictures of an integration and of a move. The pictures only decorate.
export const serviceVisualCopy = {
  en: {
    integrations: { from: 'Inbox', thing: 'Supplier invoice', kind: 'PDF', to: 'Accounts', result: 'New voucher', ready: 'Ready to review' },
    hosting: { from: 'Old hosting', thing: 'Your website', kind: 'your-name.example', to: 'New hosting', result: 'The same website', ready: 'Same address' }
  },
  da: {
    integrations: { from: 'Indbakke', thing: 'Leverandørfaktura', kind: 'PDF', to: 'Regnskab', result: 'Nyt bilag', ready: 'Klar til gennemgang' },
    hosting: { from: 'Gammelt webhotel', thing: 'Din hjemmeside', kind: 'dit-navn.example', to: 'Ny hosting', result: 'Den samme side', ready: 'Samme adresse' }
  }
} as const
