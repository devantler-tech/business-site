import assert from "node:assert/strict";
import test from "node:test";
import { approvedPages, submitPages } from "./submit-indexnow.mjs";

const origin = "https://devantler.tech";
const danish = `${origin}/da/`;
/** A site that passes every check, with optional replies that replace the normal ones. */
function site(replies = {}) {
  const sent = [];
  const request = async (url, options = {}) => {
    if (options.method === "POST") {
      sent.push({ url, body: JSON.parse(options.body) });
      return new Response("", { status: replies.submission ?? 202 });
    }
    const body = replies[url] ?? (url.endsWith(".txt") ? "devantler-tech-indexnow"
      : url.endsWith(".xml") ? approvedPages.map(page => `<url><loc>${page}</loc></url>`).join("")
        : `<!doctype html><title>Page</title><link rel="canonical" href="${url}">`);
    return typeof body === "number" ? new Response(null, { status: body, headers: { location: origin } }) : new Response(body);
  };
  return { request, sent };
}

test("a check sends nothing", async () => {
  const { request, sent } = site();
  assert.deepEqual(await submitPages([danish], { request }), { pages: [danish], submitted: false });
  assert.deepEqual(sent, []);
});

test("a submission sends exactly the named approved pages once", async () => {
  const { request, sent } = site();
  const result = await submitPages([danish, `${origin}/`], { submit: true, request });
  assert.deepEqual(sent, [{ url: "https://api.indexnow.org/indexnow",
    body: { host: "devantler.tech", key: "devantler-tech-indexnow", urlList: [danish, `${origin}/`] } }]);
  assert.equal(result.status, 202);
  assert.equal(result.accepted, true);
});

test("a refused submission is reported as not accepted", async () => {
  for (const submission of [403, 422, 429]) {
    const { request } = site({ submission });
    assert.equal((await submitPages([danish], { submit: true, request })).accepted, false);
  }
});

test("only exact approved addresses are accepted", async () => {
  for (const pages of [[], [danish, danish], [`${origin}/da`], [`${danish}?q=1`], [`${danish}#pricing`], ["http://devantler.tech/da/"],
    ["https://example.com/"], [`${origin}/portal/`], [`${origin}/terms/`], [danish, `${origin}/blog/`]]) {
    const { request, sent } = site();
    await assert.rejects(submitPages(pages, { submit: true, request }));
    assert.deepEqual(sent, [], `Sent an unapproved set: ${pages}`);
  }
});

test("nothing is sent unless every live check passes", async () => {
  const key = `${origin}/devantler-tech-indexnow.txt`, sitemap = `${origin}/sitemap-0.xml`;
  for (const replies of [{ [key]: 404 }, { [key]: "another-key" }, { [sitemap]: `<loc>${origin}/</loc>` }, { [danish]: 301 }, { [danish]: 404 },
    { [danish]: "<title>No canonical</title>" }, { [danish]: `<link rel="canonical" href="${origin}/">` }]) {
    const { request, sent } = site(replies);
    await assert.rejects(submitPages([`${origin}/`, danish], { submit: true, request }));
    assert.deepEqual(sent, [], `Sent despite ${JSON.stringify(replies)}`);
  }
});
