// A miss before selecting the queue runs normal CI. A mismatch after selection stops publication.
import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { appendFileSync, closeSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const repo = "devantler-tech/business-site";
const repositoryId = 1409101115;
const workflowId = 377703496;
const workflow = ".github/workflows/ci.yaml";
const images = {
  combined: ["business-site-container", "business-site-runtime.tar.gz", "image.tar.gz"],
  production: ["business-site-production-container", "business-site-production-runtime.tar.gz", "production-image.tar.gz"],
};
const conditional = {
  docs: "build-docs", "docs-deps": "audit-docs", "docs-audit-contract": "test-docs-audit-wrapper",
  "docs-npm-toolchain": "test-docs-npm-toolchain", "active-projects": "drift-check-active-projects",
};
const uploads = {
  "test-combined-runtime": "Upload tested container",
  "test-production-runtime": "Upload tested production container",
};

function inventory(page, key) {
  const rows = page[key];
  assert.ok(Array.isArray(rows) && rows.length === page.total_count && rows.length <= 100);
  assert.ok(rows.every(row => Number.isSafeInteger(row.id) && row.id > 0));
  assert.equal(new Set(rows.map(row => row.id)).size, rows.length);
  return rows;
}

function checkJobs(jobs, run, filters) {
  assert.ok(Array.isArray(filters) && filters.every(key => typeof key === "string" && Object.hasOwn(conditional, key)));
  assert.equal(new Set(filters).size, filters.length);
  const required = [
    "changes", "test-repository-contracts", "test-portal-identity", "test-portal-quality",
    "test-tenant-admission", "test-portal-accessibility", "test-portal-contact", "CI - Required Checks", ...Object.keys(uploads),
    ...["flows", "billing", "operator", "journeys", "access", "orders", "suggestions", "additional",
      "batch-10", "batch-11", "batch-12"].map(name => `test-portal-flows (${name})`),
  ];
  const skipped = ["queue", "portal-coverage", "Lint the whole repository", "publish-container"];
  (filters.includes("docs") ? required : skipped).push("test-svelte-company");
  for (const [key, name] of Object.entries(conditional)) (filters.includes(key) ? required : skipped).push(name);
  assert.deepEqual(jobs.map(job => job.name).sort(), [...required, ...skipped].sort());
  for (const job of jobs) {
    assert.ok(job.run_id === run.id && job.run_attempt === 1 && job.workflow_name === "CI" &&
      job.head_sha === run.head_sha && job.head_branch === run.head_branch && job.status === "completed");
    assert.equal(job.conclusion, required.includes(job.name) ? "success" : "skipped");
    if (uploads[job.name]) {
      const steps = job.steps.filter(step => step.name === uploads[job.name]);
      assert.ok(steps.length === 1 && steps[0].status === "completed" && steps[0].conclusion === "success");
    }
  }
}

// The artifacts API identifies the run but not the producing attempt. Never mix attempts.
export function snapshot(env, get) {
  const { GITHUB_SHA: source, BEFORE: base } = env;
  assert.equal(env.GITHUB_REPOSITORY, repo);
  assert.equal(env.GITHUB_REF, "refs/heads/main");
  assert.equal(env.GITHUB_EVENT_NAME, "push");
  assert.equal(env.GITHUB_WORKFLOW_SHA, source);
  for (const sha of [source, base]) assert.match(sha, /^(?!0{40}$)[a-f0-9]{40}$/);
  const runs = inventory(get(`runs?event=merge_group&head_sha=${source}&per_page=100`), "workflow_runs")
    .filter(run => run.workflow_id === workflowId || run.path === workflow);
  assert.equal(runs.length, 1);
  const [{ id, head_branch: branch }] = runs;
  assert.match(branch, new RegExp(`^gh-readonly-queue/main/pr-[1-9][0-9]*-${base}$`));
  const path = `runs/${id}`;
  function checkRun(run) {
    assert.ok(run.id === id && run.run_attempt === 1 && run.previous_attempt_url === null &&
      run.name === "CI" && run.workflow_id === workflowId && run.path === workflow &&
      run.event === "merge_group" && run.head_branch === branch && run.head_sha === source &&
      run.head_commit.id === source && run.status === "completed" && run.conclusion === "success");
    for (const repository of [run.repository, run.head_repository]) {
      assert.ok(repository.id === repositoryId && repository.full_name === repo);
    }
  }
  checkRun(runs[0]);
  checkRun(get(`${path}/attempts/1`));
  checkJobs(inventory(get(`${path}/attempts/1/jobs?per_page=100`), "jobs"), runs[0], JSON.parse(env.FILTERS));
  const artifacts = inventory(get(`${path}/artifacts?per_page=100`), "artifacts");
  const evidence = { run: id, attempt: 1, source, branch };
  for (const [kind, [name]] of Object.entries(images)) {
    const matches = artifacts.filter(item => item.name === name);
    assert.equal(matches.length, 1);
    const [{ workflow_run: owner, id: artifact, size_in_bytes: size, digest, expired, expires_at: expiry }] = matches;
    assert.ok(owner.id === id && owner.head_sha === source && owner.head_branch === branch &&
      owner.repository_id === repositoryId && owner.head_repository_id === repositoryId);
    assert.ok(expired === false && typeof expiry === "string" && Date.parse(expiry) > Date.now());
    assert.ok(Number.isSafeInteger(size) && size > 0 && size <= 512 * 1024 * 1024);
    assert.match(digest, /^sha256:[a-f0-9]{64}$/);
    evidence[kind] = { id: artifact, size, digest };
  }
  checkRun(get(path)); // A rerun could have started while reading the first attempt.
  return evidence;
}

const api = route => ["api", "--hostname", "github.com", `repos/${repo}/actions/${route}`];
const get = route => JSON.parse(execFileSync("gh", api(route), { timeout: 10000, maxBuffer: 8 * 1024 * 1024 }));
const unzip = { timeout: 30000, env: { PATH: process.env.PATH, LC_ALL: "C" } };
async function download(file, { id, size, digest }, members, mode) {
  const { stdout } = await promisify(execFile)("gh", api(`artifacts/${id}/zip`),
    { encoding: "buffer", timeout: 60000, maxBuffer: size });
  assert.equal(stdout.length, size);
  assert.equal("sha256:" + createHash("sha256").update(stdout).digest("hex"), digest);
  writeFileSync(file, stdout, { flag: "wx" });
  // Info-ZIP long format with numeric dates. Allow only the two ordinary files.
  const listing = execFileSync("unzip", ["-Z", "-l", "-T", file], unzip).toString().trimEnd().split("\n");
  const names = listing.slice(2, -1).map(line => {
    const fields = line.split(/\s+/);
    assert.ok(fields.length === 9 && fields[0].startsWith("-") && +fields[3] > 0 && +fields[3] <= 512 * 1024 * 1024);
    return fields[8];
  });
  assert.deepEqual(names.sort(), members.sort());
  // The publisher checks the same CRCs while extracting the two named files.
  if (mode === "select") await promisify(execFile)("unzip", ["-tqq", file], unzip);
}

async function main(mode, env) {
  assert.ok(["select", "verify", "confirm"].includes(mode));
  assert.match(env.GITHUB_RUN_ATTEMPT, mode === "select" ? /^1$/ : /^[1-9]\d*$/);
  assert.equal(execFileSync("git", ["rev-parse", "HEAD"], { encoding: "utf8" }).trim(), env.GITHUB_SHA);
  const evidence = snapshot(env, get);
  if (mode !== "select") assert.deepEqual(evidence, JSON.parse(env.EVIDENCE));
  if (mode === "confirm") return;
  const scratch = mkdtempSync(join(env.RUNNER_TEMP, "queue-"));
  const archive = kind => join(scratch, kind + ".zip");
  try {
    await Promise.all(Object.entries(images).map(([kind, [, ...members]]) =>
      download(archive(kind), evidence[kind], members, mode)));
    assert.deepEqual(snapshot(env, get), evidence);
    if (mode === "select") {
      appendFileSync(env.GITHUB_OUTPUT, `evidence=${JSON.stringify(evidence)}\n`);
      return;
    }
    // Never let an archive choose where a file is created.
    const target = "runtime-dist/container";
    mkdirSync("runtime-dist");
    mkdirSync(target);
    for (const [kind, [, ...members]] of Object.entries(images)) for (const name of members) {
      const fd = openSync(join(target, name), "wx");
      try { execFileSync("unzip", ["-p", archive(kind), name], { ...unzip, stdio: ["ignore", fd, "pipe"] }); }
      finally { closeSync(fd); }
    }
  } finally { rmSync(scratch, { recursive: true, force: true }); }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const mode = process.argv[2];
  try { await main(mode, process.env); }
  catch {
    if (mode === "select") console.log("No matching checked queue run. Run full CI.");
    else {
      console.error("::error::Queue evidence changed or became unavailable. Re-run all jobs for full main validation.");
      process.exitCode = 1;
    }
  }
}
