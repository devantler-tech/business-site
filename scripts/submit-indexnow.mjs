// Tell search engines, once, that approved public pages have changed.
//   node scripts/submit-indexnow.mjs https://devantler.tech/da/            checks only
//   node scripts/submit-indexnow.mjs --submit https://devantler.tech/da/   checks, then submits
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parse } from "parse5";
import { indexNowKey } from "../web/src/public-routes.ts";

const origin = "https://devantler.tech";
const endpoint = "https://api.indexnow.org/indexnow";
export const approvedPages = ["/", "/da/", "/projects/", "/da/projects/", "/integrations/", "/da/integrations/"].map(path => origin + path);

/** @param {any} node @returns {any[]} */
const nodes = node => [node, ...(node.childNodes ?? []).flatMap(nodes)];
/** @param {any} node @param {string} name */
const attr = (node, name) => node.attrs?.find((/** @type {any} */ item) => item.name === name)?.value;

/** Check every page before anything is sent; one failure stops the whole submission.
 * @param {string[]} pages @param {{submit?:boolean,request?:typeof fetch}} options */
export async function submitPages(pages, { submit = false, request = fetch } = {}) {
  assert.ok(pages.length, "Name at least one page");
  assert.equal(new Set(pages).size, pages.length, "Name each page once");
  for (const page of pages) assert.ok(approvedPages.includes(page), `Not an approved page: ${page}`);
  const read = async (/** @type {string} */ url) => {
    const response = await request(url, { redirect: "manual", signal: AbortSignal.timeout(20_000) });
    assert.equal(response.status, 200, `${url} must return 200`);
    return response.text();
  };
  assert.equal(await read(`${origin}/${indexNowKey}.txt`), indexNowKey, "The live ownership file must hold the key");
  const sitemap = await read(`${origin}/sitemap-0.xml`);
  for (const page of pages) {
    assert.ok(sitemap.includes(`<loc>${page}</loc>`), `${page} must be in the live sitemap`);
    const canonical = nodes(parse(await read(page))).filter(node => node.tagName === "link" && attr(node, "rel") === "canonical");
    assert.deepEqual(canonical.map(node => attr(node, "href")), [page], `${page} must name itself as canonical`);
  }
  if (!submit) return { pages, submitted: false };
  const response = await request(endpoint, {
    method: "POST",
    redirect: "manual",
    signal: AbortSignal.timeout(20_000),
    headers: { "Content-Type": "application/json; charset=utf-8" },
    body: JSON.stringify({ host: new URL(origin).host, key: indexNowKey, urlList: pages }),
  });
  return { pages, submitted: true, time: new Date().toISOString(), status: response.status, accepted: [200, 202].includes(response.status) };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const pages = process.argv.slice(2);
  const submit = pages[0] === "--submit";
  const result = await submitPages(submit ? pages.slice(1) : pages, { submit });
  console.log(JSON.stringify(result, null, 2));
  if (result.submitted && !result.accepted) process.exitCode = 1;
}
