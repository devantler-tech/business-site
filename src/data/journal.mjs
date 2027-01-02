import { readdirSync, readFileSync, lstatSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { parseFrontmatter } from "./frontmatter.mjs";
import { markdownToHtml } from "satteri";
import { slug } from "github-slugger";
import { coachPageFrom, launchOfferEnds, netPricesFrom, openForProjectsFrom, parseMoment, serviceAnswersFrom, siteMoment, websiteCheckFrom } from "./schedule.mjs";
import { journalConfig } from "../components/business/journal-config.js";
import { listedTagPosts } from "../components/business/journal-pages.js";

const defaultDirectory = new URL("../content/docs/blog/", import.meta.url);
const danishDirectory = new URL("../content/docs/da/blog/", import.meta.url);
/** @typedef {{title:string, description:string, href:string, date:string, dateLabel:string, excerpt:string, authors:(typeof journalConfig.authors.devantler)[], tags:{label:string,href:string}[], cover:string}} JournalPost */
/** @param {unknown} value @param {string} name */
const requiredText = (value, name) => {
  if (typeof value !== "string" || !value.trim()) throw new Error(`Journal ${name} must be nonempty text`);
  return value;
};

/** When a post may first be seen, or undefined for a post without a schedule. A publication date in
 * the future without a time stops the build, so a forgotten time never shows a post early.
 * @param {Record<string, any>} data @param {string} id @returns {string|undefined} */
export function visibleFrom(data, id) {
  if (data.visibleFrom === undefined) {
    if (data.date.getTime() > Date.now()) throw new Error(`Journal ${id}: a future date needs visibleFrom or draft: true`);
    return undefined;
  }
  parseMoment(data.visibleFrom, `Journal ${id}: visibleFrom`);
  if (!data.visibleFrom.startsWith(data.date.toISOString().slice(0, 10))) throw new Error(`Journal ${id}: visibleFrom must fall on the publication date`);
  return data.visibleFrom;
}

/** Read one post's metadata: preserve YAML timestamps and fail closed on malformed authored metadata.
 * @param {string} source @param {string} id @returns {Record<string, any>} */
function readMetadata(source, id) {
  try {
    const parsed = parseFrontmatter(source);
    if (!parsed.rawFrontmatter) throw new Error("frontmatter required");
    return parsed.frontmatter;
  }
  catch (cause) { throw new Error(`Journal ${id}: malformed YAML`, { cause }); }
}

/** Read and check every authored post except drafts, including the ones nobody may see yet. */
function authoredPosts(directory = defaultDirectory) {
  /** @type {{post:JournalPost, from:string|undefined}[]} */
  const posts = [];
  /** @param {URL} folder */
  function visit(folder, prefix = "") {
    for (const entry of readdirSync(folder, { withFileTypes: true })) {
      const file = new URL(entry.name + (entry.isDirectory() ? "/" : ""), folder);
      if (entry.isSymbolicLink()) throw new Error("Journal source must not contain symlinks");
      if (entry.isDirectory()) { visit(file, `${prefix}${entry.name}/`); continue; }
      if (entry.name.endsWith(".mdx")) throw new Error("Journal posts must use .md files");
      if (!entry.name.endsWith(".md")) continue;
      const id = prefix + entry.name.slice(0, -3);
      if (!/^[a-z0-9-]+(?:\/[a-z0-9-]+)*$/.test(id) || /^(?:\d+|tags|authors)(?:\/|$)/.test(id)) throw new Error(`Journal unsupported route: ${id}`);
      const data = readMetadata(readFileSync(file, "utf8"), id);
      if (!data || typeof data !== "object" || Array.isArray(data)) throw new Error(`Journal ${id}: metadata object required`);
      if (data.draft !== undefined && typeof data.draft !== "boolean") throw new Error(`Journal ${id}: draft must be boolean`);
      if (data.draft) continue;
      if (data.slug !== undefined) throw new Error(`Journal ${id}: custom slug needs explicit route-parity support`);
      if (data.featured !== undefined && data.featured !== false) throw new Error(`Journal ${id}: featured ordering needs explicit parity support`);
      const title = requiredText(data.title, `${id} title`);
      const description = requiredText(data.description, `${id} description`);
      const excerpt = requiredText(data.excerpt, `${id} excerpt`);
      if (!(data.date instanceof Date) || !Number.isFinite(data.date.getTime())) throw new Error(`Journal ${id}: valid YAML publication date required`);
      const authors = (Array.isArray(data.authors) ? data.authors : [data.authors]).map(author => {
        if (typeof author !== "string" || !Object.hasOwn(journalConfig.authors, author)) throw new Error(`Journal ${id}: unknown author`);
        return journalConfig.authors[/** @type {keyof typeof journalConfig.authors} */ (author)];
      });
      if (!authors.length) throw new Error(`Journal ${id}: author required`);
      if (!Array.isArray(data.tags) || data.tags.some(tag => typeof tag !== "string" || !tag.trim() || !slug(tag)) || new Set(data.tags).size !== data.tags.length) throw new Error(`Journal ${id}: distinct text tags with nonempty slugs required`);
      const cover = data.cover;
      if (!cover || typeof cover.image !== "string" || !/^(?:\.\.\/){3,}assets\/editorial\/journal-[a-z0-9-]+\.webp$/.test(cover.image)) throw new Error(`Journal ${id}: local editorial cover required`);
      const coverFile = new URL(cover.image, new URL(`${id}.md`, defaultDirectory));
      if (!coverFile.href.startsWith(new URL("../assets/editorial/", import.meta.url).href)) throw new Error(`Journal ${id}: cover escapes editorial assets`);
      if (!lstatSync(coverFile).isFile() || lstatSync(coverFile).isSymbolicLink()) throw new Error(`Journal ${id}: regular cover asset required`);
      requiredText(cover.alt, `${id} cover alt`);
      const from = visibleFrom(data, id);
      posts.push({ from, post: {
        title, description, href: `https://devantler.tech/blog/${id}/`, date: (from === undefined ? data.date : new Date(from)).toISOString(),
        dateLabel: new Intl.DateTimeFormat("en", { year:"numeric", month:"short", day:"numeric", timeZone:"UTC" }).format(data.date),
        excerpt: markdownToHtml(excerpt, { features: { frontmatter:false, gfm:true } }).html,
        authors, tags: data.tags.map(label => ({ label, href: `https://devantler.tech/blog/tags/${slug(label)}/` })),
        cover: fileURLToPath(coverFile).split("/").at(-1) ?? "",
      } });
    }
  }
  visit(directory);
  return posts;
}

/** Every post with a schedule: its route, title and cover, and when it may first be seen. */
export function scheduledPosts(directory = defaultDirectory) {
  return authoredPosts(directory).flatMap(({ post, from }) => from === undefined ? [] : [{ id: new URL(post.href).pathname.split("/").slice(2, -1).join("/"), title: post.title, cover: post.cover.replace(/\.webp$/, ""), from }]);
}

/** Every moment after this one at which the public site changes by itself, oldest first and each only once. */
export function scheduledMoments(directory = defaultDirectory, at = siteMoment()) {
  const moments = [openForProjectsFrom, websiteCheckFrom, coachPageFrom, serviceAnswersFrom, netPricesFrom, launchOfferEnds, ...authoredPosts(directory).flatMap(({ from }) => from ?? [])];
  return [...new Set(moments.map(value => Date.parse(value)).filter(value => value > at))].sort((a, b) => a - b).map(value => new Date(value).toISOString().replace(".000Z", "Z"));
}

/** Build-only projection of the actual authored collection, never an independent post inventory.
 * Leaves out the posts that nobody may see yet at the given moment. */
export function readJournal(directory = defaultDirectory, at = siteMoment()) {
  const posts = authoredPosts(directory).filter(({ from }) => from === undefined || Date.parse(from) <= at).map(({ post }) => post);
  if (!posts.length) throw new Error("Journal eligible post inventory must not be empty");
  return posts.sort((a, b) => Date.parse(b.date) - Date.parse(a.date) || a.title.localeCompare(b.title));
}

/** The Danish versions of posts that may be seen at the given moment. A version holds only its own
 * title, description, cover text and body. Everything else, also when it appears, is the English post's.
 * The newest comes first.
 * @returns {JournalPost[]} */
export function danishPosts(at = siteMoment(), directory = danishDirectory, english = defaultDirectory) {
  const originals = new Map(authoredPosts(english).map(item => [item.post.href, item]));
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const id = entry.name.replace(/\.md$/, "");
    if (!entry.isFile() || id === entry.name) throw new Error(`Danish Journal ${entry.name}: only .md files are supported`);
    const original = originals.get(`https://devantler.tech/blog/${id}/`);
    if (!original) throw new Error(`Danish Journal ${id}: the English post is missing or a draft`);
    const data = readMetadata(readFileSync(new URL(entry.name, directory), "utf8"), id);
    const extra = Object.keys(data).filter(key => !["title", "description", "coverAlt"].includes(key));
    if (extra.length) throw new Error(`Danish Journal ${id}: ${extra.join(", ")} comes from the English post`);
    requiredText(data.coverAlt, `${id} Danish cover text`);
    const post = {
      ...original.post, title: requiredText(data.title, `${id} Danish title`), description: requiredText(data.description, `${id} Danish description`),
      href: `https://devantler.tech/da/blog/${id}/`, excerpt: "", tags: [],
      dateLabel: new Intl.DateTimeFormat("da", { year:"numeric", month:"short", day:"numeric", timeZone:"Europe/Copenhagen" }).format(new Date(original.post.date)),
    };
    return original.from === undefined || Date.parse(original.from) <= at ? [post] : [];
  }).sort((a, b) => Date.parse(b.date) - Date.parse(a.date) || a.title.localeCompare(b.title, "da"));
}

/** The list of Danish posts exists from the moment the first of them may be seen. */
export const danishListPaths = () => danishPosts().length ? ["/da/blog/"] : [];

export { paginateJournal } from "../components/business/journal-pages.js";

/** Group the actual published collection with the renderer's topic/author slug conventions.
 * A post belongs to each normalized group at most once, even when its labels collide.
 * @template {{tags:{label:string,href:string}[],authors:{name:string}[]}} T
 * @param {T[]} posts
 */
export function journalArchives(posts) {
  /** @type {Map<string,{kind:'tags'|'authors',path:string,label:string,posts:T[]}>} */
  const archives = new Map();
  for (const kind of /** @type {const} */ (["tags", "authors"])) for (const post of posts) {
    const memberships = new Set();
    const groups = kind === "tags" ? post.tags.map(tag => ({label:tag.label,id:slug(tag.label)}))
      : post.authors.map(author => ({label:author.name,id:slug(author.name)}));
    for (const group of groups) {
      if (!group.id || group.id.includes("/")) throw new Error("Journal archive slug is unsupported");
      const path = `/blog/${kind}/${group.id}/`;
      const archive = archives.get(path) ?? {kind,path,label:group.label,posts:[]};
      if (kind === "authors" && archive.label !== group.label) throw new Error("Journal conflicting author archive slug");
      if (!memberships.has(path)) archive.posts.push(post);
      memberships.add(path);
      archives.set(path, archive);
    }
  }
  return [...archives.values()];
}

/** The archives that search engines may index: all but the short tag lists. */
export function listedJournalPaths() {
  const short = new Set(journalArchives(readJournal()).filter(archive => archive.kind === "tags" && archive.posts.length < listedTagPosts).map(archive => archive.path));
  return journalPaths().filter(path => !short.has(path));
}

/** Admit exactly the main, topic and author archives required by the authored inventory. */
export function journalPaths() {
  const posts = readJournal();
  const count = Math.ceil(posts.length / journalConfig.postCount);
  return [...Array.from({ length:count }, (_, index) => index === 0 ? "/blog/" : `/blog/${index + 1}/`),
    ...journalArchives(posts).map(archive => archive.path)];
}
