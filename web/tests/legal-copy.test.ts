// cspell:words fyldt handler vegne virksomhed konto oprette ved selv slettes
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { latestPrivacyUpdateLabel, legalPage, type LegalPage } from '../../src/components/business/legal-copy.ts'
import { hostedProcessorLines } from '../../src/components/business/processors.ts'
import { launchEnds } from '../../src/components/business/business-copy.ts'
import { websiteFaq } from '../../src/components/business/faq-copy.ts'
import { paceAvailability } from '../../src/components/business/addons.ts'
import { homePortalCopy } from '../../src/components/business/portal-copy.ts'

const flat = (page: LegalPage): string => [page.intro, ...page.sections.flatMap(section => [section.title, ...section.blocks.flatMap(block =>
  typeof block === 'string' ? [block] : 'list' in block ? [...block.list] : block.links.map(link => link.label))])].join('\n')

void test('the privacy notice uses the newest visible revision', () => {
  const portal = '2026-12-27'
  const hosting = '2027-01-03'
  assert.equal(latestPrivacyUpdateLabel('en', '2026-12-17', portal, hosting), 'Last updated 3 January 2027.')
  assert.equal(latestPrivacyUpdateLabel('da', '2026-12-17', portal, false), 'Senest opdateret 27. december 2026.')
  assert.equal(latestPrivacyUpdateLabel('en', '2027-01-04', portal, hosting), 'Last updated 4 January 2027.')
})

void test("the portal's privacy text appears only when FEATURE_PORTAL_PRIVACY is on", () => {
  for (const locale of ['en', 'da'] as const) {
    const off = flat(legalPage('privacy', locale, false)); const on = flat(legalPage('privacy', locale, true))
    for (const phrase of ['portal.devantler.tech', 'accounts.devantler.tech', 'GitHub', 'Amazon Web Services']) {
      assert.ok(!off.includes(phrase), `${locale} unreleased portal text leaked: ${phrase}`)
      assert.ok(on.includes(phrase), `${locale} released portal text missing: ${phrase}`)
    }
    for (const page of [off, on]) assert.match(page, /Cloudflare/)
    assert.match(on, locale === 'da' ? /i 3 år efter/ : /for 3 years after/, `${locale} portal retention names its period`)
  }
})

void test('the privacy notice describes the available customer portal features', () => {
  const cases = [
    {
      locale: 'en',
      title: 'The customer portal',
      access: /by invitation/,
      features: /update your contact details, send project requests and respond to proposals/,
      invoice: /order by invoice in the portal, I use Numina to issue the invoice and track payment/,
      invoiceData: /If you order by card, I use Numina to keep your billing contact. Numina receives your contact name and email address, any company name, country, address and CVR or VAT number you provide, and for invoices also details such as the services, charges, due date and order reference\. After each card payment, the portal emails you the invoice/
    },
    {
      locale: 'da',
      title: 'Kundeportalen',
      access: /efter invitation/,
      features: /opdatere dine kontaktoplysninger, sende projektforespørgsler og svare på tilbud/,
      invoice: /Bestiller du med faktura i portalen, bruger jeg Numina til at udstede fakturaen og følge betalingen/,
      invoiceData: /Bestiller du med kort, bruger jeg Numina til at gemme din fakturakontakt. Numina modtager navn og e-mailadresse fra dine kontaktoplysninger og det firmanavn, land, den adresse og det CVR- eller momsnummer, du eventuelt har angivet. Ved faktura modtager Numina også fakturaoplysninger som ydelser, beløb, betalingsfrist og ordrereference\. Efter hver kortbetaling sender portalen dig fakturaen på e-mail/
    }
  ] as const
  for (const { locale, title, access, features, invoice, invoiceData } of cases) {
    const notice = legalPage('privacy', locale, true)
    const portal = notice.sections.find(section => section.title === title)
    assert.ok(portal)
    const text = portal.blocks.join('\n')
    assert.match(text, access)
    assert.match(text, features)
    // The notice has to cover every portal email, offer emails and invoices included (#1711).
    assert.match(text, locale === 'en'
      ? /Emails from the portal and the sign-in service are sent through Amazon Web Services \(Amazon SES\) in Frankfurt/
      : /E-mails fra portalen og login-tjenesten sendes gennem Amazon Web Services \(Amazon SES\) i Frankfurt/)
    assert.match(text, invoice)
    assert.match(text, invoiceData)
    assert.doesNotMatch(text, /Stripe|MobilePay/)
    assert.match(flat(notice), /Numina/)
    assert.match(flat(notice), /Stripe/)
  }
})

void test('the privacy notice explains how to link an invited portal account to GitHub', () => {
  const cases = [
    {
      locale: 'en',
      title: 'The customer portal',
      linking: /choose Link when asked and sign in to your existing portal account/,
      recipients: /GitHub shares your user ID, username, public profile and email information with ZITADEL/,
      githubBoundary: /GitHub only receives information about your portal sign-in when you sign in through GitHub/,
      automatic: /automatically when your GitHub email address matches/
    },
    {
      locale: 'da',
      title: 'Kundeportalen',
      linking: /log ind på din eksisterende portalkonto for at bekræfte tilknytningen/,
      recipients: /GitHub dit bruger-id, brugernavn, din offentlige profil og dine e-mailoplysninger med ZITADEL/,
      githubBoundary: /GitHub får kun oplysninger om dit login i portalen, når du logger ind via GitHub/,
      automatic: /automatisk, når din e-mailadresse hos GitHub svarer til invitationen/
    }
  ] as const
  for (const { locale, title, linking, recipients, githubBoundary, automatic } of cases) {
    const portal = legalPage('privacy', locale, true).sections.find(section => section.title === title)
    assert.ok(portal)
    const text = portal.blocks.join('\n')
    assert.match(text, linking)
    assert.match(text, recipients)
    assert.match(text, githubBoundary)
    assert.doesNotMatch(text, automatic)
  }
})

void test('the terms do not depend on the portal flag', () => {
  for (const locale of ['en', 'da'] as const) assert.deepEqual(legalPage('terms', locale, true), legalPage('terms', locale, false))
})

void test("the project terms explain the standard start and the customer's withdrawal rights", () => {
  const cases = [
    {
      locale: 'en',
      delivery: /the delivery window starts on the day you order/,
      request: /expressly request.*in a separate checkbox/,
      completed: /fully complete the work before the withdrawal period expires/,
      proportionate: /proportionate to the full price of the agreement/,
      deferral: /If you do not ask for an early start/
    },
    {
      locale: 'da',
      delivery: /leveringsfristen fra den dag, du bestiller/,
      request: /særskilt afkrydsningsfelt.*anmode udtrykkeligt/,
      completed: /udført arbejdet helt inden da/,
      proportionate: /står i forhold til den samlede pris/,
      deferral: /Beder du ikke om tidlig start/
    }
  ] as const
  for (const item of cases) {
    for (const revisedOffer of [false, true]) {
      const text = flat(legalPage('terms', item.locale, true, revisedOffer))
      for (const required of [item.delivery, item.request, item.completed, item.proportionate]) assert.match(text, required)
      assert.doesNotMatch(text, item.deferral)
    }
  }
})

void test('the revised offer aligns the hosting and Pace terms in both languages', () => {
  const cases = [
    {
      locale: 'en',
      hosting: /bug fixes, security updates and routine maintenance/,
      pace: /Pace is a separate monthly add-on.*features of any size/s,
      price: /new monthly total\. I’ll wait for your approval before starting work on the change or charging the higher price/,
      legacy: /Clearly bounded feature requests are included/,
      blanketQuote: /Work beyond the agreed scope gets its own fixed-price quote/
    },
    {
      locale: 'da',
      hosting: /fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse/,
      pace: /Pace er et særskilt månedligt tilvalg.*funktioner i alle størrelser/s,
      price: /nye samlede månedspris\. Jeg venter på din godkendelse, før jeg går i gang med ændringen eller opkræver den højere pris/,
      legacy: /Klart afgrænsede ønsker om nye funktioner er inkluderet/,
      blanketQuote: /Arbejde ud over det aftalte omfang får sit eget fastpristilbud/
    }
  ] as const
  for (const item of cases) {
    const current = flat(legalPage('terms', item.locale, true, false))
    const revised = flat(legalPage('terms', item.locale, true, true))
    assert.match(current, item.legacy)
    assert.doesNotMatch(current, item.price)
    assert.match(revised, item.hosting)
    assert.match(revised, item.pace)
    assert.match(revised, item.price)
    assert.doesNotMatch(revised, item.legacy)
    assert.doesNotMatch(revised, item.blanketQuote)
  }
})

void test('the revised offer changes the privacy notice only where hosting needs it', () => {
  const cases = [
    {
      locale: 'en',
      customers: 'Customers',
      updated: 'Last updated 17 December 2026.',
      portalUpdated: 'Last updated 1 January 2027.',
      before: 'When I host a project that holds personal data about other people, I process that data on your behalf under a data processing agreement (GDPR Article 28) that is part of our agreement.',
      after: 'When I host a project that holds personal data about other people, I process that data on your behalf under my data processing agreement for hosting (GDPR Article 28), which is part of our agreement.',
      link: { href: '/processing-agreement/', label: 'Data processing agreement for hosting' },
      hosted: {
        title: 'Projects I host',
        blocks: [
          'If you visit or use a website, app or service that I host for a customer, the customer decides how your personal data is used there, and the customer’s own privacy notice applies. I process the data on the customer’s behalf.',
          'These other processors may process the personal data in a project I host. Each project’s processing schedule names the ones it uses:',
          { list: hostedProcessorLines('en') },
          'Before I add or replace one of them, I tell the customers it concerns by email 30 days in advance.'
        ]
      }
    },
    {
      locale: 'da',
      customers: 'Kunder',
      updated: 'Senest opdateret 17. december 2026.',
      portalUpdated: 'Senest opdateret 1. januar 2027.',
      before: 'Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter en databehandleraftale (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.',
      after: 'Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter min databehandleraftale for hosting (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.',
      link: { href: '/da/processing-agreement/', label: 'Databehandleraftale for hosting' },
      hosted: {
        title: 'Projekter, jeg hoster',
        blocks: [
          'Besøger eller bruger du en hjemmeside, app eller tjeneste, som jeg hoster for en kunde, er det kunden, der bestemmer, hvordan dine personoplysninger bruges dér, og kundens egen privatlivspolitik gælder. Jeg behandler oplysningerne på kundens vegne.',
          'Disse underdatabehandlere kan behandle personoplysningerne i et projekt, jeg hoster. Projektets behandlingsbilag nævner dem, det bruger:',
          { list: hostedProcessorLines('da') },
          'Før jeg tilføjer eller udskifter en af dem, skriver jeg til de kunder, det angår, på e-mail 30 dage før.'
        ]
      }
    }
  ] as const
  for (const { locale, customers, updated, portalUpdated, before, after, link, hosted } of cases) {
    for (const portal of [false, true]) {
      const current = legalPage('privacy', locale, portal, false); const revised = legalPage('privacy', locale, portal, true)
      const index = current.sections.findIndex(section => section.title === customers)
      assert.ok(index >= 0)
      const customerBlocks = current.sections[index].blocks
      assert.equal(customerBlocks.at(-1), before, `${locale} current notice ends the customer section with the general agreement`)
      // The whole page, field by field: only the date, the customer paragraph and link, and the hosted section may differ.
      // The portal section changed later (#2460), so a notice with it carries that date.
      // proposal-offerings.test.mjs checks the other date: the day the revised offer went live.
      assert.deepEqual(revised, {
        ...current,
        updated: portal ? portalUpdated : revised.updated,
        sections: [
          ...current.sections.slice(0, index),
          { title: customers, blocks: [...customerBlocks.slice(0, -1), after, { links: [link] }] },
          hosted,
          ...current.sections.slice(index + 1)
        ]
      }, `${locale} privacy notice (portal ${String(portal)}) changes only where hosting needs it`)
      // The AI services that read technical logs changed the current notice the same day (#912).
      assert.equal(current.updated, portal ? portalUpdated : updated, `${locale} current notice carries the date of its last change`)
    }
  }
})

void test('the portal notice says what AI agents read for the work, what they do not get, and how to reach a person', () => {
  const cases = [
    {
      locale: 'en',
      title: 'The customer portal',
      lead: 'AI agents help with the work on your project.',
      text: [/can read your request, your answers to their questions, the work we agreed on and your project’s code/, /If you turn suggestions on/, /contact details, prices and payments are not part/, /Anthropic Ireland, Limited and OpenAI Ireland Limited/, /processed in the USA/, /you can ask me instead/]
    },
    {
      locale: 'da',
      title: 'Kundeportalen',
      lead: 'AI-agenter hjælper med arbejdet på dit projekt.',
      text: [/kan de læse din forespørgsel, dine svar på deres spørgsmål, det aftalte arbejde og projektets kode/, /Slår du forslag til/, /kontaktoplysninger, priser og betalinger er ikke en del/, /Anthropic Ireland, Limited og OpenAI Ireland Limited/, /behandlet i USA/, /kan spørge mig i stedet/]
    }
  ] as const
  for (const { locale, title, lead, text } of cases) {
    const notice = legalPage('privacy', locale, true).sections.find(section => section.title === title)?.blocks.find(block => typeof block === 'string' && block.startsWith(lead))
    assert.ok(typeof notice === 'string', `${locale} notice must say what the agents read`)
    for (const phrase of text) assert.match(notice, phrase)
    // Without the portal there are no agents to describe.
    assert.doesNotMatch(JSON.stringify(legalPage('privacy', locale, false)), /AI agents|AI-agenter/)
  }
})

void test('the portal support notice states the purpose, basis, retention and right to object in both languages', () => {
  const cases = [
    { locale: 'en', title: 'Portal support', text: [/Until 31 December 2026/, /read-only view/, /no longer exists/, /case reference/, /legitimate interest in checking/, /older than 90 days/, /can object/] },
    { locale: 'da', title: 'Support i kundeportalen', text: [/Indtil den 31. december 2026/, /kun læseadgang/, /findes ikke længere/, /hvilken sag/, /berettigede interesse i at kontrollere/, /mere end 90 dage/, /gøre indsigelse/] }
  ] as const
  for (const { locale, title, text } of cases) {
    assert.ok(!legalPage('privacy', locale, false).sections.some(section => section.title === title))
    const support = legalPage('privacy', locale, true).sections.find(section => section.title === title)
    assert.ok(support)
    for (const phrase of text) assert.match(support.blocks.join('\n'), phrase)
  }
})

void test('the public problem reporting notice covers optional contact and separate retention in both languages', () => {
  const cases = [
    { locale: 'en', title: 'When you report a problem', details: [/investigate/, /email address is optional/, /legitimate interest/, /90 days/, /Backups.*30 days/] },
    { locale: 'da', title: 'Når du melder et problem', details: [/undersøge/, /e-mailadresse er frivillig/, /legitime interesse/, /90 dage/, /Sikkerhedskopier.*30 dage/] }
  ] as const
  for (const { locale, title, details } of cases) {
    for (const portal of [false, true]) {
      const notice = legalPage('privacy', locale, portal).sections.find(section => section.title === title)
      assert.ok(notice, `${locale} report privacy notice must be available to everyone`)
      for (const detail of details) assert.match(notice.blocks.join('\n'), detail)
    }
  }
})

void test('the terms and the privacy notice say how to report illegal content on a hosted site', () => {
  const cases = [
    {
      locale: 'en',
      terms: 'Illegal content on sites I host',
      contact: 'If you find illegal content on a site I host, you can report it on the reporting page. Authorities and users can also write to ned@devantler.tech in Danish or English.',
      decision: 'I assess every report myself and tell you what I decide. If the content is illegal, I can remove it or block access to it. The customer behind the site gets the reasons and can reply to them. If I suspect a crime that threatens someone’s life or safety, I notify the police.',
      privacy: 'When you report illegal content',
      retention: /^I keep reports of illegal content for one year after the case is closed, so that I can answer a complaint\. Then I delete them\./,
      basis: /Article 6\(1\)\(c\) and Article 16 of the EU Digital Services Act/
    },
    {
      locale: 'da',
      terms: 'Ulovligt indhold på sider, jeg hoster',
      contact: 'Finder du ulovligt indhold på en side, jeg hoster, kan du anmelde det på anmeldelsessiden. Myndigheder og brugere kan også skrive til ned@devantler.tech på dansk eller engelsk.',
      decision: 'Jeg vurderer selv hver anmeldelse og giver dig besked om afgørelsen. Er indholdet ulovligt, kan jeg fjerne det eller lukke for adgangen til det. Kunden bag siden får en begrundelse og kan svare på den. Er der mistanke om en forbrydelse, der truer nogens liv eller sikkerhed, giver jeg politiet besked.',
      privacy: 'Når du anmelder ulovligt indhold',
      retention: /^Anmeldelser af ulovligt indhold gemmer jeg i ét år efter, at sagen er afsluttet, så jeg kan svare på en klage\. Derefter sletter jeg dem\./,
      basis: /artikel 6, stk\. 1, litra c, og artikel 16 i EU’s forordning om digitale tjenester/
    }
  ] as const
  for (const { locale, terms, contact, decision, privacy, retention, basis } of cases) {
    const rules = legalPage('terms', locale, true, true).sections.find(section => section.title === terms)
    assert.ok(rules)
    assert.equal(rules.blocks[0], contact)
    assert.deepEqual(rules.blocks[1], { links: [{ href: `https://portal.devantler.tech/hosting/report?lang=${locale}`, label: locale === 'da' ? 'Indberet ulovligt indhold' : 'Report illegal content' }] })
    assert.equal(rules.blocks[2], decision)
    const notice = legalPage('privacy', locale, true, true).sections.find(section => section.title === privacy)
    assert.ok(notice)
    assert.match(String(notice.blocks[0]), basis)
    assert.match(String(notice.blocks[1]), retention)
  }
})

void test('the terms say what hosting may not be used for, in the approved words', () => {
  const cases = [
    {
      locale: 'en',
      title: 'What hosting may not be used for',
      words: [
        'You may not use hosting to harm others. That includes spreading harmful software, tricking people out of money or information, sending spam, attacking or searching other systems, trying to reach other customers’ data or my platform, using the servers for something other than your project, such as mining cryptocurrency, or hiding what your project does.',
        'If you do this on purpose, it is a serious breach of our agreement. I can take the project offline and end the agreement at once. I don’t refund what you have paid, neither the one-time price nor the current month. You get the reasons in writing and can reply. You can still collect your own data for at least 30 days, except what is illegal or harmful.',
        'If somebody else has broken in, or it was a mistake, it isn’t misuse. I can take the project offline to be safe, and then we solve it together.',
        'If you are a private customer, this doesn’t limit the rights the law gives you.'
      ],
      refund: 'I refund that amount immediately. Misuse is an exception: see “What hosting may not be used for”.',
      unlimited: /I refund that amount immediately\.(?! Misuse is an exception)/
    },
    {
      locale: 'da',
      title: 'Det må hostingen ikke bruges til',
      words: [
        'Du må ikke bruge hostingen til at skade andre. Det gælder blandt andet at sprede skadelig software, at franarre nogen penge eller oplysninger, at sende spam, at angribe eller afsøge andre systemer, at forsøge at få adgang til andre kunders data eller til min platform, at bruge serverne til andet end dit projekt, fx til at udvinde kryptovaluta, eller at skjule, hvad projektet gør.',
        'Gør du det med vilje, er det en væsentlig misligholdelse af aftalen. Så kan jeg straks lukke for projektet og ophæve aftalen. Du får ikke det betalte tilbage, hverken engangsprisen eller den løbende måned. Du får begrundelsen på skrift og kan svare på den. Du kan stadig hente dine egne data i mindst 30 dage, undtagen det, der er ulovligt eller skadeligt.',
        'Er andre brudt ind, eller er der tale om en fejl, er det ikke misbrug. Jeg kan lukke for projektet for en sikkerheds skyld, og så løser vi det sammen.',
        'Er du privatkunde, begrænser det ikke de rettigheder, loven giver dig.'
      ],
      refund: 'tilbagebetaler jeg straks beløbet for den periode. Misbrug er en undtagelse: Se »Det må hostingen ikke bruges til«.',
      unlimited: /tilbagebetaler jeg straks beløbet for den periode\.(?! Misbrug er en undtagelse)/
    }
  ] as const
  for (const { locale, title, words, refund, unlimited } of cases) {
    for (const revisedOffer of [false, true]) {
      const { sections } = legalPage('terms', locale, true, revisedOffer)
      const rules = sections.filter(section => section.title === title)
      assert.equal(rules.length, 1)
      assert.deepEqual(rules[0].blocks, words)
      const everything = sections.flatMap(section => section.blocks).filter(block => typeof block === 'string').join('\n')
      assert.ok(everything.includes(refund), `${locale} the refund after the end date must name the exception`)
      assert.doesNotMatch(everything, unlimited)
    }
  }
})

void test('the terms describe the portal agreement and follow-up in both languages', () => {
  const cases = [
    {
      locale: 'en',
      title: 'Proposal and agreement',
      initial: /by email or phone.*invite you to the client portal/s,
      acceptance: /review and accept.*proposal/,
      order: /place.*your order.*after accepting the proposal/,
      confirmation: /confirm.*by email before work starts/,
      followUp: /progress and submit further requests in the portal/,
      immediate: /must accept these terms and ask for work to start before the withdrawal period ends.*do not take project orders that wait/
    },
    {
      locale: 'da',
      title: 'Tilbud og aftale',
      initial: /på e-mail eller telefon.*inviterer jeg dig til kundeportalen/s,
      acceptance: /læse og acceptere.*tilbud/,
      order: /afgiver din bestilling.*efter at have accepteret tilbuddet/,
      confirmation: /bekræfter.*på e-mail, inden arbejdet begynder/,
      followUp: /følge med i dit projekt og sende nye forespørgsler i portalen/,
      immediate: /skal du acceptere disse betingelser og bede om, at arbejdet begynder inden fortrydelsesfristens udløb.*tager ikke imod projektbestillinger, der venter/
    }
  ] as const
  for (const item of cases) {
    const agreement = legalPage('terms', item.locale, true).sections.find(section => section.title === item.title)
    assert.ok(agreement)
    const [initial, proposal, order, immediate, followUp] = agreement.blocks.map(block => typeof block === 'string' ? block : '')
    assert.match(initial, item.initial)
    assert.match(proposal, item.acceptance)
    assert.match(order, item.order)
    assert.match(order, item.confirmation)
    assert.match(immediate, item.immediate)
    assert.match(followUp, item.followUp)
    assert.doesNotMatch(followUp, /mail|phone|telefon/)
  }
})

void test('the privacy notice describes Trustpilot as an external link', () => {
  for (const locale of ['en', 'da'] as const) {
    const notice = flat(legalPage('privacy', locale, true))
    assert.match(notice, locale === 'da' ? /åbner Trustpilots hjemmeside/ : /opens Trustpilot’s website/)
    assert.doesNotMatch(notice, /Tillad Trustpilot|Allow Trustpilot|180 dage|180 days/)
  }
})

void test('the terms name the offer end date, card permission, code rights, defects and moving in both languages', () => {
  const cases = [
    {
      locale: 'en',
      phrases: [
        `runs until and including ${launchEnds.en} at the latest`,
        'Payment by invoice is only for customers in Denmark. Monthly payments through Stripe are by card only.',
        'you can withdraw your permission for future card payments at any time',
        'you get the rights I hold to the code and design made specifically for you',
        'apply to the digital content and digital services you buy from me.',
        'For a one-off delivery, you can report a defect for at least two years after delivery.',
        'throughout the agreed supply period and for two months after it ends.',
        'The requirement above to write within a reasonable time does not apply to these purchases.',
        'If I make no attempt to fix the defect or deliver again within a reasonable time, you may be entitled to cancel even for a minor defect.',
        'you can collect your content, data and code for at least 30 days. This costs nothing, and I give reasonable help with the move.',
        'I delete the project’s content and data from the platform, and the backup copies no later than 30 days after that.'
      ],
      gone: /Launch offer|unless the defect is minor|launch price|\(købeloven\) may apply/
    },
    {
      locale: 'da',
      phrases: [
        `dog senest til og med ${launchEnds.da}`,
        'Betaling via faktura er kun for kunder i Danmark. Månedlige betalinger gennem Stripe sker kun med kort.',
        'kan du altid trække din tilladelse til fremtidige betalinger på kortet tilbage',
        'får du de rettigheder, jeg har, til den kode og det design, der er lavet specielt til dig',
        'gælder købelovens mangelsregler for det digitale indhold og de digitale tjenester, du køber af mig.',
        'Ved en enkelt levering kan du klage over en mangel i mindst to år efter leveringen.',
        'i hele den aftalte leveringsperiode og i to måneder efter, at den er slut.',
        'Kravet ovenfor om at skrive inden rimelig tid gælder ikke for disse køb.',
        'Hvis jeg slet ikke forsøger at rette manglen eller levere igen inden rimelig tid, kan du have ret til at ophæve aftalen selv ved en uvæsentlig mangel.',
        'kan du i mindst 30 dage få udleveret dit indhold, dine data og din kode. Det koster ikke noget, og jeg hjælper i rimeligt omfang med overgangen.',
        'sletter jeg projektets indhold og data fra platformen og sikkerhedskopierne senest 30 dage efter det.'
      ],
      gone: /kan købelovens|medmindre manglen er uvæsentlig/
    }
  ] as const
  for (const { locale, phrases, gone } of cases) {
    for (const revised of [false, true]) {
      const text = flat(legalPage('terms', locale, true, revised))
      for (const phrase of phrases) assert.ok(text.includes(phrase), `${locale}, revised ${String(revised)}: ${phrase}`)
      assert.doesNotMatch(text, gone)
    }
    assert.ok(flat(legalPage('terms', locale, true, true)).includes(paceAvailability[locale]), `${locale}: the Pace terms say who can order it`)
  }
})

void test('the texts about accounts that visitors create themselves appear only when sign-up is open', () => {
  const portalServer = (file: string): string => readFileSync(new URL(`../../server/internal/identity/${file}`, import.meta.url), 'utf8')
  const kept = /signUpCurrent = `asked_at>clock_timestamp\(\)-interval '(\d+) hours'`/.exec(portalServer('sign_up.go'))?.[1]
  assert.ok(kept !== undefined, 'the portal names how long it keeps a request')
  const cases = {
    en: { invited: /is by invitation\.|your invited portal account/, period: `deleted after ${kept} hours`, who: 'if you are 18 or older, or if you act for a company', own: /creating an account yourself or by invitation/ },
    da: { invited: /devantler\.tech efter invitation\.|du er inviteret til/, period: `slettes efter ${kept} timer`, who: 'hvis du er fyldt 18 år, eller hvis du handler på vegne af en virksomhed', own: /ved selv at oprette en konto eller efter invitation/ }
  } as const
  for (const locale of ['en', 'da'] as const) {
    const { invited, period, who, own } = cases[locale]
    const closed = flat(legalPage('privacy', locale, true, true, true, true))
    assert.match(closed, invited)
    assert.doesNotMatch(closed, own)
    assert.ok(!closed.includes(who))
    const open = flat(legalPage('privacy', locale, true, true, true, true, true))
    assert.doesNotMatch(open, invited)
    assert.match(open, own)
    assert.ok(open.includes(period), `${locale} the notice and the portal agree on how long a request is kept`)
    assert.ok(open.includes(who))
    assert.ok(portalServer('web/sign-up.html').includes(who), `${locale} the portal says the same about who can have an account`)
    assert.equal(flat(legalPage('privacy', locale, false, true, true, true, true)), flat(legalPage('privacy', locale, false, true, true, true)), 'nothing without the portal')
    assert.deepEqual(legalPage('terms', locale, true, true, true, true, true), legalPage('terms', locale, true, true, true, true))
  }
})

void test('the home page offers an account of your own only when sign-up is open', () => {
  for (const locale of ['en', 'da'] as const) {
    const closed = homePortalCopy(locale, false); const open = homePortalCopy(locale, true)
    assert.equal(closed.signUp, undefined)
    assert.match(closed.contactFirst, /invitation/)
    assert.equal(open.signUp?.href, `https://portal.devantler.tech/sign-up?lang=${locale}`)
    assert.doesNotMatch(open.contactFirst + open.instructions, /invitation/i)
    assert.equal(open.href, closed.href)
  }
})

void test('the question about payment offers an invoice only where the terms do', () => {
  const only = { en: 'Payment by invoice is only for customers in Denmark.', da: 'Betaling via faktura er kun for kunder i Danmark.' }
  for (const locale of ['en', 'da'] as const) {
    assert.ok(flat(legalPage('terms', locale, true, true)).includes(only[locale]), `${locale}: the terms no longer limit invoices to Denmark`)
    const payment = websiteFaq(locale).entries.find(entry => entry.id === 'project-payment')
    assert.match(payment?.answer ?? '', locale === 'da' ? /Kunder i Danmark kan få en faktura/ : /Customers in Denmark can get an invoice/)
  }
})
