import assert from "node:assert/strict";
import test from "node:test";
import { checkLiveServiceEnquiries } from "./check-live-service-enquiries.mjs";
import { serviceEnquiries } from "./service-enquiries.mjs";

const expectedImage = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`;
const olderImage = `ghcr.io/devantler-tech/business-site@sha256:${"b".repeat(64)}`;

const deployment = (image = expectedImage) => ({
  items: [{
    metadata: { generation: 4 },
    spec: { replicas: 2, template: { spec: { containers: [{ name: "business-site", image }] } } },
    status: { observedGeneration: 4, replicas: 2, readyReplicas: 2, updatedReplicas: 2, availableReplicas: 2 },
  }],
});

const pages = Object.entries(serviceEnquiries).flatMap(([service, languages]) =>
  Object.entries(languages).map(([locale, offer]) => {
    const url = `https://devantler.tech/${locale === "da" ? "da/" : ""}${service}/`;
    const markup = `<html lang="${locale}"><link rel="canonical" href="${url}"><h1>${offer.title}</h1>` +
      `<a href="mailto:ned@devantler.tech?subject=${encodeURIComponent(offer.subject)}">Ask</a></html>`;
    return [url, markup] as const;
  }),
);
const pageIndex = new Map(pages);

test("checks only the six named public GET routes for a complete rollout", async () => {
  const visited: string[] = [];
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async (url, options) => {
    assert.equal(options.method, "GET");
    assert.equal(options.redirect, "manual");
    visited.push(url);
    return new Response(pageIndex.get(url));
  });
  assert.deepEqual(result, { status: "passed", failures: [] });
  assert.deepEqual(visited, pages.map(([url]) => url));
});

test("an older or incomplete rollout leaves the visitor check pending", async () => {
  const incomplete = deployment();
  incomplete.items[0].status.updatedReplicas = 1;
  for (const getDeployment of [
    () => deployment(olderImage),
    () => incomplete,
    () => { throw new Error("Unavailable observer"); },
  ]) {
    const result = await checkLiveServiceEnquiries(expectedImage, getDeployment, async () => {
      assert.fail("A pending release must not open the public pages");
    });
    assert.deepEqual(result, { status: "pending", failures: [] });
  }
});

test("reports a broken enquiry or failed offer by its public route", async () => {
  const result = await checkLiveServiceEnquiries(expectedImage, deployment, async url => {
    if (url.endsWith("/da/integrations/")) return new Response(null, { status: 404 });
    const html = pageIndex.get(url) ?? "";
    return new Response(url.endsWith("/da/websites/") ? html.replace(/subject=[^"]+/, "subject=Wrong") : html);
  });
  assert.equal(result.status, "failed");
  assert.equal(result.failures.length, 2);
  assert.ok(result.failures.some(failure => failure.startsWith("/da/websites/") && failure.includes("enquiry subject")));
  assert.ok(result.failures.some(failure => failure === "/da/integrations/ HTTP 404"));
});

test("cannot claim success when the serving image changes during the public checks", async () => {
  let observations = 0;
  const result = await checkLiveServiceEnquiries(expectedImage, () => deployment(observations++ === 0 ? expectedImage : olderImage),
    async url => new Response(pageIndex.get(url)));
  assert.deepEqual(result, { status: "pending", failures: [] });
  assert.equal(observations, 2);
});
