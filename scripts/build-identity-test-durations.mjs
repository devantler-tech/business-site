import assert from "node:assert/strict";
import { pathToFileURL } from "node:url";
import { readEvidence } from "./identity-cohorts.mjs";

const testName = /^(Test|Example|Fuzz)[\p{L}\p{Nd}_]*$/u;

export function buildTestDurations(text, sourceRun, shardCount) {
  assert.ok(Number.isSafeInteger(sourceRun) && sourceRun > 0, "record the successful Actions run ID");
  assert.ok(Number.isSafeInteger(shardCount) && shardCount > 0, "record the number of completed shards");
  const packages = new Map();
  const durations = new Map();
  for (const line of text.trimEnd().split("\n")) {
    let event;
    try {
      event = JSON.parse(line);
    } catch {
      throw new Error("invalid test event JSON");
    }
    assert.ok(event && typeof event === "object", "invalid test event");
    const { Package: name, Action: action, Test: test, Elapsed: elapsed } = event;
    assert.ok(typeof name === "string" && name.length && typeof action === "string", "invalid test event");
    assert.ok(!["fail", "build-fail"].includes(action), "a failed test or package cannot inform scheduling");
    if (!packages.has(name)) packages.set(name, { started: 0, finished: 0, running: new Set(), passed: new Set() });
    const entry = packages.get(name);
    if (test === undefined) {
      if (action === "start") entry.started++;
      if (action === "pass" || action === "skip") entry.finished++;
    } else {
      assert.equal(typeof test, "string");
      assert.notEqual(action, "skip", "a skipped test cannot inform scheduling");
      if (test.includes("/")) continue;
      assert.ok(testName.test(test), "invalid top-level test name");
      if (action === "run") {
        assert.ok(!entry.running.has(test) && !entry.passed.has(test), "duplicate test start");
        entry.running.add(test);
      }
      if (action === "pass") {
        assert.ok(entry.running.delete(test), "test passed without exactly one start");
        assert.ok(Number.isFinite(elapsed) && elapsed >= 0, "invalid elapsed time");
        entry.passed.add(test);
        const total = (durations.get(test) ?? 0) + Math.max(1, Math.round(elapsed * 1000));
        assert.ok(Number.isSafeInteger(total), "test duration exceeds a safe integer");
        durations.set(test, total);
      }
    }
  }
  for (const { started, finished, running } of packages.values()) {
    assert.equal(started, shardCount, "a package needs a start from every shard");
    assert.equal(finished, shardCount, "a package needs a result from every shard");
    assert.equal(running.size, 0, "every started test needs a result");
  }
  assert.ok(durations.size >= shardCount, "a duration needs evidence for every shard");
  const milliseconds = Object.fromEntries([...durations.keys()].sort().map(name => [name, durations.get(name)]));
  return { sourceRun, milliseconds };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [file, run, shards] = process.argv.slice(2);
  assert.ok(file && /^[1-9]\d*$/.test(run) && /^[1-9]\d*$/.test(shards),
    "Supply the complete test JSONL file, successful run ID and shard count");
  const baseline = buildTestDurations(readEvidence(file), Number(run), Number(shards));
  process.stdout.write(`${JSON.stringify(baseline, null, 2)}\n`);
}
