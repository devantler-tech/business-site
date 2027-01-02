import assert from "node:assert/strict";
import {readFileSync,readdirSync,existsSync,renameSync} from "node:fs";
import {createHash} from "node:crypto";
import {parse} from "parse5";
import {XMLParser, XMLValidator} from "fast-xml-parser";
import {all,attr} from "./markup.mjs";
import {danishListPaths, danishPosts, readJournal, journalPaths} from "../../src/data/journal.mjs";
import {isDanish, readingPaths} from "../../src/data/journal-reading.mjs";
import {assertFeedParity,validateJournalFeed,feedAssetPaths} from "../../src/data/journal-feed.mjs";

const candidate = new URL("../build/",import.meta.url);
const published = new URL("../../.generated/content/",import.meta.url);
const feedPath = "blog/rss.xml";
const enabled = process.argv[2] === "enabled";
assert.ok(enabled || process.argv[2] === "disabled","declare enabled or disabled feed");
if (!enabled) {
  assert.ok(!existsSync(new URL(feedPath,candidate)),"disabled candidate feed is absent");
  const assets = new URL("_astro/",candidate);
  assert.ok(!existsSync(assets) || readdirSync(assets).length === 0,"disabled feed image assets are absent");
  console.log("Svelte feed: XML and dependent image assets absent");
} else {
  const posts = readJournal();
  const baseline = readFileSync(new URL(feedPath,published),"utf8");
  const xml = readFileSync(new URL(feedPath,candidate),"utf8");
  const check = (/** @type {string} */ value) => assertFeedParity(value,baseline,posts);
  check(xml);
  assert.equal(xml, baseline, "the English feed retains the reference bytes");
  /** @type {[string,(value:string)=>string][]} */
  const mutations = [
    ["missing item",value => value.replace(/<item>[\s\S]*?<\/item>/,"")],
    ["changed GUID",value => value.replace(/(<guid\b[^>]*>)/,"$1changed")],
    ["changed date",value => value.replace(/<pubDate>[^<]+<\/pubDate>/,"<pubDate>Thu, 01 Jan 1970 00:00:00 GMT</pubDate>")],
    ["lost full content",value => value.replace(/<content:encoded>[\s\S]*?<\/content:encoded>/,"<content:encoded>Excerpt only</content:encoded>")],
    ["wrong canonical destination",value => value.replace('href="https://devantler.tech/blog/rss.xml"','href="https://example.com/rss.xml"')],
    ["malformed XML",value => value.replace("</channel>","")],
  ];
  for (const [name,mutate] of mutations) {
    const changed = mutate(xml);
    assert.notEqual(changed,xml,`mutation must reach actual output: ${name}`);
    assert.throws(() => check(changed),/Journal feed/,`reject ${name}`);
  }
  const paths = feedAssetPaths(validateJournalFeed(xml,posts));
  assert.ok(paths.length > 1,"actual feed contains independent image dependencies");
  const digest = (/** @type {Buffer} */ value) => createHash("sha256").update(value).digest("hex");
  const checkAssets = () => {
    for (const path of paths) assert.equal(digest(readFileSync(new URL(path,candidate))),digest(readFileSync(new URL(path,published))),"every feed image and responsive variant retains actual bytes");
  };
  checkAssets();
  const file = new URL(paths[1],candidate);
  const held = new URL(`${paths[1]}.negative-control`,candidate);
  assert.ok(!existsSync(held));
  renameSync(file,held);
  try { assert.throws(checkAssets,/ENOENT/,"missing later image beside healthy images fails"); }
  finally { renameSync(held,file); }
  checkAssets();
  const danishItems = danishPosts();
  const danishFeed = new URL("da/blog/rss.xml", candidate);
  if (danishItems.length) {
    const danishXml = readFileSync(danishFeed, "utf8");
    assert.equal(XMLValidator.validate(danishXml), true, "valid Danish RSS XML");
    /** @type {{language: string, item: {title: string, link: string, guid: string}[]}} */
    const channel = new XMLParser({isArray: name => name === "item"}).parse(danishXml).rss.channel;
    assert.equal(channel.language, "da");
    assert.deepEqual(channel.item.map(item => [item.title, item.link, item.guid]),
      danishItems.map(post => [post.title, post.href, post.href]), "only currently visible Danish articles, with canonical item IDs");
  } else {
    assert.ok(!existsSync(danishFeed), "the Danish feed waits for the first public Danish article");
  }
  const homepageTitles = new Map([
    ["/","Devantler Tech Journal"],
    ["/da/",`Devantler Tech Journal (${danishItems.length ? "dansk" : "engelsk"})`],
  ]);
  for (const path of [...homepageTitles.keys(),...journalPaths(),...danishListPaths(),...readingPaths()]) {
    const elements = all(parse(readFileSync(new URL(`${path.slice(1)}index.html`,candidate),"utf8")));
    const discovery = elements.filter(node => node.tagName === "link" && attr(node,"rel") === "alternate" && attr(node,"type") === "application/rss+xml");
    assert.equal(discovery.length,1,`${path} has one feed discovery link`);
    assert.equal(discovery[0].parentNode?.tagName,"head",`${path} advertises the feed in its head`);
    const localizedFeed = isDanish(path) && danishItems.length ? "/da/blog/rss.xml" : "/blog/rss.xml";
    assert.equal(attr(discovery[0],"href"),localizedFeed,`${path} advertises the right local feed`);
    const title = homepageTitles.get(path);
    if (title) assert.equal(attr(discovery[0],"title"),title,`${path} labels the feed`);
    else assert.ok(elements.some(node => node.tagName === "a" && attr(node,"href") === localizedFeed),`${path} links to the right local feed`);
  }
  console.log(`Svelte feed: ${posts.length} complete actual items, ${paths.length} image variants, discovery and seven actual rejection controls verified`);
}
