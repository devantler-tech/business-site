import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { snapshot } from "./queue-evidence.mjs";

const source = "a".repeat(40);
const base = "b".repeat(40);
const branch = "gh-readonly-queue/main/pr-2235-" + base;
const repo = { id: 1409101115, full_name: "devantler-tech/business-site" };
const env = {
  GITHUB_REPOSITORY: repo.full_name, GITHUB_SHA: source, GITHUB_WORKFLOW_SHA: source,
  GITHUB_REF: "refs/heads/main", GITHUB_EVENT_NAME: "push", GITHUB_RUN_ATTEMPT: "1",
  BEFORE: base, FILTERS: '["docs","docs-audit-contract","docs-npm-toolchain","active-projects"]',
};
const page = (key, rows) => ({ total_count: rows.length, [key]: rows });
const step = name => ({ name, status: "completed", conclusion: "success" });
const upload = {
  "test-combined-runtime": "Upload tested container",
  "test-production-runtime": "Upload tested production container",
};

// Model the merge-group job census with the main-only probe skipped.
function records() {
  const run = {
    id: 11, ...step("CI"), run_attempt: 1, previous_attempt_url: null, event: "merge_group",
    path: ".github/workflows/ci.yaml", workflow_id: 377703496, head_branch: branch,
    head_sha: source, head_commit: { id: source }, repository: { ...repo }, head_repository: { ...repo },
  };
  const skipped = ["queue", "audit-docs", "portal-coverage", "Lint the whole repository", "publish-container"];
  const jobs = [
    "changes", "test-combined-runtime", "test-production-runtime", "CI - Required Checks",
    "build-docs", "test-svelte-company", "test-docs-audit-wrapper", "test-docs-npm-toolchain", "drift-check-active-projects",
    "test-repository-contracts", "test-portal-quality", "test-portal-identity", "test-tenant-admission",
    "test-portal-accessibility", "test-portal-contact", "test-portal-flows (billing)", "test-portal-flows (flows)",
    "test-portal-flows (operator)", "test-portal-flows (journeys)",
    "test-portal-flows (access)", "test-portal-flows (orders)", "test-portal-flows (suggestions)",
    "test-portal-flows (additional)", "test-portal-flows (batch-10)", "test-portal-flows (batch-11)",
    "test-portal-flows (batch-12)", ...skipped,
  ].map((name, i) => ({
    ...step(name), id: i + 1, run_id: 11, run_attempt: 1, workflow_name: "CI", head_sha: source, head_branch: branch,
    conclusion: skipped.includes(name) ? "skipped" : "success", steps: upload[name] ? [step(upload[name])] : [],
  }));
  const artifacts = ["business-site-container", "business-site-production-container"].map((name, i) => ({
    name, id: 21 + i, size_in_bytes: 10, digest: "sha256:" + "d".repeat(64), expired: false,
    expires_at: "2100-01-01T00:00:00Z", workflow_run: {
      id: 11, head_sha: source, head_branch: branch, repository_id: repo.id, head_repository_id: repo.id,
    },
  }));
  return {
    runs: page("workflow_runs", [structuredClone(run)]), run, attempt: structuredClone(run),
    jobs: page("jobs", jobs), artifacts: page("artifacts", artifacts),
  };
}

function inspect(data, changes = {}) {
  const routes = {
    [`runs?event=merge_group&head_sha=${source}&per_page=100`]: data.runs,
    "runs/11": data.run, "runs/11/attempts/1": data.attempt,
    "runs/11/attempts/1/jobs?per_page=100": data.jobs, "runs/11/artifacts?per_page=100": data.artifacts,
  };
  return snapshot({ ...env, ...changes }, route => routes[route]);
}

test("reuse binds the exact queue run, main base, caller, conditional jobs and both artifacts", () => {
  const data = records();
  assert.equal(inspect(data).production.id, 22);
  const noDocs = records();
  for (const job of noDocs.jobs.jobs) {
    if (["build-docs", "test-svelte-company"].includes(job.name)) job.conclusion = "skipped";
  }
  const withoutDocs = JSON.stringify(JSON.parse(env.FILTERS).filter(name => name !== "docs"));
  assert.equal(inspect(noDocs, { FILTERS: withoutDocs }).production.id, 22);
  for (const changes of [
    { GITHUB_REF: "refs/heads/topic" }, { GITHUB_REPOSITORY: "other/business-site" },
    { GITHUB_EVENT_NAME: "pull_request" }, { GITHUB_WORKFLOW_SHA: base }, { BEFORE: source },
    { FILTERS: "[]" }, { FILTERS: '["unknown"]' }, { FILTERS: "invalid" },
  ]) assert.throws(() => inspect(data, changes));
  const docs = data.jobs.jobs.find(job => job.name === "audit-docs");
  docs.conclusion = "success";
  const filters = [...JSON.parse(env.FILTERS), "docs-deps"];
  assert.equal(inspect(data, { FILTERS: JSON.stringify(filters) }).combined.id, 21);
  for (const mutation of [
    { event: "push" }, { head_branch: "gh-readonly-queue/other/pr-2235-" + base },
    { path: ".github/workflows/other.yaml" }, { workflow_id: 1 }, { head_sha: base },
    { head_repository: { ...repo, id: 9 } }, { repository: { ...repo, full_name: "fork/business-site" } },
    { status: "in_progress" }, { conclusion: "failure" }, { run_attempt: 2 },
  ]) for (const record of [d => d.run, d => d.attempt, d => d.runs.workflow_runs[0]]) {
    const changed = records();
    Object.assign(record(changed), mutation);
    assert.throws(() => inspect(changed));
  }
});

test("reject truncated pages, ambiguous evidence, missing jobs and failed matrix children", () => {
  for (const key of ["jobs", "runs", "artifacts"]) {
    const data = records();
    data[key].total_count++;
    assert.throws(() => inspect(data));
  }
  for (const [name, key] of [["runs", "workflow_runs"], ["artifacts", "artifacts"], ["jobs", "jobs"]]) {
    const data = records();
    const rows = data[name][key];
    data[name] = page(key, [...rows, { ...rows[0], id: 99 }]);
    assert.throws(() => inspect(data));
    data[name] = page(key, rows.slice(1));
    assert.throws(() => inspect(data));
  }
  for (const job of records().jobs.jobs) {
    const data = records();
    const missing = records();
    missing.jobs = page("jobs", missing.jobs.jobs.filter(item => item.name !== job.name));
    assert.throws(() => inspect(missing), job.name);
    const changed = data.jobs.jobs.find(item => item.name === job.name);
    for (const result of ["success", "skipped", "failure", "cancelled"]) {
      if (result === job.conclusion) continue;
      changed.conclusion = result;
      assert.throws(() => inspect(data), job.name);
    }
    changed.conclusion = job.conclusion;
    changed.run_attempt++;
    assert.throws(() => inspect(data));
    if (upload[job.name]) {
      changed.run_attempt = 1;
      changed.steps[0].conclusion = "skipped";
      assert.throws(() => inspect(data));
    }
  }
});

test("both containers must be current, complete, same-source queue artifacts", () => {
  for (const i of [0, 1]) for (const change of [
    { name: "other" }, { expired: true }, { expires_at: "2020-01-01T00:00:00Z" },
    { size_in_bytes: 0 }, { digest: undefined }, { digest: "sha256:bad" },
    ...[{ id: 55 }, { head_repository_id: 1 }, { head_sha: base }, { head_branch: "main" }]
      .map(fields => ({ workflow_run: { ...records().artifacts.artifacts[i].workflow_run, ...fields } })),
  ]) {
    const data = records();
    Object.assign(data.artifacts.artifacts[i], change);
    assert.throws(() => inspect(data));
  }
});

const members = [
  ["business-site-runtime.tar.gz", "image.tar.gz"],
  ["business-site-production-runtime.tar.gz", "production-image.tar.gz"],
];
function fixture(t) {
  const cwd = mkdtempSync(join(tmpdir(), "queue-evidence-"));
  t.after(() => rmSync(cwd, { force: true, recursive: true }));
  const write = (name, body) => writeFileSync(join(cwd, name), body, { mode: 0o700 });
  const data = records();
  write("git", `#!/bin/bash\n[ "$*" = "rev-parse HEAD" ] && echo ${source}\n`);
  write("gh", `#!/bin/bash
set -eu
[[ "$1 $2 $3" == "api --hostname github.com" ]]
case "$4" in
  */runs\\?*) cat runs ;;
  */runs/11) if [[ -f changed ]]; then cat changed; else cat run; fi ;;
  */attempts/1) cat attempt ;;
  */attempts/1/jobs\\?*) cat jobs ;;
  */runs/11/artifacts\\?*) cat artifacts ;;
  */artifacts/21/zip) if [[ -f race ]]; then cp race changed; fi; cat 21.zip ;;
  */artifacts/22/zip) cat 22.zip ;;
  *) exit 1 ;;
esac\n`);
  function pack(index, names, corrupt = false) {
    for (const name of names) write(name, "contents of " + name);
    const bytes = execFileSync("zip", ["-q0", "-", ...names], { cwd });
    if (corrupt) bytes[bytes.indexOf("contents of")] ^= 1;
    const artifact = data.artifacts.artifacts[index];
    write(artifact.id + ".zip", bytes);
    artifact.size_in_bytes = bytes.length;
    artifact.digest = "sha256:" + createHash("sha256").update(bytes).digest("hex");
  }
  members.forEach((names, i) => pack(i, names));
  const command = (mode, changes = {}) => {
    for (const [key, record] of Object.entries(data)) write(key, JSON.stringify(record));
    write("output", "");
    const result = spawnSync(process.execPath, [resolve("scripts/queue-evidence.mjs"), mode], {
      cwd, encoding: "utf8", env: {
        ...env, PATH: cwd + ":" + process.env.PATH, RUNNER_TEMP: cwd, GITHUB_OUTPUT: join(cwd, "output"), ...changes,
      },
    });
    assert.ifError(result.error);
    return { status: result.status, output: readFileSync(join(cwd, "output"), "utf8") };
  };
  return { data, command, write, pack, dir: join(cwd, "runtime-dist/container") };
}

test("selection fetches and checks the pair, publication verifies it again before extracting", t => {
  const { data, command, dir } = fixture(t);
  const evidence = JSON.stringify(inspect(data));
  assert.deepEqual(command("select"), { status: 0, output: `evidence=${evidence}\n` });
  assert.ok(!existsSync(dir));
  const retry = { GITHUB_RUN_ATTEMPT: "2", EVIDENCE: evidence };
  assert.deepEqual(command("verify", retry), { status: 0, output: "" });
  assert.deepEqual(readdirSync(dir).sort(), members.flat().sort());
  for (const name of members.flat()) assert.equal(readFileSync(join(dir, name), "utf8"), "contents of " + name);
  assert.equal(command("confirm", retry).status, 0);
  data.artifacts.artifacts[1].digest = "sha256:" + "0".repeat(64);
  assert.equal(command("confirm", retry).status, 1);
  data.artifacts.artifacts[1].digest = JSON.parse(evidence).production.digest;
  data.artifacts.artifacts[1].id++;
  assert.equal(command("confirm", retry).status, 1);
});

test("misses use full CI, changed inputs after selection refuse publication", t => {
  const { command, data, write, pack, dir } = fixture(t);
  const selected = { EVIDENCE: JSON.stringify(inspect(data)) };
  const miss = { status: 0, output: "" };
  assert.deepEqual(command("select", { GITHUB_RUN_ATTEMPT: "2" }), miss);
  data.artifacts.artifacts[0].digest = "sha256:" + "0".repeat(64);
  assert.deepEqual(command("select"), miss);
  assert.equal(command("verify", selected).status, 1);
  data.artifacts.artifacts[0].digest = JSON.parse(selected.EVIDENCE).combined.digest;
  write("21.zip", "truncated");
  assert.deepEqual(command("select"), miss);
  assert.equal(command("verify", selected).status, 1);
  pack(0, [...members[0], "extra"]);
  assert.deepEqual(command("select"), miss);
  pack(0, members[0], true);
  assert.deepEqual(command("select"), miss);
  pack(0, members[0]);
  write("race", JSON.stringify({ ...data.run, run_attempt: 2 }));
  assert.deepEqual(command("select"), miss);
  assert.equal(command("confirm", selected).status, 1);
  assert.ok(!existsSync(dir));
});
