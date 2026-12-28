import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { pathToFileURL } from "node:url";
import { promisify } from "node:util";
import { checkServiceEnquiry, serviceEnquiries } from "./service-enquiries.mjs";

const origin = "https://devantler.tech";
const imageFormat = /^ghcr\.io\/devantler-tech\/business-site@sha256:[a-f0-9]{64}$/u;
const runFile = promisify(execFile);

/** @typedef {{
 *   metadata?: { generation?: number, deletionTimestamp?: string },
 *   spec?: { replicas?: number, template?: { spec?: { containers?: {name: string, image: string}[] } } },
 *   status?: { observedGeneration?: number, replicas?: number, updatedReplicas?: number, readyReplicas?: number, availableReplicas?: number }
 * }} Deployment */
/** @typedef {{ items?: Deployment[] }} Deployments */
/** @typedef {() => Promise<Deployments> | Deployments} DeploymentReader */
/** @typedef {(url: string, options: RequestInit) => Promise<Response>} PageReader */

/** @returns {Promise<Deployments>} */
async function readDeployment() {
  const { stdout } = await runFile("kubectl", [
    "get", "deployment", "-n", "business-site", "-l", "app.kubernetes.io/name=business-site",
    "--request-timeout=8s", "-o", "json",
  ], { timeout: 10_000 });
  return JSON.parse(stdout);
}

/** @param {string} expectedImage @param {DeploymentReader} getDeployment */
async function servesImage(expectedImage, getDeployment) {
  try {
    const { items } = await getDeployment();
    if (!Array.isArray(items) || items.length !== 1) return false;
    const [deployment] = items;
    const { spec, status, metadata } = deployment;
    const app = spec?.template?.spec?.containers?.find(container => container.name === "business-site");
    const desired = spec?.replicas;
    const observed = metadata?.generation;
    return app?.image === expectedImage && !metadata?.deletionTimestamp && typeof observed === "number" &&
      status?.observedGeneration === observed && typeof desired === "number" && Number.isInteger(desired) && desired > 0 &&
      status.replicas === desired && status.updatedReplicas === desired && status.readyReplicas === desired && status.availableReplicas === desired;
  } catch {
    return false;
  }
}

/** @param {string} expectedImage @param {DeploymentReader} [getDeployment] @param {PageReader} [getPage] */
export async function checkLiveServiceEnquiries(expectedImage, getDeployment = readDeployment, getPage = fetch) {
  assert.match(expectedImage, imageFormat, "Supply the immutable business-site image from the signed publication");
  if (!await servesImage(expectedImage, getDeployment)) return { status: "pending", failures: [] };

  const failures = [];
  for (const [service, languages] of Object.entries(serviceEnquiries)) {
    for (const [locale, offer] of Object.entries(languages)) {
      const path = `/${locale === "da" ? "da/" : ""}${service}/`;
      try {
        const response = await getPage(`${origin}${path}`, {
          method: "GET", redirect: "manual", cache: "no-store", signal: AbortSignal.timeout(10_000),
        });
        if (response.status !== 200) throw new Error(`HTTP ${response.status}`);
        const html = await response.text();
        assert.ok(html.includes(`rel="canonical" href="${origin}${path}"`), "the offer has its own canonical URL");
        checkServiceEnquiry(html, path, locale, offer);
      } catch (error) {
        failures.push(`${path} ${error instanceof Error ? error.message : "Unable to read the offer"}`);
      }
    }
  }

  if (!await servesImage(expectedImage, getDeployment)) return { status: "pending", failures: [] };
  return { status: failures.length > 0 ? "failed" : "passed", failures };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [expectedImage, ...extra] = process.argv.slice(2);
  if (!expectedImage || extra.length > 0 || !imageFormat.test(expectedImage)) {
    console.error("Usage node web/tests/check-live-service-enquiries.mjs <immutable published business-site image>");
    process.exitCode = 1;
  } else {
    const { status, failures } = await checkLiveServiceEnquiries(expectedImage);
    if (status === "pending") {
      console.error("Live service enquiries pending. The expected image is not verified on all serving replicas.");
      process.exitCode = 2;
    } else if (status === "failed") {
      for (const failure of failures) console.error(failure);
      process.exitCode = 1;
    } else {
      console.log("Six live service enquiries passed for the expected release image.");
    }
  }
}
