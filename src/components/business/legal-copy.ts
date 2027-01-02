// cspell:words alder anmodninger anmodningen fyldt tilmelder
import { launchDiscount, launchEnds, type Locale } from './business-copy.ts'
import { visitorStatisticsNotice } from './visitor-statistics.ts'
import { paceAvailability, paceHostingCopy, pacePriceSummary } from './addons.ts'
import company from '../../data/company.json' with { type: 'json' }
import { processingAgreement } from './processing-agreement.ts'
import { aiServiceNames, hostedProcessorLines } from './processors.ts'

// Privacy notice and customer terms (#19). Plain statements of what the business
// does and of the statutory rights, not a compliance claim. These pages link to
// the company-information page. Order confirmations include the complete
// withdrawal form with the postal address.

/** A paragraph, a bullet list, or a list of links. */
export type LegalBlock = string | { list: readonly string[] } | { links: ReadonlyArray<{ href: string, label: string }> }
export interface LegalSection { title: string, blocks: readonly LegalBlock[] }
export interface LegalPage { title: string, description: string, intro: string, updated: string, sections: readonly LegalSection[], offerProfile?: 'pace', version?: string }

const privacyPublished = '2026-12-17'

/**
 * The day the revised offer goes live (#891): the release whose production-template
 * package turns FEATURE_OFFER_COPY on. MERGE STEP: set this to that release's publication
 * day before merging. The revised terms and the privacy notice's hosting text show it.
 */
export const revisedOfferPublished = '2026-12-18'
const months = {
  en: ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'],
  da: ['januar', 'februar', 'marts', 'april', 'maj', 'juni', 'juli', 'august', 'september', 'oktober', 'november', 'december']
} as const
const published = /^(\d{4})-(\d{2})-(\d{2})$/.exec(revisedOfferPublished)
if ((published == null) || new Date(Date.UTC(+published[1], +published[2] - 1, +published[3])).toISOString().slice(0, 10) !== revisedOfferPublished) {
  throw new Error('revisedOfferPublished must be a calendar date written YYYY-MM-DD')
}
/** Publication dates use YYYY-MM-DD. A hidden section contributes no date. */
export function latestPrivacyUpdateLabel (locale: Locale, initial: string, ...visibleChanges: Array<string | false>): string {
  const latest = visibleChanges.reduce<string>((date, change) => change && change > date ? change : date, initial)
  const [year, month, day] = latest.split('-').map(Number)
  const monthName = months[locale][month - 1]
  return locale === 'da'
    ? `Senest opdateret ${day}. ${monthName} ${year}.`
    : `Last updated ${day} ${monthName} ${year}.`
}
/** The terms' own date. MERGE STEP: the day the changed terms are published. */
export const termsUpdated = { en: 'Last updated 1 January 2027.', da: 'Senest opdateret 1. januar 2027.' } as const
const portalPrivacyPublished = '2027-01-01'
const statisticsPrivacyPublished = '2026-12-20'

function privacyUpdateLabel (locale: Locale, portal: boolean, hosting: boolean, statistics: boolean): string {
  return latestPrivacyUpdateLabel(locale, privacyPublished, portal && portalPrivacyPublished,
    hosting && revisedOfferPublished, statistics && statisticsPrivacyPublished)
}
/** The AI services in running text, named as in the processor list. */
const aiServices = { en: aiServiceNames.join(' and '), da: aiServiceNames.join(' og ') } as const
const companyPath = { en: '/company/', da: '/da/company/' } as const
/** The page where anyone can report illegal content on a site I host (#905). */
const contentReportPage = { en: 'https://portal.devantler.tech/hosting/report?lang=en', da: 'https://portal.devantler.tech/hosting/report?lang=da' } as const
/** What hosting may not be used for (#2241). The maintainer approved these exact words on 31 December 2026. */
const hostingMisuse = {
  en: {
    title: 'What hosting may not be used for',
    blocks: [
      'You may not use hosting to harm others. That includes spreading harmful software, tricking people out of money or information, sending spam, attacking or searching other systems, trying to reach other customers’ data or my platform, using the servers for something other than your project, such as mining cryptocurrency, or hiding what your project does.',
      'If you do this on purpose, it is a serious breach of our agreement. I can take the project offline and end the agreement at once. I don’t refund what you have paid, neither the one-time price nor the current month. You get the reasons in writing and can reply. You can still collect your own data for at least 30 days, except what is illegal or harmful.',
      'If somebody else has broken in, or it was a mistake, it isn’t misuse. I can take the project offline to be safe, and then we solve it together.',
      'If you are a private customer, this doesn’t limit the rights the law gives you.'
    ]
  },
  da: {
    title: 'Det må hostingen ikke bruges til',
    blocks: [
      'Du må ikke bruge hostingen til at skade andre. Det gælder blandt andet at sprede skadelig software, at franarre nogen penge eller oplysninger, at sende spam, at angribe eller afsøge andre systemer, at forsøge at få adgang til andre kunders data eller til min platform, at bruge serverne til andet end dit projekt, fx til at udvinde kryptovaluta, eller at skjule, hvad projektet gør.',
      'Gør du det med vilje, er det en væsentlig misligholdelse af aftalen. Så kan jeg straks lukke for projektet og ophæve aftalen. Du får ikke det betalte tilbage, hverken engangsprisen eller den løbende måned. Du får begrundelsen på skrift og kan svare på den. Du kan stadig hente dine egne data i mindst 30 dage, undtagen det, der er ulovligt eller skadeligt.',
      'Er andre brudt ind, eller er der tale om en fejl, er det ikke misbrug. Jeg kan lukke for projektet for en sikkerheds skyld, og så løser vi det sammen.',
      'Er du privatkunde, begrænser det ikke de rettigheder, loven giver dig.'
    ]
  }
} as const satisfies Record<Locale, LegalSection>
/** The sentence that pays back a prepaid period points here instead of repeating the rule. */
const misuseException = {
  en: `Misuse is an exception: see “${hostingMisuse.en.title}”.`,
  da: `Misbrug er en undtagelse: Se »${hostingMisuse.da.title}«.`
} as const
const agreementPath = { en: '/processing-agreement/', da: '/da/processing-agreement/' } as const

/** The trader line of the terms; the phone number appears once company.json has one. */
export function traderLine (locale: Locale, facts: { cvr: string, owner: string, email: string, phone?: string }): string {
  const phone = facts.phone?.trim() ?? ''
  return locale === 'da'
    ? `Devantler Tech, CVR ${facts.cvr}, en enkeltmandsvirksomhed drevet af ${facts.owner}. E-mail: ${facts.email}.${phone !== '' ? ` Telefon: ${phone}.` : ''}`
    : `Devantler Tech, CVR ${facts.cvr}, a sole proprietorship run by ${facts.owner}. Email: ${facts.email}.${phone !== '' ? ` Phone: ${phone}.` : ''}`
}

/**
 * What happens to the details of somebody who asks for an account (#904, ADR 0033 and 0034). A test keeps
 * the 24 hours equal to the portal's own period.
 */
const signUpNotice = {
  en: 'If you create an account yourself, I ask for your first name, last name and email address, and the portal records when you asked. It sends you a link that confirms the address is yours. The request is deleted after 24 hours, whether or not you confirm it. Until then it also counts towards the limits that keep automated requests out. When you confirm, your name and email address are used for your account and your own empty workspace, and the portal records the time. You can have an account if you are 18 or older, or if you act for a company. I don’t ask for your age. An account doesn’t sign you up for marketing, and you can ask me to delete it at any time.',
  da: 'Hvis du selv opretter en konto, beder jeg om dit fornavn, efternavn og din e-mailadresse, og portalen registrerer, hvornår du bad om den. Du får et link, der bekræfter, at adressen er din. Anmodningen slettes efter 24 timer, uanset om du bekræfter den. Indtil da tæller den også med i de grænser, der holder automatiske anmodninger ude. Når du bekræfter, bruges dit navn og din e-mailadresse til din konto og dit eget tomme arbejdsområde, og portalen registrerer tidspunktet. Du kan få en konto, hvis du er fyldt 18 år, eller hvis du handler på vegne af en virksomhed. Jeg spørger ikke om din alder. En konto tilmelder dig ikke markedsføring, og du kan altid bede mig om at slette den.'
} as const

// Portal-only text is unreleased content: it renders only with FEATURE_PORTAL_PRIVACY (default off).
// The hosted-project text goes out with the processing agreement and the revised
// offer (#912, #891): it renders only with FEATURE_OFFER_COPY (default off).
// Visitor statistics text likewise renders only with FEATURE_VISITOR_STATISTICS (default off).
// Text about accounts that visitors create themselves likewise renders only with FEATURE_PORTAL_SIGN_UP (default off, #904).
const privacy = (portal: boolean, hosting: boolean, statistics = false, question = false, signUp = false): Record<Locale, LegalPage> => ({
  en: {
    title: 'Privacy and cookies',
    description: 'How Devantler Tech handles personal data, what this website stores on your device, and your rights.',
    intro: `This page explains which personal data Devantler Tech handles, why, for how long, and what your rights are. It covers this website, email enquiries${portal ? ', customer agreements and the customer portal' : ' and customer agreements'}.`,
    updated: privacyUpdateLabel('en', portal, hosting, statistics),
    sections: [
      {
        title: 'Who is responsible',
        blocks: [
        `Devantler Tech (CVR ${company.cvr}), the sole proprietorship of ${company.owner}, is responsible for your personal data. Write to ${company.email} about anything on this page.`,
        { links: [{ href: companyPath.en, label: 'Company information and postal address' }] }
        ]
      },
      {
        title: 'Cookies and storage on your device',
        blocks: [
          'The public website sets no cookies of its own.',
          'The review link opens Trustpilot’s website. Trustpilot’s privacy and cookie policies apply there.',
          { links: [{ href: 'https://legal.trustpilot.com/for-everyone/end-user-privacy-terms', label: 'Trustpilot’s privacy policy' }, { href: 'https://corporate.trustpilot.com/legal/for-everyone/cookie-policy/may-2025', label: 'Trustpilot’s cookie policy' }] },
          'If you choose an appearance (System, Light or Dark), your browser saves that choice on your device so the next page uses it. The choice is never sent to me. You can remove it by clearing this site’s data in your browser.',
          ...(statistics ? [question ? visitorStatisticsNotice.en.storageWhenAsked : visitorStatisticsNotice.en.storage] : []),
          ...(portal ? ['The customer portal and its sign-in pages use their own cookies only to keep you signed in and to protect forms against forgery. The portal’s session cookie can remain after you close your browser, but expires within 30 minutes or sooner if your sign-in expires. Signing out ends the portal session immediately. Its form-protection cookie expires after 30 minutes. The sign-in service at accounts.devantler.tech sets a browser identifier that ties your sign-in sessions to this browser, kept for one year, and a form-protection cookie that expires after 12 hours. None of these cookies is used for anything else.'] : [])
        ]
      },
      {
        title: 'Visiting the website',
        blocks: [
          'Like every website, the server that delivers a page receives your IP address, browser details and the address of the page you ask for. This is used only to deliver the website and keep it secure, not to track you. The legal basis is my legitimate interest in running a secure website (GDPR Article 6(1)(f)).',
          'The website runs on my own platform on Hetzner servers in the EU and reaches you through Cloudflare’s network. These technical logs are kept only as long as they are needed for operation and security.',
          'I use Cloudflare’s aggregate request totals to understand how much traffic the website receives. The totals come from requests Cloudflare already handles and continue if you decline extended visitor statistics. They need no website analytics script or cookie.',
        `AI services from ${aiServices.en} help me run the platform and can read these logs, so your IP address may be processed in the USA. Those transfers rely on the EU standard contractual clauses.`
        ]
      },
      ...(statistics ? [visitorStatisticsNotice.en.section] : []),
      {
        title: 'When you report a problem',
        blocks: [
          'I use the category, description and any page address you submit to investigate problems with the website or portal. Your email address is optional and lets me reply about your report. My legal basis is my legitimate interest in keeping the service working and resolving reported problems (GDPR Article 6(1)(f)).',
          'Reports are deleted from the portal database after 90 days. Backups have a separate retention period of 30 days.'
        ]
      },
      {
        title: 'When you report illegal content',
        blocks: [
          'I use your report of illegal content on a site I host, and any name and email address you give, to assess the content, tell you my decision and answer a complaint. The legal basis is my legal duty to receive and assess such reports (GDPR Article 6(1)(c) and Article 16 of the EU Digital Services Act).',
          'I keep reports of illegal content for one year after the case is closed, so that I can answer a complaint. Then I delete them. Backups have a separate retention period of 30 days.'
        ]
      },
      {
        title: 'When you email me',
        blocks: [
          'I receive your name, email address, what you write and anything you attach. I use it to answer you and, if you wish, to prepare a proposal.',
          'The legal basis is that the processing is needed for steps you ask for before an agreement (GDPR Article 6(1)(b)). If you write on behalf of a business, it is my legitimate interest in answering business enquiries (Article 6(1)(f)).',
          'If no agreement follows, I delete the correspondence once six months have passed since our last contact. I check for such mail every month. If we make an agreement, the correspondence becomes part of the customer records described below.',
          'Please do not send passwords or sensitive personal data, such as health information, by email.'
        ]
      },
      {
        title: 'Customers',
        blocks: [
          'About customers I keep name and contact details, company details if you buy as a business, the agreement, invoices and payments. I use them to deliver the agreed work and hosting, to invoice and to keep accounts.',
          'The legal basis is our agreement (GDPR Article 6(1)(b)) and my legal duties to keep accounts and report VAT (Article 6(1)(c)).',
          'Accounting records, including invoices, are kept for five years from the end of the financial year they belong to, as the Danish Bookkeeping Act requires. Other customer correspondence is kept while the agreement runs and afterwards only as long as it is needed to handle any claims.',
          ...(hosting
            ? [
                'When I host a project that holds personal data about other people, I process that data on your behalf under my data processing agreement for hosting (GDPR Article 28), which is part of our agreement.',
                { links: [{ href: agreementPath.en, label: 'Data processing agreement for hosting' }] }
              ]
            : ['When I host a project that holds personal data about other people, I process that data on your behalf under a data processing agreement (GDPR Article 28) that is part of our agreement.'])
        ]
      },
      ...(hosting
        ? [{
            title: 'Projects I host',
            blocks: [
              'If you visit or use a website, app or service that I host for a customer, the customer decides how your personal data is used there, and the customer’s own privacy notice applies. I process the data on the customer’s behalf.',
              'These other processors may process the personal data in a project I host. Each project’s processing schedule names the ones it uses:',
              { list: hostedProcessorLines('en') },
              'Before I add or replace one of them, I tell the customers it concerns by email 30 days in advance.'
            ]
          }]
        : []),
      ...(portal
        ? [{
            title: 'The customer portal',
            blocks: [
              (signUp ? 'You get access to the customer portal at portal.devantler.tech by creating an account yourself or by invitation.' : 'Access to the customer portal at portal.devantler.tech is by invitation.') + ' In your workspace you can update your contact details, send project requests and respond to proposals.',
              ...(signUp ? [signUpNotice.en] : []),
              'For your portal account I keep your name, email address and sign-in details. If you save a contact profile, I keep the name and email address you enter and any company name you add. If you add billing details, I also keep your country, address and CVR or VAT number. If you give a VAT number from another EU country, the portal checks it with the European Commission’s VAT register (VIES), and I keep the answer with your order. I use this information to set up and secure your access and keep your contact details current for our work together. Your password is stored only in hashed form, and password sign-in requires two-step verification. The sign-in service logs each sign-in.',
              'If you send a project request or respond to a proposal, I keep what you send, the proposals I make and your responses. I use these records to discuss and prepare the work you request and record which proposals you accepted or declined.',
              'Before your first project request, the portal asks who you are: whether you are a private customer or a company, your name, any company name and CVR number, your website if you have one, and what you do. I use the answers to decide whether I can take on the project and to fill in your contact details, so you don’t type them twice. Only I can see them. If you never order, the portal deletes them six months after your latest request. If you order, they are kept with your other customer records, as described below.',
              `If you save text, a logo or photos for your website in the portal, I use them to build it. The people in your workspace and I can see them. AI services from ${aiServices.en} help me build the website and can read them, so they may be processed in the USA. Those transfers rely on the EU standard contractual clauses. The portal removes hidden photo details, such as where and when a photo was taken. It deletes what you saved 30 days after your website is delivered, or at once if you withdraw from the order. What you approve for the website stays in the website.`,
              `AI agents help with the work on your project. For a project you ordered, a fix or a new feature, they can read your request, your answers to their questions, the work we agreed on and your project’s code. If you turn suggestions on, they can also read the project’s goals and your earlier requests and answers. Your contact details, prices and payments are not part of what they get for this work. The agents use AI services from ${aiServices.en}, so what they read may be processed in the USA. Those transfers rely on the EU standard contractual clauses. The portal tells you when an AI agent asks you something, and you can ask me instead.`,
              'If you order by invoice in the portal, I use Numina to issue the invoice and track payment. If you order by card, I use Numina to keep your billing contact. Numina receives your contact name and email address, any company name, country, address and CVR or VAT number you provide, and for invoices also details such as the services, charges, due date and order reference. After each card payment, the portal emails you the invoice. In your contact details, you can switch these emails off or choose another address for them.',
              'Sign-in runs on my own services, ZITADEL at accounts.devantler.tech and Dex at login.devantler.tech, on the same EU platform as the portal. Emails from the portal and the sign-in service are sent through Amazon Web Services (Amazon SES) in Frankfurt.',
              'You can sign in with GitHub after linking it to your ' + (signUp ? '' : 'invited ') + 'portal account. To set up the link, choose Link when asked and sign in to your existing portal account to confirm it.',
              'When you use GitHub sign-in, GitHub shares your user ID, username, public profile and email information with ZITADEL. ZITADEL uses this information to connect your accounts and sign you in. It keeps the link to your GitHub account. GitHub only receives information about your portal sign-in when you sign in through GitHub. To remove the link, use your account settings or contact me.',
              'The legal basis is our agreement, and the steps you ask for before one (GDPR Article 6(1)(b)). Your account and portal records are kept while you are a customer, and for 3 years after your last portal access ends, the general Danish limitation period for claims. The portal then deletes the workspace records. You can ask me to delete eligible workspace records sooner. I keep records I still need for legal obligations or claims. Accounting records are kept for five years, as described above. Backups of the portal and sign-in databases are stored with Cloudflare and kept for 30 days.'
            ]
          }]
        : []),
      ...(portal
        ? [{
            title: 'Portal support',
            blocks: [
              'Until 31 December 2026, I could open a read-only view of your workspace’s status when you asked me for help. That view no longer exists.',
              'A log of earlier views remains for up to 90 days. It shows who opened the view, when, the case reference and the account involved. I keep it because I have a legitimate interest in checking that the access was appropriate (GDPR Article 6(1)(f)). The daily cleanup deletes entries older than 90 days. You can object using the contact details under Your rights below.'
            ]
          }]
        : []),
      {
        title: 'Who else receives the data',
        blocks: [
          'I do not sell personal data or share it for marketing. These providers receive data:',
          {
            list: [
              'hosting and network providers: Hetzner and Cloudflare;',
          `AI services from ${aiServices.en}, which help me run the platform and can read its technical logs. The data may be processed in the USA, and those transfers rely on the EU standard contractual clauses;`,
          portal ? 'my email provider, and Amazon Web Services for sign-in and portal emails;' : 'my email provider;',
          'Numina, for accounting and invoices;',
          'Stripe, if you pay by card or MobilePay. Your card details go to Stripe and never reach me. Stripe also receives your billing address and any VAT number for the invoice, and uses payment data for its own fraud prevention and legal duties' + (portal ? ';' : '.'),
          ...(portal ? ['GitHub, only if you choose to sign in with GitHub.'] : [])
            ]
          },
          'Public authorities, such as the Danish Tax Agency, receive data when the law requires it.',
        `Some of these providers, including ${portal ? 'Cloudflare, Stripe, Amazon Web Services and GitHub' : 'Cloudflare and Stripe'}, belong to groups based in the USA, so data may be processed there. Such transfers rely on the safeguards in each provider’s data protection terms, such as the EU standard contractual clauses or the EU–US Data Privacy Framework. Write to me if you want details.`
        ]
      },
      {
        title: 'Your rights',
        blocks: [
          'You can ask to see the personal data I hold about you, and to have it corrected or deleted. You can ask me to limit its use, object to its use, and receive the data you gave me in a structured, commonly used and machine-readable format. Write to me and I will answer within one month. Some data, such as accounting records, I must keep by law.',
          'You do not have to give me personal data, but I need your contact details to answer you and to make an agreement. I make no automated decisions about you and do no profiling.',
          'You can complain to the Danish Data Protection Agency (Datatilsynet).',
          { links: [{ href: 'https://www.datatilsynet.dk/', label: 'Datatilsynet' }] }
        ]
      }
    ]
  },
  da: {
    title: 'Privatliv og cookies',
    description: 'Sådan behandler Devantler Tech personoplysninger, hvad hjemmesiden gemmer på din enhed, og dine rettigheder.',
    intro: `Her kan du læse, hvilke personoplysninger Devantler Tech behandler, hvorfor, hvor længe, og hvilke rettigheder du har. Det gælder hjemmesiden, henvendelser på e-mail${portal ? ', kundeaftaler og kundeportalen' : ' og kundeaftaler'}.`,
    updated: privacyUpdateLabel('da', portal, hosting, statistics),
    sections: [
      {
        title: 'Hvem er ansvarlig',
        blocks: [
        `Devantler Tech (CVR ${company.cvr}), ${company.owner}s enkeltmandsvirksomhed, er dataansvarlig for dine personoplysninger. Skriv til ${company.email}, hvis du har spørgsmål til denne side.`,
        { links: [{ href: companyPath.da, label: 'Virksomhedsoplysninger og postadresse' }] }
        ]
      },
      {
        title: 'Cookies og lagring på din enhed',
        blocks: [
          'Den offentlige hjemmeside sætter ingen egne cookies.',
          'Anmeldelseslinket åbner Trustpilots hjemmeside. Der gælder Trustpilots privatlivs- og cookiepolitik.',
          { links: [{ href: 'https://legal.trustpilot.com/for-everyone/end-user-privacy-terms', label: 'Trustpilots privatlivspolitik' }, { href: 'https://dk.corporate.trustpilot.com/legal/for-everyone/cookie-policy/may-2025', label: 'Trustpilots cookiepolitik' }] },
          'Hvis du vælger et udseende (System, Lys eller Mørk), gemmer din browser valget på din enhed, så næste side bruger det. Valget sendes aldrig til mig. Du kan fjerne det ved at slette hjemmesidens data i din browser.',
          ...(statistics ? [question ? visitorStatisticsNotice.da.storageWhenAsked : visitorStatisticsNotice.da.storage] : []),
          ...(portal ? ['Kundeportalen og dens login-sider bruger kun deres egne cookies til at holde dig logget ind og til at beskytte formularer mod forfalskning. Portalens sessionscookie kan blive gemt, efter at du har lukket browseren, men udløber senest efter 30 minutter eller tidligere, hvis dit login udløber. Når du logger ud, afsluttes portalsessionen straks. Cookien til formularbeskyttelse udløber efter 30 minutter. Login-tjenesten på accounts.devantler.tech sætter et browser-id, der knytter dine login-sessioner til denne browser og gemmes i et år, og en formularbeskyttelse, der udløber efter 12 timer. Ingen af disse cookies bruges til andet.'] : [])
        ]
      },
      {
        title: 'Når du besøger hjemmesiden',
        blocks: [
          'Som ved alle hjemmesider modtager den server, der leverer siden, din IP-adresse, oplysninger om din browser og adressen på den side, du beder om. Det bruges kun til at levere hjemmesiden og holde den sikker, ikke til at spore dig. Behandlingsgrundlaget er min legitime interesse i at drive en sikker hjemmeside (databeskyttelsesforordningens artikel 6, stk. 1, litra f).',
          'Hjemmesiden kører på min egen platform på Hetzner-servere i EU og når frem til dig gennem Cloudflares netværk. Disse tekniske logs gemmes kun, så længe de er nødvendige for drift og sikkerhed.',
          'Jeg bruger Cloudflares samlede antal forespørgsler til at se, hvor meget trafik hjemmesiden får. Tallene bygger på de forespørgsler, Cloudflare allerede håndterer, og omfatter også trafik fra besøgende, der fravælger udvidet besøgsstatistik. Det kræver hverken statistikscript eller cookies på hjemmesiden.',
        `AI-tjenester fra ${aiServices.da} hjælper mig med at drive platformen og kan læse disse logs, så din IP-adresse kan blive behandlet i USA. Overførslerne bygger på EU’s standardkontraktbestemmelser.`
        ]
      },
      ...(statistics ? [visitorStatisticsNotice.da.section] : []),
      {
        title: 'Når du melder et problem',
        blocks: [
          'Jeg bruger den kategori, beskrivelse og eventuelle sideadresse, du sender, til at undersøge problemer med hjemmesiden eller portalen. Din e-mailadresse er frivillig og giver mig mulighed for at svare på din henvendelse. Behandlingsgrundlaget er min legitime interesse i at holde tjenesten i drift og løse de problemer, der bliver meldt (artikel 6, stk. 1, litra f).',
          'Henvendelser slettes fra portalens database efter 90 dage. Sikkerhedskopier har en særskilt opbevaringsperiode på 30 dage.'
        ]
      },
      {
        title: 'Når du anmelder ulovligt indhold',
        blocks: [
          'Jeg bruger din anmeldelse af ulovligt indhold på en side, jeg hoster, og det navn og den e-mailadresse, du eventuelt oplyser, til at vurdere indholdet, give dig besked om afgørelsen og svare på en klage. Retsgrundlaget er min retlige pligt til at modtage og vurdere sådanne anmeldelser (databeskyttelsesforordningens artikel 6, stk. 1, litra c, og artikel 16 i EU’s forordning om digitale tjenester).',
          'Anmeldelser af ulovligt indhold gemmer jeg i ét år efter, at sagen er afsluttet, så jeg kan svare på en klage. Derefter sletter jeg dem. Sikkerhedskopier har en særskilt opbevaringsperiode på 30 dage.'
        ]
      },
      {
        title: 'Når du skriver til mig',
        blocks: [
          'Jeg modtager dit navn, din e-mailadresse, det, du skriver, og eventuelle vedhæftede filer. Jeg bruger oplysningerne til at svare dig og, hvis du ønsker det, til at lave et tilbud.',
          'Behandlingsgrundlaget er, at behandlingen er nødvendig for at gennemføre tiltag, du har bedt om, inden en aftale indgås (artikel 6, stk. 1, litra b). Skriver du på vegne af en virksomhed, er grundlaget min legitime interesse i at besvare henvendelser fra virksomheder (artikel 6, stk. 1, litra f).',
          'Hvis der ikke bliver indgået en aftale, sletter jeg korrespondancen, når der er gået seks måneder siden vores seneste kontakt. Jeg gennemgår den slags e-mails hver måned. Indgår vi en aftale, bliver korrespondancen en del af kundeoplysningerne nedenfor.',
          'Send venligst ikke adgangskoder eller følsomme personoplysninger, fx helbredsoplysninger, på e-mail.'
        ]
      },
      {
        title: 'Kunder',
        blocks: [
          'Om kunder gemmer jeg navn og kontaktoplysninger, virksomhedsoplysninger, hvis du køber som virksomhed, aftalen, fakturaer og betalinger. Jeg bruger dem til at levere det aftalte arbejde og den aftalte hosting, til fakturering og til regnskab.',
          'Behandlingsgrundlaget er vores aftale (artikel 6, stk. 1, litra b) og mine retlige forpligtelser til at føre regnskab og indberette moms (artikel 6, stk. 1, litra c).',
          'Regnskabsmateriale, herunder fakturaer, opbevares i fem år fra udgangen af det regnskabsår, det vedrører, som bogføringsloven kræver. Anden korrespondance med kunder gemmes, mens aftalen løber, og derefter kun så længe, det er nødvendigt for at håndtere eventuelle krav.',
          ...(hosting
            ? [
                'Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter min databehandleraftale for hosting (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.',
                { links: [{ href: agreementPath.da, label: 'Databehandleraftale for hosting' }] }
              ]
            : ['Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter en databehandleraftale (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.'])
        ]
      },
      ...(hosting
        ? [{
            title: 'Projekter, jeg hoster',
            blocks: [
              'Besøger eller bruger du en hjemmeside, app eller tjeneste, som jeg hoster for en kunde, er det kunden, der bestemmer, hvordan dine personoplysninger bruges dér, og kundens egen privatlivspolitik gælder. Jeg behandler oplysningerne på kundens vegne.',
              'Disse underdatabehandlere kan behandle personoplysningerne i et projekt, jeg hoster. Projektets behandlingsbilag nævner dem, det bruger:',
              { list: hostedProcessorLines('da') },
              'Før jeg tilføjer eller udskifter en af dem, skriver jeg til de kunder, det angår, på e-mail 30 dage før.'
            ]
          }]
        : []),
      ...(portal
        ? [{
            title: 'Kundeportalen',
            blocks: [
              (signUp ? 'Du får adgang til kundeportalen på portal.devantler.tech ved selv at oprette en konto eller efter invitation.' : 'Du får adgang til kundeportalen på portal.devantler.tech efter invitation.') + ' I dit arbejdsområde kan du opdatere dine kontaktoplysninger, sende projektforespørgsler og svare på tilbud.',
              ...(signUp ? [signUpNotice.da] : []),
              'Til din portalkonto gemmer jeg dit navn, din e-mailadresse og dine loginoplysninger. Hvis du gemmer en kontaktprofil, gemmer jeg det navn og den e-mailadresse, du indtaster, og det virksomhedsnavn, du eventuelt tilføjer. Hvis du tilføjer fakturaoplysninger, gemmer jeg også dit land, din adresse og dit CVR- eller momsnummer. Hvis du angiver et momsnummer fra et andet EU-land, kontrollerer portalen det i EU-Kommissionens momsregister (VIES), og jeg gemmer svaret sammen med din ordre. Jeg bruger oplysningerne til at oprette og beskytte din adgang og holde dine kontaktoplysninger ajour under vores samarbejde. Din adgangskode gemmes kun i hashet form, og login med adgangskode kræver totrinsbekræftelse. Login-tjenesten registrerer hvert login.',
              'Hvis du sender en projektforespørgsel eller svarer på et tilbud, gemmer jeg det, du sender, de tilbud, jeg giver dig, og dine svar. Jeg bruger oplysningerne til at drøfte og forberede det arbejde, du beder om, og til at dokumentere, hvilke tilbud du har accepteret eller afslået.',
              'Før din første projektforespørgsel spørger portalen, hvem du er: om du er privatkunde eller en virksomhed, dit navn, eventuelt firmanavn og CVR-nummer, din hjemmeside, hvis du har en, og hvad du laver. Jeg bruger svarene til at afgøre, om jeg kan påtage mig projektet, og til at udfylde dine kontaktoplysninger, så du ikke skal skrive dem to gange. Kun jeg kan se dem. Hvis du aldrig bestiller noget, sletter portalen dem seks måneder efter din seneste forespørgsel. Bestiller du, gemmes de sammen med dine øvrige kundeoplysninger som beskrevet nedenfor.',
              `Hvis du gemmer tekst, logo eller billeder til din hjemmeside i portalen, bruger jeg det til at bygge den. Personerne i dit arbejdsområde og jeg kan se det. AI-tjenester fra ${aiServices.da} hjælper mig med at bygge hjemmesiden og kan læse det, så det kan blive behandlet i USA. Overførslerne bygger på EU’s standardkontraktbestemmelser. Portalen fjerner skjulte oplysninger i billederne, for eksempel hvor og hvornår et billede er taget. Den sletter det, du har gemt, 30 dage efter at hjemmesiden er leveret, eller med det samme, hvis du fortryder ordren. Det, du godkender til hjemmesiden, bliver på hjemmesiden.`,
              `AI-agenter hjælper med arbejdet på dit projekt. Når du har bestilt et projekt, en rettelse eller en ny funktion, kan de læse din forespørgsel, dine svar på deres spørgsmål, det aftalte arbejde og projektets kode. Slår du forslag til, kan de også læse projektets mål og dine tidligere forespørgsler og svar. Dine kontaktoplysninger, priser og betalinger er ikke en del af det, de får til arbejdet. Agenterne bruger AI-tjenester fra ${aiServices.da}, så det, de læser, kan blive behandlet i USA. Overførslerne bygger på EU’s standardkontraktbestemmelser. Portalen fortæller dig, når det er en AI-agent, der spørger, og du kan spørge mig i stedet.`,
              'Bestiller du med faktura i portalen, bruger jeg Numina til at udstede fakturaen og følge betalingen. Bestiller du med kort, bruger jeg Numina til at gemme din fakturakontakt. Numina modtager navn og e-mailadresse fra dine kontaktoplysninger og det firmanavn, land, den adresse og det CVR- eller momsnummer, du eventuelt har angivet. Ved faktura modtager Numina også fakturaoplysninger som ydelser, beløb, betalingsfrist og ordrereference. Efter hver kortbetaling sender portalen dig fakturaen på e-mail. Under dine kontaktoplysninger kan du slå disse e-mails fra eller vælge en anden adresse til dem.',
              'Login kører på mine egne tjenester, ZITADEL på accounts.devantler.tech og Dex på login.devantler.tech, på samme EU-platform som portalen. E-mails fra portalen og login-tjenesten sendes gennem Amazon Web Services (Amazon SES) i Frankfurt.',
              'Du kan logge ind med GitHub, når din GitHub-konto er knyttet til ' + (signUp ? 'din portalkonto' : 'den portalkonto, du er inviteret til') + '. Vælg at tilknytte kontoen, når du bliver spurgt, og log ind på din eksisterende portalkonto for at bekræfte tilknytningen.',
              'Når du bruger GitHub til at logge ind, deler GitHub dit bruger-id, brugernavn, din offentlige profil og dine e-mailoplysninger med ZITADEL. ZITADEL bruger oplysningerne til at knytte kontiene sammen og logge dig ind. ZITADEL gemmer tilknytningen til din GitHub-konto. GitHub får kun oplysninger om dit login i portalen, når du logger ind via GitHub. Du kan fjerne tilknytningen i dine kontoindstillinger eller kontakte mig.',
              'Behandlingsgrundlaget er vores aftale og de tiltag, du beder om, inden en aftale indgås (artikel 6, stk. 1, litra b). Din konto og dine portaloplysninger gemmes, mens du er kunde, og i 3 år efter, at din sidste adgang til portalen er ophørt, som er den almindelige forældelsesfrist for krav. Derefter sletter portalen oplysningerne i arbejdsområdet. Du kan bede mig om at slette oplysninger tidligere. Jeg beholder oplysninger, der stadig er nødvendige på grund af lovkrav eller retskrav. Regnskabsmateriale gemmes i fem år som beskrevet ovenfor. Sikkerhedskopier af portalens og logintjenesternes databaser opbevares hos Cloudflare i 30 dage.'
            ]
          }]
        : []),
      ...(portal
        ? [{
            title: 'Support i kundeportalen',
            blocks: [
              'Indtil den 31. december 2026 kunne jeg åbne en visning af status for dit arbejdsområde, når du bad mig om hjælp. Visningen gav kun læseadgang og findes ikke længere.',
              'En log over tidligere visninger findes i op til 90 dage. Den viser, hvem der åbnede visningen, hvornår, hvilken sag det gjaldt, og hvilken konto det drejede sig om. Jeg gemmer loggen på grund af min berettigede interesse i at kontrollere, om adgangen var berettiget (artikel 6, stk. 1, litra f). Den daglige oprydning sletter oplysningerne, når de er mere end 90 dage gamle. Du kan gøre indsigelse som beskrevet under Dine rettigheder nedenfor.'
            ]
          }]
        : []),
      {
        title: 'Hvem modtager ellers oplysningerne',
        blocks: [
          'Jeg sælger ikke personoplysninger og deler dem ikke til markedsføring. Disse leverandører modtager oplysninger:',
          {
            list: [
              'hosting- og netværksleverandører: Hetzner og Cloudflare,',
          `AI-tjenester fra ${aiServices.da}, som hjælper mig med at drive platformen og kan læse dens tekniske logs. Oplysningerne kan blive behandlet i USA, og overførslerne bygger på EU’s standardkontraktbestemmelser,`,
          portal ? 'min e-mailudbyder og Amazon Web Services til e-mails om login og portalen,' : 'min e-mailudbyder,',
          'Numina til regnskab og fakturaer,',
          'Stripe, hvis du betaler med kort eller MobilePay. Dine kortoplysninger går til Stripe og kommer aldrig frem til mig. Stripe modtager også din fakturaadresse og et eventuelt momsnummer til fakturaen og bruger betalingsoplysninger til egen forebyggelse af svindel og egne lovkrav' + (portal ? ',' : '.'),
          ...(portal ? ['GitHub, kun hvis du vælger at logge ind med GitHub.'] : [])
            ]
          },
          'Offentlige myndigheder, fx Skattestyrelsen, modtager oplysninger, når loven kræver det.',
        `Nogle af leverandørerne, herunder ${portal ? 'Cloudflare, Stripe, Amazon Web Services og GitHub' : 'Cloudflare og Stripe'}, hører til koncerner med hovedsæde i USA, så oplysninger kan blive behandlet dér. Overførslerne bygger på garantierne i hver leverandørs databeskyttelsesvilkår, fx EU’s standardkontraktbestemmelser eller EU-US Data Privacy Framework. Skriv til mig, hvis du vil have flere oplysninger.`
        ]
      },
      {
        title: 'Dine rettigheder',
        blocks: [
          'Du kan bede om at se de personoplysninger, jeg har om dig, og om at få dem rettet eller slettet. Du kan bede mig begrænse brugen, gøre indsigelse mod brugen og få de oplysninger, du selv har givet mig, i et struktureret, almindeligt anvendt og maskinlæsbart format. Skriv til mig, så svarer jeg inden for en måned. Nogle oplysninger, fx regnskabsmateriale, skal jeg gemme efter loven.',
          'Du har ikke pligt til at give mig personoplysninger, men jeg skal bruge dine kontaktoplysninger for at kunne svare dig og indgå en aftale. Jeg træffer ingen automatiske afgørelser om dig og laver ingen profilering.',
          'Du kan klage til Datatilsynet.',
          { links: [{ href: 'https://www.datatilsynet.dk/', label: 'Datatilsynet' }] }
        ]
      }
    ]
  }
}) satisfies Record<Locale, LegalPage>

const terms = (revisedOffer: boolean): Record<Locale, LegalPage> => ({
  en: {
    title: 'Terms for projects and hosting',
    description: revisedOffer
      ? 'How agreements with Devantler Tech work: proposals, prices, payment, your right of withdrawal, cancelling a project, Pace and hosting.'
      : 'How agreements with Devantler Tech work: proposals, prices, payment, your right of withdrawal and ending hosting.',
    intro: 'These terms apply when you agree a project or hosting with Devantler Tech. Your written proposal gives the details of your project. Where the proposal and these terms differ, the proposal applies, but no proposal reduces your rights as a private customer.',
    updated: termsUpdated.en,
    sections: [
      {
        title: 'Who you agree with',
        blocks: [
          traderLine('en', company),
          { links: [{ href: companyPath.en, label: 'Company information and postal address' }] }
        ]
      },
      {
        title: 'Proposal and agreement',
        blocks: [
          'Get in touch and we’ll talk through your idea by email or phone. The first conversation is free and you don’t have to commit to a project. I’ll then invite you to the client portal.',
          'You can review and accept your written proposal there. It sets out what I’ll build or host, the total price, any monthly price, the schedule and the payment terms. Before ordering, you can read these terms and the withdrawal form in the portal.',
          'For paid work, the agreement is made when you place your order in the portal after accepting the proposal. I confirm the agreement by email before work starts. The confirmation includes these terms and the withdrawal form with my postal address.',
          'I only take project orders where work can start right away. To order a project, you must accept these terms and ask for work to start before the withdrawal period ends. I do not take project orders that wait for the withdrawal period to end.',
          'You can follow your project’s progress and submit further requests in the portal.'
        ]
      },
      {
        title: 'Prices',
        blocks: [
          'Prices are in Danish kroner. For private customers and Danish businesses they include 25% Danish VAT. The prices on this website are fixed prices for the scope each offer describes; your proposal states the fixed price for your project, any monthly hosting price and the VAT that applies to you.',
          revisedOffer
            ? 'Your proposal sets out the agreed scope and fixed price for the initial project. An agreed Pace subscription covers ongoing feature development for a hosted project.'
            : 'I do not charge by the hour. Work beyond the agreed scope gets its own fixed-price quote, which you accept before the work starts.',
          'Domains, external services and usage-based charges are not part of the fixed prices. Your proposal states any such costs, or how they are calculated, before you accept.'
        ]
      },
      {
        title: 'Introductory offer',
        blocks: [
        `The first ${launchDiscount.limit} customers who order a project together with hosting get ${launchDiscount.percent}% off the project’s one-time price. Hosting is charged at the normal monthly price.`,
        `The offer is for the first ${launchDiscount.limit} customers who choose hosting and runs until and including ${launchEnds.en} at the latest. After that, the normal one-time prices apply. Your proposal states whether the introductory price applies to you.`
        ]
      },
      {
        title: 'Payment and delivery',
        blocks: [
          'Your proposal states when to pay. You pay by invoice, or by card or MobilePay where the proposal offers it. Invoices are issued through Numina; card and MobilePay payments go through Stripe. Payment by invoice is only for customers in Denmark. Monthly payments through Stripe are by card only.',
          `If you pay for monthly services by card, you can withdraw your permission for future card payments at any time. Write to ${company.email}. This does not end the agreement, even if the portal shows the monthly payment as cancelled. We then agree on how you pay from now on if you want to continue. You can also dispute a payment with your bank.`,
          'Your proposal states the schedule. For a project order, the delivery window starts on the day you order. Work can begin once any required payment is confirmed. You can try the result before it goes live.',
          `When the agreed scope is delivered, I ask you to confirm that it works and to share feedback for the final polish. Your feedback covers the scope in your proposal. ${revisedOffer
          ? 'New wishes need a new agreement, or can be handled through Pace if you have chosen it.'
          : 'New wishes need a new agreement.'}`,
          'I mark the project complete when the agreed scope is delivered. If we disagree about whether it is, I decide when to mark it complete. If you buy as a business, that decision is final under our agreement. If you are a private customer, it does not settle whether I delivered what we agreed. You keep all your rights under the law, and you can complain or take the matter to court.'
        ]
      },
      {
        title: 'Rights to your code and design',
        blocks: [
          'Once the project is paid for, you get the rights I hold to the code and design made specifically for you. If you cancel, this applies to the work you have paid for. Open source keeps its own licence. You may use, change and move the parts I reuse across projects together with your project, at no extra cost.'
        ]
      },
      {
        title: 'Your right of withdrawal (private customers)',
        blocks: [
          'As a private customer, you can withdraw from your agreement within 14 days, without giving a reason. The 14 days run from the day the agreement is made. If you receive these terms in writing only later, they run from that day instead. If the last day is a Saturday, Sunday, public holiday, 5 June, 24 December or 31 December, you have until the next working day.',
          'In the client portal, open the project request for your order, choose “Withdraw from contract”, enter your name and choose “Confirm withdrawal”. I’ll email you a receipt with your withdrawal and the date and time you submitted it.',
        `To withdraw, tell me clearly before the deadline, for example by email to ${company.email}. You can use the form below, but you do not have to. It is enough to send your message before the deadline.`,
        'Before you order a project, you expressly request in a separate checkbox that work starts within the withdrawal period, and acknowledge that your right to withdraw ends if I fully complete the work before the withdrawal period expires. A completed project does not end your right to withdraw from hosting or Pace.',
        'If you withdraw after work has started at your request, your refund is based on the work done until you withdraw. You pay only for that part, with an amount proportionate to the full price of the agreement.',
        'If you withdraw, I refund what you have paid, minus any payment for work already done, without undue delay and no later than 14 days after I receive your message. I use the same payment method you used, unless you expressly agree to another, and the refund costs you nothing.'
        ]
      },
      {
        title: 'Withdrawal form',
        blocks: [
          'Complete and return this form only if you wish to withdraw from the agreement. The copy in your order confirmation includes my postal address.',
          {
            list: [
          `To: Devantler Tech, [postal address on the company information page], ${company.email}`,
          'I/We (*) hereby give notice that I/We (*) withdraw from my/our (*) contract for the provision of the following service (*):',
          'Ordered on (*)/received on (*):',
          'Name of consumer(s):',
          'Address of consumer(s):',
          'Signature of consumer(s) (only if this form is notified on paper):',
          'Date:'
            ]
          },
          '(*) Delete as appropriate.'
        ]
      },
      ...(revisedOffer
        ? [{
            title: 'Cancelling a project',
            blocks: [
              'After the withdrawal period, or at any time if you buy as a business, you can cancel a project. What you pay for the project depends on how far the work has come:',
              {
                list: [
                  'Work not started: you pay nothing.',
                  'Work started, but no version shown to you yet: 25% of the project price in your proposal, or less if less of the work has been done.',
                  'First version delivered for your review: 75% of the project price, or less if less of the work has been done.',
                  'Project finished: the full price.'
                ]
              },
        `To cancel, write to me, for example by email to ${company.email}. Before the cancellation takes effect, I tell you in writing what you pay and what you get back, and it takes effect when you confirm. I refund the rest of what you have paid within 14 days of your confirmation, to the payment method you used. You keep the work you have paid for, and I hand over the code as your proposal describes. The project’s hosting and Pace end after the billing month in which you confirm.`,
        'This cancellation is separate from your right of withdrawal as a private customer, described above.'
            ]
          }]
        : []),
      {
        title: revisedOffer ? 'Hosting, Pace and ending them' : 'Hosting and ending it',
        blocks: [
          ...(revisedOffer
            ? [
                paceHostingCopy.en.hosting,
                paceHostingCopy.en.basis,
                paceHostingCopy.en.pace,
                'Each pace includes a share of work each month in proportion to its price. A higher pace is served first, but a request that has waited seven days for its next turn goes ahead regardless of pace, as long as your pace’s share of work for the month is not used up. Once the share is used, your further requests wait behind all other work until it renews on the 1st.',
          `${pacePriceSummary('en')} ${paceAvailability.en} You can request features for your existing project in the client portal.`,
          'Hosting and Pace are each paid in advance for each calendar month. Hosting is paid from the 1st of the month after you order it and is free until then. Pace work starts in the first month you pay for Pace. You never pay for part of a month. Your order confirmation shows the prices and when each starts.',
          'You can order Pace with your project or later. Pace ordered with your project starts on the 1st of the month after the project is marked complete, and costs nothing until then. I email you the month when the project is complete. After that, you can order Pace or move between Slow, Medium and Fast Pace in the client portal. That starts on the 1st of the month after you order it, and the portal shows the month before you confirm. If you pay by card, Pace starts one month later when you order, or the project is marked complete, just before the 1st, and when the project is complete in the same month you ordered it. No month is charged twice, and nothing is prorated when you change tier.',
          'Before you order or change Pace, you expressly request in a separate checkbox that it starts on that date, even if the 14-day withdrawal period has not ended. If you withdraw after it has started, you pay only for the work done until you withdraw, and I refund the rest of what you have paid for it. To withdraw from Pace alone, choose “Withdraw from the Pace contract” on your project request in the client portal.',
          paceHostingCopy.en.priceApproval,
          paceHostingCopy.en.review,
          paceHostingCopy.en.notice,
          'If you ask for a change that would make hosting more expensive, we can agree a new price before the three months are up. I still need your approval before I start the work or charge more.',
          'Open your project request in the client portal to end Pace or all monthly services. Your hosting continues if you end only Pace. Monthly billing ends after the billing month in which you cancel. The order shows when each billing month starts. Ending hosting ends Pace on the same date, and features not yet started are cancelled. Ending and restarting Pace in the same month does not renew its monthly share.',
          'Other monthly add-ons, such as visitor statistics and email sending, are paid together with hosting and from the same date. You can end one of them on your project request in the client portal and keep your hosting. It then ends after the billing month in which you cancel. If you end hosting, they end too.',
          `Your proposal states the notice I give if I end hosting. If you have paid for a period after the end date, I refund that amount immediately. ${misuseException.en}`
              ]
            : [
                'Hosting is optional. Its fixed monthly price covers hosting, monitoring, backups, security updates and minor fixes. Clearly bounded feature requests are included and are picked up in a monthly round, one at a time. A large wish, such as a whole new module or a new integration, gets its own fixed-price quote, which you accept before the work starts.',
                'Hosting is paid monthly and continues until it is ended. You can end it by email with one month’s notice to the end of a month, unless your proposal states a minimum period. Your proposal also states the notice I give if I end hosting.',
                `As a private customer you can in any case end hosting with one month’s notice to the end of a month once five months have passed since the agreement. If you have paid for a period after the end date, I refund that amount immediately. ${misuseException.en}`
              ]),
          'When hosting ends, I hand over your content and code as described in your proposal.'
        ]
      },
      {
        title: 'Moving to another provider',
        blocks: [
          'You can move your project to another provider. When your hosting ends, you can collect your content, data and code for at least 30 days. This costs nothing, and I give reasonable help with the move. After that, I delete the project’s content and data from the platform, and the backup copies no later than 30 days after that.'
        ]
      },
      hostingMisuse.en,
      {
        title: 'Illegal content on sites I host',
        blocks: [
          `If you find illegal content on a site I host, you can report it on the reporting page. Authorities and users can also write to ${company.email} in Danish or English.`,
          { links: [{ href: contentReportPage.en, label: 'Report illegal content' }] },
          'I assess every report myself and tell you what I decide. If the content is illegal, I can remove it or block access to it. The customer behind the site gets the reasons and can reply to them. If I suspect a crime that threatens someone’s life or safety, I notify the police.'
        ]
      },
      {
        title: 'Faults and complaints',
        blocks: [
        `If something delivered does not match what we agreed, write to ${company.email} within a reasonable time after you notice it. Then we will find a solution.`,
        'If you are a private customer, the rules on defects in the Danish Sale of Goods Act (købeloven) apply to the digital content and digital services you buy from me. For a one-off delivery, you can report a defect for at least two years after delivery. For hosting and other ongoing digital services, you can report a defect throughout the agreed supply period and for two months after it ends. The requirement above to write within a reasonable time does not apply to these purchases.',
        'As a rule, I must fix the defect or deliver again free of charge, within a reasonable time and without significant inconvenience to you. You can claim a proportionate price reduction if I fail to do so, it is clear I will not do so, or the defect persists after an attempt. A serious defect may justify an immediate reduction. In these cases, you can also cancel the agreement if the defect is more than minor. If I make no attempt to fix the defect or deliver again within a reasonable time, you may be entitled to cancel even for a minor defect. Your other statutory rights still apply.',
        'If we cannot agree, a private customer can complain to Nævnenes Hus, Toldboden 2, 8800 Viborg. If you live in another EU country, the European Consumer Centre in Denmark (Forbruger Europa) can help.',
        { links: [{ href: 'https://naevneneshus.dk/', label: 'Nævnenes Hus' }, { href: 'https://forbrugereuropa.dk/', label: 'Forbruger Europa' }] }
        ]
      },
      {
        title: 'Business customers and law',
        blocks: [
          'If you buy as a business, the sections for private customers do not apply.',
          'The agreement is governed by Danish law. If you are a private customer living in another EU country, you keep the protection your own country’s mandatory consumer law gives you.'
        ]
      }
    ]
  },
  da: {
    title: 'Vilkår for projekter og hosting',
    description: revisedOffer
      ? 'Sådan fungerer aftaler med Devantler Tech: tilbud, priser, betaling, din fortrydelsesret, afbestilling af et projekt, Pace og hosting.'
      : 'Sådan fungerer aftaler med Devantler Tech: tilbud, priser, betaling, din fortrydelsesret og opsigelse af hosting.',
    intro: 'Disse betingelser gælder, når du aftaler et projekt eller hosting med Devantler Tech. Dit skriftlige tilbud beskriver detaljerne i dit projekt. Er der uoverensstemmelse mellem tilbuddet og betingelserne, gælder tilbuddet, men intet tilbud forringer dine rettigheder som privatkunde.',
    updated: termsUpdated.da,
    sections: [
      {
        title: 'Hvem du indgår aftale med',
        blocks: [
          traderLine('da', company),
          { links: [{ href: companyPath.da, label: 'Virksomhedsoplysninger og postadresse' }] }
        ]
      },
      {
        title: 'Tilbud og aftale',
        blocks: [
          'Kontakt mig, så taler vi om din idé på e-mail eller telefon. Den første samtale er gratis og uforpligtende. Derefter inviterer jeg dig til kundeportalen.',
          'I portalen kan du læse og acceptere dit skriftlige tilbud. Det beskriver, hvad jeg skal bygge eller hoste, den samlede pris, en eventuel månedspris, tidsplanen og betalingsbetingelserne. Inden du bestiller, kan du læse disse betingelser og standardfortrydelsesformularen i portalen.',
          'Ved betalt arbejde indgår vi aftalen, når du afgiver din bestilling i portalen efter at have accepteret tilbuddet. Jeg bekræfter aftalen på e-mail, inden arbejdet begynder. E-mailen indeholder disse betingelser og fortrydelsesformularen med min postadresse.',
          'Jeg tager kun imod projektbestillinger, hvor arbejdet kan begynde med det samme. For at bestille et projekt skal du acceptere disse betingelser og bede om, at arbejdet begynder inden fortrydelsesfristens udløb. Jeg tager ikke imod projektbestillinger, der venter, til fortrydelsesfristen er udløbet.',
          'Du kan følge med i dit projekt og sende nye forespørgsler i portalen.'
        ]
      },
      {
        title: 'Priser',
        blocks: [
          'Priserne er i danske kroner. For privatkunder og danske virksomheder er de inkl. 25 % moms. Priserne på hjemmesiden er faste priser for det omfang, hver ydelse beskriver; dit tilbud oplyser den faste pris for dit projekt, en eventuel månedspris for hosting og den moms, der gælder for dig.',
          revisedOffer
            ? 'Dit tilbud beskriver det aftalte omfang og fastprisen for det første projekt. Et aftalt Pace-abonnement dækker videreudvikling af et projekt, jeg hoster for dig.'
            : 'Jeg tager ikke betaling pr. time. Arbejde ud over det aftalte omfang får sit eget fastpristilbud, som du accepterer, før arbejdet begynder.',
          'Domæner, eksterne tjenester og forbrugsafhængige gebyrer indgår ikke i de faste priser. Dit tilbud oplyser sådanne udgifter, eller hvordan de beregnes, før du accepterer.'
        ]
      },
      {
        title: 'Introduktionstilbud',
        blocks: [
        `De første ${launchDiscount.limit} kunder, der bestiller et projekt sammen med hosting, får ${launchDiscount.percent} % rabat på projektets engangspris. Hosting koster den normale månedspris.`,
        `Tilbuddet gælder de første ${launchDiscount.limit} kunder, der vælger hosting, dog senest til og med ${launchEnds.da}. Derefter gælder de normale engangspriser. Dit tilbud oplyser, om introduktionsprisen gælder for dig.`
        ]
      },
      {
        title: 'Betaling og levering',
        blocks: [
          'Dit tilbud oplyser, hvornår du skal betale. Du betaler via faktura eller med kort eller MobilePay, hvis tilbuddet giver mulighed for det. Fakturaer udstedes gennem Numina; betaling med kort og MobilePay sker gennem Stripe. Betaling via faktura er kun for kunder i Danmark. Månedlige betalinger gennem Stripe sker kun med kort.',
          `Betaler du månedlige ydelser med kort, kan du altid trække din tilladelse til fremtidige betalinger på kortet tilbage. Skriv til ${company.email}. Det opsiger ikke aftalen, selv om portalen viser den månedlige betaling som opsagt. Vi aftaler så, hvordan du betaler fremover, hvis du vil fortsætte. Du kan også gøre indsigelse mod en betaling hos din bank.`,
          'Dit tilbud oplyser tidsplanen. Ved en projektbestilling regnes leveringsfristen fra den dag, du bestiller. Arbejdet kan begynde, når en eventuel påkrævet betaling er bekræftet. Du kan afprøve resultatet, før det går i luften.',
          `Når det aftalte omfang er leveret, beder jeg dig bekræfte, at det virker, og give feedback til den sidste finpudsning. Din feedback gælder det omfang, der står i dit tilbud. ${revisedOffer
          ? 'Nye ønsker kræver en ny aftale eller kan løses gennem Pace, hvis du har valgt det.'
          : 'Nye ønsker kræver en ny aftale.'}`,
          'Jeg markerer projektet som færdigt, når det aftalte omfang er leveret. Er vi uenige om det, afgør jeg, hvornår det markeres som færdigt. Køber du som virksomhed, er den afgørelse endelig efter vores aftale. Er du privatkunde, afgør den ikke, om jeg har leveret det aftalte. Du beholder alle dine rettigheder efter loven, og du kan klage eller gå til domstolene.'
        ]
      },
      {
        title: 'Rettigheder til din kode og dit design',
        blocks: [
          'Når projektet er betalt, får du de rettigheder, jeg har, til den kode og det design, der er lavet specielt til dig. Afbestiller du, gælder det for det arbejde, du har betalt for. Open source følger sin egen licens. Dele, som jeg bruger i flere projekter, må du bruge, ændre og flytte sammen med dit projekt uden ekstra betaling.'
        ]
      },
      {
        title: 'Din fortrydelsesret (privatkunder)',
        blocks: [
          'Som privatkunde kan du fortryde din aftale inden for 14 dage uden at give en begrundelse. De 14 dage regnes fra den dag, aftalen indgås. Får du først disse betingelser på skrift senere, regnes de i stedet fra den dag. Falder den sidste dag på en lørdag, søndag, helligdag, grundlovsdag, juleaftensdag eller nytårsaftensdag, har du frist til den følgende hverdag.',
          'Åbn projektforespørgslen for din bestilling i kundeportalen, vælg »Fortryd aftale«, skriv dit navn, og vælg »Bekræft fortrydelse«. Jeg sender dig en kvittering på e-mail med din fortrydelse og dato og klokkeslæt for indsendelsen.',
        `Hvis du vil fortryde, skal du give mig en tydelig besked inden fristen, fx på e-mail til ${company.email}. Du kan bruge formularen nedenfor, men det er ikke et krav. Det er nok, at du sender beskeden inden fristens udløb.`,
        'Før du bestiller et projekt, skal du i et særskilt afkrydsningsfelt anmode udtrykkeligt om, at arbejdet begynder inden fristens udløb. Samtidig anerkender du, at fortrydelsesretten ophører, hvis jeg har udført arbejdet helt inden da. Et færdigt projekt ophæver ikke din ret til at fortryde hosting eller Pace.',
        'Fortryder du, efter at arbejdet er begyndt på din anmodning, afhænger tilbagebetalingen af det arbejde, der er udført, indtil du fortryder. Du betaler kun for den del, og beløbet står i forhold til den samlede pris for aftalen.',
        'Fortryder du, tilbagebetaler jeg det, du har betalt, med fradrag af en eventuel betaling for udført arbejde, uden unødig forsinkelse og senest 14 dage efter, at jeg har modtaget din besked. Jeg bruger samme betalingsmiddel, som du brugte, medmindre du udtrykkeligt accepterer et andet, og tilbagebetalingen koster dig intet.'
        ]
      },
      {
        title: 'Standardfortrydelsesformular',
        blocks: [
          'Denne formular udfyldes og returneres kun, hvis fortrydelsesretten gøres gældende. Udgaven i din ordrebekræftelse indeholder min postadresse.',
          {
            list: [
          `Til: Devantler Tech, [postadressen under virksomhedsoplysninger], ${company.email}`,
          'Jeg/vi (*) meddeler herved, at jeg/vi (*) ønsker at gøre fortrydelsesretten gældende i forbindelse med min/vores (*) aftale om levering af følgende tjenesteydelser (*):',
          'Bestilt den (*)/modtaget den (*):',
          'Forbrugerens navn (Forbrugernes navne):',
          'Forbrugerens adresse (Forbrugernes adresse):',
          'Forbrugerens underskrift (Forbrugernes underskrifter) (kun hvis formularens indhold meddeles på papir):',
          'Dato:'
            ]
          },
          '(*) Det ikke relevante udstreges.'
        ]
      },
      ...(revisedOffer
        ? [{
            title: 'Afbestilling af et projekt',
            blocks: [
              'Efter fortrydelsesfristen, eller når som helst hvis du køber som virksomhed, kan du afbestille et projekt. Hvad du betaler for projektet, afhænger af, hvor langt arbejdet er nået:',
              {
                list: [
                  'Arbejdet er ikke begyndt: Du betaler intet.',
                  'Arbejdet er begyndt, men du har endnu ikke set en version: 25 % af projektprisen i dit tilbud, eller mindre, hvis en mindre del af arbejdet er udført.',
                  'Den første version er leveret til din gennemgang: 75 % af projektprisen, eller mindre, hvis en mindre del af arbejdet er udført.',
                  'Projektet er færdigt: hele prisen.'
                ]
              },
        `Du afbestiller ved at skrive til mig, fx på e-mail til ${company.email}. Inden afbestillingen får virkning, oplyser jeg dig skriftligt, hvad du betaler, og hvad du får tilbage, og den får virkning, når du bekræfter. Resten af det, du har betalt, tilbagebetaler jeg senest 14 dage efter din bekræftelse med samme betalingsmiddel, som du brugte. Du beholder det arbejde, du har betalt for, og jeg overdrager koden som beskrevet i dit tilbud. Projektets hosting og Pace ophører efter den faktureringsmåned, hvor du bekræfter.`,
        'Afbestillingen er adskilt fra din fortrydelsesret som privatkunde, som er beskrevet ovenfor.'
            ]
          }]
        : []),
      {
        title: revisedOffer ? 'Hosting, Pace og opsigelse' : 'Hosting og opsigelse',
        blocks: [
          ...(revisedOffer
            ? [
                paceHostingCopy.da.hosting,
                paceHostingCopy.da.basis,
                paceHostingCopy.da.pace,
                'Hvert tempo giver hver måned en andel af arbejdet i forhold til sin pris. Ønsker fra et højere tempo behandles først, men et ønske, der har ventet i syv dage på sin næste tur, kommer foran uanset tempo, så længe dit tempos andel af arbejdet for måneden ikke er brugt op. Når andelen er brugt, venter dine øvrige ønsker bag alt andet arbejde, indtil den fornyes den 1.',
          `${pacePriceSummary('da')} ${paceAvailability.da} Du kan sende ønsker til dit eksisterende projekt i kundeportalen.`,
          'Hosting og Pace betales hver for sig forud for hver kalendermåned. Hosting betales fra den 1. i måneden efter din bestilling og er gratis indtil da. Arbejdet i Pace begynder i den første måned, du betaler for Pace. Du betaler aldrig for en del af en måned. Din ordrebekræftelse viser priserne, og hvornår hver ydelse begynder.',
          'Du kan bestille Pace sammen med dit projekt eller senere. Pace, du bestiller sammen med projektet, begynder den 1. i måneden efter, at projektet er markeret som færdigt, og koster ikke noget indtil da. Jeg sender dig måneden på e-mail, når projektet er færdigt. Derefter kan du bestille Pace eller skifte mellem Slow, Medium og Fast Pace i kundeportalen. Det begynder den 1. i måneden efter din bestilling, og portalen viser måneden, før du bekræfter. Betaler du med kort, begynder Pace en måned senere, hvis du bestiller, eller projektet markeres som færdigt, lige før den 1., og hvis projektet er færdigt i samme måned, som du bestilte det. Ingen måned betales to gange, og intet beregnes forholdsmæssigt, når du skifter tempo.',
          'Før du bestiller eller skifter Pace, skal du i et særskilt afkrydsningsfelt anmode udtrykkeligt om, at det begynder den dato, selv om fortrydelsesfristen på 14 dage ikke er udløbet. Fortryder du, efter at det er begyndt, betaler du kun for det arbejde, der er udført, indtil du fortryder, og jeg tilbagebetaler resten af det, du har betalt for det. Vil du kun fortryde Pace, vælger du »Fortryd aftale om Pace« på din projektforespørgsel i kundeportalen.',
          paceHostingCopy.da.priceApproval,
          paceHostingCopy.da.review,
          paceHostingCopy.da.notice,
          'Hvis du beder om en ændring, der gør hosting dyrere, kan vi aftale en ny pris, før de tre måneder er gået. Jeg skal stadig have din godkendelse, før jeg går i gang eller opkræver mere.',
          'Du kan opsige Pace eller alle månedlige ydelser ved at åbne din projektforespørgsel i kundeportalen. Din hosting fortsætter, hvis du kun opsiger Pace. Den månedlige betaling ophører efter den faktureringsmåned, hvor du opsiger. Din ordre viser, hvornår hver faktureringsmåned begynder. Opsiger du hosting, ophører Pace samme dag, og funktioner, der ikke er påbegyndt, annulleres. Opsiger du Pace og bestiller det igen i samme måned, fornyes månedens andel ikke.',
          'Andre månedlige tilvalg, fx besøgsstatistik og afsendelse af e-mail, betales sammen med hosting og fra samme dato. Du kan opsige et af dem på din projektforespørgsel i kundeportalen og beholde din hosting. Det ophører så efter den faktureringsmåned, hvor du opsiger. Opsiger du hosting, ophører de også.',
          `Dit tilbud oplyser, med hvilket varsel jeg kan opsige hostingen. Har du betalt for en periode efter ophøret, tilbagebetaler jeg straks beløbet for den periode. ${misuseException.da}`
              ]
            : [
                'Hosting er valgfri. Den faste månedspris dækker hosting, overvågning, backup, sikkerhedsopdateringer og mindre rettelser. Klart afgrænsede ønsker om nye funktioner er inkluderet og tages op i en månedlig runde, ét ad gangen. Et stort ønske, fx et helt nyt modul eller en ny integration, får sit eget fastpristilbud, som du accepterer, før arbejdet begynder.',
                'Hosting betales månedligt og fortsætter, indtil den opsiges. Du kan opsige den på e-mail med en måneds varsel til udgangen af en måned, medmindre dit tilbud angiver en bindingsperiode. Dit tilbud oplyser også, med hvilket varsel jeg kan opsige hostingen.',
                `Som privatkunde kan du under alle omstændigheder opsige hostingen med en måneds varsel til udgangen af en måned, når der er gået fem måneder efter aftalens indgåelse. Har du betalt for en periode efter ophøret, tilbagebetaler jeg straks beløbet for den periode. ${misuseException.da}`
              ]),
          'Når hostingen ophører, overdrager jeg dit indhold og din kode som beskrevet i dit tilbud.'
        ]
      },
      {
        title: 'Flytning til en anden leverandør',
        blocks: [
          'Du kan flytte dit projekt til en anden leverandør. Når din hosting ophører, kan du i mindst 30 dage få udleveret dit indhold, dine data og din kode. Det koster ikke noget, og jeg hjælper i rimeligt omfang med overgangen. Derefter sletter jeg projektets indhold og data fra platformen og sikkerhedskopierne senest 30 dage efter det.'
        ]
      },
      hostingMisuse.da,
      {
        title: 'Ulovligt indhold på sider, jeg hoster',
        blocks: [
          `Finder du ulovligt indhold på en side, jeg hoster, kan du anmelde det på anmeldelsessiden. Myndigheder og brugere kan også skrive til ${company.email} på dansk eller engelsk.`,
          { links: [{ href: contentReportPage.da, label: 'Indberet ulovligt indhold' }] },
          'Jeg vurderer selv hver anmeldelse og giver dig besked om afgørelsen. Er indholdet ulovligt, kan jeg fjerne det eller lukke for adgangen til det. Kunden bag siden får en begrundelse og kan svare på den. Er der mistanke om en forbrydelse, der truer nogens liv eller sikkerhed, giver jeg politiet besked.'
        ]
      },
      {
        title: 'Fejl og klager',
        blocks: [
        `Hvis det leverede ikke svarer til det aftalte, så skriv til ${company.email} inden rimelig tid efter, at du har opdaget det. Så finder vi en løsning.`,
        'Er du privatkunde, gælder købelovens mangelsregler for det digitale indhold og de digitale tjenester, du køber af mig. Ved en enkelt levering kan du klage over en mangel i mindst to år efter leveringen. Ved hosting og andre løbende digitale tjenester kan du klage i hele den aftalte leveringsperiode og i to måneder efter, at den er slut. Kravet ovenfor om at skrive inden rimelig tid gælder ikke for disse køb.',
        'Jeg skal som udgangspunkt rette manglen eller levere igen uden beregning, inden rimelig tid og uden væsentlig ulempe for dig. Du kan kræve et forholdsmæssigt afslag i prisen, hvis jeg ikke gør det, hvis det står klart, at jeg ikke vil gøre det, eller hvis manglen er der endnu efter et forsøg. En alvorlig mangel kan give ret til et afslag med det samme. I disse tilfælde kan du også ophæve aftalen, hvis manglen ikke er uvæsentlig. Hvis jeg slet ikke forsøger at rette manglen eller levere igen inden rimelig tid, kan du have ret til at ophæve aftalen selv ved en uvæsentlig mangel. Dine øvrige lovbestemte rettigheder gælder fortsat.',
        'Kan vi ikke blive enige, kan en privatkunde klage til Nævnenes Hus, Toldboden 2, 8800 Viborg. Bor du i et andet EU-land, kan Forbruger Europa hjælpe.',
        { links: [{ href: 'https://naevneneshus.dk/', label: 'Nævnenes Hus' }, { href: 'https://forbrugereuropa.dk/', label: 'Forbruger Europa' }] }
        ]
      },
      {
        title: 'Erhvervskunder og lovvalg',
        blocks: [
          'Køber du som virksomhed, gælder afsnittene for privatkunder ikke.',
          'Aftalen er underlagt dansk ret. Er du privatkunde med bopæl i et andet EU-land, bevarer du den beskyttelse, som dit eget lands ufravigelige forbrugerregler giver dig.'
        ]
      }
    ]
  }
} as const satisfies Record<Locale, LegalPage>)

export type LegalKind = 'privacy' | 'terms' | 'processing-agreement'

/** Use the same release setting for the public offer, its terms and the processing agreement for hosting. */
export function legalPage (kind: LegalKind, locale: Locale, portal: boolean, revisedOffer = false, statistics = false, question = false, signUp = false): LegalPage {
  if (kind === 'processing-agreement') return processingAgreement[locale]
  if (kind === 'privacy') return privacy(portal, revisedOffer, statistics, question, signUp)[locale]
  const copy = terms(revisedOffer)[locale]
  return revisedOffer ? { ...copy, offerProfile: 'pace' } : copy
}
