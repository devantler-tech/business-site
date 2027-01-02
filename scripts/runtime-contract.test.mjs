// cspell:words mapfile
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import test from "node:test";
import * as yaml from "js-yaml";

const workflow = yaml.load(readFileSync(".github/workflows/ci.yaml", "utf8"));
const validation = "${{ !cancelled() && needs.queue.outputs.evidence == '' }}";
test("required checks retain the public and portal browser runs and both keyboard journeys", () => {
  const { jobs } = workflow;
  for (const [job, command] of [
    ["build-docs", "bash scripts/check-svelte-frontend.sh --frontend-only"],
    ["test-svelte-company", "bash scripts/check-svelte-company.sh"],
    ["test-portal-accessibility", "bash scripts/check-portal-accessibility.sh"],
    ["test-portal-accessibility", "TestPortalKeyboardJourney"],
  ]) {
    assert.ok(jobs.status.needs.includes(job));
    const step = jobs[job].steps.find(step => step.run?.includes(command));
    assert.ok(step, command);
    assert.equal(step.if, undefined);
    assert.ok(!step["continue-on-error"]);
    if (command === "TestPortalKeyboardJourney") {
      assert.equal(jobs[job].needs, "queue");
      assert.equal(jobs[job].if, validation);
      assert.ok(!jobs[job]["continue-on-error"]);
      assert.deepEqual(jobs[job].services, jobs["test-portal-identity"].services);
      assert.match(step.run, /for lang in en da; do/);
      assert.match(step.run, /-tags=portalvisual/);
    }
  }
  const shell = name => readFileSync("scripts/check-" + name + ".sh", "utf8").replace(/^\s*#.*$/gm, "");
  assert.ok(shell("svelte-frontend").includes("bash scripts/check-svelte-company.sh"));
  assert.ok(shell("svelte-company").includes("node scripts/check-accessibility.mjs public web/build"));
  assert.ok(shell("portal-accessibility").includes("node scripts/check-accessibility.mjs portal"));
});

test("the two docs jobs run every standalone frontend check once and propagate failures", () => {
  const { jobs } = workflow;
  const docs = jobs["build-docs"], company = jobs["test-svelte-company"];
  assert.equal(company.if, docs.if);
  assert.deepEqual(company.needs, docs.needs);
  assert.deepEqual(company.permissions, { contents: "read" });
  assert.deepEqual(company.steps.slice(0, -1), docs.steps.filter(s => s.uses?.startsWith("actions/checkout@") ||
    s.uses?.startsWith("actions/setup-node@") || s.run === "npm ci"));
  for (const job of [docs, company]) {
    assert.ok(!job["continue-on-error"]);
    for (const step of job.steps) {
      assert.equal(step.if, undefined);
      assert.ok(!step["continue-on-error"]);
    }
  }
  const commands = [docs, company].flatMap(job => job.steps.map(s => s.run).filter(s => s?.includes("check-svelte-")));
  assert.deepEqual(commands, ["bash scripts/check-svelte-frontend.sh --frontend-only", "bash scripts/check-svelte-company.sh"]);

  // Record the real shell sequence without rebuilding the site. Fail each command in turn.
  function trace(args, fail = "") {
    return spawnSync("bash", ["-c", `
      record() { echo "$*"; [[ "$*" != "$FAIL" ]]; }
      npm() { record npm "$@"; }
      node() { record node "$@"; }
      bash() { record bash "$@"; }
      source scripts/check-svelte-frontend.sh "$@"
    `, "frontend", ...args], { encoding: "utf8", env: { ...process.env, FAIL: fail } });
  }
  const standalone = trace([]), args = commands[0].split(" ").slice(2), frontend = trace(args);
  assert.equal(standalone.status, 0, standalone.stderr);
  assert.equal(frontend.status, 0, frontend.stderr);
  assert.equal(frontend.stdout + commands[1] + "\n", standalone.stdout);
  const checks = standalone.stdout.trim().split("\n");
  assert.equal(checks.length, 21);
  assert.equal(new Set(checks).size, checks.length);
  for (const check of checks) {
    assert.equal(trace(check === commands[1] ? [] : args, check).status, 1, check);
  }
});

test("generated lint reports stay ignored without excluding source", () => {
  for (const path of [
    "megalinter-reports/megalinter.log",
    "megalinter-reports/updated_sources/megalinter-reports/sbom/trivy.json",
  ]) {
    const ignored = spawnSync(
      "git",
      ["-c", "core.excludesFile=/dev/null", "check-ignore", "--no-index", "--verbose", "--", path],
      { encoding: "utf8" },
    );
    assert.ifError(ignored.error);
    assert.equal(ignored.status, 0, `${path} must be ignored by the repository`);
    assert.match(ignored.stdout, /^\.gitignore:\d+:\/megalinter-reports\//);
  }
  for (const path of [
    "server/internal/identity/portal_links_test.go",
    "server/DEPENDENCIES.md",
    "scripts/runtime-contract.test.mjs",
  ]) {
    const source = spawnSync("git", ["-c", "core.excludesFile=/dev/null", "check-ignore", "--no-index", "--", path], {
      encoding: "utf8",
    });
    assert.ifError(source.error);
    assert.equal(source.status, 1, `${path} must remain eligible for validation and fixes`);
    assert.equal(source.stdout, "");
  }
});
test("the shipped source does not track generated lint reports", () => {
  const tracked = spawnSync("git", ["ls-files", "-z", "--", "megalinter-reports"], { encoding: "utf8" });
  assert.ifError(tracked.error);
  assert.equal(tracked.status, 0);
  assert.equal(tracked.stdout, "", "lint artifacts belong in the workflow artifact, not the application source");
});
const ordinaryShards = (step) => step.name === "Test and verify the assigned ordinary shards";
const ordinaryInventory = (step) => step.run ===
  "go test -race -cover ./... -list '^(Test|Example|Fuzz)' -count=1 -timeout=90s -json > test-inventory.jsonl";
const databaseProvision = (step) => step.run ===
  "psql -h localhost -U portal_fixture_owner -d postgres -v ON_ERROR_STOP=1 -f testdata/provision.sql";
const contactHost = (step) => step.run ===
  "go test -race -tags=contacttrialintegration ./internal/identity -run '^TestContactTrialHost' -count=1 -timeout=90s";
const contactHTTP = (step) => step.run === "bash scripts/check-go-contact.sh";

/** Reject missing, conditional or error-tolerant runtime checks in the actual CI workflow. */
function assertRuntime(workflow) {
  const job = workflow.jobs["test-portal-identity"];
  assert.equal(job.if, validation);
  const steps = job.steps;
  const flows = workflow.jobs["test-portal-flows"];
  const flowSteps = flows.steps;
  const contact = workflow.jobs["test-portal-contact"];
  assert.ok(contact, "retain the dedicated tagged contact job");
  const contactSteps = contact.steps;
  const quality = workflow.jobs["test-portal-quality"];
  assert.equal(quality.if, validation);
  assert.ok(quality["continue-on-error"] == null || quality["continue-on-error"] === false);
  const qualitySteps = quality.steps;
  const runtime = workflow.jobs["test-combined-runtime"];
  assert.equal(runtime.if, validation);
  assert.equal(runtime.needs, "queue");
  const packageSteps = runtime.steps;
  const node = steps.findIndex((s) => s.uses?.startsWith("actions/setup-node@"));
  const install = qualitySteps.findIndex((s) => s.run === "npm ci" && s["working-directory"] === ".");
  const qualityNode = qualitySteps.findIndex(s => s.uses?.startsWith("actions/setup-node@"));
  const qualityGo = qualitySteps.findIndex(s => s.uses?.startsWith("actions/setup-go@"));
  const go = steps.findIndex((s) => s.uses?.startsWith("actions/setup-go@"));
  const flowGo = flowSteps.findIndex((s) => s.uses?.startsWith("actions/setup-go@"));
  const compilerInstall = packageSteps.findIndex((s) => s.run === "npm --prefix web ci" && s["working-directory"] === ".");
  const database = steps.findIndex(databaseProvision);
  const flowDatabase = flowSteps.findIndex(databaseProvision);
  const contactCheckout = contactSteps.findIndex((s) => s.uses?.startsWith("actions/checkout@"));
  const contactGo = contactSteps.findIndex((s) => s.uses?.startsWith("actions/setup-go@"));
  const contactDatabase = contactSteps.findIndex(databaseProvision);
  const host = contactSteps.findIndex(contactHost);
  const contactIntegration = contactSteps.findIndex(contactHTTP);
  const ordinary = steps.findIndex(ordinaryShards);
  const flowOrdinary = flowSteps.findIndex(ordinaryShards);
  const identityInventory = steps.findIndex(ordinaryInventory);
  const flowInventory = flowSteps.findIndex(ordinaryInventory);
  const browser = steps.findIndex(
    (s) => s.run === "node --test scripts/portal-request-limits.test.mjs" && s["working-directory"] === ".",
  );
  const build = packageSteps.findIndex(
    (s) => s.run === "bash scripts/package-runtime.sh --release" && s["working-directory"] === ".",
  );
  const inventory = packageSteps.findIndex(
    (s) => s.run === "bash scripts/runtime-dependencies.test.sh" && s["working-directory"] === ".",
  );
  const smoke = packageSteps.findIndex(
    (s) => s.run === "node scripts/runtime-smoke.test.mjs runtime-dist" && s["working-directory"] === ".",
  );
  const extract = packageSteps.findIndex(
    (s) =>
      s.run?.includes('tar -xzf runtime-dist/business-site-runtime.tar.gz -C "$extracted"') &&
      s["working-directory"] === ".",
  );
  const uploadIndex = packageSteps.findIndex((s) => s.with?.name === "business-site-runtime");
  assert.equal(steps[node]?.with?.["node-version-file"], ".node-version");
  assert.equal(steps[node]?.with?.["node-version"], undefined);
  const packageInstall = packageSteps.findIndex(s => s.run === "npm ci");
  const packageGo = packageSteps.findIndex(s => s.uses?.startsWith("actions/setup-go@"));
  const packageNode = packageSteps.findIndex(s => s.uses?.startsWith("actions/setup-node@"));
  assert.equal(packageSteps[packageNode]?.with?.["node-version-file"], ".node-version");
  assert.equal(packageSteps[packageGo]?.with?.["go-version-file"], "server/go.mod");
  assert.ok(node >= 0 && qualityNode >= 0 && qualityGo >= 0 && install > qualityNode && packageInstall > packageNode && compilerInstall > packageInstall && build > compilerInstall && smoke > build);
  assert.equal(qualitySteps[qualityNode].with["node-version-file"], ".node-version");
  assert.equal(qualitySteps[qualityGo].with["go-version-file"], "server/go.mod");
  assert.ok(flowGo >= 0 && flowDatabase > flowGo && flowInventory > flowDatabase && flowOrdinary > flowInventory);
  assert.deepEqual(flowSteps[flowGo].with, steps[go]?.with);
  assert.deepEqual(flowSteps[flowDatabase], steps[database]);
  for (const step of [flowSteps[flowGo], flowSteps[flowDatabase]]) {
    assert.equal(step.if, undefined);
    assert.ok(step["continue-on-error"] == null || step["continue-on-error"] === false);
  }
  assert.ok(contactCheckout >= 0 && contactGo > contactCheckout && contactDatabase > contactGo &&
    host > contactDatabase && contactIntegration > host,
    "check out and provision the dedicated fixture before running both tagged contact checks");
  assert.equal(contactSteps[contactCheckout].uses, steps.find((s) => s.uses?.startsWith("actions/checkout@")).uses);
  assert.equal(contactSteps[contactCheckout].with?.["persist-credentials"], false);
  assert.equal(contactSteps[contactGo].uses, steps[go]?.uses);
  assert.equal(contactSteps[contactGo].with?.["go-version-file"], "server/go.mod");
  assert.equal(contactSteps[contactGo].with?.["go-version"], undefined);
  assert.deepEqual(contactSteps[contactDatabase], steps[database]);
  assert.equal(contactSteps[host]["working-directory"] ?? contact.defaults?.run?.["working-directory"], "server");
  assert.equal(contactSteps[contactIntegration]["working-directory"], ".");
  for (const index of [contactCheckout, contactGo, contactDatabase, host, contactIntegration]) {
    assert.equal(contactSteps[index].if, undefined);
    assert.ok(contactSteps[index]["continue-on-error"] == null || contactSteps[index]["continue-on-error"] === false);
  }
  const allSteps = Object.values(workflow.jobs).flatMap((job) => job.steps ?? []);
  assert.equal(allSteps.filter(ordinaryInventory).length, 2);
  assert.equal(allSteps.filter(ordinaryShards).length, 2);
  assert.equal(allSteps.filter((step) => step.run?.includes("TestContactTrialHost")).length, 1);
  assert.equal(allSteps.filter((step) => step.run?.includes("scripts/check-go-contact.sh")).length, 1);
  assert.ok(
    go >= 0 && database > go && identityInventory > database && ordinary > identityInventory,
    "retain the complete ordinary Go suite, serialized packages and its original timeout",
  );
  assert.equal(steps[ordinary].run, flowSteps[flowOrdinary].run);
  assert.deepEqual(steps[ordinary].env, { PORTAL_TEST_BATCH: "0" });
  assert.deepEqual(flowSteps[flowOrdinary].env, { PORTAL_TEST_BATCH: "${{ matrix.batch }}" });
  for (const [stage, stageSteps, listing, running] of [
    [job, steps, identityInventory, ordinary],
    [flows, flowSteps, flowInventory, flowOrdinary],
  ]) {
    for (const index of [listing, running]) {
      const step = stageSteps[index];
      assert.equal(step["working-directory"] ?? stage.defaults?.run?.["working-directory"], "server");
      assert.equal(step.if, undefined);
      assert.ok(step["continue-on-error"] == null || step["continue-on-error"] === false);
    }
    assert.equal(stageSteps[running].shell, "bash");
  }
  const lines = steps[ordinary].run.split("\n").map(line => line.trim());
  let before = -1;
  for (const command of [
    "first=$((PORTAL_TEST_BATCH * 4 + 1))",
    "last=$((first + 3))",
    "mapfile -t others < <(go list ./... | grep -vE '/internal/(identity|runtimeapp)$')",
    "for ((shard = first; shard <= last; shard++)); do",
    'pattern="$(node ../scripts/identity-cohorts.mjs pattern 36 "$shard")"',
    'go test -race -coverprofile="coverage-$shard.out" -p=1 ./internal/identity ./internal/runtimeapp -count=1 -timeout=90s -json -run "$pattern" | tee "test-$shard.jsonl"',
    'go test -race -coverprofile=others.out "${others[@]}" -count=1 -timeout=90s -json -run "$pattern" | tee -a "test-$shard.jsonl"',
    'tail -n +2 others.out >> "coverage-$shard.out"',
    'node ../scripts/identity-cohorts.mjs verify 36 "$shard"',
    "done",
  ]) {
    const index = lines.indexOf(command);
    assert.ok(index > before);
    before = index;
  }
  assert.ok(inventory > packageInstall && inventory < build, "verify compiled-module inventory before packaging");
  assert.ok(
    browser > node,
    "run the actual served browser controls with explicitly configured Node before packaging",
  );
  assert.ok(extract > smoke && uploadIndex > extract, "test the extracted archive before upload");
  assert.match(packageSteps[extract]?.run ?? "", /node scripts\/runtime-smoke\.test\.mjs "\$extracted"/);
  for (const index of [
    node,
    go,
    database,
    browser,
  ]) {
    assert.equal(steps[index].if, undefined, "required runtime steps cannot be conditional");
    assert.ok(
      steps[index]["continue-on-error"] == null || steps[index]["continue-on-error"] === false,
      "required runtime failures cannot be ignored",
    );
  }
  for (const index of [qualityNode, qualityGo, install]) {
    assert.equal(qualitySteps[index].if, undefined);
    assert.ok(qualitySteps[index]["continue-on-error"] == null || qualitySteps[index]["continue-on-error"] === false);
  }
  const publisher = workflow.jobs["publish-container"];
  assert.ok(publisher.needs.includes("test-portal-quality"));
  assert.ok(publisher.if.includes("needs.test-portal-quality.result == 'success'"));
  assert.ok(publisher.if.includes("needs.test-portal-quality.result == 'skipped'"));
  assert.ok(workflow.jobs.status.needs.includes("test-portal-quality"));
  assert.match(workflow.jobs.status.steps[0].with["job-results"], /needs\.test-portal-quality\.result/);
  for (const index of [packageGo, packageNode, packageInstall, compilerInstall, inventory, build, smoke, extract, uploadIndex]) {
    assert.equal(packageSteps[index].if, undefined, "required package steps cannot be conditional");
    assert.ok(packageSteps[index]["continue-on-error"] == null || packageSteps[index]["continue-on-error"] === false);
  }
  assert.ok(workflow.jobs.status.needs.includes("test-combined-runtime"));
  assert.match(workflow.jobs.status.steps[0].with["job-results"], /needs\.test-combined-runtime\.result/);
  assert.ok(workflow.jobs.status.needs.includes("test-portal-identity"));
  assert.match(workflow.jobs.status.steps[0].with["job-results"], /needs\.test-portal-identity\.result/);
  assert.ok(workflow.jobs.status.needs.includes("test-portal-flows"));
  assert.match(workflow.jobs.status.steps[0].with["job-results"], /needs\.test-portal-flows\.result/);
  const upload = packageSteps.find((s) => s.with?.name === "business-site-runtime");
  assert.equal(upload?.with?.["if-no-files-found"], "error");
  assert.equal(upload?.with?.path, "runtime-dist/business-site-runtime.tar.gz");
}
test("CI builds and exercises the combined package whenever queue evidence is absent", () => assertRuntime(workflow));
test("an explicit server directory overrides the ordinary suite job default", () => {
  const explicit = structuredClone(workflow);
  const job = explicit.jobs["test-portal-identity"];
  job.defaults.run["working-directory"] = ".";
  for (const step of job.steps) {
    if (ordinaryShards(step) || ordinaryInventory(step)) {
      step["working-directory"] = "server";
    }
  }
  assertRuntime(explicit);
});

/** The extra production profile must be built and tested, not a metadata promise. */
function assertProductionProfile(w) {
  const steps = w.jobs["test-production-runtime"].steps;
  const build = steps.findIndex(
    (s) => s.run === "bash scripts/package-runtime.sh --release --production-template",
  );
  const smoke = steps.findIndex((s) => s.run === "node scripts/runtime-smoke.test.mjs runtime-production-dist");
  const extract = steps.findIndex((s) =>
    s.run?.includes('tar -xzf runtime-production-dist/business-site-runtime.tar.gz -C "$extracted"'),
  );
  const image = steps.findIndex((s) => s.run?.includes("--tag business-site:production-test"));
  const exercise = steps.findIndex(
    (s) => s.run === "node scripts/container-smoke.test.mjs business-site:production-test runtime-production-dist",
  );
  assert.ok(build >= 0 && smoke > build && extract > smoke && image > extract && exercise > image);
  assert.match(steps[extract].run, /node scripts\/runtime-smoke\.test\.mjs "\$extracted"/);
  assert.equal(steps[build].env.GH_TOKEN, "${{ github.token }}");
  for (const i of [build, smoke, extract, image, exercise]) {
    assert.equal(steps[i].if, undefined);
    assert.ok(steps[i]["continue-on-error"] == null || steps[i]["continue-on-error"] === false);
    assert.equal(steps[i]["working-directory"], ".");
  }
  const archive = steps.find((s) => s.run?.includes("docker save business-site:production-test"));
  assert.match(archive?.run ?? "", /runtime-production-dist\/business-site-runtime.tar.gz/);
  assert.ok(steps.indexOf(archive) > exercise);
  assert.equal(archive.if, undefined);
  assert.ok(archive["continue-on-error"] == null || archive["continue-on-error"] === false);
  const upload = steps.find((s) => s.with?.name === "business-site-production-container");
  assert.ok(steps.indexOf(upload) > steps.indexOf(archive), "the publisher needs the tested production image");
  assert.equal(upload.with.path, "runtime-production-dist/container");
  assert.equal(upload.with["if-no-files-found"], "error");
  assert.equal(upload.if, undefined);
  assert.ok(upload["continue-on-error"] == null || upload["continue-on-error"] === false);
}
test("CI exercises the actual production package and image", () => {
  assertProductionProfile(workflow);
  for (const change of [
    (w) => {
      w.jobs["test-production-runtime"].steps.find(
        (s) => s.run === "bash scripts/package-runtime.sh --release --production-template",
      ).if = "false";
    },
    (w) => {
      w.jobs["test-production-runtime"].steps.find(
        (s) => s.run === "node scripts/runtime-smoke.test.mjs runtime-production-dist",
      )["continue-on-error"] = true;
    },
    (w) => {
      delete w.jobs["test-production-runtime"].steps.find(
        (s) => s.run === "bash scripts/package-runtime.sh --release --production-template",
      ).env.GH_TOKEN;
    },
    (w) => {
      w.jobs["test-production-runtime"].steps = w.jobs["test-production-runtime"].steps.filter(
        (s) => s.run !== "node scripts/container-smoke.test.mjs business-site:production-test runtime-production-dist",
      );
    },
    (w) => {
      w.jobs["test-production-runtime"].steps = w.jobs["test-production-runtime"].steps.filter(
        (s) => !s.run?.includes("tar -xzf runtime-production-dist/"),
      );
    },
    (w) => {
      w.jobs["test-production-runtime"].steps.find((s) => s.run?.includes("tar -xzf runtime-production-dist/")).if =
        "false";
    },
    (w) => {
      w.jobs["test-production-runtime"].steps.find((s) => s.run?.includes("tar -xzf runtime-production-dist/"))[
        "continue-on-error"
      ] = true;
    },
  ]) {
    const invalid = structuredClone(workflow);
    change(invalid);
    assert.throws(() => assertProductionProfile(invalid));
  }
});
for (const [name, mutate] of [
  [
    "ordinary Go suite from repository root",
    (w) => {
      w.jobs["test-portal-identity"].steps.find(ordinaryShards)[
        "working-directory"
      ] = ".";
    },
  ],
  [
    "ordinary Go suite with wrong job directory",
    (w) => {
      w.jobs["test-portal-identity"].defaults.run["working-directory"] = ".";
    },
  ],
  [
    "ordinary Go suite without module directory",
    (w) => {
      delete w.jobs["test-portal-identity"].defaults;
    },
  ],
  [
    "concurrent ordinary package execution",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace(" -p=1", "");
    },
  ],
  [
    "widened ordinary package execution",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace("-p=1", "-p=2");
    },
  ],
  [
    "extended ordinary package deadline",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace("-timeout=90s", "-timeout=120s");
    },
  ],
  [
    "missing complete ordinary Go suite",
    (w) => {
      w.jobs["test-portal-identity"].steps = w.jobs["test-portal-identity"].steps.filter(
        (s) => !ordinaryShards(s),
      );
    },
  ],
  [
    "missing ordinary shards on the flows runner",
    (w) => {
      const job = w.jobs["test-portal-flows"];
      job.steps = job.steps.filter((s) => !ordinaryShards(s));
    },
  ],
  [
    "missing shard verification",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace('node ../scripts/identity-cohorts.mjs verify 36 "$shard"', "true");
    },
  ],
  [
    "duplicated ordinary shards",
    (w) => {
      const steps = w.jobs["test-portal-identity"].steps;
      steps.push(structuredClone(steps.find(ordinaryShards)));
    },
  ],
  [
    "ordinary shards ignore errors from the Go pipeline",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace('tee "test-$shard.jsonl"', 'tee "test-$shard.jsonl" || true');
    },
  ],
  [
    "narrowed ordinary Go suite",
    (w) => {
      const step = w.jobs["test-portal-identity"].steps.find(ordinaryShards);
      step.run = step.run.replace("./...", "./internal/contacttrialhost");
    },
  ],
  [
    "conditional ordinary Go suite",
    (w) => {
      w.jobs["test-portal-identity"].steps.find(ordinaryShards).if = "false";
    },
  ],
  [
    "ignored ordinary Go suite failures",
    (w) => {
      w.jobs["test-portal-identity"].steps.find(ordinaryShards)[
        "continue-on-error"
      ] = true;
    },
  ],
  [
    "missing real Go host controls",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      steps.splice(steps.findIndex(contactHost), 1);
    },
  ],
  [
    "conditional real Go host controls",
    (w) => {
      w.jobs["test-portal-contact"].steps.find(contactHost).if = "false";
    },
  ],
  [
    "ignored real Go host failures",
    (w) => {
      w.jobs["test-portal-contact"].steps.find(contactHost)["continue-on-error"] = true;
    },
  ],
  [
    "Go host controls before database provision",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      steps.unshift(...steps.splice(steps.findIndex(contactHost), 1));
    },
  ],
  [
    "conditional checkout for the dedicated contact job",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      const index = steps.findIndex((s) => s.uses?.startsWith("actions/checkout@"));
      steps[index] = { ...steps[index], if: "false" };
    },
  ],
  [
    "unpinned Go for the dedicated contact job",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      const index = steps.findIndex((s) => s.uses?.startsWith("actions/setup-go@"));
      steps[index] = { ...steps[index], with: { "go-version": "stable" } };
    },
  ],
  [
    "missing contact integration database provision",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      steps.splice(steps.findIndex(databaseProvision), 1);
    },
  ],
  [
    "conditional contact integration database provision",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      const index = steps.findIndex(databaseProvision);
      steps[index] = { ...steps[index], if: "false" };
    },
  ],
  [
    "ignored contact integration database provision",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      const index = steps.findIndex(databaseProvision);
      steps[index] = { ...steps[index], "continue-on-error": true };
    },
  ],
  [
    "contact integration before database provision",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      steps.push(...steps.splice(steps.findIndex(databaseProvision), 1));
    },
  ],
  [
    "missing real Go contact controls",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      steps.splice(steps.findIndex(contactHTTP), 1);
    },
  ],
  [
    "conditional real Go contact controls",
    (w) => {
      w.jobs["test-portal-contact"].steps.find(contactHTTP).if = "false";
    },
  ],
  [
    "contact controls moved back into an ordinary flows shard",
    (w) => {
      const { steps } = w.jobs["test-portal-contact"];
      w.jobs["test-portal-flows"].steps.push(...steps.splice(steps.findIndex(contactHTTP), 1));
    },
  ],
  [
    "contact controls duplicated in identity",
    (w) => {
      const contact = w.jobs["test-portal-contact"].steps.find(contactHTTP);
      w.jobs["test-portal-identity"].steps.push(structuredClone(contact));
    },
  ],
  [
    "host controls duplicated in flows",
    (w) => {
      const host = w.jobs["test-portal-contact"].steps.find(contactHost);
      w.jobs["test-portal-flows"].steps.push(structuredClone(host));
    },
  ],
  [
    "ignored real Go contact failures",
    (w) => {
      w.jobs["test-portal-contact"].steps.find(contactHTTP)["continue-on-error"] = true;
    },
  ],
  [
    "conditional public frontend compiler install",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "npm --prefix web ci").if = "false";
    },
  ],
  [
    "package build before compiler install",
    (w) => {
      const steps = w.jobs["test-combined-runtime"].steps;
      const i = steps.findIndex((s) => s.run === "npm --prefix web ci");
      steps.push(...steps.splice(i, 1));
    },
  ],
  [
    "missing compiled inventory checks",
    (w) => {
      w.jobs["test-combined-runtime"].steps = w.jobs["test-combined-runtime"].steps.filter(
        (s) => s.run !== "bash scripts/runtime-dependencies.test.sh",
      );
    },
  ],
  [
    "conditional compiled inventory checks",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "bash scripts/runtime-dependencies.test.sh").if =
        "false";
    },
  ],
  [
    "ignored compiled inventory failures",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "bash scripts/runtime-dependencies.test.sh")[
        "continue-on-error"
      ] = true;
    },
  ],
  [
    "conditional build",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "bash scripts/package-runtime.sh --release").if =
        "false";
    },
  ],
  [
    "ignored smoke failure",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "node scripts/runtime-smoke.test.mjs runtime-dist")[
        "continue-on-error"
      ] = true;
    },
  ],
  [
    "skipped dependency install",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run === "npm ci").if = "false";
    },
  ],
  [
    "missing browser controls",
    (w) => {
      w.jobs["test-portal-identity"].steps = w.jobs["test-portal-identity"].steps.filter(
        (s) => s.run !== "node --test scripts/portal-request-limits.test.mjs",
      );
    },
  ],
  [
    "conditional browser controls",
    (w) => {
      w.jobs["test-portal-identity"].steps.find(
        (s) => s.run === "node --test scripts/portal-request-limits.test.mjs",
      ).if = "false";
    },
  ],
  [
    "ignored browser failure",
    (w) => {
      w.jobs["test-portal-identity"].steps.find((s) => s.run === "node --test scripts/portal-request-limits.test.mjs")[
        "continue-on-error"
      ] = true;
    },
  ],
  [
    "missing build",
    (w) => {
      w.jobs["test-combined-runtime"].steps = w.jobs["test-combined-runtime"].steps.filter(
        (s) => s.run !== "bash scripts/package-runtime.sh --release",
      );
    },
  ],
  [
    "unaggregated runtime",
    (w) => {
      w.jobs.status.needs = w.jobs.status.needs.filter((n) => n !== "test-combined-runtime");
    },
  ],
  [
    "unarchived upload",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.with?.name === "business-site-runtime").with.path =
        "runtime-dist";
    },
  ],
  [
    "skipped archive extraction",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run?.includes("tar -xzf")).if = "false";
    },
  ],
  [
    "ignored extracted-package failure",
    (w) => {
      w.jobs["test-combined-runtime"].steps.find((s) => s.run?.includes("tar -xzf"))["continue-on-error"] = true;
    },
  ],
]) {
  test(`runtime contract rejects ${name}`, () => {
    const changed = structuredClone(workflow);
    mutate(changed);
    assert.throws(() => assertRuntime(changed));
  });
}
