// Browser checks use only the generated site and the Go link checker's fictional
// pages. Nothing listens on a port. All requests are answered here or blocked.
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import { basename, join } from "node:path";
import { doubleText, inspectPage, launchBrowser, preparePage } from "./accessibility.mjs";

const origin = "http://127.0.0.1:3109";
const [, , area, input] = process.argv;
assert.ok(["public", "portal"].includes(area) && input, "expected public <build directory> or portal <fixture file>");
const isPublic = area === "public";
const { checkPublic, checkNotFoundKeyboard } = isPublic ? await import("./public-accessibility.mjs") : {};
const { inspectPortal, checkAccountDeletionKeyboard, checkApplicationFileKeyboard } = isPublic ? {} : await import("./portal-accessibility.mjs");
const accountDeletionFixture = doc => doc.HTML.includes("data-customer-account-delete>");

async function publicDocuments() {
  const paths = (await readdir(input, { recursive: true }))
    .filter(file => file.endsWith(".html")).map(file => "/" + file.replace(/index\.html$/, "")).sort();
  const { frontendEntries } = await import("../web/src/public-routes.ts");
  const expected = frontendEntries("true", "true", "true", "true", "true", "true", "true", "true", "true").filter(path => path.endsWith("/"));
  assert.deepEqual(paths, [...expected, "/404.html", "/da/404.html"].sort(), "check every published page, including both 404s");
  return Promise.all(paths.map(async path => ({
    Name: path, Language: path.startsWith("/da/") ? "da" : "en",
    HTML: await readFile(join(input, path, path.endsWith("/") ? "index.html" : ""), "utf8"),
  })));
}

const documents = isPublic ? await publicDocuments() : JSON.parse(await readFile(input, "utf8"));
if (isPublic) {
  const { companyRedirect } = await import("./public-build.mjs");
  for (const prefix of ["", "da/"]) {
    documents.push({ Name: "/" + prefix + "company/?identity=off", Language: prefix ? "da" : "en", HTML: companyRedirect(prefix) });
  }
}
assert.equal(new Set(documents.map(doc => doc.Name)).size, documents.length, "each state needs its own name");
for (const language of ["en", "da"]) {
  assert.ok(documents.some(doc => doc.Language === language), "missing " + language);
  if (!isPublic) {
    assert.ok(documents.some(doc => doc.Language === language && accountDeletionFixture(doc)), `missing ${language} account deletion fixture`);
  }
}

const browser = await launchBrowser();
const failures = [];
let visited = 0;
let completed = 0;
const queue = documents.values();

// Expressive Code makes wide code focusable a quarter of a second after each resize.
// Give it time. If it never does, the scan reports the code block as before.
function codeBlocksReady(page) {
  return page.waitForFunction(() => [...document.querySelectorAll(".expressive-code pre")]
    .every(pre => pre.scrollWidth <= pre.clientWidth || pre.hasAttribute("tabindex")), null, { timeout: 5000 }).catch(() => {});
}

async function worker() {
  const page = await browser.newPage({ serviceWorkers: "block", reducedMotion: "reduce" });
  await preparePage(page);
  let current;
  const assets = new Set();
  await page.route("**/*", async route => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin || request.method() !== "GET") return route.abort();
    if (request.isNavigationRequest()) {
      // Inspect native continuation links before an automatic redirect can leave the document.
      const body = current.HTML.replace('http-equiv="refresh"', 'data-http-equiv="refresh"');
      return route.fulfill({ contentType: "text/html; charset=utf-8", body });
    }
    const path = decodeURIComponent(url.pathname);
    if (current.HTML.includes("data-destination=") && request.resourceType() === "script") {
      return route.fulfill({ contentType: "text/javascript", body: "" });
    }
    if (path.split("/").includes("..")) return route.abort();
    const file = isPublic ? join(input, path) : join("server/internal/identity/web", basename(path));
    try {
      await route.fulfill({ path: file });
    } catch {
      assets.add(path);
      await route.abort();
    }
  });

  for (const doc of queue) {
    current = doc;
    const path = isPublic ? doc.Name : "/portal/?lang=" + doc.Language;
    await page.goto(origin + path);
    await page.evaluate(() => document.fonts.ready);
    if (!isPublic && doc.Name.startsWith("workspace-chat-")) await checkWorkspaceChat(page, doc.Language);
    if (!isPublic && accountDeletionFixture(doc)) await checkAccountDeletionKeyboard(page, doc.Language);
    if (!isPublic && doc.Name.startsWith("repository-application-file-")) await checkApplicationFileKeyboard(page, doc.Language);
    const issues = new Map();
    for (const scheme of ["light", "dark"]) {
      if (scheme === "dark") {
        // Also expose controls and help in native disclosures, without submitting a form.
        await page.evaluate(() => {
          for (const details of document.querySelectorAll("details")) details.open = true;
        });
      }
      await page.emulateMedia({ colorScheme: scheme });
      for (const width of [320, 768, 1280]) {
        await page.setViewportSize({ width, height: 800 });
        for (const scale of [100, 200]) {
          if (scale === 200) await doubleText(page);
          // Check both mobile and desktop semantics, with contrast in both themes.
          // Recheck target geometry and overflow at every size and text scale.
          const scan = scale === 100 && width === (scheme === "light" ? 320 : 1280);
          if (scan && isPublic) await codeBlocksReady(page);
          const errors = await inspectPage(page, doc.Language, scan);
          if (isPublic) errors.push(...await checkPublic(page, path, scheme === "dark" && width === 320 && scale === 200));
          else errors.push(...await inspectPortal(page));
          for (const error of errors) {
            if (!issues.has(error)) issues.set(error, [scheme, width, scale].join("/"));
          }
          visited++;
        }
        await page.evaluate(() => {
          for (const [node, size, priority] of window.originalSizes) {
            node.style.setProperty("font-size", size, priority);
          }
          delete window.originalSizes;
        });
      }
    }
    if (isPublic && path.endsWith("/404.html")) {
      await checkNotFoundKeyboard(page, doc.Language);
      console.log(path, "360 px keyboard check passed in light and dark");
    }
    for (const [error, example] of issues) {
      const report = [doc.Name, example, error].join(" ");
      failures.push(report);
      console.error(report);
    }
    if (++completed % 20 === 0) console.log(completed, "documents checked");
  }
  assert.deepEqual([...assets], [], "local assets must load");
  // Exercise the same checker against a deliberately broken copy of the last document.
  // Inject only in memory, after the unmodified page has passed through every layout.
  await page.evaluate(() => {
    const broken = document.createElement("button");
    broken.id = "deliberate-fault";
    broken.style.minWidth = "200vw";
    document.body.append(broken);
  });
  const defects = await inspectPage(page, current.Language);
  assert.ok(defects.some(error => error.startsWith("button-name ") && error.includes("deliberate-fault")),
    "the checker accepted an unnamed button");
  assert.ok(defects.includes("horizontal overflow"), "the checker accepted an oversized button");
  await page.close();
}

try {
  await Promise.all([worker(), worker()]);
  assert.equal(visited, documents.length * 12);
  console.log(area, documents.length, "documents,", visited, "layouts,", failures.length, "failures");
  assert.equal(failures.length, 0, "accessibility regressions");
} finally {
  await browser.close();
}

// Exercise only the local fixture. No portal or Mattermost server is contacted.
async function checkWorkspaceChat(page, lang) {
  const pattern = "**/portal/chat*";
  const actions = [];
  await page.route(pattern, async route => {
    const request = route.request();
    assert.equal(request.headers()["x-chat-workspace"], "fictional-workspace");
    if (request.method() === "POST") {
      const fields = new URLSearchParams(request.postData());
      assert.equal(fields.get("csrf_token"), "fixture");
      assert.equal(fields.get("binding"), "fictional-workspace");
      assert.ok(fields.get("nonce"));
      const action = fields.get("action") || "message";
      if (action === "message") assert.equal(fields.get("message"), "Example");
      else {
        assert.equal(fields.get("ref"), action === "accept" ? "offer" : "active");
        assert.ok(!fields.has("message"));
      }
      actions.push(action);
      return route.fulfill({ status: 204 });
    }
    const active = actions.length === 1;
    const action = active ? "stop" : "accept";
    const controls = actions.length > 1 ? "" :
      `<input type="hidden" form="assistant-choice" name="ref" value="${active ? "active" : "offer"}">
       <button type="submit" form="assistant-choice" name="action" value="${action}">${action}</button>`;
    return route.fulfill({
      contentType: "text/html",
      body: `<div id="chat-log" data-binding="fictional-workspace">${controls}</div>`,
    });
  });
  const button = page.locator(".support-launcher");
  const panel = page.locator("#support-panel");
  await button.click();
  const accept = panel.locator('[value="accept"]');
  await accept.waitFor({ timeout: 5000 });
  assert.deepEqual(actions, []);
  const initial = page.viewportSize();
  for (const width of [320, 1280]) {
    await page.setViewportSize({ width, height: 720 });
    const box = await panel.boundingBox();
    assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= width && box.y + box.height <= 720);
  }
  if (initial) await page.setViewportSize(initial);
  await panel.locator("[data-call]").click();
  const input = panel.locator("textarea");
  assert.match(await input.inputValue(), lang === "da" ? /samtale/ : /call/);
  await input.fill("Example");
  await accept.click();
  const stop = panel.locator('[value="stop"]');
  await stop.click({ timeout: 5000 });
  await stop.waitFor({ state: "hidden", timeout: 5000 });
  assert.equal(await input.inputValue(), "Example");
  await panel.locator('.chat-composer [type="submit"]').click();
  await page.waitForFunction(() => document.querySelector("#support-panel textarea").value === "");
  assert.deepEqual(actions, ["accept", "stop", "message"]);
  await page.keyboard.press("Escape");
  assert.ok(await panel.isHidden());
  assert.ok(await button.evaluate(element => element === document.activeElement));
  await page.unroute(pattern);
}
