import assert from "node:assert/strict";
import test from "node:test";
import { buildTestDurations } from "./build-identity-test-durations.mjs";

const event = (name, action, fields = {}) => ({ Package: name, Action: action, ...fields });
const jsonLines = events => events.map(row => JSON.stringify(row)).join("\n");

function packageRun(name, test, elapsed) {
  return [
    event(name, "start"),
    event(name, "run", { Test: test }),
    event(name, "pass", { Test: test, Elapsed: elapsed }),
    event(name, "pass"),
  ];
}

test("the seed adds times for identical names in serial packages and excludes nested test double counting", () => {
  const events = [...packageRun("app/one", "TestShared", 1.25), ...packageRun("app/two", "TestShared", 0.5)];
  events.splice(2, 0, event("app/one", "pass", { Test: "TestShared/child", Elapsed: 0.75 }));
  assert.deepEqual(buildTestDurations(jsonLines(events), 421, 1), { sourceRun: 421, milliseconds: { TestShared: 1750 } });
});

test("the seed requires complete successful package and top-level test results", () => {
  const events = packageRun("app/one", "TestExample", 0);
  assert.deepEqual(buildTestDurations(jsonLines(events), 421, 1).milliseconds, { TestExample: 1 });
  assert.throws(() => buildTestDurations(jsonLines(events.slice(0, -1)), 421, 1), /result from every shard/);
  assert.throws(() => buildTestDurations(jsonLines([events[0], events[1], events[3]]), 421, 1), /started test needs a result/);
  assert.throws(() => buildTestDurations(jsonLines([events[0], events[2], events[3]]), 421, 1), /without exactly one start/);
  assert.throws(() => buildTestDurations(jsonLines(events.toSpliced(2, 1, { ...events[2], Action: "skip" })), 421, 1), /skipped test/);
  assert.throws(() => buildTestDurations(jsonLines(events.toSpliced(2, 1, { ...events[2], Elapsed: -1 })), 421, 1), /invalid elapsed time/);
});
