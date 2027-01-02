import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { load } from "js-yaml";
import { checkIntegrationJourneys, followIntegrationLink } from "../web/tests/check-live-integration-journey.mjs";

function journeyCaptures() {
  return ["en-phone", "da-phone", "en-desktop", "da-desktop"].map(label => ({
    label,
    versions: ["v4.5.6", "v4.5.6", "v4.5.6"],
    price: "7.500 kr.",
    example: "An example integration",
  }));
}

test("the live check needs distinct phone and desktop journeys in both languages", () => {
  checkIntegrationJourneys(journeyCaptures());
  assert.throws(() => checkIntegrationJourneys(journeyCaptures().slice(1)), /en-phone/);
  const captures = journeyCaptures();
  captures[3].label = captures[0].label;
  assert.throws(() => checkIntegrationJourneys(captures), /da-desktop/);
});

test("every journey shows a price and example from one stable release", () => {
  for (const [change, message] of [
    [{ versions: ["", "v4.5.6", "v4.5.6"] }, /published version/],
    [{ versions: ["v4.5.6", "v4.5.6", "v4.5.7"] }, /one version/],
    [{ price: "Contact us for a quote" }, /starting price/],
    [{ example: " " }, /worked example/],
  ]) {
    const captures = journeyCaptures();
    Object.assign(captures[0], change);
    assert.throws(() => checkIntegrationJourneys(captures), message);
  }
});

test("the capture follows only a visible link to the expected localized page", async () => {
  const pathname = "/da/integrations/example/";
  let url = "https://devantler.tech/da/integrations/";
  let href = pathname;
  let visible = true;
  let visits = 0;
  const page = {
    url: () => url,
    goto: async destination => {
      visits++;
      url = destination;
      return { ok: () => true, status: () => 200 };
    },
    locator: selector => {
      if (selector === "html") return { getAttribute: async () => "da" };
      if (selector.includes(".release-version")) return { innerText: async () => "v4.5.6" };
      assert.equal(selector, `main a[href="${pathname}"]`);
      return { first: () => ({ waitFor: async () => assert.ok(visible, "missing visible link"), getAttribute: async () => href }) };
    },
  };
  assert.equal(await followIntegrationLink(page, pathname, "da"), "v4.5.6");
  href = "/integrations/example/";
  await assert.rejects(followIntegrationLink(page, pathname, "da"), /https:\/\/devantler.tech\/da\/integrations\/example\//);
  visible = false;
  await assert.rejects(followIntegrationLink(page, pathname, "da"), /missing visible link/);
  assert.equal(visits, 1);
});

test("only a reviewed main dispatch can select a public live check", () => {
  const path = new URL("../.github/workflows/check-live-mobile-pricing.yaml", import.meta.url);
  const workflow = load(readFileSync(path, "utf8"));
  assert.deepEqual(Object.keys(workflow.on), ["workflow_dispatch"]);
  const { journey, expected_version: expectedVersion } = workflow.on.workflow_dispatch.inputs;
  assert.equal(journey.default, "mobile-pricing");
  assert.deepEqual(journey.options, ["mobile-pricing", "integration", "service-offers", "service-share-previews"]);
  assert.equal(expectedVersion.type, "string");
  const job = workflow.jobs.capture;
  assert.match(job.if, /github\.event_name == 'workflow_dispatch'.*github\.ref == 'refs\/heads\/main'/);
  assert.deepEqual(job.permissions, { contents: "read" });
  for (const [id, option] of [
    ["capture", "mobile-pricing"],
    ["capture-integration", "integration"],
    ["capture-service-offers", "service-offers"],
    ["check-service-share-previews", "service-share-previews"],
  ]) {
    assert.equal(job.steps.find(step => step.id === id).if, `\${{ inputs.journey == '${option}' }}`);
  }
  assert.equal(job.steps.find(step => step.id === "capture-service-offers").env.EXPECTED_WEBSITE_VERSION, "${{ inputs.expected_version }}");
  const sharePreviews = job.steps.find(step => step.id === "check-service-share-previews");
  assert.equal(sharePreviews.env.EXPECTED_WEBSITE_VERSION, "${{ inputs.expected_version }}");
  assert.equal(sharePreviews.run.trim(), 'node web/tests/check-live-service-enquiries.mjs --share-previews "$EXPECTED_WEBSITE_VERSION"');
});
