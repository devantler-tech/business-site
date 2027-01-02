import assert from "node:assert/strict";
import { readingPaths } from "../../src/data/journal-reading.mjs";
import { artifact, assertDiscovery } from "./discovery-output.mjs";

// cspell:words llms
const healthy=artifact("web/build"), baseline=artifact(".generated/content");
assertDiscovery(healthy,baseline);
/** @param {Map<string,Buffer>} files @param {string} path @param {string|RegExp} before @param {string} after */
const replace = (files,path,before,after) => {
  const original=files.get(path); assert.ok(original);
  const changed=Buffer.from(original.toString().replace(before,after));
  assert.notDeepEqual(changed,original,"control must reach the actual artifact"); files.set(path,changed);
};
const card = (/** @type {string} */ locale) => [...healthy.keys()].find(path => new RegExp(`^_app/immutable/assets/share-${locale}\\..*\\.jpeg$`).test(path));
const english = card("en"), danish = card("da");
assert.ok(english && danish,"both real sharing cards required for the independent dependency controls");
const articles = readingPaths();
const englishOnlyArticle = articles.find(path => path.startsWith("/blog/") && !articles.includes(`/da${path}`));
assert.ok(englishOnlyArticle,"an English-only Journal article is required for the locale control");
const shareAlternate = /<meta property="og:locale:alternate" content="[^"]+"[^>]*>/;
const alternateFinding = /Public discovery alternate share locale/;
/** @type {[string,(files:Map<string,Buffer>)=>void,RegExp?][]} */
const controls = [
  ["missing CV",files => { files.delete("pdfs/nikolai-emil-damm-cv.pdf"); }],
  ["wrong but valid PDF",files => { files.set("pdfs/nikolai-emil-damm-cv.pdf",/** @type {Buffer} */ (healthy.get("pdfs/thesis.pdf"))); }],
  ["lost native CV download",files => replace(files,"about/index.html",/ download(?:="")?/,"")],
  ["lost Danish CV download beside healthy English",files => replace(files,"da/about/index.html",/ download(?:="")?/,"")],
  ["missing thesis beside healthy CV",files => { files.delete("pdfs/thesis.pdf"); }],
  ["missing favicon",files => { files.delete("favicon.png"); }],
  ["missing sharing dependency",files => { files.delete(english); }],
  ["English card on Danish pages",files => replace(files,"da/about/index.html",danish,english)],
  ["missing robots",files => { files.delete("robots.txt"); }],
  ["missing service index",files => { files.delete("llms.txt"); }],
  ["unlisted service index destination",files => replace(files,"llms.txt","https://devantler.tech/)","https://devantler.tech/portal/)")],
  ["missing sitemap index",files => { files.delete("sitemap-index.xml"); }],
  ["missing canonical member",files => replace(files,"sitemap-0.xml","<url><loc>https://devantler.tech/about/</loc></url>","")],
  ["repeated description",files => replace(files,"da/about/index.html",/<meta name="description" content="[^"]*"/,/<meta name="description" content="[^"]*"/.exec(String(files.get("about/index.html")))?.[0] ?? "")],
  ["stale membership",files => replace(files,"sitemap-0.xml","https://devantler.tech/about/","https://devantler.tech/not-admitted/")],
  ["duplicate redirect member",files => replace(files,"sitemap-0.xml","</urlset>","<url><loc>https://devantler.tech/templates/gitops-tenant-template/</loc></url></urlset>")],
  ["missing real HTML",files => { files.delete("about/index.html"); }],
  ["incorrect Danish locale",files => replace(files,"da/about/index.html",'property="og:locale" content="da_DK"','property="og:locale" content="en_GB"')],
  ["missing homepage share alternate",files => replace(files,"index.html",shareAlternate,""),alternateFinding],
  ["incorrect Danish homepage share alternate",files => replace(files,"da/index.html",shareAlternate,'<meta property="og:locale:alternate" content="da_DK">'),alternateFinding],
  ["duplicate homepage share alternate",files => replace(files,"index.html","</head>",'<meta property="og:locale:alternate" content="da_DK"></head>'),alternateFinding],
  ["Danish share alternate on an English-only article",files => replace(files,`${englishOnlyArticle.slice(1)}index.html`,"</head>",'<meta property="og:locale:alternate" content="da_DK"></head>'),alternateFinding],
  ["incorrect canonical",files => replace(files,"da/about/index.html",'rel="canonical" href="https://devantler.tech/da/about/"','rel="canonical" href="https://devantler.tech/about/"')],
  ["incorrect language alternative",files => replace(files,"da/about/index.html",'hreflang="da"','hreflang="sv"')],
  ["broken social image",files => replace(files,"about/index.html",/property="og:image" content="[^"]+"/,'property="og:image" content="https://devantler.tech/missing.webp"')],
  ["duplicate social description",files => replace(files,"about/index.html","</head>",'<meta property="og:description" content="duplicate"></head>')],
  ...(healthy.has("websites/index.html") ? /** @type {typeof controls} */ ([
    ["general picture on a service page",files => replace(files,"websites/index.html",/share-websites-en\.[^".]+\.jpeg/,english.split("/").at(-1) ?? "")],
    ["service heading that its picture doesn't show",files => replace(files,"da/websites/index.html",/<h1([^>]*)>[^<]*/,"<h1$1>Another heading")],
    ["service picture without a description",files => replace(files,"websites/index.html",/property="og:image:alt" content="[^"]+"/,'property="og:image:alt" content="Devantler Tech"')],
  ]) : []),
  ["publisher configuration leaked",files => { files.set("CNAME",Buffer.from("devantler.tech")); }],
];
for (const [name,mutate,finding = /Public discovery/] of controls) {
  const files=new Map(healthy);
  mutate(files);
  assert.throws(() => assertDiscovery(files,baseline),finding,`reject ${name}`);
  console.log(`Rejected real public artifact control: ${name}`);
}
assertDiscovery(healthy,baseline);
