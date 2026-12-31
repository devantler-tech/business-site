import assert from "node:assert/strict";
import { readdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { checkShards, loadTestDurations, readEvidence } from "./identity-cohorts.mjs";

// The independent no-test run defines the blocks, including packages without tests.
// Its initialization hits must never contribute to the total.
function blocks(profile) {
  const lines = profile.split("\n");
  assert.equal(lines.shift(), "mode: atomic");
  assert.equal(lines.pop(), "");
  const rows = new Map();
  for (const line of lines) {
    const [, location, statements, hits] = /^(.+:\d+\.\d+,\d+\.\d+) (\d+) (\d+)$/.exec(line);
    assert.ok(!rows.has(location));
    rows.set(location, { statements, hits: Number(hits) });
  }
  assert.ok(rows.size > 0);
  return rows;
}

export function collect(root, env) {
  const prefix = `portal-${env.GITHUB_SHA}-${env.GITHUB_RUN_ID}-${env.GITHUB_RUN_ATTEMPT}-`;
  const runners = ["identity", "flows", "billing", "operator", "journeys", "access", "orders", "suggestions", "additional",
    "batch-10", "batch-11", "batch-12"];
  const shardsPerRunner = 4;
  const batches = new Map(runners.map((runner, batch) => [prefix + runner, batch]));
  const folders = readdirSync(root, { withFileTypes: true });
  assert.deepEqual(folders.map((dir) => dir.name).sort(), [...batches.keys()].sort());

  const files = new Map();
  for (const dir of folders) {
    assert.ok(dir.isDirectory());
    const folder = join(root, dir.name);
    const names = readdirSync(folder);
    const batch = batches.get(dir.name);
    const batchShards = Array.from({ length: shardsPerRunner }, (_, index) => batch * shardsPerRunner + index + 1);
    const expected = batchShards.flatMap(shard => [`test-${shard}.jsonl`, `coverage-${shard}.out`]);
    if (batch === 0) expected.push("test-inventory.jsonl", "portal-shape.out");
    assert.deepEqual(names.sort(), expected.sort(), "runner must supply exactly its assigned shard evidence");
    for (const name of names) {
      assert.ok(!files.has(name), "duplicate group evidence");
      files.set(name, join(folder, name));
    }
  }
  const shardCount = runners.length * shardsPerRunner;
  const shards = Array.from({ length: shardCount }, (_, index) => index + 1);
  const events = shards.map((shard) => `test-${shard}.jsonl`);
  const profiles = shards.map((shard) => `coverage-${shard}.out`);
  const read = (name) => readEvidence(files.get(name));
  const coverage = profiles.map(read);
  checkShards(["test-inventory.jsonl", ...events].map(read), coverage, shardCount, undefined, loadTestDurations());

  const total = blocks(read("portal-shape.out"));
  for (const row of total.values()) row.hits = 0;
  for (const profile of coverage) {
    const rows = blocks(profile);
    assert.equal(rows.size, total.size);
    for (const [location, row] of rows) {
      const target = total.get(location);
      assert.equal(target?.statements, row.statements);
      target.hits += row.hits;
      assert.ok(Number.isSafeInteger(target.hits));
    }
  }
  return "mode: atomic\n" + [...total].map(([key, row]) => `${key} ${row.statements} ${row.hits}\n`).join("");
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    const report = collect(join(process.env.RUNNER_TEMP, "portal"), process.env);
    writeFileSync("coverage.out", report, { flag: "wx" });
  } catch {
    console.error("Incomplete or inconsistent portal test and coverage evidence. Re-run all jobs.");
    process.exitCode = 1;
  }
}
