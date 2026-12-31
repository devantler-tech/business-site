import assert from "node:assert/strict";
import { copyFileSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { load } from "js-yaml";
import { selectFamilies } from "./identity-cohorts.mjs";
import { collect } from "./portal-coverage.mjs";

const { jobs } = load(readFileSync(".github/workflows/ci.yaml", "utf8"));
const matrix = jobs["test-portal-flows"];
const runners = ["identity", ...matrix.strategy.matrix.cohort];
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

const examples = {
  core: "TestRuntime", commerce: "TestOrder", payments: "TestPaid", projects: "TestProgress",
  statements: "TestAChange", "requests-appointments": "TestRequest", work: "TestWorkApproval",
  "work-reviews": "TestWorkReview", leases: "TestWorkLeaseRenewal", "lease-claims": "TestWorkLeaseClaim",
  suggestions: "TestSuggestionReview", "suggestion-leases": "TestSuggestionLease",
  "automatic-suggestions": "TestAutomaticLease",
  private: "TestPrivate", agreements: "TestProposal", retention: "TestRetention", operator: "TestOperatorDirectory",
  "operator-inbox": "TestOperatorInbox", "contact-migration": "TestContact", journeys: "TestCustomerHome",
  broker: "TestBroker", "project-lifecycle": "TestHosting",
};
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
  for (const runner of runners) {
    const dir = join(root, prefix + runner);
    mkdirSync(dir);
    const steps = runner === "identity" ? jobs["test-portal-identity"].steps :
      matrix.steps.filter(step => step.if === "matrix.cohort == '" + runner + "'");
    for (const step of steps) {
      const group = step.run?.match(/-coverprofile=coverage-([a-z-]+)\.out/)?.[1];
      if (!group) continue;
      const Test = examples[group];
      put(dir, "test-" + group + ".jsonl", events([{ Action: "run", Test }, { Action: "pass", Test }]));
      put(dir, "coverage-" + group + ".out", profile);
    }
    if (runner === "identity") {
      put(dir, "portal-shape.out", profile);
      put(dir, "test-inventory.jsonl", events(Object.values(examples).map(Output => ({ Action: "output", Output }))));
    }
  }
  return { root, files };
}

test("all groups contribute once, excluding reference initialization hits", t => {
  const { root } = fixture(t);
  assert.equal(collect(root, env), profile.replace(" 1 1\n", " 1 " + selectFamilies([]).length + "\n"));
});

for (const [label, mutate] of [
  ["missing runner", (f, root) => rmSync(join(root, prefix + "flows"), { recursive: true })],
  ["missing group", f => { rmSync(f["test-leases.jsonl"]); rmSync(f["coverage-leases.out"]); }],
  ["duplicate group", (f, root) => copyFileSync(f["coverage-core.out"], join(root, prefix + "access", "coverage-core.out"))],
  ["repeated test", f => writeFileSync(f["test-core.jsonl"], events(["run", "pass", "run", "pass"].map(Action => ({ Action, Test: "TestRuntime" }))))],
  ["failed test", f => writeFileSync(f["test-core.jsonl"], events([{ Action: "run", Test: "TestRuntime" }, { Action: "fail", Test: "TestRuntime" }]))],
  ["missing test", f => writeFileSync(f["test-core.jsonl"], events([]))],
  ["missing profile", f => rmSync(f["coverage-core.out"])],
  ["missing reference", f => rmSync(f["portal-shape.out"])],
  ["same missing block everywhere", f => {
    for (const group of selectFamilies([])) writeFileSync(f["coverage-" + group + ".out"], profile.slice(0, profile.lastIndexOf("example.test")));
  }],
  ["one truncated profile", f => writeFileSync(f["coverage-core.out"], profile.slice(0, profile.lastIndexOf("example.test")))],
  ["unsafe counter", f => writeFileSync(f["coverage-core.out"], profile.replace(" 2 0", " 2 9007199254740992"))],
  ["wrong mode", f => writeFileSync(f["coverage-core.out"], profile.replace("atomic", "set"))],
  ["foreign block", f => writeFileSync(f["coverage-core.out"], profile.replace("p.go", "q.go"))],
  ["changed statement count", f => writeFileSync(f["coverage-core.out"], profile.replace(" 2 0", " 1 0"))],
  ["duplicate block", f => writeFileSync(f["coverage-core.out"], profile.replace("3.1,4.2", "1.1,2.2"))],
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
