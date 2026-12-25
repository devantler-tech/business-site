import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { outputEnabled, outputRoot as root, outputScripts, readOutputPage } from "./site-output-fixture.mjs";
import catalogue from "../../src/data/public-products.json" with { type: "json" };
import { publicStarSnapshot, selectPublicTools } from "../../src/data/public-products.ts";

const enabled = outputEnabled(process.argv[2]);
const expected = selectPublicTools(catalogue, publicStarSnapshot);
for (const locale of ["en", "da"]) {
  const prefix = locale === "da" ? "da/" : "";
  const path = `${prefix}projects/index.html`;
  const html = await readOutputPage(path, enabled, `missing enabled Projects route: ${path}`);
  if (html === null) continue;
  const sponsorshipEnabled = process.env.FEATURE_COMPANY_SPONSORSHIP === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const sponsorshipUrl = "https://github.com/sponsors/devantler-tech";
  assert.equal(html.split(sponsorshipUrl).length - 1, sponsorshipEnabled ? 1 : 0, "only the released company page links to Sponsors");
  if (sponsorshipEnabled) {
    const sponsorLink = html.match(/<a\b[^>]*\bhref="https:\/\/github\.com\/sponsors\/devantler-tech"[^>]*>(.*?)<\/a>/s);
    assert.ok(sponsorLink, "the sponsor action is a link");
    assert.ok(sponsorLink[0].includes('rel="noreferrer"'), "the sponsor link prevents sending a referrer");
    const label = locale === "da" ? "Støt vores arbejde på GitHub" : "Sponsor our work on GitHub";
    assert.ok(sponsorLink[1].trim().startsWith(label), "the sponsor action uses the visitor's language");
  }
  const cards = [...html.matchAll(/data-public-product="([^"]+)" data-stars="(\d+)"/g)];
  assert.ok(cards.length >= 3 && cards.length <= 6, "a curated showcase of up to six tools, without filler");
  assert.deepEqual(cards.map(([, name, stars]) => [name, Number(stars)]), expected.map(({ repository, stars }) => [repository, stars]));
  assert.ok(html.includes(`datetime="${publicStarSnapshot.fetchedAt}"`), "keep the actual complete snapshot timestamp machine-readable");
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech/${prefix}projects/"`));
  assert.ok(html.includes('href="/projects/" lang="en"') && html.includes('href="/da/projects/" lang="da"'));
  for (const id of ["main", "technical-title", "technical-projects", "more-public-products", "open-title", "family-title", "-self-hosted-personal-apps", "️-platform---", "research", "-data-product-", "-exploration-of-state-of-the-art-technology-architectures-and-tools-to-create-future-proof-data-spaces", "-reusable-workflows-", "-actions-", "️-world-at-ruin--", "-unifi-provider---"]) {
    assert.ok(html.includes(`id="${id}"`), `missing retained destination ${id}`);
  }
  assert.ok(html.indexOf("id=\"family-title\"") < html.indexOf("id=\"open-title\""), "client work comes before the developer tools");
  assert.ok(html.indexOf("href=\"#family-title\"") < html.indexOf("href=\"#open-title\""), "the page index follows the same order");
  assert.ok(html.includes(locale === "da" ? "Hosting af dit projekt har en fast månedspris" : "Hosting for your project has a fixed monthly price"), "the hosting example agrees with the fixed monthly price");
  assert.ok(html.includes('data-ksail-workflow') && html.includes('data-ksail-detail'));
  assert.ok(html.includes('PolyForm Shield'));
  assert.ok(html.includes('href="https://github.com/orgs/devantler-tech/repositories"'));
  assert.ok(html.includes('href="https://ascoachingogvaner.dk/"'));
  const caseStudyPreview = process.env.FEATURE_COACHING_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const danishCaseInquiry = process.env.FEATURE_PROJECT_INQUIRY === "true"
    ? "Hjemmeside – AS Coaching og Vaner"
    : "Hjemmeside på Fyn";
  const inquirySubject = locale === "da" ? danishCaseInquiry : "Website enquiry from the AS Coaching case study";
  assert.equal(html.includes('id="as-coaching-og-vaner"'), caseStudyPreview, "the case study has a shareable heading destination only in the preview");
  assert.equal(html.includes(`href="mailto:ned@devantler.tech?subject=${encodeURIComponent(inquirySubject)}"`), caseStudyPreview, "the preview has the localized inquiry link");
  const integrationPreview = process.env.FEATURE_BOOKKEEPER_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const integration = html.match(/<article\b[^>]*\bid="bookkeeper-integration"[^>]*>([\s\S]*?)<\/article>/)?.[1];
  const integrationSubject = locale === "da" ? "Integrationsprojekt via Bookkeeper" : "Integration enquiry from Bookkeeper";
  const integrationMail = `mailto:ned@devantler.tech?subject=${encodeURIComponent(integrationSubject)}`;
  assert.equal(Boolean(integration), integrationPreview, "the integration case follows its own release flag");
  assert.equal(html.includes(integrationMail), integrationPreview, "the integration inquiry follows the same flag as the case");
  if (integration) {
    assert.ok(integration.includes('href="https://github.com/devantler-tech/bookkeeper"'));
    assert.ok(integration.includes(`href="/${prefix}#services"`));
    const inquiryLink = integration.match(/href="(mailto:[^"]+)"/)?.[1];
    assert.ok(inquiryLink, "the integration case contains an inquiry link");
    const inquiry = new URL(inquiryLink.replaceAll("&amp;", "&"));
    assert.equal(inquiry.pathname, "ned@devantler.tech");
    assert.equal(inquiry.searchParams.get("subject"), integrationSubject);
    assert.deepEqual(inquiry.searchParams.get("body")?.split("\r\n\r\n"), locale === "da" ? [
      "Hvad vil du gerne automatisere?", "Hvilke systemer drejer det sig om?", "Hvornår skal det være klar? (Valgfrit)",
    ] : [
      "What would you like to automate?", "Which systems are involved?", "When would you like it ready? (Optional)",
    ], "the email asks for the workflow, systems and optional timing");
  }
  const workshopEnabled = process.env.FEATURE_WORKSHOP_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const workshop = html.match(/<article\b[^>]*\bid="workshop-web-app"[^>]*>([\s\S]*?)<\/article>/)?.[1];
  assert.equal(Boolean(workshop), workshopEnabled, "the demo follows its own release flag and company identity");
  if (workshop) {
    assert.match(workshop, /<summary\b/);
    assert.match(workshop, /<table\b/);
    assert.match(workshop, /<fieldset\b[^>]*\bhidden\b/);
    assert.match(workshop, /data-demo-fallback\b/);
    assert.doesNotMatch(workshop, /<form\b|<input\b[^>]*type="(?:text|email|tel)"/, "the sample cannot submit or collect visitor details");
    const inquiryLink = workshop.match(/href="(mailto:[^"]+)"/)?.[1];
    assert.ok(inquiryLink);
    const inquiry = new URL(inquiryLink.replaceAll("&amp;", "&"));
    assert.equal(inquiry.pathname, "ned@devantler.tech");
    assert.equal(inquiry.searchParams.get("subject"), locale === "da" ? "Webapp – arrangement" : "Web app project – event app");
    assert.ok(inquiry.searchParams.get("body"));
    assert.equal(workshop.includes(`href="/${prefix}#offer-web-app"`), process.env.FEATURE_WEB_APP_OFFER_PAGE === "true", "the case opens the web-app price card in one click");
  }
  for (const [id, shown] of [["as-coaching-og-vaner", caseStudyPreview], ["bookkeeper-integration", Boolean(integration)], ["workshop-web-app", Boolean(workshop)]]) {
    assert.equal(new RegExp(`<article\\b[^>]*id="${id}"[^>]*data-case`).test(html), shown, `switching language keeps ${id} open`);
  }
  const hosting = html.match(/<article\b[^>]*data-hosting-project[^>]*>([\s\S]*?)<\/article>/)?.[1];
  assert.ok(hosting?.includes(`href="/${prefix}#services"`), "the hosting card leads to the actual hosting offer");
  const checked = html.match(/<time datetime="([^"]+)">([^<]+)<\/time>/);
  assert.ok(checked && checked[1] === publicStarSnapshot.fetchedAt, "the ranking keeps its exact machine-readable observation");
  assert.ok(!/UTC|\d{2}:\d{2}/.test(checked[2]), "the visible ranking check is a quiet date, not an operational timestamp");
  assert.ok(html.includes('href="/pdfs/thesis.pdf"'));
  assert.ok(/<details\b[^>]*>[\s\S]*?<summary\b[^>]*>[\s\S]*?id="-data-product-"/.test(html), "research remains in a native disclosure");
  assert.ok(!/href="#research"|<section\b[^>]*aria-labelledby="research-title"/.test(html), "Research is not promoted in the section index or as a feature");
  const archive = html.match(/<details\b([^>]*\bid="research"[^>]*)>([\s\S]*?)<\/details>/);
  assert.ok(archive, "Historical bookmarks retain a native disclosure");
  assert.ok(!/\bopen(?:\s|=|$)/.test(archive[1]), "Historical references start closed");
  assert.ok(archive[2].includes(locale === "da" ? "Tidligere forskning" : "Earlier research"));
  assert.ok(!/Family project|family member|Familieprojekt|familieprojekter|Wedding App|github\.com\/[^"]+\/blob\//.test(html));
  assert.equal(/mailto:|CVR|46830385/.test(html),process.env.FEATURE_COMPANY_IDENTITY === "true");
  assert.ok(!/sveltekit.start/.test(html));
  const scripts = outputScripts(html);
  const controllers = [
    /^\/_app\/immutable\/assets\/theme\.[A-Za-z0-9_-]+\.js$/,
    /^\/_app\/immutable\/assets\/project-reveal\.[A-Za-z0-9_-]+\.js$/,
  ];
  if (workshopEnabled) controllers.push(/^\/_app\/immutable\/assets\/workshop-demo\.[A-Za-z0-9_-]+\.js$/);
  assert.equal(scripts.length, controllers.length, "only the approved local controllers load");
  for (const controller of controllers) {
    const matches = scripts.filter(script => controller.test(script.attrs.find(attribute => attribute.name === "src")?.value ?? ""));
    assert.equal(matches.length, 1, "each approved controller loads once");
    const script = matches[0];
    const src = script.attrs.find(attribute => attribute.name === "src")?.value;
    assert.ok(src);
    assert.equal(script.attrs.find(attribute => attribute.name === "type")?.value, src.endsWith(".mjs") ? "module" : undefined, "only the collector controller is a module");
    await readFile(new URL(src.slice(1), root));
  }
}
for (const section of ["active", "completed"]) {
  const file = new URL(`projects/${section}/index.html`, root);
  if (!enabled) { await assert.rejects(readFile(file), { code: "ENOENT" }); continue; }
  const html = await readFile(file, "utf8");
  const anchor = section === "active" ? "open-title" : "research";
  assert.ok(html.includes(`href="/projects/#${anchor}"`));
  assert.ok(html.includes(`data-fallback="#${anchor}"`) && html.includes('data-destination="/projects/"'));
  assert.ok(html.includes('name="description" content="The former Projects lists now open in the Devantler Tech project catalogue."'));
}
console.log(`Svelte Projects output: ${enabled ? "curated tools, bilingual visitor paths and legacy bookmarks" : "all new routes absent"} verified`);
