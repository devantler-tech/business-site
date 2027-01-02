// cspell:words installationsvejledningen speciale
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { parse, serialize } from "parse5";
import { readerText } from "../../scripts/reader-text.mjs";
import { elementsIn, outputEnabled, outputRoot as root, outputScripts, readOutputPage } from "./site-output-fixture.mjs";
import catalogue from "../../src/data/public-products.json" with { type: "json" };
import { publicStarSnapshot, selectPublicTools } from "../../src/data/public-products.ts";

const enabled = outputEnabled(process.argv[2]);
const inquiryAddress = "ned@devantler.tech";
const agentPluginsSetupEnabled = process.env.FEATURE_AGENT_PLUGINS_SETUP === "true";
const agentPluginsRepo = "https://github.com/devantler-tech/agent-plugins";
const agentPluginsSetupUrl = `${agentPluginsRepo}/blob/main/docs/installation.md`;
// KSail is the main product and leads the page. The other tools follow their stars.
const ranked = selectPublicTools(catalogue, publicStarSnapshot);
const expected = [...ranked.filter(({ repository }) => repository === "ksail"), ...ranked.filter(({ repository }) => repository !== "ksail")];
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
  assert.ok(html.includes(`rel="canonical" href="https://devantler.tech/${prefix}projects/"`));
  assert.ok(html.includes('href="/projects/" lang="en"') && html.includes('href="/da/projects/" lang="da"'));
  for (const id of ["main", "technical-title", "technical-projects", "more-public-products", "open-title", "family-title", "-self-hosted-personal-apps", "️-platform---", "engineering-checks", "research", "research-title", "-data-product-", "-exploration-of-state-of-the-art-technology-architectures-and-tools-to-create-future-proof-data-spaces", "-reusable-workflows-", "-actions-", "️-world-at-ruin--", "-unifi-provider---"]) {
    assert.ok(html.includes(`id="${id}"`), `missing retained destination ${id}`);
  }
  assert.ok(html.indexOf("id=\"family-title\"") < html.indexOf("id=\"open-title\""), "client work comes before the developer tools");
  // Each example leads to the page about that service, and to the prices until that page is released.
  /** @type {(id: string) => string} */
  const example = id => html.match(new RegExp(`<article\\b[^>]*\\bdata-example="${id}"[^>]*>([\\s\\S]*?)</article>`))?.[1] ?? "";
  for (const [service, flag] of [["websites", "FEATURE_WEBSITE_OFFER_PAGE"], ["web-apps", "FEATURE_WEB_APP_OFFER_PAGE"], ["integrations", "FEATURE_INTEGRATION_OFFER_PAGE"]]) {
    const shown = example(service);
    if (!shown && service !== "websites") continue;
    const released = process.env[flag] === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true" && (service !== "websites" || process.env.FEATURE_OFFER_COPY === "true");
    assert.ok(shown.includes(`href="/${prefix}${released ? `${service}/` : "#services"}"`), `the ${service} example leads to the matching service`);
    assert.match(shown, /class="stage [^"]*"[^>]*aria-hidden="true"/, `the ${service} example has a picture`);
  }
  assert.ok(html.includes('data-ksail-workflow') && html.includes('data-ksail-detail'));
  assert.ok(html.includes('PolyForm Shield'));
  assert.ok(html.includes('href="https://github.com/orgs/devantler-tech/repositories"'));
  assert.ok(html.includes('href="https://ascoachingogvaner.dk/"'));
  const caseStudyPreview = process.env.FEATURE_COACHING_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const danishCaseInquiry = process.env.FEATURE_PROJECT_INQUIRY === "true"
    ? "Hjemmeside (AS - Coaching, vaner og ro)"
    : "Hjemmeside på Fyn";
  const inquirySubject = locale === "da" ? danishCaseInquiry : "Website enquiry (AS - Coaching, vaner og ro)";
  assert.equal(html.includes('id="as-coaching-og-vaner"'), caseStudyPreview, "the case study has a shareable heading destination only in the preview");
  assert.equal(html.includes(`href="mailto:${inquiryAddress}?subject=${encodeURIComponent(inquirySubject)}"`), caseStudyPreview, "the preview has the localized inquiry link");
  const integrationPreview = process.env.FEATURE_BOOKKEEPER_CASE_STUDY === "true" && process.env.FEATURE_COMPANY_IDENTITY === "true";
  const integration = html.match(/<article\b[^>]*\bid="bookkeeper-integration"[^>]*>([\s\S]*?)<\/article>/)?.[1];
  const integrationSubject = locale === "da" ? "Integrationsprojekt via Bookkeeper" : "Integration enquiry from Bookkeeper";
  const integrationMail = `mailto:${inquiryAddress}?subject=${encodeURIComponent(integrationSubject)}`;
  assert.equal(Boolean(integration), integrationPreview, "the integration case follows its own release flag");
  assert.equal(html.includes(integrationMail), integrationPreview, "the integration inquiry follows the same flag as the case");
  if (integration) {
    assert.ok(integration.includes('href="https://github.com/devantler-tech/bookkeeper"'));
    const inquiryLink = integration.match(/href="(mailto:[^"]+)"/)?.[1];
    assert.ok(inquiryLink, "the integration case contains an inquiry link");
    const inquiry = new URL(inquiryLink.replaceAll("&amp;", "&"));
    assert.equal(inquiry.pathname, inquiryAddress);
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
    assert.equal(inquiry.pathname, inquiryAddress);
    assert.equal(inquiry.searchParams.get("subject"), locale === "da" ? "Webapp – arrangement" : "Web app project – event app");
    assert.ok(inquiry.searchParams.get("body"));
  }
  const document = parse(html, { sourceCodeLocationInfo: true });
  const agentPlugins = elementsIn(document, "article").find(article => article.attrs.some(({ name, value }) => name === "data-public-product" && value === "agent-plugins"));
  assert.equal(Boolean(agentPlugins), expected.some(({ repository }) => repository === "agent-plugins"), "the ranking determines whether the Agent Plugins card is visible");
  let htmlWithoutSetupHref = html;
  if (agentPlugins) {
    const pluginLinks = elementsIn(agentPlugins, "a");
    /** @param {string} url */
    const linksTo = url => pluginLinks.filter(link => link.attrs.some(({ name, value }) => name === "href" && value === url));
    assert.equal(linksTo(agentPluginsRepo).length, 1, "the Agent Plugins card always links to its source");
    const setupLinks = linksTo(agentPluginsSetupUrl);
    assert.equal(setupLinks.length, agentPluginsSetupEnabled ? 1 : 0, "the Agent Plugins installation link follows its own release flag");
    const agentPluginsText = readerText(serialize(agentPlugins));
    for (const assistant of ["VS Code", "GitHub Copilot CLI", "Claude Code", "Codex"]) {
      assert.equal(agentPluginsText.includes(assistant), agentPluginsSetupEnabled, `the setup release controls whether the card names ${assistant}`);
    }
    if (agentPluginsSetupEnabled) {
      const [setupLink] = setupLinks;
      const label = locale === "da" ? "Læs installationsvejledningen" : "Read the installation guide";
      assert.equal(readerText(serialize(setupLink)).replace(/ ?↗$/, ""), label, "the installation action uses the visitor's language");
      // Exempt only the verified href. Every other occurrence remains subject to the page guard.
      const href = setupLink.sourceCodeLocation?.attrs?.href;
      assert.ok(href, "the installation link has an authored href");
      htmlWithoutSetupHref = html.slice(0, href.startOffset) + html.slice(href.endOffset);
    }
  }
  assert.doesNotMatch(htmlWithoutSetupHref, /github\.com\/[^"]+\/blob\//, "only the released installation link can point to a GitHub file");

  const featuredWork = elementsIn(document, "section").find(section => section.attrs.some(({ name, value }) => name === "aria-labelledby" && value === "family-title"));
  assert.ok(featuredWork, "Projects has a featured work section");
  const contacts = elementsIn(document, "p").filter(paragraph => paragraph.attrs.some(({ name }) => name === "data-project-inquiry-contact"));
  const expectedContacts = caseStudyPreview || integrationPreview || workshopEnabled ? 1 : 0;
  assert.equal(contacts.length, expectedContacts, "the case inquiries share one email fallback when released");
  assert.equal(readerText(serialize(featuredWork)).split(inquiryAddress).length - 1, expectedContacts, "featured work shows the shared inquiry address once when it is needed");
  if (expectedContacts) {
    const [contact] = contacts;
    assert.ok(elementsIn(featuredWork, "p").includes(contact), "the email fallback belongs to featured work");
    assert.ok(contact.childNodes.some(node => "value" in node && node.value.includes(inquiryAddress)), "the fallback address is plain text");
    assert.ok(!contact.attrs.some(({ name, value }) => name === "hidden" || (name === "aria-hidden" && value === "true")), "the fallback is visible");
  }
  for (const [id, shown] of [["as-coaching-og-vaner", caseStudyPreview], ["bookkeeper-integration", Boolean(integration)], ["workshop-web-app", Boolean(workshop)]]) {
    assert.equal(new RegExp(`<article\\b[^>]*id="${id}"[^>]*data-case`).test(html), shown, `switching language keeps ${id} open`);
  }
  assert.doesNotMatch(html, /thesis|master’s research|earlier research|mit speciale|tidligere forskning/i, "the page shows current work, not old studies");
  assert.ok(!/Family project|family member|Familieprojekt|familieprojekter|Wedding App/.test(html));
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
  const anchor = "open-title";
  assert.ok(html.includes(`href="/projects/#${anchor}"`));
  assert.ok(html.includes(`data-fallback="#${anchor}"`) && html.includes('data-destination="/projects/"'));
  assert.ok(html.includes('name="description" content="The former Projects lists now open in the Devantler Tech project catalogue."'));
}
console.log(`Svelte Projects output: ${enabled ? "curated tools, bilingual visitor paths and legacy bookmarks" : "all new routes absent"} verified`);
