import assert from "node:assert/strict";
import { closeSync, constants, fstatSync, openSync, readSync } from "node:fs";
import { pathToFileURL } from "node:url";

const testName = /^(Test|Example|Fuzz)\S*$/;
const goIdentifier = /^[\p{L}_][\p{L}\p{Nd}_]*$/u;

/** Read complete go test JSON, retaining package completion and top-level test events. */
function parse(text, listing = false) {
  assert.ok(typeof text === "string" && text.length > 0 && text.length <= 16 * 1024 * 1024, "bounded nonempty test output required");
  const packages = new Map();
  for (const line of text.trimEnd().split("\n")) {
    const e = JSON.parse(line);
    assert.ok(
      e && typeof e.Package === "string" && e.Package.length > 0 && typeof e.Action === "string",
      "invalid test event",
    );
    assert.ok(!["fail", "build-fail"].includes(e.Action), "a failed package/test is not evidence");
    if (!packages.has(e.Package))
      packages.set(e.Package, { started: 0, finished: 0, skipped: false, tests: new Map() });
    const p = packages.get(e.Package);
    if (listing && e.Action === "output" && typeof e.Output === "string") {
      const name = e.Output.trimEnd();
      if (testName.test(name)) {
        assert.ok(!name.includes("/") && !p.tests.has(name), "duplicate or nested inventory name");
        assert.match(name, goIdentifier, "invalid inventory test name");
        p.tests.set(name, { run: 0, pass: 0 });
      }
    }
    if (e.Test !== undefined) {
      assert.equal(listing, false, "listing unexpectedly executed a test");
      assert.ok(typeof e.Test === "string" && testName.test(e.Test), "invalid executed test name");
      assert.notEqual(e.Action, "skip", "a skipped test is not examined input");
      if (e.Test.includes("/")) continue; // Parent execution includes all its subtests.
      if (!p.tests.has(e.Test)) p.tests.set(e.Test, { run: 0, pass: 0 });
      if (e.Action === "run" || e.Action === "pass") p.tests.get(e.Test)[e.Action]++;
    } else if (e.Action === "start") p.started++;
    else if (e.Action === "pass" || e.Action === "skip") {
      p.finished++;
      p.skipped = e.Action === "skip";
    }
  }
  assert.ok(packages.size > 0, "complete package inventory required");
  for (const p of packages.values()) {
    assert.equal(p.started, 1, "package must start once");
    assert.equal(p.finished, 1, "package must finish once");
    if (p.skipped) assert.equal(p.tests.size, 0, "only packages without tests may be skipped");
  }
  return packages;
}

function durationEntries(durations) {
  const reason = "test durations must be a nonempty object of positive safe integer milliseconds";
  assert.ok(durations && typeof durations === "object" && !Array.isArray(durations), reason);
  const entries = Object.entries(durations);
  assert.ok(entries.length > 0 && entries.every(([name, milliseconds]) =>
    testName.test(name) && goIdentifier.test(name) &&
    Number.isSafeInteger(milliseconds) && milliseconds > 0), reason);
  return entries;
}

/** Load the checked-in timing baseline used by all CI runners and the coverage verifier. */
export function loadTestDurations(path = new URL("./identity-test-durations.json", import.meta.url)) {
  const baseline = JSON.parse(readEvidence(path));
  assert.ok(baseline && typeof baseline === "object" && Object.keys(baseline).length === 2 &&
    Object.hasOwn(baseline, "sourceRun") && Object.hasOwn(baseline, "milliseconds") &&
    Number.isSafeInteger(baseline.sourceRun) && baseline.sourceRun > 0, "invalid test duration baseline");
  durationEntries(baseline.milliseconds);
  return baseline.milliseconds;
}

/** Assign distinct top-level names so one Go selector covers all packages identically. */
function assignShards(inventory, count, durations) {
  assert.ok(Number.isSafeInteger(count) && count > 0, "shard count must be a positive integer");
  const names = new Set();
  for (const { tests } of inventory.values()) {
    for (const name of tests.keys()) names.add(name);
  }
  assert.ok(names.size >= count, "each shard needs at least one distinct inventory test name");
  const sortedNames = [...names].sort();
  if (durations === undefined) {
    return new Map(sortedNames.map((name, index) => [name, (index % count) + 1]));
  }

  const timings = new Map(durationEntries(durations).map(([name, milliseconds]) => [name, BigInt(milliseconds)]));
  const scale = BigInt(timings.size);
  // Scale by the baseline size so the mean and total shard loads stay exact.
  const scaledMean = [...timings.values()].reduce((total, milliseconds) => total + milliseconds, 0n);
  const estimates = sortedNames.map(name => [name, timings.has(name) ? timings.get(name) * scale : scaledMean]);
  // Stable sorting preserves alphabetical order for equal durations.
  estimates.sort(([, a], [, b]) => a === b ? 0 : a > b ? -1 : 1);

  const loads = Array(count).fill(0n);
  const assignment = new Map();
  for (const [name, estimate] of estimates) {
    let lightest = 0;
    for (let index = 1; index < count; index++) {
      if (loads[index] < loads[lightest]) lightest = index;
    }
    loads[lightest] += estimate;
    assignment.set(name, lightest + 1);
  }
  return assignment;
}

function validShard(shard, count) {
  return Number.isSafeInteger(shard) && shard >= 1 && shard <= count;
}

/** Build the exact top-level Go run pattern for one shard. Inventory names are Go identifiers. */
export function shardPattern(listing, count, shard, durations) {
  assert.ok(validShard(shard, count), "shard number must be within the shard count");
  const assignment = assignShards(parse(listing, true), count, durations);
  const names = [];
  for (const [name, assigned] of assignment) {
    if (assigned === shard) names.push(name);
  }
  return `^(${names.sort().join("|")})$`;
}

/** Verify each selected shard against every package's compiled test inventory. */
export function checkShards(outputs, coverage, count, selected, durations) {
  const inventory = parse(outputs[0], true);
  const assignment = assignShards(inventory, count, durations);
  if (selected === undefined) selected = Array.from({ length: count }, (_, index) => index + 1);
  assert.ok(
    Array.isArray(selected) && selected.length > 0 && [...selected].every((shard) => validShard(shard, count)) &&
      new Set(selected).size === selected.length,
    "selected shards must be in range and distinct",
  );
  assert.equal(outputs.length, selected.length + 1, "retain every selected shard's test output");
  assert.equal(coverage.length, selected.length, "retain every selected shard's coverage profile");
  for (const profile of coverage) {
    assert.match(
      profile,
      /^mode: atomic\n(?:[^\n]+:\d+\.\d+,\d+\.\d+ \d+ \d+\n)+$/,
      "complete race/atomic coverage profile required",
    );
  }
  const packageNames = [...inventory.keys()].sort();
  const shards = {};
  let tests = 0;
  for (const [index, shard] of selected.entries()) {
    const result = parse(outputs[index + 1]);
    assert.deepEqual([...result.keys()].sort(), packageNames, "every module package must be examined");
    let pairs = 0;
    for (const [name, p] of inventory) {
      const actual = result.get(name);
      const expected = [...p.tests.keys()].filter((test) => assignment.get(test) === shard);
      assert.deepEqual(
        [...actual.tests.keys()].sort(),
        expected.sort(),
        "test shard must exactly match compiled inventory",
      );
      if (actual.skipped) assert.ok(p.skipped, "a package with compiled tests cannot be skipped");
      for (const state of actual.tests.values())
        assert.deepEqual(state, { run: 1, pass: 1 }, "each selected test must run and pass exactly once");
      pairs += expected.length;
    }
    shards[shard] = pairs;
    tests += pairs;
  }
  return { packages: inventory.size, tests, shards };
}

/** Read bounded regular-file evidence for the command-line verifier. */
export function readEvidence(path) {
  const limit = 16 * 1024 * 1024;
  assert.ok(
    Number.isInteger(constants.O_NOFOLLOW) && Number.isInteger(constants.O_NONBLOCK),
    "safe evidence-open flags required",
  );
  // Open first without following a final symlink or waiting on a FIFO. Check and
  // read this same descriptor; a later pathname replacement cannot change it.
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  try {
    const info = fstatSync(fd);
    assert.ok(info.isFile() && info.size > 0 && info.size <= limit, "bounded regular test evidence required");
    const bytes = Buffer.alloc(limit + 1);
    let used = 0;
    while (used < bytes.length) {
      const count = readSync(fd, bytes, used, bytes.length - used, null);
      if (count === 0) break;
      used += count;
    }
    assert.ok(used > 0 && used <= limit, "test evidence exceeded its byte bound");
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, used));
  } finally {
    closeSync(fd);
  }
}

/** Produce a public failure diagnostic without reflecting evidence or file paths. */
export function failureDiagnostic(error) {
  // Node appends input diffs even to explicitly supplied AssertionError messages.
  // Admit only a closed fixed first line; never print the complete message.
  const candidate = error instanceof assert.AssertionError ? error.message.split("\n", 1)[0] : undefined;
  const reason = [
    "bounded nonempty test output required",
    "invalid test event",
    "a failed package/test is not evidence",
    "duplicate or nested inventory name",
    "invalid inventory test name",
    "listing unexpectedly executed a test",
    "invalid executed test name",
    "a skipped test is not examined input",
    "complete package inventory required",
    "package must start once",
    "package must finish once",
    "only packages without tests may be skipped",
    "expected pattern or verify with a shard count and number",
    "shard count must be a positive integer",
    "shard number must be within the shard count",
    "each shard needs at least one distinct inventory test name",
    "invalid test duration baseline",
    "test durations must be a nonempty object of positive safe integer milliseconds",
    "selected shards must be in range and distinct",
    "retain every selected shard's test output",
    "retain every selected shard's coverage profile",
    "complete race/atomic coverage profile required",
    "every module package must be examined",
    "test shard must exactly match compiled inventory",
    "a package with compiled tests cannot be skipped",
    "each selected test must run and pass exactly once",
    "safe evidence-open flags required",
    "bounded regular test evidence required",
    "test evidence exceeded its byte bound",
  ].find((fixed) => fixed === candidate);
  const prefix = "Ordinary Go shard evidence is incomplete or failed";
  return reason ? `${prefix}: ${reason}` : `${prefix}.`;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    const [mode, countArgument, shardArgument] = process.argv.slice(2);
    const count = Number(countArgument);
    const shard = Number(shardArgument);
    assert.ok(
      process.argv.length === 5 && (mode === "pattern" || mode === "verify") &&
        String(count) === countArgument && String(shard) === shardArgument,
      "expected pattern or verify with a shard count and number",
    );
    assert.ok(Number.isSafeInteger(count) && count > 0, "shard count must be a positive integer");
    assert.ok(validShard(shard, count), "shard number must be within the shard count");
    const inventory = readEvidence("test-inventory.jsonl");
    const durations = loadTestDurations();
    if (mode === "pattern") {
      console.log(shardPattern(inventory, count, shard, durations));
    } else {
      const result = checkShards(
        [inventory, readEvidence(`test-${shard}.jsonl`)],
        [readEvidence(`coverage-${shard}.out`)],
        count,
        [shard],
        durations,
      );
      console.log(`Ordinary Go shard ${shard} verified (tests=${result.tests}, packages=${result.packages}, coverage=atomic).`);
    }
  } catch (error) {
    console.error(failureDiagnostic(error));
    process.exitCode = 1;
  }
}
