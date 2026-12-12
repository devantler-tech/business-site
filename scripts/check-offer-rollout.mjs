import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const [directory, ...extra] = process.argv.slice(2);
assert.ok(directory && extra.length === 0, 'Usage: check-offer-rollout.mjs <build-directory>');
const preview = process.env.FEATURE_OFFER_COPY === 'true';
const legacyProjects = (process.env.FEATURE_CLIENT_PORTFOLIO ?? 'true') !== 'true'
  && (process.env.FEATURE_FEATURED_PORTFOLIO ?? 'true') !== 'true';
// These visitor-visible alternatives distinguish a preview leak from the
// published offer through actual maintenance terms, not neutral labels (#41).
// Retire this check with the temporary gate after activation.
const cases = [
  ['', 'There are no hourly rates: work beyond the agreed scope gets its own fixed-price quote before it starts.', 'Hosted projects include routine maintenance in the agreed monthly price;'],
  ['da', 'Der er ingen timepriser: Arbejde ud over det aftalte omfang får sit eget fastpristilbud, før det begynder.', 'Hostede projekter har løbende vedligeholdelse med i den aftalte månedspris;'],
  ['about', 'Planned work, not an emergency service', 'Included maintenance, agreed development'],
  ['da/about', 'Planlagt arbejde, ikke akut beredskab', 'Inkluderet vedligeholdelse, aftalt udvikling'],
  ...(legacyProjects ? [
    ['projects', 'ongoing care is scoped separately.', 'Routine maintenance is included for hosted projects;'],
    ['da/projects', 'løbende vedligeholdelse aftales særskilt.', 'Løbende vedligeholdelse er inkluderet for hostede projekter;'],
  ] : []),
];
for (const [route, published, revised] of cases) {
  const page = readFileSync(resolve(directory, route, 'index.html'), 'utf8');
  assert.ok(page.includes(preview ? revised : published), `${route || '/'} uses the ${preview ? 'preview' : 'published'} offer`);
  assert.ok(!page.includes(preview ? published : revised), `${route || '/'} must not mix offer variants`);
}
for (const route of ['', 'da', 'about', 'da/about', 'projects', 'da/projects']) {
  const page = readFileSync(resolve(directory, route, 'index.html'), 'utf8');
  for (const tier of ['Slow Pace', 'Medium Pace', 'Fast Pace']) {
    if (preview && (route === '' || route === 'da')) {
      assert.ok(page.includes(tier), `${route || '/'} includes ${tier} in the revised offer`);
    } else if (!preview) {
      assert.ok(!page.includes(tier), `${route || '/'} must retain the current published offer`);
    }
  }
}
const paceCases = [
  ['', ['Slow Pace at DKK 500', 'Medium Pace at DKK 1,500', 'Fast Pace at DKK 3,000', 'per month, including VAT'], 'Clearly bounded feature requests are included', 'your approval before starting work on the change'],
  ['da', ['Slow Pace til 500 kr.', 'Medium Pace til 1.500 kr.', 'Fast Pace til 3.000 kr.', 'om måneden inkl. moms'], 'Klart afgrænsede ønsker om nye funktioner er inkluderet', 'din godkendelse, før jeg går i gang med ændringen'],
];
for (const [prefix, prices, previousTerms, priceApproval] of paceCases) {
  const home = readFileSync(resolve(directory, prefix, 'index.html'), 'utf8');
  for (const price of prices) {
    assert.equal(home.includes(price), preview, `${prefix || '/'} shows ${price} only with the revised offer`);
  }
  assert.equal(home.includes(priceApproval), preview, `${prefix || '/'} shows price approval only with the revised offer`);
  if (process.env.FEATURE_COMPANY_IDENTITY !== 'true') continue;
  const terms = readFileSync(resolve(directory, prefix, 'terms', 'index.html'), 'utf8');
  const privacy = readFileSync(resolve(directory, prefix, 'privacy', 'index.html'), 'utf8');
  assert.equal(terms.includes('data-offer-profile="pace"'), preview, `${prefix || '/'} terms identify the selected offer`);
  assert.ok(!privacy.includes('data-offer-profile'), `${prefix || '/'} privacy does not establish an offer`);
  for (const price of prices) {
    assert.equal(terms.includes(price), preview, `${prefix || '/'} terms agree with the homepage on ${price}`);
  }
  assert.equal(terms.includes(previousTerms), !preview, `${prefix || '/'} terms retain the previous feature allowance until activation`);
  assert.equal(terms.includes(priceApproval), preview, `${prefix || '/'} terms agree with the homepage on price approval`);
}
// The client-facing Projects page links back to Home's quality highlight; it
// has no hosting terms to distinguish. Its inquiry label is neutral in both states.
for (const [route, label, home] of [['projects', 'Discuss your project', '/'], ['da/projects', 'Tal om dit projekt', '/da/']]) {
  const page = readFileSync(resolve(directory, route, 'index.html'), 'utf8');
  assert.ok(page.includes(label), `${route} retains a size-neutral inquiry`);
  assert.ok(page.includes(`href="${home}#contact"`), `${route} retains its localized inquiry destination`);
}
console.log(`PASS: six business routes retain neutral inquiries and the ${preview ? 'preview' : 'published'} offer boundaries`);
