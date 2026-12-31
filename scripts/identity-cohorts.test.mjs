import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { checkShards, failureDiagnostic, loadTestDurations, readEvidence, shardPattern } from "./identity-cohorts.mjs";

const identity = "example.test/identity";
const other = "example.test/other";
const empty = "example.test/no-tests";
const coverage = "mode: atomic\nexample.test/identity/broker.go:1.1,2.2 1 1\n";

const event = (Package, Action, extra = {}) => ({ Package, Action, ...extra });
const jsonLines = (events) => events.map((e) => JSON.stringify(e)).join("\n") + "\n";

function listing(pkg, names) {
  return [
    event(pkg, "start"),
    ...names.map((name) => event(pkg, "output", { Output: name + "\n" })),
    event(pkg, names.length ? "pass" : "skip"),
  ];
}

function execution(pkg, names) {
  return [
    event(pkg, "start"),
    ...names.flatMap((Test) => [event(pkg, "run", { Test }), event(pkg, "pass", { Test })]),
    event(pkg, "pass"),
  ];
}

const identityNames = ["TestShared", "TestAlpha", "FuzzBroker"];
const otherNames = ["TestZulu", "TestShared", "ExampleBroker", "TestAlphaLonger", "TestΩ"];
const emptyEvents = listing(empty, []);
const inventory = [...listing(identity, identityNames), ...listing(other, otherNames), ...emptyEvents];
const first = [
  ...execution(identity, []),
  ...execution(other, ["ExampleBroker", "TestAlphaLonger", "TestΩ"]),
  ...emptyEvents,
];
const second = [
  ...execution(identity, ["FuzzBroker", "TestShared"]),
  ...execution(other, ["TestShared"]),
  ...emptyEvents,
];
const third = [
  ...execution(identity, ["TestAlpha", "TestAlpha/subcase"]),
  ...execution(other, ["TestZulu"]),
  ...emptyEvents,
];

function checkSecond(result = second, profile = coverage, listed = inventory) {
  return checkShards([listed, result].map(jsonLines), [profile], 3, [2]);
}

test("sorted distinct names form deterministic round-robin shards with exact Go patterns", () => {
  const reordered = [
    ...emptyEvents,
    ...listing(other, [...otherNames].reverse()),
    ...listing(identity, [...identityNames].reverse()),
  ];
  const patterns = [
    "^(ExampleBroker|TestAlphaLonger|TestΩ)$",
    "^(FuzzBroker|TestShared)$",
    "^(TestAlpha|TestZulu)$",
  ];
  for (const [index, pattern] of patterns.entries()) {
    assert.equal(shardPattern(jsonLines(inventory), 3, index + 1), pattern);
    assert.equal(shardPattern(jsonLines(reordered), 3, index + 1), pattern);
  }
  assert.ok(!new RegExp(patterns[2]).test("TestAlphaLonger"));
  assert.ok(!new RegExp(patterns[2]).test("NotTestAlpha"));
});

test("complete shards count package/test pairs including shared names, examples and fuzz seeds", () => {
  assert.deepEqual(checkShards([inventory, first, second, third].map(jsonLines), [coverage, coverage, coverage], 3), {
    packages: 3,
    tests: 8,
    shards: { 1: 3, 2: 3, 3: 2 },
  });
  assert.deepEqual(checkShards([inventory, third, first].map(jsonLines), [coverage, coverage], 3, [3, 1]), {
    packages: 3,
    tests: 5,
    shards: { 1: 3, 3: 2 },
  });
});

test("weighted shards put the longest tests first and break ties by name and shard index", () => {
  const durations = { TestSlowB: 10, TestRegularB: 4, TestSlowA: 10, TestRegularA: 3 };
  const names = ["TestRegularB", "TestSlowB", "TestSlowA", "TestNew", "TestRegularA"];
  const listed = jsonLines([...listing(identity, names), ...listing(other, ["TestSlowA"])]);
  const reordered = jsonLines([...listing(other, ["TestSlowA"]), ...listing(identity, [...names].reverse())]);
  const secondDurations = Object.fromEntries(Object.entries(durations).reverse());
  for (const [source, timings] of [[listed, durations], [reordered, secondDurations]]) {
    assert.equal(shardPattern(source, 2, 1, timings), "^(TestNew|TestSlowA)$");
    assert.equal(shardPattern(source, 2, 2, timings), "^(TestRegularA|TestRegularB|TestSlowB)$");
  }
  const results = [
    [...execution(identity, ["TestNew", "TestSlowA"]), ...execution(other, ["TestSlowA"])],
    [...execution(identity, ["TestRegularA", "TestRegularB", "TestSlowB"]), ...execution(other, [])],
  ];
  assert.deepEqual(checkShards([listed, ...results.map(jsonLines)], [coverage, coverage], 2, undefined, durations), {
    packages: 2,
    tests: 6,
    shards: { 1: 3, 2: 3 },
  });
  assert.throws(() => checkShards([listed, jsonLines(results[0])], [coverage], 2, [2], durations),
    /test shard must exactly match compiled inventory/);
});

test("unmeasured tests use the exact mean of the entire baseline", () => {
  const listed = jsonLines(listing(identity, ["TestLong", "TestMedium", "TestKnown", "TestNew"]));
  const durations = { TestLong: 8, TestMedium: 5, TestKnown: 4, TestRemoved: 1 };
  // The missing estimate is 4.5, so it is placed before TestKnown (4).
  assert.equal(shardPattern(listed, 2, 1, durations), "^(TestKnown|TestLong)$");
  assert.equal(shardPattern(listed, 2, 2, durations), "^(TestMedium|TestNew)$");
  const slowerBaseline = { ...durations, TestRemoved: 21 };
  assert.equal(shardPattern(listed, 2, 1, slowerBaseline), "^(TestKnown|TestNew)$");
  assert.equal(shardPattern(listed, 2, 2, slowerBaseline), "^(TestLong|TestMedium)$");
});

test("invalid duration maps and baseline files fail closed", (t) => {
  const path = evidenceFile(t);
  const milliseconds = { TestAlpha: 1, TestΩ: Number.MAX_SAFE_INTEGER };
  const baseline = { sourceRun: 123, milliseconds };
  fs.writeFileSync(path, JSON.stringify(baseline));
  assert.deepEqual(loadTestDurations(path), milliseconds);
  for (const invalid of [null, [], {}, { "TestAlpha/subcase": 1 }, { TestAlpha: "1" },
    { TestAlpha: 0 }, { TestAlpha: -1 }, { TestAlpha: 0.5 }, { TestAlpha: Number.MAX_SAFE_INTEGER + 1 }]) {
    assert.throws(() => shardPattern(jsonLines(inventory), 3, 1, invalid), /positive safe integer milliseconds/);
    assert.throws(() => checkShards([jsonLines(inventory), jsonLines(first)], [coverage], 3, [1], invalid),
      /positive safe integer milliseconds/);
    fs.writeFileSync(path, JSON.stringify({ ...baseline, milliseconds: invalid }));
    assert.throws(() => loadTestDurations(path), /positive safe integer milliseconds/);
  }
  for (const invalid of [{ milliseconds }, { ...baseline, sourceRun: "123" }, { ...baseline, sourceRun: 0 },
    { ...baseline, sourceRun: 1.5 }, { ...baseline, extra: true }]) {
    fs.writeFileSync(path, JSON.stringify(invalid));
    assert.throws(() => loadTestDurations(path), /invalid test duration baseline/);
  }
  fs.writeFileSync(path, "{");
  assert.throws(() => loadTestDurations(path), SyntaxError);
});

test("newly compiled tests join shards regardless of their old cohort prefixes", () => {
  const existing = "TestTheCustomerSeesWhatTheProjectWaitsFor";
  const newRequest = "TestExistingProjectRequest";
  const newClosure = "TestRetentionProjectCloseEndsTestOrder";
  const newDeletion = "TestWorkLeaseStorageProjectDeletionUnpaidOrder";
  const listed = jsonLines(listing(identity, [existing, newRequest, newClosure, newDeletion]));
  assert.equal(shardPattern(listed, 2, 1), `^(${newRequest}|${existing})$`);
  assert.equal(shardPattern(listed, 2, 2), `^(${newClosure}|${newDeletion})$`);
  const results = [execution(identity, [newRequest, existing]), execution(identity, [newClosure, newDeletion])];
  assert.deepEqual(checkShards([listed, ...results.map(jsonLines)], [coverage, coverage], 2), {
    packages: 1,
    tests: 4,
    shards: { 1: 2, 2: 2 },
  });
});

test("a name repeated across packages belongs to both executions in one shard", () => {
  assert.deepEqual(checkSecond(), { packages: 3, tests: 3, shards: { 2: 3 } });
  assert.throws(
    () => checkSecond(second.filter((e) => !(e.Package === other && e.Test === "TestShared"))),
    /test shard must exactly match compiled inventory/,
  );
});

test("pattern mode refuses inventory names with regexp syntax, duplicate names or nested names", () => {
  for (const names of [["TestFixture(Leak)"], ["TestShared", "TestShared"], ["TestShared/subcase"]]) {
    assert.throws(() => shardPattern(jsonLines(listing(identity, names)), 1, 1), assert.AssertionError);
  }
});

test("shard count and selection fail closed", () => {
  for (const count of [0, -1, 1.5, 8, Number.MAX_SAFE_INTEGER + 1]) {
    assert.throws(() => shardPattern(jsonLines(inventory), count, 1), assert.AssertionError);
    assert.throws(() => checkShards([inventory, second].map(jsonLines), [coverage], count), assert.AssertionError);
  }
  for (const selected of [[], [0], [4], [2, 2], Array(1)]) {
    assert.throws(
      () => checkShards([inventory, second].map(jsonLines), [coverage], 3, selected),
      /selected shards must be in range and distinct/,
    );
  }
});

for (const [fault, result, reason] of [
  ["omitted test", second.filter((e) => e.Test !== "FuzzBroker"), /test shard must exactly match compiled inventory/],
  ["duplicated test", [...second, ...second.filter((e) => e.Test === "FuzzBroker")], /must run and pass exactly once/],
  ["test from another shard", first, /test shard must exactly match compiled inventory/],
  ["missing run", second.filter((e) => e.Action !== "run"), /must run and pass exactly once/],
  ["missing pass", second.filter((e) => !(e.Test && e.Action === "pass")), /must run and pass exactly once/],
  ["failed test", [...second, event(identity, "fail", { Test: "FuzzBroker" })], /failed package\/test/],
  ["skipped test", [...second, event(identity, "skip", { Test: "FuzzBroker" })], /skipped test/],
  ["skipped subtest", [...second, event(identity, "skip", { Test: "FuzzBroker/subcase" })], /skipped test/],
  ["failed package", [...second, event(identity, "fail")], /failed package\/test/],
  ["unfinished package", second.filter((e) => e.Package !== empty || e.Action !== "skip"), /must finish once/],
  ["omitted package", second.filter((e) => e.Package !== empty), /every module package must be examined/],
  ["foreign package", second.map((e) => e.Package === empty ? { ...e, Package: "foreign" } : e), /every module package must be examined/],
]) {
  test("result validation refuses " + fault, () => assert.throws(() => checkSecond(result), reason));
}

test("a package with compiled tests must pass even when this shard selects none of them", () => {
  const skipped = [...emptyEvents, ...listing(identity, []), ...first.filter((e) => e.Package === other)];
  assert.throws(
    () => checkShards([inventory, skipped].map(jsonLines), [coverage], 3, [1]),
    /a package with compiled tests cannot be skipped/,
  );
});

test("each selected shard requires a complete atomic coverage profile and execution stream", () => {
  for (const profile of ["", "mode: atomic\n", coverage.replace("atomic", "set")]) {
    assert.throws(() => checkSecond(second, profile), /complete race\/atomic coverage profile required/);
  }
  assert.throws(() => checkShards([inventory, second].map(jsonLines), [], 3, [2]), /retain every selected shard's coverage profile/);
  assert.throws(() => checkShards([inventory].map(jsonLines), [coverage], 3, [2]), /retain every selected shard's test output/);
});

function assertMalformed(text) {
  assert.throws(() => checkShards([jsonLines(inventory), text], [coverage], 3, [2]));
}

test("malformed or truncated test output is not evidence", () => {
  for (const text of ["{", "{}\n", jsonLines(second) + "{"]) {
    assertMalformed(text);
  }
});
test("malformed-input refusal control fails if the suspect stream is actually valid", () => {
  assert.throws(() => assertMalformed(jsonLines(second)), assert.AssertionError);
});

test("public diagnostics identify a fixed reason but never include assertion input diffs", () => {
  const reason = "test shard must exactly match compiled inventory";
  const error = new assert.AssertionError({
    actual: ["FICTIONAL_PRIVATE_SENTINEL"],
    expected: [],
    operator: "deepStrictEqual",
    message: reason,
  });
  assert.match(error.message, /FICTIONAL_PRIVATE_SENTINEL/);
  assert.equal(failureDiagnostic(error), "Ordinary Go shard evidence is incomplete or failed: " + reason);
});

test("parser, OS and unknown/generated assertion diagnostics remain generic", () => {
  const generic = "Ordinary Go shard evidence is incomplete or failed.";
  for (const error of [
    new SyntaxError("FICTIONAL_PRIVATE_SENTINEL"),
    new Error("FICTIONAL_PRIVATE_SENTINEL"),
    new assert.AssertionError({ actual: "FICTIONAL_PRIVATE_SENTINEL", expected: "other", operator: "strictEqual" }),
    new assert.AssertionError({ message: "FICTIONAL_PRIVATE_SENTINEL" }),
  ]) {
    assert.equal(failureDiagnostic(error), generic);
  }
});

test("CLI prints only the exact Go pattern and verifies the matching shard files", (t) => {
  const dir = dirname(evidenceFile(t));
  const names = Array.from({ length: 32 }, (_, i) => "TestFixture" + String(i).padStart(2, "0"));
  const inventoryPath = join(dir, "test-inventory.jsonl");
  const resultPath = join(dir, "test-1.jsonl");
  const coveragePath = join(dir, "coverage-1.out");
  const result = execution(identity, ["TestFixture17"]);
  fs.writeFileSync(inventoryPath, jsonLines(listing(identity, names)));

  const scriptDir = join(dir, "scripts");
  fs.mkdirSync(scriptDir);
  const script = join(scriptDir, "identity-cohorts.mjs");
  const durationPath = join(scriptDir, "identity-test-durations.json");
  fs.copyFileSync(fileURLToPath(new URL("./identity-cohorts.mjs", import.meta.url)), script);
  fs.writeFileSync(durationPath, JSON.stringify({ sourceRun: 123, milliseconds: { TestFixture17: 500, TestFixture00: 10 } }));
  const run = (...args) => {
    const runResult = spawnSync(process.execPath, [script, ...args], {
      cwd: dir,
      encoding: "utf8",
      timeout: 3000,
    });
    assert.ifError(runResult.error);
    return runResult;
  };
  const pattern = run("pattern", "32", "1");
  assert.equal(pattern.status, 0);
  assert.equal(pattern.stdout, "^(TestFixture17)$\n");
  assert.equal(pattern.stderr, "");

  fs.writeFileSync(resultPath, jsonLines(result));
  fs.writeFileSync(coveragePath, coverage);
  const verify = run("verify", "32", "1");
  assert.equal(verify.status, 0);
  assert.equal(verify.stderr, "");
  assert.match(verify.stdout, /shard 1 verified \(tests=1, packages=1, coverage=atomic\)/);
  assert.doesNotMatch(verify.stdout, /TestFixture|example\.test/);

  const prefix = "Ordinary Go shard evidence is incomplete or failed";
  const checkFailure = (runResult, diagnostic) => {
    assert.equal(runResult.status, 1);
    assert.equal(runResult.stdout, "");
    assert.equal(runResult.stderr.trim(), diagnostic);
    assert.doesNotMatch(runResult.stderr, /FICTIONAL_PRIVATE_SENTINEL/);
    assert.ok(!runResult.stderr.includes(dir));
  };
  checkFailure(run("FICTIONAL_PRIVATE_SENTINEL", "32", "1"), prefix + ": expected pattern or verify with a shard count and number");
  checkFailure(run("pattern", "32", "0"), prefix + ": shard number must be within the shard count");
  fs.writeFileSync(
    resultPath,
    jsonLines(result.map((e) => ({ ...e, Package: "example.test/FICTIONAL_PRIVATE_SENTINEL" }))),
  );
  checkFailure(run("verify", "32", "1"), prefix + ": every module package must be examined");
  fs.writeFileSync(resultPath, '{"FICTIONAL_PRIVATE_SENTINEL":');
  checkFailure(run("verify", "32", "1"), prefix + ".");
  fs.unlinkSync(resultPath);
  checkFailure(run("verify", "32", "1"), prefix + ".");
  fs.writeFileSync(inventoryPath, jsonLines(listing(identity, ["Test(FICTIONAL_PRIVATE_SENTINEL)"])));
  checkFailure(run("pattern", "1", "1"), prefix + ": invalid inventory test name");

  fs.writeFileSync(inventoryPath, jsonLines(listing(identity, names)));
  fs.writeFileSync(resultPath, jsonLines(result));
  fs.writeFileSync(durationPath, JSON.stringify({ sourceRun: 0, milliseconds: { TestFixture17: 500 } }));
  for (const mode of ["pattern", "verify"])
    checkFailure(run(mode, "32", "1"), prefix + ": invalid test duration baseline");
});

/** Own and clean one private temporary file tree for descriptor tests. */
function evidenceFile(t) {
  const dir = fs.mkdtempSync(join(tmpdir(), "identity-evidence-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const path = join(dir, "evidence");
  fs.writeFileSync(path, "original evidence");
  return path;
}

/** Inject a deterministic race after the actual metadata API, restoring both APIs afterward. */
function afterMetadata(change, run) {
  const originals = { statSync: fs.statSync, fstatSync: fs.fstatSync };
  const restore = () => {
    Object.assign(fs, originals);
    syncBuiltinESMExports();
  };
  for (const name of Object.keys(originals))
    fs[name] = (...args) => {
      const result = originals[name](...args);
      restore();
      change();
      return result;
    };
  syncBuiltinESMExports();
  try {
    run();
  } finally {
    restore();
  }
}

test("evidence reads the opened file, not a replacement swapped after metadata inspection", (t) => {
  const path = evidenceFile(t);
  afterMetadata(
    () => {
      fs.renameSync(path, path + ".original");
      fs.writeFileSync(path, "unchecked replacement");
    },
    () => assert.equal(readEvidence(path), "original evidence"),
  );
});
test("evidence refuses symlinks instead of checking and following their targets", (t) => {
  const path = evidenceFile(t);
  fs.symlinkSync(path, path + ".link");
  assert.throws(() => readEvidence(path + ".link"));
});
test("evidence enforces its byte bound even when a checked file grows before the read", (t) => {
  const path = evidenceFile(t);
  afterMetadata(
    () => fs.truncateSync(path, 16 * 1024 * 1024 + 1),
    () => assert.throws(() => readEvidence(path)),
  );
});
test("evidence admits an ordinary file and refuses empty, oversized and directory inputs", (t) => {
  const path = evidenceFile(t);
  assert.equal(readEvidence(path), "original evidence");
  fs.truncateSync(path, 0);
  assert.throws(() => readEvidence(path));
  fs.truncateSync(path, 16 * 1024 * 1024 + 1);
  assert.throws(() => readEvidence(path));
  assert.throws(() => readEvidence(join(path, "..")));
});

test("evidence refuses a FIFO without blocking on its open", (t) => {
  const path = evidenceFile(t) + ".fifo";
  const made = spawnSync("mkfifo", [path], { encoding: "utf8", timeout: 1500 });
  assert.ifError(made.error);
  assert.equal(made.status, 0);
  const result = spawnSync(
    process.execPath,
    [
      "--input-type=module",
      "-e",
      "const {readEvidence}=await import(process.argv[1]); try {readEvidence(process.argv[2]); process.exit(1);} catch {process.exit(0);}",
      new URL("./identity-cohorts.mjs", import.meta.url).href,
      path,
    ],
    { encoding: "utf8", timeout: 1500 },
  );
  assert.ifError(result.error);
  assert.equal(result.status, 0);
});

test("evidence rejects malformed UTF-8 rather than replacing invalid bytes", (t) => {
  const path = evidenceFile(t);
  fs.writeFileSync(path, Buffer.from([0xff]));
  assert.throws(() => readEvidence(path));
});
