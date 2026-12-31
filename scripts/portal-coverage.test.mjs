import assert from "node:assert/strict";
import { copyFileSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { load } from "js-yaml";
import { collect } from "./portal-coverage.mjs";

const { jobs } = load(readFileSync(".github/workflows/ci.yaml", "utf8"));
const matrix = jobs["test-portal-flows"];
const runners = [{ cohort: "identity", batch: 0 }, ...matrix.strategy.matrix.include];
const shardCount = 48;
const env = { GITHUB_SHA: "a".repeat(40), GITHUB_RUN_ID: "43", GITHUB_RUN_ATTEMPT: "2" };
const prefix = `portal-${env.GITHUB_SHA}-43-2-`;
const pr = "github.event_name == 'pull_request'";

test("even a documentation PR requires complete coverage with read-only jobs", () => {
  const pattern = "portal-${{ github.sha }}-${{ github.run_id }}-${{ github.run_attempt }}-";
  const report = jobs["portal-coverage"];
  assert.equal(report.if, pr + " && !cancelled() && " +
    "needs.test-portal-identity.result == 'success' && needs.test-portal-flows.result == 'success'");
  assert.deepEqual(report.needs, ["test-portal-identity", "test-portal-flows"]);
  const reference = jobs["test-portal-identity"].steps.at(-2);
  assert.equal(reference.if, pr);
  assert.ok(reference.run.endsWith('diff -u "$RUNNER_TEMP/plain" "$RUNNER_TEMP/race"\n' +
    "go test -race -p=1 -count=1 -timeout=90s -run '^$' -coverprofile=portal-shape.out ./...\n"));
  assert.ok(jobs.status.needs.includes("portal-coverage"));
  assert.ok(jobs.status.steps[0].with["job-results"].includes(
    "needs.portal-coverage.result == (github.event_name == 'pull_request' && 'success' || 'skipped') && 'success' || 'failure'"));
  for (const job of [jobs["test-portal-identity"], matrix, report]) {
    assert.equal(job["timeout-minutes"], 10);
    assert.deepEqual(job.permissions, { contents: "read" });
    assert.equal(job.secrets, undefined);
    for (const step of job.steps) assert.ok(!step["continue-on-error"]);
    const upload = job.steps.at(-1);
    assert.match(upload.uses, /^actions\/upload-artifact@/);
    assert.equal(upload.with["if-no-files-found"], "error");
    if (job === report) continue;
    assert.equal(job.if, "${{ !cancelled() && needs.queue.outputs.evidence == '' }}");
    assert.equal(upload.if, pr);
    assert.equal(upload.with.name, pattern + (job === matrix ? "${{ matrix.cohort }}" : "identity"));
  }
  const download = report.steps.find(s => s.uses?.startsWith("actions/download-artifact@"));
  assert.deepEqual(download.with, { pattern: pattern + "*", path: "${{ runner.temp }}/portal" });
  assert.match(report.steps.at(-2).run, /^node \.\.\/scripts\/portal-coverage.mjs\ngo tool cover -func=coverage.out /);
});

const testName = shard => `TestRuntime${String(shard).padStart(2, "0")}`;
const profile = "mode: atomic\nexample.test/p.go:1.1,2.2 1 1\nexample.test/p.go:3.1,4.2 2 0\n";
const events = rows => [{ Action: "start" }, ...rows, { Action: "pass" }]
  .map(row => JSON.stringify({ Package: "example.test", ...row })).join("\n") + "\n";

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), "portal-groups-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const files = {};
  const put = (dir, name, data) => {
    files[name] = join(dir, name);
    writeFileSync(files[name], data, { flag: "wx" });
  };
  for (const { cohort, batch } of runners) {
    const dir = join(root, prefix + cohort);
    mkdirSync(dir);
    for (let shard = batch * 4 + 1; shard <= (batch + 1) * 4; shard++) {
      const Test = testName(shard);
      put(dir, `test-${shard}.jsonl`, events([{ Action: "run", Test }, { Action: "pass", Test }]));
      put(dir, `coverage-${shard}.out`, profile);
    }
    if (cohort === "identity") {
      put(dir, "portal-shape.out", profile);
      const inventory = Array.from({ length: shardCount }, (_, index) => ({ Action: "output", Output: testName(index + 1) }));
      put(dir, "test-inventory.jsonl", events(inventory));
    }
  }
  return { root, files };
}

test("all groups contribute once, excluding reference initialization hits", t => {
  assert.deepEqual(runners.slice(-3), [
    { cohort: "batch-10", batch: 9 },
    { cohort: "batch-11", batch: 10 },
    { cohort: "batch-12", batch: 11 },
  ]);
  const { root } = fixture(t);
  assert.equal(collect(root, env), profile.replace(" 1 1\n", ` 1 ${shardCount}\n`));
});

for (const [label, mutate] of [
  ["missing runner", (f, root) => rmSync(join(root, prefix + "flows"), { recursive: true })],
  ["missing shard", f => { rmSync(f["test-5.jsonl"]); rmSync(f["coverage-5.out"]); }],
  ["duplicate shard", (f, root) => copyFileSync(f["coverage-1.out"], join(root, prefix + "access", "coverage-1.out"))],
  ["missing final runner", (f, root) => rmSync(join(root, prefix + "batch-12"), { recursive: true })],
  ["final shard moved to a different runner", (f, root) => {
    for (const name of ["test-48.jsonl", "coverage-48.out"])
      renameSync(f[name], join(root, prefix + "batch-11", name));
  }],
  ["repeated test", f => writeFileSync(f["test-1.jsonl"], events(["run", "pass", "run", "pass"].map(Action => ({ Action, Test: testName(1) }))))],
  ["failed test", f => writeFileSync(f["test-1.jsonl"], events([{ Action: "run", Test: testName(1) }, { Action: "fail", Test: testName(1) }]))],
  ["missing test", f => writeFileSync(f["test-1.jsonl"], events([]))],
  ["missing profile", f => rmSync(f["coverage-1.out"])],
  ["missing reference", f => rmSync(f["portal-shape.out"])],
  ["same missing block everywhere", f => {
    for (let shard = 1; shard <= shardCount; shard++) writeFileSync(f[`coverage-${shard}.out`], profile.slice(0, profile.lastIndexOf("example.test")));
  }],
  ["one truncated profile", f => writeFileSync(f["coverage-1.out"], profile.slice(0, profile.lastIndexOf("example.test")))],
  ["unsafe counter", f => writeFileSync(f["coverage-1.out"], profile.replace(" 2 0", " 2 9007199254740992"))],
  ["wrong mode", f => writeFileSync(f["coverage-1.out"], profile.replace("atomic", "set"))],
  ["foreign block", f => writeFileSync(f["coverage-1.out"], profile.replace("p.go", "q.go"))],
  ["changed statement count", f => writeFileSync(f["coverage-1.out"], profile.replace(" 2 0", " 1 0"))],
  ["duplicate block", f => writeFileSync(f["coverage-1.out"], profile.replace("3.1,4.2", "1.1,2.2"))],
  ["earlier attempt", (f, root) => renameSync(join(root, prefix + "orders"), join(root, prefix.replace("-2-", "-1-") + "orders"))],
]) test("coverage refuses " + label, t => {
  const { root, files } = fixture(t);
  mutate(files, root);
  assert.throws(() => collect(root, env));
});
for (const key of ["GITHUB_SHA", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT"]) {
  test("coverage refuses a different " + key, t => {
    const { root } = fixture(t);
    assert.throws(() => collect(root, { ...env, [key]: "different" }));
  });
}
