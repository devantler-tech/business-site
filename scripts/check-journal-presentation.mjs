import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { parse } from "parse5";
import { isDanish, readingPaths } from "../src/data/journal-reading.mjs";
import { danishListPaths, journalPaths } from "../src/data/journal.mjs";

const root=process.argv[2]??"dist";
const walk=node=>[node,...(node.childNodes??[]).flatMap(walk)];
const attr=(node,name)=>node?.attrs?.find(item=>item.name===name)?.value;
const hasClass=(node,name)=>(attr(node,"class")??"").split(/\s+/).includes(name);
for(const path of [...journalPaths(),...readingPaths()]) {
  const html=readFileSync(join(root,path,"index.html"),"utf8");
  const nodes=walk(parse(html));
  assert.equal(nodes.filter(node=>node.tagName==="h1").length,1, path+": one page heading");
  const feed=isDanish(path)?"/da/blog/rss.xml":"/blog/rss.xml";
  assert.ok(nodes.some(node=>node.tagName==="a"&&attr(node,"href")===feed), path+": visible RSS journey");
  assert.ok(nodes.some(node=>attr(node,"data-business-footer")!==undefined), path+": shared business frame");
  const cards=nodes.filter(node=>hasClass(node,"sl-blog-preview"));
  if(readingPaths().includes(path)) {
    assert.equal(cards.length,0,path+": reading prose is not an archive card");
    assert.ok(nodes.some(node=>hasClass(node,"sl-markdown-content")),path+": complete article body");
    assert.ok(nodes.some(node=>node.tagName==="article"),path+": native reading article");
    if(path==="/blog/macos-as-a-developer-machine/") {
      for(const [id,heading,title] of [
        ["remote-development","h4","Remote Development Extensions"],
        ["remote-development-1","h2","Remote Development Workflow"]
      ]) {
        const targets=nodes.filter(node=>attr(node,"id")===id);
        assert.equal(targets.length,1,`#${id}: one historical bookmark target`);
        assert.equal(targets[0].parentNode?.tagName,heading,`#${id}: original heading level`);
        assert.equal(targets[0].childNodes.map(node=>node.value).join(""),title,`#${id}: original section`);
      }
    }
  } else {
    assert.ok(cards.length>0,path+": complete story archive");
    assert.ok(nodes.some(node=>node.tagName==="details"&&hasClass(node,"browse")),path+": native browse disclosure");
    assert.equal(nodes.filter(node=>hasClass(node,"browse-group")).length,2,path+": recent posts and topic choices");
    if(path==="/blog/") assert.equal(cards.length,5,"first archive page retains five stories");
  }
  const translated=isDanish(path)||[...danishListPaths(),...readingPaths()].includes(`/da${path}`);
  assert.equal(html.includes("/da/blog/"),translated,path+": only a page with a Danish version names one");
  assert.ok(!html.includes("sveltekit.start"),path+": reading without application hydration");
}
console.log("Journal: complete Svelte archives, reading surfaces, native browsing and shared business frame verified.");
