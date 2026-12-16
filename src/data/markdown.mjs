import assert from "node:assert/strict";
import { markdownToHast, defineMdastPlugin } from "satteri";
import GithubSlugger from "github-slugger";
import { ExpressiveCode, loadShikiTheme } from "expressive-code";
import { toHtml } from "hast-util-to-html";

const code = new ExpressiveCode({themes:await Promise.all([loadShikiTheme("github-dark"),loadShikiTheme("github-light")]), themeCssSelector:theme => `[data-theme="${theme.type}"]`});
const elements = new Set("a p h1 h2 h3 h4 h5 h6 em strong del s b i u code pre blockquote ul ol li table thead tbody tfoot tr th td caption img br hr div span section aside details summary sup sub kbd samp mark abbr time figure figcaption".split(" "));
/** @param {any} node @returns {string} */
const text = node => node.type === "text" ? node.value : (node.children ?? []).map(text).join("");
/** @param {unknown} value */
export const escapeHtml = value => String(value).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");

/** Note kinds and their default titles. GitHub alerts (`> [!NOTE]`) use the first five;
 * `:::name` blocks also accept `danger`. */
const notes = /** @type {Record<string,string>} */ ({note:"Note",tip:"Tip",important:"Important",warning:"Warning",caution:"Caution",danger:"Danger"});
const githubAlert = /^\[!(note|tip|important|warning|caution)\]\s*/i;
/** @param {any} node @param {{source:string}} ctx */
const literal = (node, ctx) => {
  const value = ctx.source.slice(node.position.start.offset, node.position.end.offset);
  assert.ok(value.startsWith(":"), "Markdown directive source mismatch");
  return {type:"text",value};
};
/** Whether block `a` ends on the line before block `b` starts, with no blank line between them.
 * @param {any} a @param {any} b @param {{source:string}} ctx */
const adjacentLines = (a, b, ctx) => ["paragraph","leafDirective"].includes(a?.type) && ["paragraph","leafDirective"].includes(b?.type)
  && ctx.source.slice(a.position.end.offset, b.position.start.offset).split("\n").length === 2;
// `:::note` blocks become notes. Satteri's directive syntax also reads `:name` and `::name`,
// which ordinary prose (`localhost:8080`, `:latest`) produces, so those keep their authored text.
// A `::name` line is read as its own block, so it records which neighbouring lines it shares a
// paragraph with, and whether it sits in a tight list item, and `joinLines` puts the text back.
const directives = defineMdastPlugin({
  name: "devantler-notes",
  containerDirective(node, ctx) {
    assert.ok(Object.hasOwn(notes, node.name), `Unsupported Markdown directive ":::${node.name}"`);
    const titled = node.children[0]?.type === "paragraph" && node.children[0].data?.directiveLabel === true;
    ctx.setField(node, "data", {hName:"aside",hProperties:{dataNote:node.name,dataNoteTitled:String(titled)}});
  },
  leafDirective(node, ctx) {
    const parent = ctx.parent(node), siblings = parent.children, index = /** @type {number} */ (ctx.indexOf(node));
    const list = parent.type === "listItem" ? /** @type {any} */ (ctx.parent(parent)) : undefined;
    const tight = list !== undefined && !list.spread && !list.children.some((/** @type {any} */ item) => item.spread);
    const hProperties = {dataJoinPrevious:String(adjacentLines(siblings[index - 1], node, ctx)),dataJoinNext:String(adjacentLines(node, siblings[index + 1], ctx)),dataJoinInline:String(tight)};
    // A custom node, because a tight list item would drop a paragraph's line breaks.
    ctx.replaceNode(node, {type:"directiveLine",data:{hName:"p",hProperties},children:[literal(node, ctx)]});
  },
  textDirective(node, ctx) { ctx.replaceNode(node, literal(node, ctx)); },
});

/** Rejoin each `::name` line with the paragraph lines it was written between, in place.
 * @param {any} parent */
function joinLines(parent) {
  if (!parent.children) return;
  /** @type {any[]} */
  const children = [];
  /** @type {any} the last kept paragraph, while only whitespace follows it */
  let last;
  let inlineEnd = false;
  const blank = (/** @type {any} */ node) => node.type === "text" && !node.value.trim();
  for (const node of parent.children) {
    if (blank(node)) { children.push(node); continue; }
    const paragraph = node.type === "element" && node.tagName === "p";
    if (paragraph && node.properties?.dataJoinInline === "true") {
      // A tight list item holds its lines as text, without paragraphs.
      if (children.every(blank)) children.length = 0;
      children.push(...node.children);
      last = undefined;
      inlineEnd = true;
      continue;
    }
    inlineEnd = false;
    if (paragraph && last && (node.properties?.dataJoinPrevious === "true" || last.properties?.dataJoinNext === "true")) {
      children.splice(children.indexOf(last) + 1);
      last.children.push({type:"text",value:"\n"}, ...node.children);
      last.properties = {...last.properties, dataJoinNext:node.properties?.dataJoinNext};
      continue;
    }
    children.push(node);
    last = paragraph ? node : undefined;
  }
  if (inlineEnd) while (children.length > 0 && blank(children.at(-1))) children.pop();
  for (const node of children) if (node.properties) for (const flag of ["dataJoinPrevious","dataJoinNext","dataJoinInline"]) delete node.properties[flag];
  parent.children = children;
}

/** Turn a GitHub alert or a `:::note` block into a titled Devantler Tech note, in place.
 * @param {any} node */
function note(node) {
  let kind, title;
  const first = node.children?.find((/** @type {any} */ child) => child.type === "element");
  if (node.tagName === "aside" && node.properties?.dataNote) {
    kind = String(node.properties.dataNote);
    assert.ok(Object.hasOwn(notes, kind), "Unsupported Markdown note");
    if (node.properties.dataNoteTitled === "true") {
      assert.equal(first?.tagName, "p", "Markdown note title must be a paragraph");
      node.children.splice(node.children.indexOf(first), 1);
      if (text(first).trim()) title = first.children;
    }
  } else if (node.tagName === "blockquote" && first?.tagName === "p") {
    const start = first.children?.[0];
    const alert = start?.type === "text" && start.value.match(githubAlert);
    if (!alert) return;
    kind = alert[1].toLowerCase();
    start.value = start.value.slice(alert[0].length);
    // `> [!NOTE]` on its own line, followed by a blank `>` line, leaves an empty paragraph.
    if (first.children.every((/** @type {any} */ child) => child.type === "text" && !child.value.trim())) node.children.splice(node.children.indexOf(first), 1);
  } else return;
  node.tagName = "aside";
  node.properties = {className:["reading-note",`reading-note--${kind}`]};
  node.children.unshift({type:"element",tagName:"p",properties:{className:["reading-note__title"]},children:title ?? [{type:"text",value:notes[kind]}]});
}

/** Compile authored Markdown, never execute MDX imports, expressions or components.
 * Images are resolved by the build owner; rendering does not fetch remote resources.
 * @param {string} source @param {{image?:(src:string)=>Promise<Record<string,unknown>>}} options
 */
export async function renderMarkdownBody(source, {image} = {}) {
  const tree = markdownToHast(source, {features:{gfm:true,frontmatter:false,rawHtml:true,smartPunctuation:true,directive:true},mdastPlugins:[directives]});
  const slugger = new GithubSlugger();
  const styles = new Set();
  /** @param {any} parent */
  async function visit(parent) {
    joinLines(parent);
    for (const [index,node] of (parent.children ?? []).entries()) {
      if (node.type === "text") assert.ok(!/^(?:import|export)\s/m.test(node.value), "Executable MDX is unsupported");
      if (node.type === "raw") throw new Error("Unsupported raw Markdown content");
      if (node.type !== "element") continue;
      assert.ok(elements.has(node.tagName), "Unsupported executable Markdown element");
      for (const [name,value] of Object.entries(node.properties ?? {})) {
        assert.ok(!/^on/i.test(name), "Unsupported executable Markdown attribute");
        if (["href","src"].includes(name)) assert.ok(["https:","http:","mailto:","tel:"].includes(new URL(String(value),"https://devantler.tech/").protocol), "Unsupported executable Markdown URL");
      }
      if (/^h[1-6]$/.test(node.tagName)) node.properties.id = slugger.slug(text(node));
      if (node.tagName === "pre" && node.children?.[0]?.tagName === "code") {
        const block = node.children[0];
        const language = block.data?.lang ?? block.properties?.className?.find((/** @type {string} */ name) => name.startsWith("language-"))?.slice(9) ?? "text";
        const value = text(block).replace(/\n$/, "");
        if (language === "mermaid") {
          parent.children[index] = {type:"element",tagName:"pre",properties:{className:["mermaid"]},children:[{type:"text",value}]};
        } else {
          const result = await code.render({code:value,language,meta:block.data?.meta ?? ""});
          for (const style of result.styles) styles.add(style);
          parent.children[index] = result.renderedGroupAst;
        }
        continue;
      }
      if (node.tagName === "img" && image && !/^https:\/\//.test(node.properties.src)) Object.assign(node.properties, await image(node.properties.src));
      note(node);
      await visit(node);
      if (/^h[2-6]$/.test(node.tagName)) {
        const label = `Section titled “${text(node)}”`;
        const icon = {type:"element",tagName:"svg",properties:{width:16,height:16,viewBox:"0 0 24 24",fill:"none",stroke:"currentColor",strokeWidth:2},children:[{type:"element",tagName:"path",properties:{d:"M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2"},children:[]}]};
        parent.children[index] = {type:"element",tagName:"div",properties:{className:["sl-heading-wrapper",`level-${node.tagName}`]},children:[node,{type:"element",tagName:"a",properties:{className:["sl-anchor-link"],href:`#${node.properties.id}`},children:[{type:"element",tagName:"span",properties:{ariaHidden:"true",className:["sl-anchor-icon"]},children:[icon]},{type:"element",tagName:"span",properties:{className:["sr-only"],dataPagefindIgnore:""},children:[{type:"text",value:label}]}]}]};
      }
    }
  }
  await visit(tree);
  return {html:toHtml(tree),css:[await code.getBaseStyles(),await code.getThemeStyles(),...styles].join("\n")};
}
