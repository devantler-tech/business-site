import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";
import { legalPage, type LegalPage } from "../../src/components/business/legal-copy.ts";
import { processingAgreement, processingAgreementDigests, processingAgreementVersion } from "../../src/components/business/processing-agreement.ts";
import { hostedProcessors, hostedProcessorLines } from "../../src/components/business/processors.ts";

// The standard data processing agreement for hosting (#912), its per-offer
// schedules and the one processor list, against the limits the portal enforces
// (server/internal/webapp/order_terms.go, server/internal/identity/processing_schedule.go)
// and the maintainer's decisions of 17 December 2026.

const locales = ["en", "da"] as const;
const offers = ["website", "web-app", "web-service"] as const;
const schedules = new URL("../../server/processing-schedules/", import.meta.url);

/** The portal stores a schedule trimmed, with CRLF turned into LF, and counts Unicode code points. */
const normalized = (text: string) => text.replace(/\r\n?/g, "\n").trim();
const schedule = (name: string) => normalized(readFileSync(new URL(name, schedules), "utf8"));
const templates = offers.flatMap(offer => locales.map(locale => ({ offer, locale, text: schedule(`${offer}.${locale}.txt`) })));
const samples = locales.map(locale => ({ locale, text: schedule(`sample-web-app.${locale}.txt`) }));

/** The page as plain text, the way the portal reads <main>: one paragraph per heading, paragraph and list item. */
const plain = (page: LegalPage) => [page.title, page.intro, ...page.sections.flatMap(section => [section.title, ...section.blocks.flatMap(block =>
  typeof block === "string" ? [block] : "list" in block ? [...block.list] : block.links.map(link => `${link.label} (${link.href})`))]), page.updated].join("\n\n");
const agreement = Object.fromEntries(locales.map(locale => [locale, plain(legalPage("processing-agreement", locale, true, true))])) as Record<typeof locales[number], string>;
const hostedPrivacy = Object.fromEntries(locales.map(locale => [locale, plain(legalPage("privacy", locale, true, true))])) as Record<typeof locales[number], string>;
const everything = [...Object.values(agreement), ...Object.values(hostedPrivacy), ...templates.map(item => item.text), ...samples.map(item => item.text)];

test("both languages carry one version the portal accepts", () => {
  assert.match(processingAgreementVersion, /^[a-zA-Z0-9][a-zA-Z0-9.-]{0,39}$/);
  assert.equal(processingAgreementVersion, "2026-12-17");
  for (const locale of locales) assert.equal(legalPage("processing-agreement", locale, false).version, processingAgreementVersion);
  for (const kind of ["privacy", "terms"] as const) for (const locale of locales) assert.equal(legalPage(kind, locale, true, true).version, undefined);
});

test("the version changes whenever the text does", () => {
  const digest = createHash("sha256").update(JSON.stringify(locales.map(locale => plain(processingAgreement[locale])))).digest("hex");
  assert.equal(digest, processingAgreementDigests[processingAgreementVersion],
    `the agreement text changed: give it a new processingAgreementVersion and add the digest ${digest}`);
  const versions = Object.keys(processingAgreementDigests);
  assert.equal(versions.at(-1), processingAgreementVersion, "the current version is the newest entry");
  assert.equal(new Set(Object.values(processingAgreementDigests)).size, versions.length, "two versions cannot share one text");
  // The processor list is section 6 of the agreement; its comment names the version it belongs to.
  assert.ok(readFileSync(new URL("../../src/components/business/processors.ts", import.meta.url), "utf8").includes(`agreement version ${processingAgreementVersion}`));
});

test("each language is complete, within the portal's 65,536 bytes and free of refused characters", () => {
  assert.equal(processingAgreement.en.sections.length, 11);
  assert.equal(processingAgreement.da.sections.length, processingAgreement.en.sections.length);
  processingAgreement.en.sections.forEach((section, index) => {
    const number = `${index + 1}. `;
    assert.ok(section.title.startsWith(number) && processingAgreement.da.sections[index].title.startsWith(number), `section ${number}exists in both languages`);
  });
  for (const locale of locales) {
    const text = agreement[locale];
    assert.ok(Buffer.byteLength(text, "utf8") <= 65536, `${locale} agreement is too long for the portal`);
    assert.ok(Buffer.byteLength(text, "utf8") > 8000, `${locale} agreement lost its text`);
    assert.doesNotMatch(text, /[^\P{Cc}\n]|\p{Cf}/u, `${locale} agreement holds a character the portal refuses`);
    assert.ok(text.includes("46830385"), `${locale} agreement names the processor by CVR`);
    assert.doesNotMatch(text, /\[|\]|__BUSINESS_ADDRESS|postal address|postadresse/, `${locale} agreement keeps no draft brackets or address placeholder`);
  }
});

test("every approved deadline appears in both languages", () => {
  const deadlines: Record<typeof locales[number], RegExp[]> = {
    en: [/by email 30 days in advance/, /within 3 working days/, /at the latest 48 hours after I became aware/, /If you ask within 30 days after the end/,
      /from the platform 30 days after the end/, /at the latest 30 days later/, /written questions within 30 days/, /with 30 days’ notice/],
    da: [/på e-mail 30 dage før/, /senest 3 arbejdsdage efter/, /senest 48 timer efter, at jeg er blevet opmærksom/, /senest 30 dage efter ophøret/,
      /fra platformen 30 dage efter ophøret/, /senest 30 dage senere/, /skriftlige spørgsmål senest 30 dage efter/, /med 30 dages varsel/],
  };
  for (const locale of locales) for (const deadline of deadlines[locale]) assert.match(agreement[locale], deadline, `${locale} agreement`);
  const retention: Record<typeof locales[number], RegExp[]> = {
    en: [/technical logs are kept for 2 days in the log store\. Log files on the servers rotate as they grow and are deleted with each new version\./, /kept for up to 30 days/, /within 30 days after hosting ends/, /from the platform after 30 days/, /at the latest 30 days later/],
    da: [/tekniske logs gemmes i 2 dage i loglageret\. Logfiler på serverne roteres, når de vokser, og slettes ved hver ny version\./, /gemmes i op til 30 dage/, /senest 30 dage efter ophøret/, /fra platformen efter 30 dage/, /senest 30 dage senere/],
  };
  for (const { offer, locale, text } of [...templates, ...samples.map(sample => ({ offer: "sample", ...sample }))]) {
    for (const deadline of retention[locale]) assert.match(text, deadline, `${offer} ${locale} schedule`);
  }
  assert.match(hostedPrivacy.en, /by email 30 days in advance/);
  assert.match(hostedPrivacy.da, /på e-mail 30 dage før/);
});

test("a breach is reported within 48 hours, never the withdrawn 24", () => {
  for (const text of everything) assert.doesNotMatch(text, /24 hours|24 timer|24-hour|24 timers/);
  assert.match(agreement.en, /Breaches:.*48 hours/);
  assert.match(agreement.da, /Brud på persondatasikkerheden:.*48 timer/);
});

test("backups are never said to stay in the EU", () => {
  const allowed = /outside the EU|uden for EU|EU–US Data Privacy Framework|EU-US Data Privacy Framework|EU standard contractual clauses|EU['’]s standardkontraktbestemmelser/g;
  let backupSentences = 0;
  for (const text of everything) {
    for (const sentence of text.split(/(?<=[.:;])\s+|\n+/)) {
      if (!/backup|sikkerhedskop/i.test(sentence)) continue;
      backupSentences++;
      assert.doesNotMatch(sentence.replace(allowed, ""), /\bEU\b|\bEØS\b|\bEEA\b|Europe/, `backup sentence claims a European location: ${sentence}`);
    }
  }
  assert.ok(backupSentences > 20, "the check examined the backup sentences");
  for (const locale of locales) {
    assert.match(agreement[locale], locale === "da" ? /Sikkerhedskopierne kan blive opbevaret uden for EU/ : /The backups may be stored outside the EU/);
    assert.match(agreement[locale], locale === "da" ? /Cloudflare, Inc\. \(USA\): sikkerhedskopierne .*EU-US Data Privacy Framework og EU’s standardkontraktbestemmelser/
      : /Cloudflare, Inc\. \(USA\): the backups .*EU–US Data Privacy Framework and the EU standard contractual clauses/);
  }
  // Section 7: a transfer may rely on either safeguard or both (maintainer, 17 December 2026).
  assert.match(agreement.en, /which safeguard applies: the EU–US Data Privacy Framework, which the European Commission has found adequate for certified companies, the EU standard contractual clauses, or both\./);
  assert.match(agreement.da, /hvilken garanti overførslen bygger på: EU-US Data Privacy Framework, som Europa-Kommissionen har vurderet sikrer et tilstrækkeligt beskyttelsesniveau hos certificerede virksomheder, EU’s standardkontraktbestemmelser eller begge dele\./);
  for (const { offer, locale, text } of templates) assert.match(text, locale === "da" ? /Cloudflare, Inc\.: backup, som kan ligge uden for EU/ : /Cloudflare, Inc\.: backups, which may be stored outside the EU/, `${offer} ${locale}`);
});

test("the site's delivery network is optional and tied to a Devantler Tech domain", () => {
  assert.match(agreement.en, /For a site on a Devantler Tech domain, also DNS and the network that delivers the site.*A site on the customer’s own domain reaches the platform through the customer’s own DNS provider, without Cloudflare’s network/);
  assert.match(agreement.da, /For en side på et Devantler Tech-domæne også DNS og det netværk.*En side på kundens eget domæne når platformen gennem kundens egen DNS-udbyder uden om Cloudflares netværk/);
  for (const { offer, locale, text } of templates) {
    const line = text.split("\n").find(item => item.startsWith("- Cloudflare"));
    assert.ok(line, `${offer} ${locale} names Cloudflare`);
    // The network is an optional field the operator deletes for a customer's own domain.
    assert.match(line, locale === "da" ? /\{, og for et Devantler Tech-domæne DNS og det netværk[^}]*globalt\}/ : /\{, and for a Devantler Tech domain, DNS and the network[^}]*worldwide\}/);
  }
});

test("the agreement, the privacy notice and every schedule use one list of processors", () => {
  const names = hostedProcessors.map(processor => processor.name);
  assert.deepEqual(names, ["Hetzner Online GmbH", "Cloudflare, Inc.", "GitHub, Inc.", "Amazon Web Services EMEA SARL", "Anthropic Ireland, Limited", "OpenAI Ireland Limited"]);
  for (const locale of locales) {
    const lists = (page: LegalPage) => page.sections.flatMap(section => section.blocks.flatMap(block => typeof block === "object" && "list" in block ? [[...block.list]] : []));
    assert.ok(lists(processingAgreement[locale]).some(list => JSON.stringify(list) === JSON.stringify(hostedProcessorLines(locale))), `${locale} agreement lists the processors`);
    assert.ok(lists(legalPage("privacy", locale, true, true)).some(list => JSON.stringify(list) === JSON.stringify(hostedProcessorLines(locale))), `${locale} privacy notice lists the same processors`);
    assert.ok(!lists(legalPage("privacy", locale, true, false)).some(list => JSON.stringify(list) === JSON.stringify(hostedProcessorLines(locale))), `${locale} privacy notice keeps the list unreleased`);
  }
  for (const { offer, locale, text } of [...templates, ...samples.map(sample => ({ offer: "sample", ...sample }))]) {
    for (const name of names) assert.ok(text.includes(name), `${offer} ${locale} schedule omits ${name}`);
  }
});

test("visitor statistics are a removable project field with their own delivery and retention details", () => {
  const statistics = /visitor statistics|besøgsstatistik/i;
  const content = {
    en: "Visitor statistics: page views, referrers, visit IDs, approximate location and device. Script and data via Cloudflare. Data older than 12 months is deleted.",
    da: "Besøgsstatistik: sidevisninger, henvisninger, besøgs-id, omtrentlig placering og enhed. Script og data via Cloudflare. Data ældre end 12 måneder slettes.",
  };
  for (const { offer, locale, text } of templates) {
    const instruction = locale === "da" ? "Slet, hvis ingen." : "Delete if none.";
    assert.deepEqual(text.split("\n").filter(line => statistics.test(line)), [`- {${content[locale]} ${instruction}}`], `${offer} ${locale} template`);
  }
  for (const { locale, text } of samples) {
    assert.deepEqual(text.split("\n").filter(line => statistics.test(line)), [`- ${content[locale]}`], `${locale} filled sample`);
  }
});

// Maintainer, 17 December 2026: AI services keep reading the platform's technical
// logs for operations, so both AI providers are named, by the Irish entity that
// contracts in the EEA, everywhere the processors are listed and in the privacy
// notice's recipients, since they also read this website's and the portal's logs.
// Slack is not a processor: alerts move to GitHub issues without hosted projects'
// personal data (devantler-tech/platform#4683).
const aiProviders = ["Anthropic Ireland, Limited", "OpenAI Ireland Limited"] as const;
/** A product name or a US parent: the texts name only the Irish contracting entities. */
const productOrParent = /Claude|Codex|\bGPT|ChatGPT|Anthropic,? PBC|OpenAI,? (?:OpCo|Inc\b|L\.?L\.?C\b)/i;
/** The privacy notice in every release combination: portal text on or off, hosted-project text on or off. */
const privacyNotices = locales.flatMap(locale => [false, true].flatMap(portal => [false, true].map(hosting => ({ locale, label: `${locale} privacy notice (portal ${portal}, hosting ${hosting})`, page: legalPage("privacy", locale, portal, hosting) }))));

test("both AI providers are named consistently, in either language", () => {
  for (const locale of locales) {
    const lines = hostedProcessorLines(locale).filter(line => /\bAI\b/.test(line));
    assert.deepEqual(lines.map(line => line.slice(0, line.indexOf(" ("))), [...aiProviders], `${locale} processor list names both AI providers`);
    for (const line of lines) {
      assert.match(line, locale === "da" ? /\(Irland\): AI-tjenester, der hjælper med at drive og vedligeholde platformen\. De kan læse tekniske logs, som kan indeholde IP-adresser, og oplysningerne kan blive behandlet i USA\. Overførsler til USA bygger på EU’s standardkontraktbestemmelser\.$/
        : /\(Ireland\): AI services that help operate and maintain the platform\. They can read technical logs, which may contain IP addresses, and the data may be processed in the USA\. Transfers to the USA rely on the EU standard contractual clauses\.$/, `${locale} AI provider line`);
    }
    for (const name of aiProviders) {
      assert.ok(agreement[locale].includes(name), `${locale} agreement names ${name}`);
      assert.ok(hostedPrivacy[locale].includes(name), `${locale} privacy notice names ${name}`);
    }
    assert.doesNotMatch(agreement[locale], productOrParent, `${locale} agreement names a product or another entity`);
  }
  for (const { offer, locale, text } of [...templates, ...samples.map(sample => ({ offer: "sample", ...sample }))]) {
    assert.ok(text.includes(locale === "da"
      ? "- Anthropic Ireland, Limited og OpenAI Ireland Limited: AI-tjenester, der hjælper med at drive platformen og kan læse tekniske logs. USA. Irland."
      : "- Anthropic Ireland, Limited and OpenAI Ireland Limited: AI services that help run the platform and can read technical logs. USA. Ireland."), `${offer} ${locale} schedule names both AI providers`);
    assert.doesNotMatch(text, productOrParent, `${offer} ${locale} schedule names a product or another entity`);
  }
});

test("the product and parent check recognises them, and not the Irish entities", () => {
  for (const sample of ["claude code", "Claude Opus", "codex-local", "GPT-5", "ChatGPT Business", "Anthropic PBC", "Anthropic, PBC", "OpenAI OpCo, LLC", "OpenAI, Inc.", "OpenAI LLC"]) assert.match(sample, productOrParent, `the check recognises ${sample}`);
  for (const name of aiProviders) assert.doesNotMatch(name, productOrParent, `the check accepts ${name}`);
});

test("the privacy notice names both AI providers as recipients of the technical logs, with the transfer safeguard", () => {
  for (const processor of hostedProcessors.filter(item => (aiProviders as readonly string[]).includes(item.name))) assert.equal(processor.safeguard, "scc", `${processor.name} relies on the standard contractual clauses, as the privacy notice says`);
  for (const { locale, label, page } of privacyNotices) {
    const section = (title: string) => {
      const found = page.sections.find(item => item.title === title);
      assert.ok(found, `${label} has the section ${title}`);
      return found.blocks.flatMap(block => typeof block === "string" ? [block] : "list" in block ? [...block.list] : []);
    };
    const visiting = section(locale === "da" ? "Når du besøger hjemmesiden" : "Visiting the website");
    const recipients = section(locale === "da" ? "Hvem modtager ellers oplysningerne" : "Who else receives the data");
    assert.ok(visiting.includes(locale === "da"
      ? "AI-tjenester fra Anthropic Ireland, Limited og OpenAI Ireland Limited hjælper mig med at drive platformen og kan læse disse logs, så din IP-adresse kan blive behandlet i USA. Overførslerne bygger på EU’s standardkontraktbestemmelser."
      : "AI services from Anthropic Ireland, Limited and OpenAI Ireland Limited help me run the platform and can read these logs, so your IP address may be processed in the USA. Those transfers rely on the EU standard contractual clauses."), `${label} says the AI services read the visitors' technical logs`);
    assert.ok(recipients.includes(locale === "da"
      ? "AI-tjenester fra Anthropic Ireland, Limited og OpenAI Ireland Limited, som hjælper mig med at drive platformen og kan læse dens tekniske logs. Oplysningerne kan blive behandlet i USA, og overførslerne bygger på EU’s standardkontraktbestemmelser,"
      : "AI services from Anthropic Ireland, Limited and OpenAI Ireland Limited, which help me run the platform and can read its technical logs. The data may be processed in the USA, and those transfers rely on the EU standard contractual clauses;"), `${label} lists the AI services as recipients`);
    for (const name of aiProviders) {
      assert.ok(visiting.some(text => text.includes(name)), `${label} names ${name} where it describes visits`);
      assert.ok(recipients.some(text => text.includes(name)), `${label} names ${name} as a recipient`);
    }
    assert.doesNotMatch(plain(page), productOrParent, `${label} names a product or another entity`);
  }
  assert.equal(privacyNotices.length, 8, "the check covered both languages and every release combination");
});

test("only Devantler Tech has access, and AI services read technical logs without training on them", () => {
  const confidentiality = (locale: typeof locales[number]) => processingAgreement[locale].sections[3].blocks.join("\n");
  assert.match(confidentiality("en"), /^Within Devantler Tech, only I have access to the personal data in your project\. I use AI services to help run the platform\. They can read technical logs, which may contain IP addresses\. Training their models on the data is turned off, and I check that it stays off\. I keep the personal data confidential, also after the agreement ends\./);
  assert.match(confidentiality("da"), /^Hos Devantler Tech er det kun mig, der har adgang til personoplysningerne i dit projekt\. Jeg bruger AI-tjenester til at hjælpe med at drive platformen\. De kan læse tekniske logs, som kan indeholde IP-adresser\. Træning af deres modeller på oplysningerne er slået fra, og jeg kontrollerer, at den forbliver slået fra\. Jeg holder personoplysningerne fortrolige, også efter at aftalen er ophørt\./);
  // New processors still need 30 days' notice by email.
  assert.match(agreement.en, /Before I add or replace a processor, I tell you by email 30 days in advance/);
  assert.match(agreement.da, /Før jeg tilføjer eller udskifter en underdatabehandler, skriver jeg til dig på e-mail 30 dage før/);
  // Section 11: a processor change follows section 6, not the customer's acceptance (maintainer, 17 December 2026).
  assert.match(agreement.en, /I can change this agreement only if you accept the change\. The exceptions are changes to the other processors, which follow section 6, and changes the law requires, which I tell you about as early as I can\./);
  assert.match(agreement.da, /Jeg kan kun ændre aftalen, hvis du accepterer ændringen\. Undtaget er ændringer af underdatabehandlerne, som følger punkt 6, og ændringer, som loven kræver\. Dem giver jeg dig besked om så tidligt som muligt\./);
});

test("Slack is not a processor and appears nowhere", () => {
  for (const text of everything) assert.doesNotMatch(text, /Slack/i);
  assert.ok(everything.length >= 12, "the check covered the agreement, the privacy notice and every schedule");
});

test("sensitive data needs a separate written agreement, and no unconfirmed sign-in claim is made", () => {
  assert.match(agreement.en, /special categories of personal data \(GDPR Article 9\), national identity numbers \(CPR numbers\) or children’s data only after we have made a separate written agreement on the extra measures/);
  assert.match(agreement.da, /følsomme oplysninger \(databeskyttelsesforordningens artikel 9\), CPR-numre eller oplysninger om børn hoster jeg kun, når vi har indgået en særskilt skriftlig aftale om de ekstra foranstaltninger/);
  for (const { offer, locale, text } of templates) assert.match(text, locale === "da" ? /særskilt skriftlig aftale/ : /separate written agreement/, `${offer} ${locale} schedule asks`);
  assert.doesNotMatch(agreement.en, /two-step|two-factor/i);
  assert.doesNotMatch(agreement.da, /totrins/i);
});

test("each offer's schedule fits the portal in both languages", () => {
  for (const { offer, locale, text } of templates) {
    assert.ok([...text].length <= 2000, `${offer} ${locale} template has ${[...text].length} code points`);
    assert.ok([...text].length > 1500, `${offer} ${locale} template lost its text`);
    assert.doesNotMatch(text, /[^\P{Cc}\n\t]|\[|\]/u, `${offer} ${locale} template keeps a refused character or a draft bracket`);
    assert.ok(text.startsWith(locale === "da" ? "Projektets behandlingsbilag: " : "Project processing schedule: "));
    assert.ok(text.includes("Devantler Tech, CVR 46830385"));
  }
});

test("a filled sample schedule stays within the limit with every optional line kept", () => {
  for (const { locale, text } of samples) {
    assert.ok([...text].length <= 2000, `${locale} sample has ${[...text].length} code points`);
    assert.doesNotMatch(text, /[{}[\]]/, `${locale} sample still holds a field to fill`);
    assert.match(text, /CVR 12345678, Eksempelvej 100/, `${locale} sample uses fictional customer data`);
    assert.match(text, locale === "da" ? /Devantler Tech-domæne DNS.*\n.*\n- Amazon Web Services EMEA SARL: udgående e-mails/ : /Devantler Tech domain, DNS.*\n.*\n- Amazon Web Services EMEA SARL: email/, `${locale} sample keeps the optional lines`);
  }
});
