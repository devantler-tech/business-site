import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { markdownToHast, defineMdastPlugin } from "satteri";
import GithubSlugger from "github-slugger";
import { definePlugin, ExpressiveCode, loadShikiTheme } from "expressive-code";
import { selectAll } from "expressive-code/hast";
import { toHtml } from "hast-util-to-html";

const copyButtonType = definePlugin({
  name: "Journal copy button type",
  hooks: {
    postprocessRenderedBlockGroup({ renderData }) {
      for (const button of selectAll("button[data-code]:not([type])", renderData.groupAst)) {
        button.properties.type = "button";
      }
    },
  },
});
const code = new ExpressiveCode({
  themes: await Promise.all([loadShikiTheme("github-dark"), loadShikiTheme("github-light")]),
  themeCssSelector: theme => `[data-theme="${theme.type}"]`,
  plugins: [copyButtonType],
});
const elements = new Set("a p h1 h2 h3 h4 h5 h6 em strong del s b i u code pre blockquote ul ol li table thead tbody tfoot tr th td caption img br hr div span section aside details summary sup sub kbd samp mark abbr time figure figcaption".split(" "));
/** @param {any} node @returns {string} */
const text = node => node.type === "text" ? node.value : (node.children ?? []).map(text).join("");
/** @param {unknown} value */
export const escapeHtml = value => String(value).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");

/** Note kinds and their default titles. GitHub alerts (`> [!NOTE]`) use the first five;
 * `:::name` blocks also accept `danger`. */
const notes = /** @type {Record<string,string>} */ ({note:"Note",tip:"Tip",important:"Important",warning:"Warning",caution:"Caution",danger:"Danger"});
/** A GitHub alert marker, alone on its line. */
const githubAlert = /^\[!(note|tip|important|warning|caution)\][ \t]*(\n|$)/i;
const features = {gfm:true,frontmatter:false,rawHtml:true,smartPunctuation:true};

/** Replace each `:::note` block's opening and closing lines with comment markers, so the rest of
 * the source parses as ordinary Markdown. Satteri's directive syntax would also read prose such
 * as `:latest` or a `::name` line, so it is used only to find the note blocks.
 * @param {string} source @param {string} marker
 * @returns {{source:string,blocks:{kind:string,label:string|undefined}[],definitions:string}} */
function markNotes(source, marker) {
  /** @type {{start:number,end:number,kind:string,label:string|undefined,html:boolean}[]} */
  const blocks = [];
  /** @type {string[]} */
  const definitions = [];
  const escape = (/** @type {string} */ value, /** @type {RegExp} */ special) => value.replace(special, "\\$&");
  markdownToHast(source, {features:{...features,directive:true},mdastPlugins:[defineMdastPlugin({
    name: "devantler-notes",
    containerDirective(directive, ctx) {
      const node = /** @type {any} */ (directive);
      assert.ok(Object.hasOwn(notes, node.name), `Unsupported Markdown directive ":::${node.name}"`);
      const label = node.children[0]?.data?.directiveLabel === true ? node.children[0] : undefined;
      assert.ok(!label || ctx.source[label.position.start.offset] === "[", "Markdown note source mismatch");
      blocks.push({start:node.position.start.offset,end:node.position.end.offset,kind:node.name,label:label && ctx.source.slice(label.position.start.offset + 1, label.position.end.offset - 1),html:node.children.at(-1)?.type === "html"});
    },
    // Titles are parsed on their own, so they get the document's link definitions. The values
    // are already decoded, so `&` is escaped to keep an entity from being decoded twice. The
    // label is the identifier: its source text, still escaped, which references are matched on.
    definition(node) {
      definitions.push(`[${node.identifier}]: <${escape(node.url, /[<>\\&]/g)}>${node.title == null ? "" : ` "${escape(node.title, /["\\&]/g)}"`}`);
    },
  })]});
  /** @type {[number,number,string][]} */
  const edits = [];
  for (const [index,{start,end,html}] of blocks.entries()) {
    assert.ok(source.startsWith(":::", start), "Markdown note source mismatch");
    const lineStart = source.lastIndexOf("\n", start - 1) + 1, lineEnd = source.indexOf("\n", start), last = source.lastIndexOf("\n", end - 1) + 1;
    // The closing marker goes in the opening fence's container: its quote markers, and spaces in
    // place of a list marker. The closing fence's own indentation could put it inside a list.
    const opening = source.slice(lineStart, start);
    assert.ok(/^[ \t>*+\-.)0-9]*$/.test(opening), "Markdown note source mismatch");
    const prefix = opening.replace(/[^ \t>]/g, " ");
    assert.ok(lineEnd !== -1 && lineEnd < last && /^[ \t>]*:{3,}[ \t]*$/.test(source.slice(last, end)), "Unclosed Markdown note");
    // Raw HTML runs to the next blank line, so a note ending in HTML gets one before its closing marker.
    edits.push([start, lineEnd, `<!--${marker}:${index}-->`], [last, end, `${html ? `${prefix.trimEnd()}\n` : ""}${prefix}<!--${marker}-->`]);
  }
  for (const [from,to,value] of edits.sort((a, b) => b[0] - a[0])) source = source.slice(0, from) + value + source.slice(to);
  return {source,blocks,definitions:definitions.join("\n")};
}

/** A tight list item renders its paragraphs without `<p>`, but a note's paragraphs keep theirs. So a
 * note paragraph directly inside a list item is wrapped here, and `wrapNotes` unwraps it.
 * @param {string} marker */
const keepNoteParagraphs = marker => defineMdastPlugin({
  name: "devantler-note-paragraphs",
  paragraph(node, ctx) {
    const parent = ctx.parent(node), index = ctx.indexOf(node);
    if (parent?.type !== "listItem" || index === undefined) return;
    let depth = 0;
    for (const sibling of parent.children.slice(0, index)) {
      if (sibling.type === "html" && sibling.value.startsWith(`<!--${marker}`)) depth += sibling.value === `<!--${marker}-->` ? -1 : 1;
    }
    if (depth > 0) ctx.wrapNode(node, {type:"noteParagraph",data:{hName:"div",hProperties:{dataNoteParagraph:marker}},children:[]});
  },
});

/** Wrap the content between each pair of note markers in a titled note, in place.
 * @param {any} parent @param {string} marker @param {{blocks:{kind:string,label:string|undefined}[],definitions:string}} marked @param {Set<number>} opened */
function wrapNotes(parent, marker, marked, opened) {
  if (!parent.children) return;
  /** @type {any[][]} */
  const stack = [[]];
  for (const node of parent.children) {
    if (node.type === "element" && node.properties?.dataNoteParagraph === marker) {
      stack.at(-1)?.push(...node.children);
      continue;
    }
    const value = node.type === "comment" && node.value.startsWith(marker) ? node.value.slice(marker.length) : undefined;
    if (value === "") {
      assert.ok(stack.length > 1, "Markdown note structure mismatch");
      stack.pop();
    } else if (value !== undefined) {
      const index = Number(value.slice(1)), block = marked.blocks[index];
      assert.ok(block && !opened.has(index), "Markdown note structure mismatch");
      opened.add(index);
      const label = block.label === undefined ? [] : inline(block.label, marked.definitions);
      // Only a title of whitespace falls back to the kind's name; an image or other element is kept.
      const aside = noteElement(block.kind, label.some((/** @type {any} */ node) => node.type !== "text" || node.value.trim()) ? label : undefined, []);
      stack.at(-1)?.push(aside);
      stack.push(aside.children);
    } else if (stack.length === 1 || node.type !== "text" || node.value.trim()) {
      wrapNotes(node, marker, marked, opened);
      stack.at(-1)?.push(node);
    }
  }
  assert.equal(stack.length, 1, "Markdown note structure mismatch");
  parent.children = stack[0];
}
/** A note title's inline content, parsed with the document's link definitions. A label is inline
 * Markdown, so a leading no-break space keeps `# x` or `- x` from starting a block; it is then removed.
 * @param {string} label @param {string} definitions */
function inline(label, definitions) {
  const blocks = /** @type {any} */ (markdownToHast(` ${label}\n\n${definitions}`, {features})).children.filter((/** @type {any} */ node) => node.type !== "text" || node.value.trim());
  const start = blocks[0]?.children?.[0];
  assert.ok(blocks.length === 1 && blocks[0].tagName === "p" && start?.type === "text" && start.value.startsWith(" "), "Markdown note title must be inline Markdown");
  start.value = start.value.slice(1);
  return blocks[0].children;
}

/** Title paragraphs this renderer made. A title's first line follows `:::note[`, so it never starts a source line. */
const titles = new WeakSet();
/** A titled Devantler Tech note. A missing title falls back to the kind's name.
 * @param {string} kind @param {any[]|undefined} title @param {any[]} children */
const noteElement = (kind, title, children) => {
  const heading = {type:"element",tagName:"p",properties:{className:["reading-note__title"]},children:title ?? [{type:"text",value:notes[kind]}]};
  titles.add(heading);
  return {type:"element",tagName:"aside",properties:{className:["reading-note",`reading-note--${kind}`]},children:[heading, ...children]};
};

/** Turn a GitHub alert (`> [!NOTE]`) into a titled Devantler Tech note, in place. Authored HTML,
 * such as an `aside`, stays as written.
 * @param {any} node */
function note(node) {
  const first = node.children?.find((/** @type {any} */ child) => child.type === "element");
  if (node.tagName !== "blockquote" || first?.tagName !== "p") return;
  const start = first.children?.[0];
  const alert = start?.type === "text" && start.value.match(githubAlert);
  // A marker that ends its text node is alone on its line only if a line break or nothing follows it.
  const next = first.children[1];
  if (!alert || (!alert[2] && next && next.tagName !== "br")) return;
  const kind = alert[1].toLowerCase();
  start.value = start.value.slice(alert[0].length);
  if (!alert[2] && next) first.children.splice(1, 1);
  // `> [!NOTE]` on its own line, followed by a blank `>` line, leaves an empty paragraph.
  if (first.children.every((/** @type {any} */ child) => child.type === "text" && !child.value.trim())) node.children.splice(node.children.indexOf(first), 1);
  Object.assign(node, noteElement(kind, undefined, node.children));
}

/** Compile authored Markdown, never execute MDX imports, expressions or components.
 * Images are resolved by the build owner; rendering does not fetch remote resources.
 * @param {string} source @param {{image?:(src:string)=>Promise<Record<string,unknown>>,sectionLabel?:string}} options
 */
export async function renderMarkdownBody(source, {image, sectionLabel = "Section titled"} = {}) {
  // Satteri drops a leading byte order mark before reporting offsets and reads CR and CRLF as line
  // endings, so the source is normalized once, for both parses.
  source = source.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const marker = `devantler-note-${randomUUID()}`, marked = markNotes(source, marker), opened = new Set();
  const tree = markdownToHast(marked.source, {features,mdastPlugins:[keepNoteParagraphs(marker)]});
  wrapNotes(tree, marker, marked, opened);
  assert.equal(opened.size, marked.blocks.length, "Markdown note structure mismatch");
  const slugger = new GithubSlugger();
  const styles = new Set();
  /** @param {any} parent @param {boolean} [inTitle] */
  async function visit(parent, inTitle = false) {
    for (const [index,node] of (parent.children ?? []).entries()) {
      // An MDX statement starts a source line. In a generated title, which follows `:::note[`, only
      // text after a line break can start one, whatever inline element holds it.
      if (node.type === "text") assert.ok(!(inTitle ? /\n(?:import|export)\s/ : /^(?:import|export)\s/m).test(node.value), "Executable MDX is unsupported");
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
      await visit(node, inTitle || titles.has(node));
      if (/^h[2-6]$/.test(node.tagName)) {
        const label = `${sectionLabel} “${text(node)}”`;
        const icon = {type:"element",tagName:"svg",properties:{width:16,height:16,viewBox:"0 0 24 24",fill:"none",stroke:"currentColor",strokeWidth:2},children:[{type:"element",tagName:"path",properties:{d:"M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2"},children:[]}]};
        parent.children[index] = {type:"element",tagName:"div",properties:{className:["sl-heading-wrapper",`level-${node.tagName}`]},children:[node,{type:"element",tagName:"a",properties:{className:["sl-anchor-link"],href:`#${node.properties.id}`},children:[{type:"element",tagName:"span",properties:{ariaHidden:"true",className:["sl-anchor-icon"]},children:[icon]},{type:"element",tagName:"span",properties:{className:["sr-only"],dataPagefindIgnore:""},children:[{type:"text",value:label}]}]}]};
      }
    }
  }
  await visit(tree);
  return {html:toHtml(tree),css:[await code.getBaseStyles(),await code.getThemeStyles(),...styles].join("\n")};
}
