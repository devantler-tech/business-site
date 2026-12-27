import assert from 'node:assert/strict';
import test from 'node:test';
import { createBusinessCopy } from '../src/components/business/business-copy.ts';
import { createClientCopy } from '../src/components/business/client-copy.ts';
import { createSupportingCopy, previewSupporting } from '../src/components/business/supporting-copy.ts';
import { publishedOffer } from '../src/components/business/published-offer.ts';

for (const identity of [false, true]) for (const offer of [false, true]) {
  test(`permanent customer invitation is independent of identity=${identity}, offer=${offer}`, () => {
    const selected = createBusinessCopy(identity, offer);
    for (const locale of ['en', 'da']) {
      // The description's price includes Danish VAT, which private customers in Denmark and
      // the EU and businesses in Denmark pay; EU businesses outside Denmark do not.
      assert.match(selected[locale].description, locale === 'da' ? /inkl\. moms for privatkunder i Danmark og EU samt virksomheder i Danmark\./ : /incl\. VAT for private customers in Denmark and the EU and businesses in Denmark\./);
      assert.match(selected[locale].intro, /\(SDaaS\)/);
      assert.match(selected[locale].intro, locale === 'da' ? /privatkunder og virksomheder i Danmark og resten af EU/ : /from Funen, Denmark\..*private customers and businesses across the EU/);
      assert.doesNotMatch(selected[locale].title, /for businesses|til virksomheder/);
      assert.doesNotMatch(selected[locale].steps[0].text + selected[locale].contactText + selected[locale].offerCopy[0].description, /your business|din virksomhed/);
      const [conversation, proposal, project] = selected[locale].steps;
      // The homepage shows no phone number, so its first step must not offer a call (#605).
      assert.match(conversation.text, locale === 'da' ? /på e-mail\./ : /by email\./);
      assert.match(proposal.text, locale === 'da' ? /inviterer dig til kundeportalen.*acceptere dit tilbud/ : /invite you to the client portal.*accept your proposal/);
      assert.match(project.text, locale === 'da' ? /Følg arbejdet.*send nye forespørgsler i portalen/ : /Track progress.*send further requests in the portal/);
      assert.equal(selected[locale].contactAction, locale === 'da' ? identity ? 'Skriv en e-mail til mig' : 'Skriv til mig på LinkedIn' : identity ? 'Email me' : 'Message me on LinkedIn');
      // The terms promise fixed prices, so the home page must say the same (#1701).
      assert.ok(selected[locale].priceNote.startsWith(locale === 'da' ? 'Priserne er faste priser i danske kroner for det omfang, hver ydelse beskriver.' : 'Prices are fixed prices in DKK for the scope each offer describes.'));
      assert.match(selected[locale].priceNote, locale === 'da' ? /inkl\. 25 % moms/ : /include 25% (?:Danish )?VAT/);
    }
  });
}
for (const offer of [false, true]) test(`permanent supporting invitation is independent of offer=${offer}`, () => {
  const selected = createSupportingCopy(offer);
  for (const locale of ['en', 'da']) {
    assert.doesNotMatch(selected[locale].principles[2].text, /your business|din virksomhed/);
    assert.equal(selected[locale].engineeringScope, (offer ? previewSupporting[locale] : publishedOffer.supporting[locale]).engineeringScope);
  }
});

test('the hosting and pace model appears only in revised offer copy', () => {
  const liveBusiness = createBusinessCopy(true, false);
  const previewBusiness = createBusinessCopy(true, true);
  const previewClient = createClientCopy(true);
  const previewAbout = createSupportingCopy(true);
  for (const locale of ['en', 'da']) {
    const hosting = previewBusiness[locale].hostingText.join(' ');
    assert.deepEqual(liveBusiness[locale].hostingText, [publishedOffer.copy[locale].hostingText]);
    assert.match(hosting, /Slow Pace.*Medium Pace.*Fast Pace/);
    assert.match(hosting, locale === 'da' ? /Jeg venter på din godkendelse/ : /I’ll wait for your approval/);
    const relatedCopy = [
      hosting,
      previewBusiness[locale].qualityScope,
      previewBusiness[locale].steps[2].text,
      previewClient[locale].qualityScope,
      previewAbout[locale].engineeringScope,
      ...previewAbout[locale].principles.map(({ text }) => text),
    ].join(' ');
    assert.doesNotMatch(relatedCopy, /new agreement|ny aftale|before each iteration|før hver etape/i);
  }
});
