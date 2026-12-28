// The end every offer page shares. The questions and the button's label come from the page's own copy.
export const offerInquiryCopy = {
  en: {
    intro: "Answer what you can. The email already has these questions in it.",
    withoutApp: (address: string) => `Does the button not open your email? Write to ${address} from the mail you normally use, and answer the same questions.`,
  },
  da: {
    intro: "Svar på det, der giver mening. Spørgsmålene står allerede i mailen.",
    withoutApp: (address: string) => `Åbner knappen ikke et mailprogram? Skriv til ${address} fra den mail, du plejer at bruge, og svar på de samme spørgsmål.`,
  },
} as const;
