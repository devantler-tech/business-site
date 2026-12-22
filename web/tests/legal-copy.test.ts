import test from "node:test";
import assert from "node:assert/strict";
import { legalPage, type LegalPage } from "../../src/components/business/legal-copy.ts";
import { hostedProcessorLines } from "../../src/components/business/processors.ts";

const flat = (page: LegalPage) => [page.intro, ...page.sections.flatMap(section => [section.title, ...section.blocks.flatMap(block =>
  typeof block === "string" ? [block] : "list" in block ? [...block.list] : block.links.map(link => link.label))])].join("\n");

test("the portal's privacy text appears only when FEATURE_PORTAL_PRIVACY is on", () => {
  for (const locale of ["en", "da"] as const) {
    const off = flat(legalPage("privacy", locale, false)), on = flat(legalPage("privacy", locale, true));
    for (const phrase of ["portal.devantler.tech", "accounts.devantler.tech", "GitHub", "Amazon Web Services"]) {
      assert.ok(!off.includes(phrase), `${locale} unreleased portal text leaked: ${phrase}`);
      assert.ok(on.includes(phrase), `${locale} released portal text missing: ${phrase}`);
    }
    for (const page of [off, on]) assert.match(page, /Cloudflare/);
    assert.match(on, locale === "da" ? /i 3 år efter/ : /for 3 years after/, `${locale} portal retention names its period`);
  }
});

test("the privacy notice describes the available customer portal features", () => {
  const cases = [
    { locale: "en", title: "The customer portal", access: /by invitation/,
      features: /update your contact details, send project requests and respond to proposals/,
      invoice: /order by invoice in the portal, I use Numina to issue the invoice and track payment/,
      invoiceData: /Numina receives your contact name and email address, any company name you provide, and invoice details such as the services, charges, due date and order reference/ },
    { locale: "da", title: "Kundeportalen", access: /efter invitation/,
      features: /opdatere dine kontaktoplysninger, sende projektforespørgsler og svare på tilbud/,
      invoice: /Bestiller du med faktura i portalen, bruger jeg Numina til at udstede fakturaen og følge betalingen/,
      invoiceData: /Numina modtager navn og e-mailadresse fra dine kontaktoplysninger, dit firmanavn, hvis du har angivet det, samt fakturaoplysninger som ydelser, beløb, betalingsfrist og ordrereference/ },
  ] as const;
  for (const { locale, title, access, features, invoice, invoiceData } of cases) {
    const notice = legalPage("privacy", locale, true);
    const portal = notice.sections.find(section => section.title === title);
    assert.ok(portal);
    const text = portal.blocks.join("\n");
    assert.match(text, access);
    assert.match(text, features);
    assert.match(text, /Amazon SES/);
    assert.match(text, invoice);
    assert.match(text, invoiceData);
    assert.doesNotMatch(text, /Stripe|MobilePay/);
    assert.match(flat(notice), /Numina/);
    assert.match(flat(notice), /Stripe/);
  }
});

test("the privacy notice explains how to link an invited portal account to GitHub", () => {
  const cases = [
    { locale: "en", title: "The customer portal", linking: /choose Link when asked and sign in to your existing portal account/,
      recipients: /GitHub shares your user ID, username, public profile and email information with ZITADEL/,
      githubBoundary: /GitHub only receives information about your portal sign-in when you sign in through GitHub/,
      automatic: /automatically when your GitHub email address matches/ },
    { locale: "da", title: "Kundeportalen", linking: /log ind på din eksisterende portalkonto for at bekræfte tilknytningen/,
      recipients: /GitHub dit bruger-id, brugernavn, din offentlige profil og dine e-mailoplysninger med ZITADEL/,
      githubBoundary: /GitHub får kun oplysninger om dit login i portalen, når du logger ind via GitHub/,
      automatic: /automatisk, når din e-mailadresse hos GitHub svarer til invitationen/ },
  ] as const;
  for (const { locale, title, linking, recipients, githubBoundary, automatic } of cases) {
    const portal = legalPage("privacy", locale, true).sections.find(section => section.title === title);
    assert.ok(portal);
    const text = portal.blocks.join("\n");
    assert.match(text, linking);
    assert.match(text, recipients);
    assert.match(text, githubBoundary);
    assert.doesNotMatch(text, automatic);
  }
});

test("the terms do not depend on the portal flag", () => {
  for (const locale of ["en", "da"] as const) assert.deepEqual(legalPage("terms", locale, true), legalPage("terms", locale, false));
});

test("the project terms explain the standard start and the customer's withdrawal rights", () => {
  const cases = [
    { locale: "en", delivery: /the delivery window starts on the day you order/,
      request: /expressly request.*in a separate checkbox/, completed: /fully complete the work before the withdrawal period expires/,
      proportionate: /proportionate to the full price of the agreement/, deferral: /If you do not ask for an early start/ },
    { locale: "da", delivery: /leveringsfristen fra den dag, du bestiller/,
      request: /særskilt afkrydsningsfelt.*anmode udtrykkeligt/, completed: /udført arbejdet helt inden da/,
      proportionate: /står i forhold til den samlede pris/, deferral: /Beder du ikke om tidlig start/ },
  ] as const;
  for (const item of cases) {
    for (const revisedOffer of [false, true]) {
      const text = flat(legalPage("terms", item.locale, true, revisedOffer));
      for (const required of [item.delivery, item.request, item.completed, item.proportionate]) assert.match(text, required);
      assert.doesNotMatch(text, item.deferral);
    }
  }
});

test("the revised offer aligns the hosting and Pace terms in both languages", () => {
  const cases = [
    { locale: "en", hosting: /bug fixes, security updates and routine maintenance/,
      pace: /Pace is a separate monthly add-on.*features of any size/s,
      price: /new monthly total\. I’ll wait for your approval before starting work on the change or charging the higher price/,
      legacy: /Clearly bounded feature requests are included/,
      blanketQuote: /Work beyond the agreed scope gets its own fixed-price quote/ },
    { locale: "da", hosting: /fejlrettelser, sikkerhedsopdateringer og almindelig vedligeholdelse/,
      pace: /Pace er et særskilt månedligt tilvalg.*funktioner i alle størrelser/s,
      price: /nye samlede månedspris\. Jeg venter på din godkendelse, før jeg går i gang med ændringen eller opkræver den højere pris/,
      legacy: /Klart afgrænsede ønsker om nye funktioner er inkluderet/,
      blanketQuote: /Arbejde ud over det aftalte omfang får sit eget fastpristilbud/ },
  ] as const;
  for (const item of cases) {
    const current = flat(legalPage("terms", item.locale, true, false));
    const revised = flat(legalPage("terms", item.locale, true, true));
    assert.match(current, item.legacy);
    assert.doesNotMatch(current, item.price);
    assert.match(revised, item.hosting);
    assert.match(revised, item.pace);
    assert.match(revised, item.price);
    assert.doesNotMatch(revised, item.legacy);
    assert.doesNotMatch(revised, item.blanketQuote);
  }
});

test("the revised offer changes the privacy notice only where hosting needs it", () => {
  const cases = [
    {
      locale: "en", customers: "Customers", updated: "Last updated 17 December 2026.",
      before: "When I host a project that holds personal data about other people, I process that data on your behalf under a data processing agreement (GDPR Article 28) that is part of our agreement.",
      after: "When I host a project that holds personal data about other people, I process that data on your behalf under my data processing agreement for hosting (GDPR Article 28), which is part of our agreement.",
      link: { href: "/processing-agreement/", label: "Data processing agreement for hosting" },
      hosted: { title: "Projects I host", blocks: [
        "If you visit or use a website, app or service that I host for a customer, the customer decides how your personal data is used there, and the customer’s own privacy notice applies. I process the data on the customer’s behalf.",
        "These other processors may process the personal data in a project I host. Each project’s processing schedule names the ones it uses:",
        { list: hostedProcessorLines("en") },
        "Before I add or replace one of them, I tell the customers it concerns by email 30 days in advance.",
      ] },
    },
    {
      locale: "da", customers: "Kunder", updated: "Senest opdateret 17. december 2026.",
      before: "Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter en databehandleraftale (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.",
      after: "Når jeg hoster et projekt med personoplysninger om andre, behandler jeg dem på dine vegne efter min databehandleraftale for hosting (databeskyttelsesforordningens artikel 28), som er en del af vores aftale.",
      link: { href: "/da/processing-agreement/", label: "Databehandleraftale for hosting" },
      hosted: { title: "Projekter, jeg hoster", blocks: [
        "Besøger eller bruger du en hjemmeside, app eller tjeneste, som jeg hoster for en kunde, er det kunden, der bestemmer, hvordan dine personoplysninger bruges dér, og kundens egen privatlivspolitik gælder. Jeg behandler oplysningerne på kundens vegne.",
        "Disse underdatabehandlere kan behandle personoplysningerne i et projekt, jeg hoster. Projektets behandlingsbilag nævner dem, det bruger:",
        { list: hostedProcessorLines("da") },
        "Før jeg tilføjer eller udskifter en af dem, skriver jeg til de kunder, det angår, på e-mail 30 dage før.",
      ] },
    },
  ] as const;
  for (const { locale, customers, updated, before, after, link, hosted } of cases) {
    for (const portal of [false, true]) {
      const current = legalPage("privacy", locale, portal, false), revised = legalPage("privacy", locale, portal, true);
      const index = current.sections.findIndex(section => section.title === customers);
      assert.ok(index >= 0);
      const customerBlocks = current.sections[index].blocks;
      assert.equal(customerBlocks.at(-1), before, `${locale} current notice ends the customer section with the general agreement`);
      // The whole page, field by field: only the date, the customer paragraph and link, and the hosted section may differ.
      // The hosting text goes live with the revised terms, so it carries their date.
      assert.deepEqual(revised, {
        ...current,
        updated: legalPage("terms", locale, portal, true).updated,
        sections: [
          ...current.sections.slice(0, index),
          { title: customers, blocks: [...customerBlocks.slice(0, -1), after, { links: [link] }] },
          hosted,
          ...current.sections.slice(index + 1),
        ],
      }, `${locale} privacy notice (portal ${portal}) changes only where hosting needs it`);
      // The AI services that read technical logs changed the current notice the same day (#912).
      assert.equal(current.updated, updated, `${locale} current notice carries the date of its last change`);
    }
  }
});

test("the portal support notice states the purpose, basis, retention and right to object in both languages", () => {
  const cases = [
    { locale: "en", title: "Portal support", text: [/record your request/, /read-only/, /legitimate interest/, /90 days/, /can object/] },
    { locale: "da", title: "Support i kundeportalen", text: [/dokumenterer jeg din henvendelse/, /læseadgang/, /berettigede interesse/, /90 dage/, /gøre indsigelse/] },
  ] as const;
  for (const { locale, title, text } of cases) {
    assert.ok(!legalPage("privacy", locale, false).sections.some(section => section.title === title));
    const support = legalPage("privacy", locale, true).sections.find(section => section.title === title);
    assert.ok(support);
    for (const phrase of text) assert.match(support.blocks.join("\n"), phrase);
  }
});

test("the public problem reporting notice covers optional contact and separate retention in both languages", () => {
  const cases = [
    { locale: "en", title: "When you report a problem", details: [/investigate/, /email address is optional/, /legitimate interest/, /90 days/, /Backups.*30 days/] },
    { locale: "da", title: "Når du melder et problem", details: [/undersøge/, /e-mailadresse er frivillig/, /legitime interesse/, /90 dage/, /Sikkerhedskopier.*30 dage/] },
  ] as const;
  for (const { locale, title, details } of cases) {
    for (const portal of [false, true]) {
      const notice = legalPage("privacy", locale, portal).sections.find(section => section.title === title);
      assert.ok(notice, `${locale} report privacy notice must be available to everyone`);
      for (const detail of details) assert.match(notice.blocks.join("\n"), detail);
    }
  }
});

test("the terms describe the portal agreement and follow-up in both languages", () => {
  const cases = [
    { locale: "en", title: "Proposal and agreement", initial: /by email or phone.*invite you to the client portal/s,
      acceptance: /review and accept.*proposal/, order: /place.*your order.*after accepting the proposal/,
      confirmation: /confirm.*by email before work starts/, followUp: /progress and submit further requests in the portal/ },
    { locale: "da", title: "Tilbud og aftale", initial: /på e-mail eller telefon.*inviterer jeg dig til kundeportalen/s,
      acceptance: /læse og acceptere.*tilbud/, order: /afgiver din bestilling.*efter at have accepteret tilbuddet/,
      confirmation: /bekræfter.*på e-mail, inden arbejdet begynder/, followUp: /følge med i dit projekt og sende nye forespørgsler i portalen/ },
  ] as const;
  for (const item of cases) {
    const agreement = legalPage("terms", item.locale, true).sections.find(section => section.title === item.title);
    assert.ok(agreement);
    const [initial, proposal, order, followUp] = agreement.blocks.map(block => typeof block === "string" ? block : "");
    assert.match(initial, item.initial);
    assert.match(proposal, item.acceptance);
    assert.match(order, item.order);
    assert.match(order, item.confirmation);
    assert.match(followUp, item.followUp);
    assert.doesNotMatch(followUp, /mail|phone|telefon/);
  }
});

test("the privacy notice describes Trustpilot as an external link", () => {
  for (const locale of ["en", "da"] as const) {
    const notice = flat(legalPage("privacy", locale, true));
    assert.match(notice, locale === "da" ? /åbner Trustpilots hjemmeside/ : /opens Trustpilot’s website/);
    assert.doesNotMatch(notice, /Tillad Trustpilot|Allow Trustpilot|180 dage|180 days/);
  }
});

test("the portal privacy notice explains review invitations and opt-out in both languages", () => {
  const cases = [
    { locale: "en", title: "Review invitations",
      details: [/hand over or close out/, /once/, /legitimate interest/, /email address, preferred language and an invitation reference/,
        /up to two years/, /outside the EEA and UK/, /until your portal account is deleted/, /sign in and open Email preferences/, /access and service continue/] },
    { locale: "da", title: "Invitationer til at skrive anmeldelser",
      details: [/afleveret eller afsluttet arbejde/, /én gang/, /berettigede interesse/, /e-mailadresse, dit foretrukne sprog og en invitationsreference/,
        /op til to år/, /uden for EØS og Storbritannien/, /indtil din portalkonto er slettet/, /logge ind og åbne E-mailindstillinger/, /beholder din adgang og dine ydelser/] },
  ] as const;
  for (const { locale, title, details } of cases) {
    assert.ok(!legalPage("privacy", locale, false).sections.some(section => section.title === title));
    const section = legalPage("privacy", locale, true).sections.find(section => section.title === title);
    assert.ok(section);
    for (const detail of details) assert.match(section.blocks.join("\n"), detail);
    const destinations = section.blocks.flatMap(block => typeof block !== "string" && "links" in block
      ? block.links.map(link => link.href)
      : []);
    assert.deepEqual(destinations, [
      `https://portal.devantler.tech/?lang=${locale}`,
      "https://corporate.trustpilot.com/legal/for-businesses/data-processing-agreement/oct-2026",
    ]);
  }
});
