import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync, readdirSync, existsSync } from "node:fs";
import { join } from "node:path";
import { parse } from "parse5";
import { processingAgreementPortalDigests, processingAgreementVersion } from "../../src/components/business/processing-agreement.ts";
import { hostedProcessors } from "../../src/components/business/processors.ts";
import { launchOffered } from "../../src/data/schedule.mjs";

/** @typedef {{nodeName:string,tagName?:string,value?:string,attrs?:{name:string,value:string}[],childNodes?:MarkupNode[]}} MarkupNode */
/** @param {MarkupNode} node @returns {MarkupNode[]} */
const walk = node => [node, ...(node.childNodes ?? []).flatMap(walk)];
/** @param {MarkupNode|undefined} node @param {string} name */
const attr = (node, name) => node?.attrs?.find(item => item.name === name)?.value;
/** @param {MarkupNode} node */
const text = node => walk(node).filter(item => item.nodeName === "#text").map(item => item.value).join(" ").replace(/\s+/g, " ").trim();
/** @param {MarkupNode[]} nodes @param {string} name */
const find = (nodes, name) => nodes.find(node => attr(node, name) !== undefined);
/** @param {string} path */
const load = path => { assert.ok(existsSync(path), "required bilingual page is missing"); return walk(parse(readFileSync(path, "utf8"))); };
/** @param {MarkupNode} node */
const links = node => walk(node).filter(item => item.tagName === "a").map(item => [text(item), attr(item,"href")]);
/** @param {MarkupNode} node */
const trustpilotLink = node => node.tagName === "a" && attr(node, "class")?.split(/\s+/).includes("trustpilot-link");
/** @param {MarkupNode} node */
const loadsTrustpilot = node => {
  const imageCandidates = attr(node, "srcset")?.split(",").map(entry => entry.trim().split(/\s+/)[0]) ?? [];
  const targets = [attr(node, "src"), attr(node, "data-src"), ...imageCandidates];
  return targets.some(target => {
    if (!target) return false;
    const { hostname } = new URL(target, "https://devantler.tech");
    return hostname === "trustpilot.com" || hostname.endsWith(".trustpilot.com");
  });
};
/** @param {string} dir @returns {string[]} */
const files = dir => readdirSync(dir, {withFileTypes:true}).flatMap(entry => entry.isDirectory() ? files(join(dir,entry.name)) : [join(dir,entry.name)]);
/** The portal's privacy section is released separately from the rest of the notice. */
const portalPrivacy = process.env.FEATURE_PORTAL_PRIVACY === "true";
const paceOffer = process.env.FEATURE_OFFER_COPY === "true";
/** The portal's plain text for a published agreement, as server/internal/webapp/order_terms.go documentText reads it.
 * Words split on /\s+/u like Go's strings.Fields. The two differ only for U+0085 (a space to Go) and U+FEFF
 * (a space to JavaScript); both are control or format characters, which make the document invalid in either reader.
 * @param {MarkupNode} root @returns {{text:string,valid:boolean}} */
const portalText = root => {
  let out = "", valid = true;
  /** @param {MarkupNode} node @param {MarkupNode|undefined} parent */
  const visit = (node, parent) => {
    if (node.nodeName === "#text") {
      if (/[^\P{Cc}\n\r\t]|\p{Cf}/u.test(node.value ?? "")) valid = false;
      out += " " + (node.value ?? "").split(/\s+/u).filter(Boolean).join(" ") + " ";
      return;
    }
    if (["script","style","iframe","object","embed","form","input","button"].includes(node.tagName ?? "")) { valid = false; return; }
    // A span is a line of its own only directly inside <address>, as in the Go reader.
    const block = ["h1","h2","h3","p","li","br","address"].includes(node.tagName ?? "") || (node.tagName === "span" && parent?.tagName === "address");
    if (block) out += "\n";
    for (const child of node.childNodes ?? []) visit(child, node);
    const href = node.tagName === "a" ? attr(node,"href") : undefined;
    if (href !== undefined) out += " (" + (/^\/(?!\/)/u.test(href) ? "https://devantler.tech" : "") + href + ") ";
    if (block) out += "\n";
  };
  visit(root, undefined);
  return { text: out.split("\n").map(line => line.trim()).filter(Boolean).join("\n\n"), valid };
};
/** The published phone number, or "" until the business adds one to company.json. */
const companyPhone = JSON.parse(readFileSync(new URL("../../src/data/company.json", import.meta.url), "utf8")).phone?.trim() ?? "";

/** Validate inline text exactly as the rendered paragraph joins its text nodes.
 * @param {string} candidate @param {string} locale
 */
export function assertMonthlyVATSpacing(candidate, locale) {
  const nodes = load(join(candidate, locale === "da" ? "da/index.html" : "index.html"));
  const prices = nodes.filter(node => node.tagName === "p" && attr(node,"class")?.split(/\s+/).includes("hosting-price"));
  assert.equal(prices.length, 3, "all monthly prices remain visible");
  for (const price of prices) {
    const inlineText = walk(price).filter(node => node.nodeName === "#text").map(node => node.value).join("");
    assert.match(inlineText, locale === "da" ? /\/ måned\s+inkl[.] moms/ : /\/ month\s+incl[.] VAT/,
      "monthly period and VAT label must remain separate words");
  }
}

/** Validate real generated artifacts against literal public facts and private-input boundaries.
 * @param {string} candidate
 * @param {{identity:boolean,projectInquiry?:boolean,scope:boolean,template:boolean,address:string}} options
 */
export function assertCompanyOutput(candidate, {identity, projectInquiry = false, scope, template, address}) {
  for (const locale of ["en", "da"]) assertMonthlyVATSpacing(candidate, locale);
  const expectedAddress = template ? ["__BUSINESS_ADDRESS_LINE_1__", "__BUSINESS_ADDRESS_LINE_2__"] : address.split("\n");
  const companyPages = new Set([join(candidate,"company/index.html"),join(candidate,"da/company/index.html")]);
  for (const [prefix,locale] of [["","en"],["da/","da"]]) {
    for (const route of ["", "about/", "projects/"]) {
      const path = `${prefix}${route}index.html`;
      const actual = load(join(candidate,path));
      const footer = find(actual,"data-business-footer");
      assert.ok(footer, "real shared business footer is required");
      assert.equal(links(footer).some(([label, href]) =>
        label === (locale === "da" ? "Meld et problem" : "Report a problem") &&
        href === `https://portal.devantler.tech/report-a-problem?lang=${locale}`), identity);
      for (const suffix of ["about/","projects/","#contact"]) assert.ok(links(footer).some(([,href])=>href===`/${prefix}${suffix}`), "localized footer journey is missing");


      if (identity) {
        assert.ok(text(footer).includes(locale === 'da' ? 'Enkeltmandsvirksomhed' : 'Sole proprietorship'), 'current ordinary registration is independently required');
        assert.doesNotMatch(text(footer), /PMV|personally owned small business|personligt ejet mindre virksomhed/i, 'current footer cannot retain PMV wording');
      }
      assert.equal(walk(footer).some(node => attr(node,"href") === `/${prefix}company/`),identity);
      for (const kind of ["privacy/","terms/"]) assert.equal(links(footer).some(([,href]) => href === `/${prefix}${kind}`),identity,"privacy and terms footer links follow company identity");
      assert.equal(actual.some(node => attr(node,"href") === "mailto:ned@devantler.tech"),identity);
      assert.equal(!!find(actual,"data-customer-scope"),scope);
      for (const language of ["en","da","x-default"]) assert.ok(actual.some(node => attr(node,"hreflang") === language && attr(node,"href") === `https://devantler.tech/${language === "da" ? "da/" : ""}${route}`), "canonical language alternative is local and complete");
      assert.ok(actual.some(node => attr(node,"rel") === "canonical" && attr(node,"href") === `https://devantler.tech/${prefix}${route}`));
      assert.ok(actual.some(node => node.tagName === "html" && attr(node,"lang") === locale));
      const profileLinks = walk(footer).filter(trustpilotLink);
      assert.equal(profileLinks.length, Number(identity), "the profile link follows the company release");
      assert.ok(!actual.some(loadsTrustpilot), "the page makes no Trustpilot subresource requests");
      assert.ok(!find(actual, "data-review-consent"), "the direct link needs no review consent banner");
      if (identity) {
        const [directLink] = profileLinks;
        assert.equal(attr(directLink, "hidden"), undefined, "the link is visible by default");
        assert.equal(attr(directLink, "href"), "https://www.trustpilot.com/review/devantler.tech");
        assert.equal(attr(directLink, "rel"), "noreferrer");
        assert.equal(text(directLink).replace(/\s*↗$/, ""), locale === "da" ? "Anmeldelser på Trustpilot" : "Reviews on Trustpilot");
      }
      if (route === "about/") {
        const background = actual.find(node => attr(node, "aria-labelledby") === "background-title");
        assert.ok(background, "About has a background section");
        const description = walk(background).find(node => node.tagName === "p");
        assert.ok(description, "About describes the background");
        assert.ok(links(description).some(([label, href]) =>
          label.length > 0 && href === `/${prefix}projects/`),
        "the public projects mentioned in the About text link to Projects in the same language");
        const backgroundLinks = links(background);
        assert.ok(backgroundLinks.some(([, href]) => href === "/pdfs/nikolai-emil-damm-cv.pdf")
          && backgroundLinks.some(([, href]) => href === "/blog/"), "the About background keeps the CV and Journal links");
      }
      if (route === "") {
        const contact = actual.find(node => attr(node,"id") === "contact");
        assert.ok(contact);
        assert.ok(!walk(contact).some(trustpilotLink), "the contact section keeps its contact actions together");
        const contactLinks = links(contact).map(([,href]) => href);
        const email = contactLinks.find(href => href?.startsWith("mailto:"));
        const draftEnabled = identity && projectInquiry;
        assert.equal(Boolean(email), identity, "the project email follows company identity");
        assert.ok(contactLinks.some(href => href === "https://www.linkedin.com/in/nikolai-emil-damm-14a786150/"), "the LinkedIn route remains available");
        const contactAddress = walk(contact).find(node => attr(node, "class")?.split(/\s+/).includes("contact-address"));
        assert.equal(contactAddress && text(contactAddress), draftEnabled ? "ned@devantler.tech" : undefined, "the visible company address follows the project inquiry setting");
        if (email && draftEnabled) {
          const draft = new URL(email);
          assert.equal(draft.pathname, "ned@devantler.tech", "the draft targets the company inbox");
          assert.equal(draft.searchParams.get("subject"), locale === "da" ? "Projektforespørgsel – Devantler Tech" : "Project inquiry – Devantler Tech");
          assert.deepEqual(draft.searchParams.get("body")?.split("\r\n\r\n"), locale === "da"
            ? ["Hej Nikolai,", "Det vil jeg gerne bygge eller gøre lettere", "Min tidsplan og mit budget, hvis jeg kender dem"]
            : ["Hi Nikolai,", "What I’d like to build or make easier", "My timing and budget, if known"]);
        } else if (email) {
          assert.equal(email, "mailto:ned@devantler.tech", "the published contact action is unchanged with the new draft off");
        }


        /** @param {MarkupNode[]} nodes */
        const offers = nodes => nodes.filter(node => attr(node,"data-offer") !== undefined).map(node => [attr(node,"data-offer"),attr(node,"data-setup"),attr(node,"data-monthly"),text(node)]);

        assert.deepEqual(offers(actual).map(item => item.slice(0,3)),[["website","6000","300"],["app","15000","800"],["service","9500","500"],["other",undefined,undefined]]);
        assert.deepEqual(actual.filter(node => attr(node,"data-launch-setup") !== undefined).map(node => attr(node,"data-launch-setup")),launchOffered() ? ["4500","11250","7125"] : [],"each offer shows its launch price while the offer runs");
        const launchOffer = find(actual,"data-launch-offer");
        if (launchOffered()) assert.ok(launchOffer && text(launchOffer).includes(locale === "da" ? "De første 50 kunder" : "the first 50 customers"),"the launch offer states its limit");
        else assert.equal(launchOffer, undefined, "an ended offer leaves the page");
      }
    }
    for (const kind of ["privacy","terms"]) {
      const legalPath = join(candidate,`${prefix}${kind}/index.html`);
      if (!identity) { assert.equal(existsSync(legalPath),false,`disabled ${kind} route must be absent, not merely empty`); continue; }
      const page = load(legalPath), main = find(page,"data-legal-page");
      assert.ok(main && attr(main,"data-legal-page") === kind,`${kind} page renders its legal content`);
      assert.ok(page.some(node => node.tagName === "html" && attr(node,"lang") === locale));
      assert.ok(page.some(node => attr(node,"rel") === "canonical" && attr(node,"href") === `https://devantler.tech/${prefix}${kind}/`));
      for (const language of ["en","da","x-default"]) assert.ok(page.some(node => attr(node,"hreflang") === language && attr(node,"href") === `https://devantler.tech/${language === "da" ? "da/" : ""}${kind}/`));
      for (const fact of ["46830385","ned@devantler.tech"]) assert.ok(text(main).includes(fact),`${kind} page names the registered business`);
      if (kind === "terms") assert.ok(companyPhone ? text(main).includes(companyPhone) : !/Phone:|Telefon:/.test(text(main)), "terms name the phone number exactly when one is set");
      assert.ok(links(main).some(([,href]) => href === `/${prefix}company/`),`${kind} page links to the postal address instead of copying it`);
      const required = kind === "privacy"
        ? (locale === "da" ? ["Datatilsynet","seks måneder","fem år","cookies"] : ["Datatilsynet","six months","five years","cookies"])
        : (locale === "da" ? ["14 dage","Standardfortrydelsesformular","Nævnenes Hus","købeloven"] : ["14 days","Withdrawal form","Nævnenes Hus","Sale of Goods Act"]);
      for (const phrase of required) assert.ok(text(main).includes(phrase),`${kind} page is missing: ${phrase}`);
      if (kind === "terms") {
        const earlyStartTerms = locale === "da"
          ? ["særskilt afkrydsningsfelt", "anmode udtrykkeligt", "arbejdet begynder inden fristens udløb",
            "fortrydelsesretten ophører, hvis jeg har udført arbejdet helt inden da"]
          : ["expressly request", "separate checkbox",
            "your right to withdraw ends if I fully complete the work before the withdrawal period expires"];
        assert.ok(
          walk(main).some(node => node.tagName === "p" && earlyStartTerms.every(phrase => text(node).includes(phrase))),
          `${locale} terms explain the separate express request and when withdrawal ends`,
        );
        assert.ok(
          text(main).includes(locale === "da" ? "Jeg tager ikke imod projektbestillinger, der venter, til fortrydelsesfristen er udløbet." : "I do not take project orders that wait for the withdrawal period to end."),
          `${locale} terms refuse orders that wait for the withdrawal period to end`,
        );
        const [publishedNotice, paceNotice] = locale === "da"
          ? ["en måneds varsel", "Den månedlige betaling ophører efter den faktureringsmåned, hvor du opsiger."]
          : ["one month’s notice", "Monthly billing ends after the billing month in which you cancel."];
        assert.equal(attr(main, "data-offer-profile"), paceOffer ? "pace" : undefined, `${locale} terms use the selected offer`);
        assert.equal(text(main).includes(publishedNotice), !paceOffer, `${locale} terms must use the correct hosting notice`);
        assert.equal(text(main).includes(paceNotice), paceOffer, `${locale} terms must use the correct Pace notice`);
      }
      // List items carry the withdrawal form and the recipients; headings alone must not satisfy them.
      const items = walk(main).filter(node => node.tagName === "li").map(text);
      const listed = kind === "privacy"
        ? ["Numina","Stripe","Cloudflare","Anthropic Ireland, Limited","OpenAI Ireland Limited"]
        : (locale === "da" ? ["Forbrugerens underskrift","Bestilt den (*)/modtaget den (*)"] : ["Signature of consumer(s)","Ordered on (*)/received on (*)"]);
      for (const phrase of listed) assert.ok(items.some(item => item.includes(phrase)),`${kind} list is missing: ${phrase}`);
      if (kind === "privacy") {
        const sections = walk(main).filter(node => node.tagName === "section");
        /** @param {string} title */
        const withHeading = (title) => sections.find(section =>
          section.childNodes?.some(node => node.tagName === "h2" && text(node) === title));
        // The hosted-project processors go out with the revised offer and name their own providers, GitHub included.
        const hosted = withHeading(locale === "da" ? "Projekter, jeg hoster" : "Projects I host");
        assert.equal(!!hosted, paceOffer, `${locale} hosted-project processors follow FEATURE_OFFER_COPY`);
        if (hosted) for (const { name } of hostedProcessors) assert.ok(text(hosted).includes(name), `${locale} hosted section names ${name}`);
        const hostedNodes = new Set(hosted ? walk(hosted) : []);
        const ownText = walk(main).filter(node => node.nodeName === "#text" && !hostedNodes.has(node)).map(node => node.value).join(" ").replace(/\s+/g, " ");
        // The AI services read the technical logs of this website and the portal too, so the notice names them outside the hosted-project list.
        for (const name of ["Anthropic Ireland, Limited", "OpenAI Ireland Limited"]) assert.ok(ownText.includes(name), `${locale} privacy notice names ${name} as a recipient`);
        for (const phrase of ["accounts.devantler.tech", "GitHub"]) {
          assert.equal(ownText.includes(phrase), portalPrivacy, `portal privacy text follows FEATURE_PORTAL_PRIVACY: ${phrase}`);
        }
        const portal = withHeading(locale === "da" ? "Kundeportalen" : "The customer portal");
        assert.equal(!!portal, portalPrivacy, `${locale} portal retention follows FEATURE_PORTAL_PRIVACY`);
        const backupPeriod = locale === "da" ? "30 dage" : "30 days";
        if (portal) assert.ok(text(portal).includes(backupPeriod), `${locale} portal backup retention is visible`);
        const reports = withHeading(locale === "da" ? "Når du melder et problem" : "When you report a problem");
        assert.ok(reports, `${locale} public reports have their own notice`);
        for (const period of [locale === "da" ? "90 dage" : "90 days", backupPeriod]) {
          assert.ok(text(reports).includes(period), `${locale} public reports disclose ${period}`);
        }
      }
    }
    const agreementPath = join(candidate,`${prefix}processing-agreement/index.html`);
    if (!identity || !paceOffer) {
      assert.equal(existsSync(agreementPath),false,"the unreleased processing agreement must be absent, not merely empty");
      if (identity) {
        const privacy = find(load(join(candidate,`${prefix}privacy/index.html`)),"data-legal-page");
        assert.ok(privacy && !links(privacy).some(([,href]) => href?.includes("processing-agreement")),"privacy notice cannot link an absent agreement");
      }
    } else {
      const page = load(agreementPath);
      const marked = page.filter(node => attr(node,"data-processing-agreement") !== undefined);
      assert.equal(marked.length,1,"exactly one element carries the processing agreement version");
      const [main] = marked;
      assert.equal(main.tagName,"main","the processing agreement version is on <main>");
      assert.equal(attr(main,"data-processing-agreement"),processingAgreementVersion,`${locale} agreement carries the approved version`);
      assert.equal(attr(main,"data-legal-page"),undefined,"the agreement is not read as terms");
      assert.ok(page.some(node => node.tagName === "html" && attr(node,"lang") === locale));
      assert.ok(page.some(node => attr(node,"rel") === "canonical" && attr(node,"href") === `https://devantler.tech/${prefix}processing-agreement/`));
      for (const language of ["en","da","x-default"]) assert.ok(page.some(node => attr(node,"hreflang") === language && attr(node,"href") === `https://devantler.tech/${language === "da" ? "da/" : ""}processing-agreement/`));
      const extracted = portalText(main);
      assert.ok(extracted.valid,`${locale} agreement holds content the portal refuses`);
      assert.ok(Buffer.byteLength(extracted.text,"utf8") <= 65536,`${locale} agreement exceeds the portal limit`);
      assert.ok(Buffer.byteLength(extracted.text,"utf8") > 8000,`${locale} agreement rendered without its text`);
      const stored = createHash("sha256").update(extracted.text).digest("hex");
      assert.equal(stored,processingAgreementPortalDigests[processingAgreementVersion]?.[/** @type {"en"|"da"} */ (locale)],
        `the ${locale} text the portal stores changed: give the agreement a new version and record its digest ${stored}`);
      for (const phrase of locale === "da" ? ["Databehandleraftale for hosting","46830385","senest 48 timer","30 dages varsel","uden for EU","De kan læse tekniske logs","Anthropic Ireland, Limited","OpenAI Ireland Limited","Amazon Web Services"]
        : ["Data processing agreement for hosting","46830385","at the latest 48 hours","30 days’ notice","outside the EU","They can read technical logs","Anthropic Ireland, Limited","OpenAI Ireland Limited","Amazon Web Services"]) {
        assert.ok(extracted.text.includes(phrase),`${locale} agreement is missing: ${phrase}`);
      }
      assert.doesNotMatch(extracted.text,/24 hours|24 timer|\[|Claude|Codex|\bGPT|Slack/i,`${locale} agreement keeps a withdrawn deadline, a draft bracket, an AI product name or Slack`);
      const privacy = find(load(join(candidate,`${prefix}privacy/index.html`)),"data-legal-page");
      assert.ok(privacy && links(privacy).some(([,href]) => href === `/${prefix}processing-agreement/`),"privacy notice links the agreement in the same language");
    }
    const path = join(candidate,`${prefix}company/index.html`);
    if (!identity) { assert.equal(existsSync(path),false,"disabled company route must be absent, not merely empty"); continue; }
    const actual = load(path);
    const disclosure = find(actual,"data-company-disclosure");
    assert.ok(disclosure,"complete registered facts and escaped address disclosure is required");

    const registration = locale === 'da' ? 'Enkeltmandsvirksomhed' : 'Sole proprietorship';
    for (const fact of ["Devantler Tech","46830385",registration,"Nikolai Emil Damm","ned@devantler.tech"]) assert.ok(text(disclosure).includes(fact),"registered company fact is missing");
    assert.equal(!!find(actual,"data-company-phone"), companyPhone !== "", "company page shows the phone number exactly when one is set");
    if (companyPhone) assert.ok(text(disclosure).includes(companyPhone), "company page shows the published phone number");
    {
      const document = actual.find(node => node.tagName === 'html');
      assert.ok(document, 'current disclosure has a document element');
      assert.doesNotMatch(text(document), /PMV|personally owned small business|personligt ejet mindre virksomhed/i, 'current disclosure and serialized facts cannot retain PMV wording');
    }
    const addressNode = find(actual,"data-company-address");
    assert.ok(addressNode && attr(addressNode,"data-pagefind-ignore") !== undefined,"required address stays out of search");
    assert.ok(JSON.stringify((addressNode.childNodes ?? []).filter(node => node.tagName).map(node => text(node))) === JSON.stringify(expectedAddress),"both address lines render as escaped text");
    assert.ok(walk(addressNode).every(node => !node.tagName || ["address","span"].includes(node.tagName)),"address cannot inject markup");
    assert.ok(actual.some(node => attr(node,"rel") === "canonical" && attr(node,"href") === `https://devantler.tech/${prefix}company/`));
    for (const language of ["en","da","x-default"]) assert.ok(actual.some(node => attr(node,"hreflang") === language && attr(node,"href") === `https://devantler.tech/${language === "da" ? "da/" : ""}company/`));
  }
  // Supporting frames participate too, not only the six top-level pages.
  for (const route of ["blog/index.html", "blog/welcome/index.html", "blog/tags/kubernetes/index.html"]) {
    const nodes = load(join(candidate,route)), footer = find(nodes,"data-business-footer");
    assert.ok(footer,"supporting page retains the business footer");
    assert.equal(links(footer).some(([,href]) => href === "/company/"),identity);
    for (const kind of ["/privacy/","/terms/"]) assert.equal(links(footer).some(([,href]) => href === kind),identity,"supporting footer links the privacy notice and terms");
    if (identity) {
      assert.ok(text(footer).includes('Sole proprietorship'), 'supporting footer independently identifies the ordinary business');
      assert.doesNotMatch(text(footer), /\bPMV\b/i);
    }
  }
  for (const file of files(candidate)) {
    const bytes = readFileSync(file);
    // Consumer law needs the phone only before an agreement: on the company page and the terms.
    if (companyPhone) assert.ok(!bytes.includes(Buffer.from(companyPhone)) || /^(?:da\/)?(?:company|terms)\/(?:index\.html|__data\.json)$/.test(file.slice(candidate.length + 1)), `phone number leaked into ${file.slice(candidate.length + 1)}`);
    for (const needle of ["company-address-fixture-187", "1234 Exampletown"]) {
      assert.ok(!bytes.includes(Buffer.from(needle)) || (identity && !template && companyPages.has(file)), "address leaked outside the two disclosure HTML pages");
    }
    assert.ok(!bytes.includes(Buffer.from("__BUSINESS_ADDRESS_LINE_")) || (identity && template && companyPages.has(file)),"template address leaked into unrelated output");
    if (file.endsWith(".html") && !companyPages.has(file)) assert.ok(!find(walk(parse(bytes.toString())),"data-company-address"),"address marker leaked into unrelated route");
  }
}
