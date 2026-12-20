import type { Locale } from './business-copy.ts';
import type { LegalPage } from './legal-copy.ts';
import { hostedProcessorLines } from './processors.ts';
import company from '../../data/company.json' with { type: 'json' };

// The standard data processing agreement for hosting (GDPR Article 28, #912).
// The maintainer approved the English and Danish text and its deadlines on
// 17 December 2026, with breach notice at the latest 48 hours after becoming
// aware. The portal reads these two pages into hosted checkout and the order
// confirmation (server/internal/webapp/order_terms.go): one <main> carries
// data-processing-agreement="<version>", both languages carry the same version,
// and each page's text stays within 65,536 bytes. Change the version with every
// change of wording, so each order keeps the text its customer accepted.

/** The approved version: the date of the maintainer's decisions. */
export const processingAgreementVersion = '2026-12-17';

/**
 * SHA-256 of the agreement's text in both languages for every approved version.
 * web/tests/processing-agreement.test.ts fails when the text no longer matches
 * the digest of processingAgreementVersion: changed wording, including a change
 * to the processor list, needs a new version and a new entry here. Never edit an
 * entry once a customer may have accepted its version, because orders keep the
 * version their customer accepted. The maintainer's wording fixes of 17 December
 * 2026, and the AI services and log wording that followed, kept 2026-12-17
 * because nothing was published and no customer had accepted any version yet.
 */
export const processingAgreementDigests: Readonly<Record<string, string>> = {
  '2026-12-17': '2d0972b1f8bd72aa57ff65a5b32d3c94167fb96b329d3ae8790a8492f9e977ad',
};

/**
 * SHA-256 of the text the portal stores for each language of every approved
 * version: what it extracts from the built <main data-processing-agreement>
 * (server/internal/webapp/order_terms.go; portalText in web/tests/company-output.mjs).
 * A markup change inside <main>, in LegalPage.svelte or Shell.svelte, changes
 * that text, so it needs a new version and new entries just like a wording change.
 */
export const processingAgreementPortalDigests: Readonly<Record<string, Readonly<Record<'en' | 'da', string>>>> = {
  '2026-12-17': {
    en: '0211c410b6a05e3f72cac234a118032ae22c78d8c6208ba5babbdf4e4e7e21cf',
    da: 'c9b47cf79d446b591f24aa83aa4a4dfa68b075021141c4ffb0a98fc454934d82',
  },
};

const en: LegalPage = {
  title: 'Data processing agreement for hosting',
  description: 'The standard data processing agreement (GDPR Article 28) that is part of every order with hosting from Devantler Tech.',
  intro: 'This agreement applies when Devantler Tech hosts a project for you and the project holds personal data about other people, such as the visitors to your website or the users of your app. It is part of your order with hosting. The order also contains the project processing schedule, which describes your project.',
  updated: `Version ${processingAgreementVersion}.`,
  version: processingAgreementVersion,
  sections: [
    { title: '1. Who does what', blocks: [
      'You are the controller. You decide why personal data is processed in your project, and you make sure there is a legal basis for it. You are also responsible for the data you put into the project and for your instructions being lawful.',
      `Devantler Tech (CVR ${company.cvr}) is your processor. In this agreement, “I” means Devantler Tech and “you” means the customer named in the order.`,
      'Words such as personal data, processing and personal data breach mean what they mean in the GDPR (Regulation (EU) 2016/679).',
    ] },
    { title: '2. What I process, and why', blocks: [
      'I host and run your project on my platform. This covers storage, backups, monitoring, security updates and technical logs, and the maintenance and changes in your order.',
      'I process the personal data only to host and maintain your project. I do not use it for my own purposes, I do not sell it, and I share it only with the other processors in section 6.',
      'The project processing schedule lists the kinds of personal data, the people they are about, the providers involved, and how long logs and backups are kept.',
      'I host a project that holds special categories of personal data (GDPR Article 9), national identity numbers (CPR numbers) or children’s data only after we have made a separate written agreement on the extra measures it needs.',
      'The processing lasts as long as your hosting runs, and until I have returned or deleted the data as described in section 9.',
    ] },
    { title: '3. Your instructions', blocks: [
      'I process the personal data only on your documented instructions. Your instructions are this agreement, the project processing schedule, your order and anything you later ask me in writing, in the portal or by email.',
      'This also applies to transfers outside the EU and the EEA. I make them only through the other processors in section 6, with the safeguards named there.',
      'If EU or Danish law requires me to process the data in another way, I tell you before I do, unless that law forbids it.',
      'If I believe that an instruction breaks data protection law, I tell you at once.',
      'An instruction that changes the agreed work or price is handled like any other change under the terms for projects and hosting.',
    ] },
    { title: '4. Confidentiality', blocks: [
      'Within Devantler Tech, only I have access to the personal data in your project. I use AI services to help run the platform. They can read technical logs, which may contain IP addresses. Training their models on the data is turned off, and I check that it stays off. I keep the personal data confidential, also after the agreement ends.',
      'If anyone else is ever to work with the data, I first make sure that they are bound by confidentiality.',
    ] },
    { title: '5. Security', blocks: [
      'I protect the data with measures that fit the risk (GDPR Article 32). These are in place today:',
      { list: [
        'Your project runs on my own platform on Hetzner servers in data centres in Germany and Finland, in the EU.',
        'Each project runs separately, with its own access rights. Network rules block all traffic that the project does not need.',
        'People reach your project over encrypted connections (HTTPS). Traffic between the parts of your project on different servers is encrypted too.',
        'Passwords and keys are kept in a separate secret store, never in plain text in the code.',
        'Every change to the platform is reviewed and recorded before it goes live. Your project’s software only runs if my own release pipeline has signed it.',
        'Security updates are installed regularly. The platform is checked automatically for known vulnerabilities, and for unusual behaviour while it runs.',
        'The platform is monitored around the clock, and alerts reach me.',
        'The data is backed up every day to Cloudflare, a separate storage provider. The backups may be stored outside the EU (section 7). They are encrypted where they are stored, and I check every day that they completed.',
      ] },
      'I review these measures when the platform changes, and at least once a year.',
    ] },
    { title: '6. Other processors', blocks: [
      'You give me general written authorisation to use the other processors listed here. Your project processing schedule names the ones your project uses. The same list is on my privacy page.',
      { list: hostedProcessorLines('en') },
      'Before I add or replace a processor, I tell you by email 30 days in advance: who it is, what it will do and where it processes the data.',
      'You can object within that period. If we cannot find a solution, you can end your hosting before the change takes effect, without notice and at no cost. If you have paid for a period after the end, I refund that amount.',
      'I give every other processor the same data protection obligations as this agreement, by contract. I remain responsible to you for their work.',
    ] },
    { title: '7. Transfers outside the EU and the EEA', blocks: [
      'Some of the other processors are based in the USA, so data may be processed there. This includes the backups, which may be stored outside the EU. Section 6 states for each processor what it does with the data and which safeguard applies: the EU–US Data Privacy Framework, which the European Commission has found adequate for certified companies, the EU standard contractual clauses, or both.',
      'I make no other transfers unless you ask me to in writing.',
    ] },
    { title: '8. Helping you', blocks: [
      { list: [
        'People’s rights: If someone asks me to see, correct, delete or receive their data from your project, I forward the request to you within 3 working days. I do not answer it myself unless you ask me to. I help you find, export, correct or delete their data in the project.',
        'Breaches: If I become aware of a personal data breach in your project, I tell you without undue delay and at the latest 48 hours after I became aware of it. I tell you what happened, which data and people may be affected, the likely consequences, and what I have done or propose to do. If I do not know everything yet, I send what I know and the rest as soon as I have it. You decide whether to report the breach to the Danish Data Protection Agency (Datatilsynet) and whether to tell the people affected. I help you with both. I record every breach.',
        'Assessments: I give you the information about the hosting that you need for an impact assessment, and for consulting the Danish Data Protection Agency (GDPR Articles 35 and 36).',
      ] },
      'This help is part of the hosting price. If a request needs work beyond that, I give you a fixed-price quote before I start. Help with a breach in my part of the service is always free.',
    ] },
    { title: '9. When hosting ends', blocks: [
      'When your hosting ends, you can have the personal data back. After that, I delete it.',
      'If you ask within 30 days after the end, I give you a copy of the data in a common, machine-readable format, together with your content and code as described in your proposal.',
      'I delete the data from the platform 30 days after the end, or sooner if you ask. Copies in backups are deleted automatically when the backups expire, at the latest 30 days later.',
      'I keep nothing unless EU or Danish law requires me to. In that case I tell you what I keep and why.',
      'I confirm the deletion to you by email.',
    ] },
    { title: '10. Showing that I keep this agreement', blocks: [
      'I give you the information you need to see that I keep this agreement. I answer written questions within 30 days.',
      'You, or an independent auditor bound by confidentiality, may audit my processing once a year with 30 days’ notice, and also after a breach or when an authority asks for it. An audit starts with written questions and documents. I pass on my providers’ own audit reports where their terms allow it. You pay your own costs and your auditor’s.',
      'I keep a record of the processing I carry out for you (GDPR Article 30(2)), and I cooperate with the Danish Data Protection Agency.',
    ] },
    { title: '11. Changes, law and courts', blocks: [
      'I can change this agreement only if you accept the change. The exceptions are changes to the other processors, which follow section 6, and changes the law requires, which I tell you about as early as I can.',
      'If this agreement differs from the terms for projects and hosting or from your proposal on data protection, this agreement applies.',
      'The agreement is governed by Danish law. Disputes are settled by the Danish courts. If you are a private customer, this does not limit your right under EU rules to go to court in your own country.',
      'The agreement applies for as long as I process personal data for you.',
    ] },
  ],
};

const da: LegalPage = {
  title: 'Databehandleraftale for hosting',
  description: 'Standarddatabehandleraftalen (databeskyttelsesforordningens artikel 28), som er en del af enhver bestilling med hosting hos Devantler Tech.',
  intro: 'Denne aftale gælder, når Devantler Tech hoster et projekt for dig, og projektet indeholder personoplysninger om andre, fx besøgende på din hjemmeside eller brugere af din app. Aftalen er en del af din bestilling med hosting. Bestillingen indeholder også projektets behandlingsbilag, som beskriver netop dit projekt.',
  updated: `Version ${processingAgreementVersion}.`,
  version: processingAgreementVersion,
  sections: [
    { title: '1. Hvem gør hvad', blocks: [
      'Du er dataansvarlig. Du bestemmer, hvorfor der behandles personoplysninger i dit projekt, og du sørger for, at der er et lovligt grundlag for det. Du står også inde for de oplysninger, du lægger i projektet, og for at dine instrukser er lovlige.',
      `Devantler Tech (CVR ${company.cvr}) er din databehandler. I aftalen betyder “jeg” Devantler Tech, og “du” betyder den kunde, der står i bestillingen.`,
      'Ord som personoplysninger, behandling og brud på persondatasikkerheden betyder det samme som i databeskyttelsesforordningen (forordning (EU) 2016/679).',
    ] },
    { title: '2. Hvad jeg behandler, og hvorfor', blocks: [
      'Jeg hoster og driver dit projekt på min platform. Det omfatter opbevaring, backup, overvågning, sikkerhedsopdateringer og tekniske logs samt den vedligeholdelse og de ændringer, der står i din bestilling.',
      'Jeg behandler kun personoplysningerne for at hoste og vedligeholde dit projekt. Jeg bruger dem ikke til mine egne formål, jeg sælger dem ikke, og jeg deler dem kun med underdatabehandlerne i punkt 6.',
      'Projektets behandlingsbilag beskriver, hvilke slags personoplysninger der er tale om, hvem de handler om, hvilke leverandører der er involveret, og hvor længe logs og backup gemmes.',
      'Et projekt med følsomme oplysninger (databeskyttelsesforordningens artikel 9), CPR-numre eller oplysninger om børn hoster jeg kun, når vi har indgået en særskilt skriftlig aftale om de ekstra foranstaltninger, det kræver.',
      'Behandlingen varer, så længe din hosting løber, og indtil jeg har udleveret eller slettet oplysningerne som beskrevet i punkt 9.',
    ] },
    { title: '3. Dine instrukser', blocks: [
      'Jeg behandler kun personoplysningerne efter dine dokumenterede instrukser. Dine instrukser er denne aftale, projektets behandlingsbilag, din bestilling og det, du senere beder mig om skriftligt i portalen eller på e-mail.',
      'Det gælder også overførsler til lande uden for EU og EØS. Dem foretager jeg kun gennem underdatabehandlerne i punkt 6 og med de garantier, der står dér.',
      'Kræver EU-retten eller dansk ret, at jeg behandler oplysningerne på en anden måde, fortæller jeg dig det først, medmindre loven forbyder det.',
      'Mener jeg, at en instruks er i strid med reglerne om databeskyttelse, siger jeg det til dig med det samme.',
      'En instruks, der ændrer det aftalte arbejde eller prisen, behandles som alle andre ændringer efter vilkårene for projekter og hosting.',
    ] },
    { title: '4. Tavshedspligt', blocks: [
      'Hos Devantler Tech er det kun mig, der har adgang til personoplysningerne i dit projekt. Jeg bruger AI-tjenester til at hjælpe med at drive platformen. De kan læse tekniske logs, som kan indeholde IP-adresser. Træning af deres modeller på oplysningerne er slået fra, og jeg kontrollerer, at den forbliver slået fra. Jeg holder personoplysningerne fortrolige, også efter at aftalen er ophørt.',
      'Skal andre nogensinde arbejde med oplysningerne, sørger jeg først for, at de har tavshedspligt.',
    ] },
    { title: '5. Sikkerhed', blocks: [
      'Jeg beskytter oplysningerne med foranstaltninger, der passer til risikoen (databeskyttelsesforordningens artikel 32). Disse er på plads i dag:',
      { list: [
        'Dit projekt kører på min egen platform på Hetzner-servere i datacentre i Tyskland og Finland, altså i EU.',
        'Hvert projekt kører for sig med sine egne adgangsrettigheder. Netværksregler blokerer al trafik, som projektet ikke har brug for.',
        'Forbindelsen til dit projekt er krypteret (HTTPS). Det samme gælder trafikken mellem dele af dit projekt, der kører på forskellige servere.',
        'Adgangskoder og nøgler ligger i et særskilt lager til hemmeligheder og aldrig som klartekst i koden.',
        'Alle ændringer af platformen bliver gennemgået og registreret, før de går i drift. Dit projekts software kører kun, hvis min egen udgivelsesproces har signeret den.',
        'Sikkerhedsopdateringer installeres jævnligt. Platformen bliver automatisk tjekket for kendte sårbarheder og for usædvanlig adfærd, mens den kører.',
        'Platformen bliver overvåget døgnet rundt, og alarmer når frem til mig.',
        'Oplysningerne bliver sikkerhedskopieret hver dag hos Cloudflare, en separat lagerleverandør. Sikkerhedskopierne kan blive opbevaret uden for EU (punkt 7). De er krypteret der, hvor de ligger, og jeg tjekker hver dag, at de er gennemført.',
      ] },
      'Jeg gennemgår foranstaltningerne, når platformen ændres, og mindst én gang om året.',
    ] },
    { title: '6. Underdatabehandlere', blocks: [
      'Du giver mig en generel skriftlig godkendelse til at bruge de underdatabehandlere, der står her. Projektets behandlingsbilag nævner dem, dit projekt bruger. Den samme liste står på min side om privatliv.',
      { list: hostedProcessorLines('da') },
      'Før jeg tilføjer eller udskifter en underdatabehandler, skriver jeg til dig på e-mail 30 dage før: hvem det er, hvad den skal gøre, og hvor den behandler oplysningerne.',
      'Du kan gøre indsigelse inden for den frist. Finder vi ikke en løsning, kan du opsige din hosting uden varsel og uden omkostninger, før ændringen træder i kraft. Har du betalt for en periode efter ophøret, får du beløbet tilbage.',
      'Hver underdatabehandler får ved kontrakt de samme forpligtelser til at beskytte data som i denne aftale. Jeg er fortsat ansvarlig over for dig for deres arbejde.',
    ] },
    { title: '7. Overførsel til lande uden for EU og EØS', blocks: [
      'Nogle af underdatabehandlerne har hovedsæde i USA, så oplysninger kan blive behandlet dér. Det gælder også sikkerhedskopierne, som kan blive opbevaret uden for EU. Punkt 6 oplyser for hver underdatabehandler, hvad den gør med oplysningerne, og hvilken garanti overførslen bygger på: EU-US Data Privacy Framework, som Europa-Kommissionen har vurderet sikrer et tilstrækkeligt beskyttelsesniveau hos certificerede virksomheder, EU’s standardkontraktbestemmelser eller begge dele.',
      'Jeg foretager ikke andre overførsler, medmindre du skriftligt beder mig om det.',
    ] },
    { title: '8. Hjælp til dig', blocks: [
      { list: [
        'De registreredes rettigheder: Beder nogen mig om at se, rette, slette eller få udleveret deres oplysninger i dit projekt, sender jeg anmodningen videre til dig senest 3 arbejdsdage efter. Jeg svarer ikke selv, medmindre du beder mig om det. Jeg hjælper dig med at finde, udtrække, rette eller slette personens oplysninger i projektet.',
        'Brud på persondatasikkerheden: Bliver jeg opmærksom på et brud i dit projekt, giver jeg dig besked uden unødig forsinkelse og senest 48 timer efter, at jeg er blevet opmærksom på det. Jeg fortæller, hvad der er sket, hvilke oplysninger og personer det kan berøre, hvilke konsekvenser det sandsynligvis får, og hvad jeg har gjort eller foreslår at gøre. Ved jeg ikke det hele endnu, sender jeg det, jeg ved, og resten, så snart jeg har det. Du beslutter, om bruddet skal anmeldes til Datatilsynet, og om de berørte skal have besked. Jeg hjælper dig med begge dele. Jeg registrerer alle brud.',
        'Konsekvensanalyser: Jeg giver dig de oplysninger om hostingen, som du skal bruge til en konsekvensanalyse og til en forudgående høring af Datatilsynet (databeskyttelsesforordningens artikel 35 og 36).',
      ] },
      'Hjælpen er en del af hostingprisen. Kræver en anmodning arbejde ud over det, får du et fastpristilbud, før jeg går i gang. Hjælp ved et brud i min del af ydelsen er altid gratis.',
    ] },
    { title: '9. Når hostingen ophører', blocks: [
      'Når din hosting ophører, kan du få personoplysningerne udleveret. Derefter sletter jeg dem.',
      'Beder du om det senest 30 dage efter ophøret, får du en kopi af oplysningerne i et almindeligt, maskinlæsbart format sammen med dit indhold og din kode som beskrevet i dit tilbud.',
      'Jeg sletter oplysningerne fra platformen 30 dage efter ophøret, eller før, hvis du beder om det. Kopier i sikkerhedskopierne slettes automatisk, når sikkerhedskopierne udløber, senest 30 dage senere.',
      'Jeg gemmer intet, medmindre EU-retten eller dansk ret kræver det. I så fald fortæller jeg dig, hvad jeg gemmer, og hvorfor.',
      'Jeg bekræfter sletningen over for dig på e-mail.',
    ] },
    { title: '10. Dokumentation og revision', blocks: [
      'Jeg giver dig de oplysninger, du har brug for til at se, at jeg overholder aftalen. Jeg svarer på skriftlige spørgsmål senest 30 dage efter.',
      'Du eller en uafhængig revisor med tavshedspligt kan revidere min behandling én gang om året med 30 dages varsel og desuden efter et brud, eller når en myndighed beder om det. En revision begynder med skriftlige spørgsmål og dokumenter. Jeg giver dig mine leverandørers egne revisionsrapporter, når deres vilkår tillader det. Du betaler selv dine egne og din revisors omkostninger.',
      'Jeg fører en fortegnelse over de behandlinger, jeg udfører for dig (databeskyttelsesforordningens artikel 30, stk. 2), og jeg samarbejder med Datatilsynet.',
    ] },
    { title: '11. Ændringer, lovvalg og værneting', blocks: [
      'Jeg kan kun ændre aftalen, hvis du accepterer ændringen. Undtaget er ændringer af underdatabehandlerne, som følger punkt 6, og ændringer, som loven kræver. Dem giver jeg dig besked om så tidligt som muligt.',
      'Er der forskel på denne aftale og vilkårene for projekter og hosting eller dit tilbud, når det gælder databeskyttelse, går denne aftale forud.',
      'Aftalen er underlagt dansk ret. Tvister afgøres af de danske domstole. Er du privatkunde, begrænser det ikke din ret efter EU-reglerne til at gå til domstolene i dit eget land.',
      'Aftalen gælder, så længe jeg behandler personoplysninger for dig.',
    ] },
  ],
};

/** The standard text in both languages, with the same version. */
export const processingAgreement: Record<Locale, LegalPage> = { en, da };
