import test from "node:test";
import assert from "node:assert/strict";
import { legalPage, type LegalPage } from "../../src/components/business/legal-copy.ts";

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
      payments: /place orders|follow payments|orders and payment status|send.*to (Stripe|Numina)/ },
    { locale: "da", title: "Kundeportalen", access: /efter invitation/,
      features: /opdatere dine kontaktoplysninger, sende projektforespørgsler og svare på tilbud/,
      payments: /afgive ordrer|følge betalinger|ordrer og betalingsstatus|sender.*til (Stripe|Numina)/ },
  ] as const;
  for (const { locale, title, access, features, payments } of cases) {
    const notice = legalPage("privacy", locale, true);
    const portal = notice.sections.find(section => section.title === title);
    assert.ok(portal);
    const text = portal.blocks.join("\n");
    assert.match(text, access);
    assert.match(text, features);
    assert.match(text, /Amazon SES/);
    assert.doesNotMatch(text, payments);
    assert.match(flat(notice), /Numina/);
    assert.match(flat(notice), /Stripe/);
  }
});

test("the privacy notice distinguishes workspace retention from sign-in access", () => {
  const cases = [
    { locale: "en", title: "The customer portal",
      workspace: /I keep workspace records .* for 3 years after your last workspace access ends/,
      account: /You can still sign in without a workspace while your account is active/,
      close: /ask me to close your account/,
      conflated: /your account and portal records/i },
    { locale: "da", title: "Kundeportalen",
      workspace: /Jeg gemmer oplysningerne i dine arbejdsområder.* i 3 år efter, at din sidste adgang til et arbejdsområde er ophørt/,
      account: /Så længe din konto er aktiv, kan du logge ind, også når du ikke har adgang til et arbejdsområde/,
      close: /bede mig om at lukke din konto/,
      conflated: /din konto og dine portaloplysninger/i },
  ] as const;
  for (const { locale, title, workspace, account, close, conflated } of cases) {
    const portal = legalPage("privacy", locale, true).sections.find(section => section.title === title);
    assert.ok(portal, `${locale} portal privacy section missing`);
    const blocks = portal.blocks.filter(block => typeof block === "string");
    const workspaceRetention = blocks.find(block => workspace.test(block));
    const accountClosure = blocks.find(block => account.test(block) && close.test(block));
    assert.ok(workspaceRetention, `${locale} the three-year period must describe workspace records`);
    assert.ok(accountClosure, `${locale} explain sign-in and how to ask for account closure`);
    assert.notEqual(workspaceRetention, accountClosure);
    assert.doesNotMatch(blocks.join("\n"), conflated);
  }
});

test("the terms do not depend on the portal flag", () => {
  for (const locale of ["en", "da"] as const) assert.deepEqual(legalPage("terms", locale, true), legalPage("terms", locale, false));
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
    assert.deepEqual(legalPage("privacy", item.locale, true, true), legalPage("privacy", item.locale, true, false));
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
