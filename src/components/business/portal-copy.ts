/** Public wayfinding to the customer portal. */
interface PortalCopy { href: string, login: string, contactFirst: string, heading: string, instructions: string, signUp?: { href: string, label: string } }

export const portalCopy = {
  en: {
    href: 'https://portal.devantler.tech/?lang=en',
    login: 'Login',
    contactFirst: 'New client? Get in touch first so we can discuss your project. Portal access is by invitation.',
    heading: 'Already a client?',
    instructions: 'Sign in with the account from your invitation email.'
  },
  da: {
    href: 'https://portal.devantler.tech/?lang=da',
    login: 'Log ind',
    contactFirst: 'Ny kunde? Kontakt mig først, så vi kan tale om dit projekt. Adgang til kundeportalen kræver en invitation.',
    heading: 'Er du allerede kunde?',
    instructions: 'Log ind med kontoen fra din invitationsmail.'
  }
} as const

// Unreleased: visitors can ask for an account themselves (#904). Shown only with
// FEATURE_PORTAL_SIGN_UP (default off), which follows the portal's own PORTAL_SIGN_UP_FLAG.
const signUpCopy = {
  en: {
    contactFirst: 'New client? Write to me about your project, or create an account in the client portal and send your request there.',
    instructions: 'Sign in with the account you use for the client portal.',
    signUp: { href: 'https://portal.devantler.tech/sign-up?lang=en', label: 'Create an account' }
  },
  da: {
    contactFirst: 'Ny kunde? Skriv til mig om dit projekt, eller opret en konto i kundeportalen, og send din forespørgsel dér.',
    instructions: 'Log ind med den konto, du bruger til kundeportalen.',
    signUp: { href: 'https://portal.devantler.tech/sign-up?lang=da', label: 'Opret en konto' }
  }
} as const

/** The home page's portal texts, with or without the way to an account of one's own. */
export function homePortalCopy (locale: 'en' | 'da', signUp: boolean): PortalCopy {
  return signUp ? { ...portalCopy[locale], ...signUpCopy[locale] } : portalCopy[locale]
}
