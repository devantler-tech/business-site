import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { launchOfferEnds } from '../src/data/schedule.mjs';
import { createBusinessCopy, launchDiscount, launchEnds, vatInclusiveOffers } from '../src/components/business/business-copy.ts';
import { addonsCopy, paceHostingCopy, standardAddons } from '../src/components/business/addons.ts';
import { legalPage, revisedOfferPublished, termsUpdated } from '../src/components/business/legal-copy.ts';

// The portal generates proposals from server/internal/identity/offerings.json
// (ADR 0030, #552). It must say exactly what the published site says, at the
// same VAT-inclusive prices, or a generated quote would contradict the offer.
const catalogue = JSON.parse(readFileSync(new URL('../server/internal/identity/offerings.json', import.meta.url), 'utf8'));
const published = createBusinessCopy(true, false);

function offerPrices(offerings) {
  return offerings.map(({ id, setup, monthly }) => ({ id, setup, monthly }));
}

function termsText(locale, revised) {
  return legalPage('terms', locale, true, revised).sections
    .flatMap(section => section.blocks)
    .flatMap(block => typeof block === 'string' ? [block] : block.list ?? [])
    .join('\n');
}

test('generated proposals use the published VAT-inclusive prices', () => {
  assert.deepEqual(offerPrices(catalogue.offerings), offerPrices(vatInclusiveOffers));
});

test('generated proposals use the published offering copy in both languages', () => {
  for (const lang of ['en', 'da']) {
    assert.deepEqual(catalogue.offerings.map(offering => offering.text[lang]),
      published[lang].offerCopy.map(({ title, description, includes, boundary }) => ({ title, description, includes, boundary })), lang);
    assert.deepEqual([catalogue.hosting[lang]], published[lang].hostingText, `${lang} hosting`);
    assert.ok(published[lang].priceNote.endsWith(catalogue.vat[lang]), `${lang} VAT note`);
  }
});

test('the drift check notices a changed price', () => {
  const changed = structuredClone(catalogue);
  changed.offerings[0].setup += 1;
  assert.notDeepEqual(offerPrices(changed.offerings), offerPrices(vatInclusiveOffers));
});

test('generated proposals carry the published launch offer and the free first consultation', () => {
  const { percent, limit, appliesTo, requiresHosting, until, text } = catalogue.launchDiscount;
  assert.deepEqual({ percent, limit }, launchDiscount, 'same discount and customer limit as the site');
  assert.equal(appliesTo, 'setup', 'the discount applies to the one-time price only');
  assert.equal(requiresHosting, true, 'only orders with hosting qualify');
  assert.equal(until, launchOfferEnds, 'the portal and the public pages end the offer at the same moment');
  // The last minute the portal gives the discount falls on the last day the site names.
  const lastMinute = new Date(Date.parse(until) - 60_000);
  for (const [lang, locale] of [['en', 'en-GB'], ['da', 'da-DK']]) {
    assert.equal(new Intl.DateTimeFormat(locale, { dateStyle: 'long', timeZone: 'Europe/Copenhagen' }).format(lastMinute), launchEnds[lang], `${lang}: the portal and the site end the offer on the same day`);
    assert.ok(published[lang].launchNote.startsWith(text[lang]), `${lang} proposal launch text matches the site`);
    assert.ok(published[lang].servicesIntro.includes(catalogue.consultation[lang].replace(/\.$/, '')), `${lang} site and proposals both offer a free first consultation`);
  }
});

test('the portal sells exactly the published add-ons at the published prices', () => {
  assert.deepEqual(catalogue.addons, JSON.parse(JSON.stringify(standardAddons)));
});

function checkWebsiteAddonLinks(read) {
  const text = read(new URL('../server/WEBSITE-ADDONS.md', import.meta.url), 'utf8');
  assert.ok(text.trim(), 'Empty website add-on reference');
  const rows = text.split('\n');
  for (const { id, offerings } of catalogue.addons) {
    if (!offerings.includes('website')) continue;
    const row = rows.find(line => line.startsWith(`| \`${id}\` `));
    assert.ok(row?.includes('](') || row?.includes(']['), `Missing delivery link for ${id}`);
  }
}

test('the public code reference links every website add-on to instructions or an issue', () => {
  checkWebsiteAddonLinks(readFileSync);
});

test('website add-on checks reject unreadable, empty and incomplete references', () => {
  assert.throws(() => checkWebsiteAddonLinks(() => { throw new Error('read failed'); }), /read failed/);
  assert.throws(() => checkWebsiteAddonLinks(() => ''), /Empty website add-on reference/);
  assert.throws(() => checkWebsiteAddonLinks(() => '# Only a title'), /Missing delivery link/);
});

// cspell:words månedens højeste niveau
test('the Pace catalogue explains priority and separate payments across projects', () => {
  for (const [lang, wait, share, payment, level] of [
    ['en', 'seven days', 'monthly share', 'separately for each Pace plan', 'highest paid level'],
    ['da', 'syv dage', 'månedens andel', 'hvert Pace-abonnement for sig', 'højeste betalte niveau'],
  ]) {
    for (const addon of standardAddons.filter(addon => addon.tier)) {
      const { description } = addon.text[lang];
      assert.ok(description.includes(wait) && description.includes(share), `${lang} ${addon.id} omits the priority exception`);
    }
    const intro = addonsCopy[lang].intro(false);
    assert.ok(intro.includes(payment) && intro.includes(level), `${lang} omits how plans work across projects`);
  }
});

test('proposals for the revised offer agree with both published languages', () => {
  const revised = createBusinessCopy(true, true);
  for (const lang of ['en', 'da']) {
    const { hosting, basis, pace, priceApproval } = paceHostingCopy[lang];
    assert.equal(catalogue.paceHosting[lang], [hosting, basis, pace, priceApproval].join(' '), `${lang} Pace hosting`);
    assert.deepEqual(catalogue.offerings.map(offering => offering.paceText[lang]),
      revised[lang].offerCopy.map(({ title, description, includes, boundary }) => ({ title, description, includes, boundary })), lang);
  }
});

// A generated quote stores the hosting paragraph and the VAT line as its monthly
// terms (generatedProposal), so detail beyond the stored limit belongs in the terms.
test('generated quotes keep their monthly terms within the stored limit', () => {
  const sql = readFileSync(new URL('../server/internal/identity/quote-monthly-terms.sql', import.meta.url), 'utf8');
  const limit = Number(sql.match(/char_length\(monthly_terms\) <= (\d+)/)?.[1]);
  assert.ok(limit > 0, 'the monthly terms limit was not found');
  const go = readFileSync(new URL('../server/internal/identity/proposal.go', import.meta.url), 'utf8');
  assert.equal(Number(go.match(/\{"monthly_terms", "monthly-terms", (\d+),/)?.[1]), limit, 'the Go validation and the stored limit differ');
  for (const lang of ['en', 'da']) {
    for (const hosting of [catalogue.hosting[lang], catalogue.paceHosting[lang]]) {
      const length = [...`${hosting} ${catalogue.vat[lang]}`].length;
      assert.ok(length <= limit, `${lang} monthly terms have ${length} characters, over ${limit}`);
    }
  }
});

test('the revised homepage and terms show the same monthly Pace prices as the portal catalogue', () => {
  const revised = createBusinessCopy(true, true);
  for (const [locale, tiers, period] of [
    ['en', ['Slow Pace at DKK 500', 'Medium Pace at DKK 1,500', 'Fast Pace at DKK 3,000'], 'per month, including VAT'],
    ['da', ['Slow Pace til 500 kr.', 'Medium Pace til 1.500 kr.', 'Fast Pace til 3.000 kr.'], 'om måneden inkl. moms'],
  ]) {
    const active = termsText(locale, true);
    const inactive = termsText(locale, false);
    for (const clause of [...tiers, period]) {
      assert.ok(revised[locale].hostingText.some(paragraph => paragraph.includes(clause)), `${locale} revised homepage lacks ${clause}`);
      assert.ok(active.includes(clause), `${locale} revised terms lack ${clause}`);
    }
    for (const tier of tiers) {
      assert.ok(!inactive.includes(tier), `${locale} published terms expose a Pace price`);
      assert.ok(!published[locale].hostingText.some(paragraph => paragraph.includes(tier)), `${locale} published homepage exposes a Pace price`);
    }
  }
});

test('the revised offer separates Pace delivery and cancellation from hosting', () => {
  const revised = createBusinessCopy(true, true);
  for (const [locale, delivery, cancellation, retainedHosting, lastMonth, legacyNotice] of [
    [
      'en',
      'Individual features have no fixed delivery date.',
      'Open your project request in the client portal to end Pace or all monthly services.',
      'Your hosting continues if you end only Pace.',
      'Monthly billing ends after the billing month in which you cancel.',
      'You can end it by email with one month’s notice',
    ],
    [
      'da',
      'Der er ingen fast leveringsdato for den enkelte funktion.',
      'Du kan opsige Pace eller alle månedlige ydelser ved at åbne din projektforespørgsel i kundeportalen.',
      'Din hosting fortsætter, hvis du kun opsiger Pace.',
      'Den månedlige betaling ophører efter den faktureringsmåned, hvor du opsiger.',
      'Du kan opsige den på e-mail med en måneds varsel',
    ],
  ]) {
    const active = termsText(locale, true);
    const inactive = termsText(locale, false);
    for (const text of [revised[locale].hostingText.join(' '), catalogue.paceHosting[locale], active]) {
      assert.ok(text.includes(delivery), `${locale} revised offer omits its delivery terms`);
    }
    for (const clause of [cancellation, retainedHosting, lastMonth]) {
      assert.ok(active.includes(clause), `${locale} revised terms omit ${clause}`);
      assert.ok(!inactive.includes(clause), `${locale} published terms expose ${clause}`);
    }
    assert.ok(!active.includes(legacyNotice), `${locale} revised offer retains the old cancellation notice`);
    assert.ok(inactive.includes(legacyNotice), `${locale} published offer lost its cancellation notice`);
  }
});

test('the revised homepage, terms and proposal explain approval of a higher hosting price', () => {
  const revised = createBusinessCopy(true, true);
  for (const [locale, clause] of [
    ['en', 'I’ll wait for your approval before starting work on the change or charging the higher price.'],
    ['da', 'Jeg venter på din godkendelse, før jeg går i gang med ændringen eller opkræver den højere pris.'],
  ]) {
    const active = termsText(locale, true);
    const inactive = termsText(locale, false);
    assert.ok(revised[locale].hostingText.includes(paceHostingCopy[locale].priceApproval), `${locale} revised homepage puts price approval in its own paragraph`);
    for (const text of [revised[locale].hostingText.join(' '), catalogue.paceHosting[locale], active]) {
      assert.equal(text.split(clause).length, 2, `${locale} revised offer must explain the approval once`);
    }
    assert.ok(!inactive.includes(clause) && !published[locale].hostingText.some(paragraph => paragraph.includes(clause)) &&
      !catalogue.hosting[locale].includes(clause), `${locale} current offer changed before publication approval`);
  }
});

test('only the revised offer explains how a fixed subscription price can change', () => {
  const revised = createBusinessCopy(true, true);
  for (const [locale, basis, average, safeguards] of [
    ['en', 'base price, infrastructure costs and expected traffic', 'three full months’ average use and costs',
      ['lower or higher', 'last three full calendar months', 'similar services', 'A single spike is never enough',
        'both monthly totals', 'Unless you explicitly agree, your price stays the same', 'first day of a future month']],
    ['da', 'Grundpris, driftsudgifter og forventet trafik', 'tre hele måneders forbrug og udgifter i snit',
      ['lavere eller højere', 'seneste tre hele kalendermåneder', 'tilsvarende ydelser', 'En enkelt spidsbelastning er aldrig nok',
        'begge månedspriser', 'Prisen er uændret, medmindre du udtrykkeligt siger ja', 'den første i en kommende måned']],
  ]) {
    const terms = termsText(locale, true);
    for (const clause of [basis, average]) {
      for (const text of [terms, revised[locale].hostingText.join(' '), catalogue.paceHosting[locale]]) {
        assert.ok(text.includes(clause), `${locale} missing ${clause}`);
      }
      for (const text of [termsText(locale, false), published[locale].hostingText.join(' '), catalogue.hosting[locale]]) {
        assert.ok(!text.includes(clause), `${locale} changed the earlier offer`);
      }
    }
    for (const clause of safeguards) assert.ok(terms.includes(clause), `${locale} terms missing ${clause}`);
  }
});

test('the add-on drift check notices a changed add-on price', () => {
  const changed = structuredClone(catalogue);
  changed.addons[0].price += 1;
  assert.notDeepEqual(changed.addons, JSON.parse(JSON.stringify(standardAddons)));
});

test('both versions of the terms state who decides that the agreed scope is delivered', () => {
  for (const [locale, clauses] of [
    ['en', ['Your feedback covers the scope in your proposal.', 'If you are a private customer, it does not settle whether I delivered what we agreed. You keep all your rights under the law']],
    ['da', ['Din feedback gælder det omfang, der står i dit tilbud.', 'Er du privatkunde, afgør den ikke, om jeg har leveret det aftalte. Du beholder alle dine rettigheder efter loven']],
  ]) for (const revised of [false, true]) {
    const text = JSON.stringify(legalPage('terms', locale, true, revised).sections);
    for (const clause of clauses) assert.ok(text.includes(clause), `${locale} revised=${revised} terms omit: ${clause}`);
  }
});

// The decisions of 16 December 2026 on business-site#891: Pace priority and its
// monthly share, billing and tier changes, and fixed-stage project cancellation.
// They stay in the revised offer until its publication is approved.
test('the revised terms state the decided Pace, billing and project cancellation rules', () => {
  for (const [locale, clauses, hours] of [
    ['en', [
      'Each pace includes a share of work each month in proportion to its price.',
      'A higher pace is served first, but a request that has waited seven days for its next turn goes ahead regardless of pace, as long as your pace’s share of work for the month is not used up.',
      'Pace work starts in the first month you pay for Pace.',
      'Once the share is used, your further requests wait behind all other work until it renews on the 1st.',
      'from the 1st of the month after you order',
      // Pace follows a completed project and starts at the next renewal (quotePaceChange).
      'Pace ordered with your project starts on the 1st of the month after the project is marked complete, and costs nothing until then.',
      'That starts on the 1st of the month after you order it, and the portal shows the month before you confirm.',
      'If you withdraw after it has started, you pay only for the work done until you withdraw',
      'New wishes need a new agreement, or can be handled through Pace if you have chosen it.',
      'Ending hosting ends Pace on the same date, and features not yet started are cancelled.',
      'Work not started: you pay nothing.',
      '25% of the project price in your proposal, or less if less of the work has been done.',
      'First version delivered for your review: 75% of the project price, or less if less of the work has been done.',
      'I tell you in writing what you pay and what you get back, and it takes effect when you confirm.',
      'within 14 days of your confirmation',
      'The project’s hosting and Pace end after the billing month in which you confirm.',
    ], /\b(\d+|one|two|three|four|five|six|eight|ten|twelve|sixteen|twenty|twenty-four|thirty|forty)[\s-]*([a-z]+[\s-]+)?(hours?|hrs?)\b/i],
    ['da', [
      'Hvert tempo giver hver måned en andel af arbejdet i forhold til sin pris.',
      'Ønsker fra et højere tempo behandles først, men et ønske, der har ventet i syv dage på sin næste tur, kommer foran uanset tempo, så længe dit tempos andel af arbejdet for måneden ikke er brugt op.',
      'Arbejdet i Pace begynder i den første måned, du betaler for Pace.',
      'Når andelen er brugt, venter dine øvrige ønsker bag alt andet arbejde, indtil den fornyes den 1.',
      'fra den 1. i måneden efter din bestilling',
      'Pace, du bestiller sammen med projektet, begynder den 1. i måneden efter, at projektet er markeret som færdigt, og koster ikke noget indtil da.',
      'Det begynder den 1. i måneden efter din bestilling, og portalen viser måneden, før du bekræfter.',
      'Fortryder du, efter at det er begyndt, betaler du kun for det arbejde, der er udført, indtil du fortryder',
      'Nye ønsker kræver en ny aftale eller kan løses gennem Pace, hvis du har valgt det.',
      'Opsiger du hosting, ophører Pace samme dag, og funktioner, der ikke er påbegyndt, annulleres.',
      'Arbejdet er ikke begyndt: Du betaler intet.',
      '25 % af projektprisen i dit tilbud, eller mindre, hvis en mindre del af arbejdet er udført.',
      'Den første version er leveret til din gennemgang: 75 % af projektprisen, eller mindre, hvis en mindre del af arbejdet er udført.',
      'oplyser jeg dig skriftligt, hvad du betaler, og hvad du får tilbage, og den får virkning, når du bekræfter.',
      'senest 14 dage efter din bekræftelse',
      'Projektets hosting og Pace ophører efter den faktureringsmåned, hvor du bekræfter.',
    ], /\b(\d+|en|to|tre|fire|fem|seks|otte|ti|tolv|seksten|tyve|fireogtyve|tredive|fyrre)[\s-]*([a-zæøå]+[\s-]*)?timer?\b/iu],
  ]) {
    const active = termsText(locale, true);
    const inactive = termsText(locale, false);
    for (const clause of clauses) {
      assert.ok(active.includes(clause), `${locale} revised terms omit: ${clause}`);
      assert.ok(!inactive.includes(clause), `${locale} published terms expose: ${clause}`);
    }
    const homepageCopy = createBusinessCopy(true, true)[locale];
    assert.ok(homepageCopy, `${locale} revised homepage copy is missing`);
    const homepage = JSON.stringify(homepageCopy);
    for (const text of [active, catalogue.paceHosting[locale], paceHostingCopy[locale].pace, homepage]) {
      assert.ok(!hours.test(text), `${locale} revised offer must not publish Pace hours`);
    }
  }
});

test('the revised terms carry their publication date and name the cancellation section', () => {
  // The maintainer approved the revised wording on 17 December 2026 (#1494); it
  // cannot be published before that. The merge step sets the actual day.
  assert.match(revisedOfferPublished, /^\d{4}-\d{2}-\d{2}$/);
  assert.ok(revisedOfferPublished >= '2026-12-17', 'the revised offer is published on or after its approval');
  const day = new Date(`${revisedOfferPublished}T00:00:00Z`);
  for (const [locale, label, date, cancelling] of [
    ['en', 'Last updated', new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(day), 'cancelling a project'],
    ['da', 'Senest opdateret', new Intl.DateTimeFormat('da-DK', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(day), 'afbestilling af et projekt'],
  ]) {
    const revised = legalPage('terms', locale, true, true);
    const current = legalPage('terms', locale, true, false);
    assert.equal(legalPage('privacy', locale, false, true).updated, `${label} ${date}.`, `${locale} the privacy notice's hosting text shows the offer's publication date`);
    assert.equal(revised.updated, termsUpdated[locale], `${locale} revised terms show their own date`);
    assert.equal(current.updated, termsUpdated[locale], `${locale} published terms show their own date`);
    assert.ok(revised.description.includes(cancelling), `${locale} revised description omits cancellation`);
    assert.ok(!current.description.includes(cancelling), `${locale} published description names cancellation`);
  }
});
