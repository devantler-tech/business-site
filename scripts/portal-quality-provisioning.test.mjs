import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { load } from 'js-yaml';

const root = process.cwd();
const checkers = ['htmlhint', 'secretlint', 'cspell'];
const exactVersion = /^\d+\.\d+\.\d+(?:-[\dA-Za-z-]+(?:\.[\dA-Za-z-]+)*)?(?:\+[\dA-Za-z-]+(?:\.[\dA-Za-z-]+)*)?$/;

const manifest = JSON.parse(readFileSync('package.json'));
const lock = JSON.parse(readFileSync('package-lock.json'));
const workflow = load(readFileSync('.github/workflows/ci.yaml', 'utf8'));

function assertProvisioning(manifest, lock, workflow) {
  const steps = workflow.jobs['test-portal-quality'].steps;
  const install = steps.findIndex(s => s.run === 'npm ci');
  assert.ok(install >= 0);
  const witness = steps.findIndex(s => s.run === 'node --test scripts/portal-quality-provisioning.test.mjs');
  assert.ok(witness > install);
  for (const index of [install, witness]) {
    assert.equal(steps[index]['working-directory'], '.');
    assert.equal(steps[index].if, undefined);
    assert.ok(steps[index]['continue-on-error'] == null || steps[index]['continue-on-error'] === false);
  }
  for (const name of checkers) {
    const version = manifest.devDependencies[name];
    assert.match(version ?? '', exactVersion, `${name} must use an exact version`);
    assert.equal(lock.packages[''].devDependencies[name], version);
    const entry = lock.packages[`node_modules/${name}`];
    assert.equal(entry.version, version);
    assert.match(entry.integrity, /^sha512-/);
    const packageArgument = `--package="${name}@$(node -p 'require("./package.json").devDependencies.${name}')"`;
    const check = steps.findIndex(s => s.run?.includes(packageArgument));
    assert.ok(check > install, `${name}'s actual pinned checker must remain after npm ci`);
  }
}

test('portal checker provisioning is exact and part of the existing clean install', () => assertProvisioning(manifest, lock, workflow));

test('a synchronized checker bump needs no CI workflow edit', () => {
  const updatedManifest = structuredClone(manifest);
  const updatedLock = structuredClone(lock);
  for (const name of checkers) {
    const version = '123.0.0';
    updatedManifest.devDependencies[name] = version;
    updatedLock.packages[''].devDependencies[name] = version;
    updatedLock.packages[`node_modules/${name}`].version = version;
  }
  assertProvisioning(updatedManifest, updatedLock, workflow);
});

for (const [name, mutate] of [
  ['missing checker', (m) => { delete m.devDependencies.htmlhint; }],
  ['floating checker', (m) => { m.devDependencies.htmlhint = `^${m.devDependencies.htmlhint}`; }],
  ['stale root lock', (_, l) => { l.packages[''].devDependencies.htmlhint = '0.0.1'; }],
  ['stale installed lock', (_, l) => { l.packages['node_modules/htmlhint'].version = '0.0.1'; }],
  ['literal workflow pin', (_, __, w) => {
    const step = w.jobs['test-portal-quality'].steps.find(s => s.run?.includes('--package="htmlhint@'));
    step.run = 'npx --yes --package=htmlhint@0.0.1 -- node --test scripts/portal-template-quality.test.mjs';
  }],
  ['missing integrity', (_, l) => { delete l.packages['node_modules/htmlhint'].integrity; }],
  ['missing fault control', (_, __, w) => { w.jobs['test-portal-quality'].steps = w.jobs['test-portal-quality'].steps.filter(s => !s.run?.includes('portal-quality-provisioning')); }],
  ['conditional fault control', (_, __, w) => { w.jobs['test-portal-quality'].steps.find(s => s.run?.includes('portal-quality-provisioning')).if = 'false'; }],
  ['ignored fault control', (_, __, w) => { w.jobs['test-portal-quality'].steps.find(s => s.run?.includes('portal-quality-provisioning'))['continue-on-error'] = true; }],
  ['wrong fault-control directory', (_, __, w) => { delete w.jobs['test-portal-quality'].steps.find(s => s.run?.includes('portal-quality-provisioning'))['working-directory']; }],
]) {
  test(`locked provisioning rejects ${name}`, () => {
    const inputs = [manifest, lock, workflow].map(value => structuredClone(value));
    mutate(...inputs);
    assert.throws(() => assertProvisioning(...inputs));
  });
}

// Real npm/npx against a deliberately stalled loopback registry. This isolates
// resolution latency from checker execution; it is not a registry outage claim
// or a cold-install benchmark. A clean install can still require the registry.
test('installed exact checkers need no registry resolution and retain observer failures', { timeout: 45000 }, async () => {
  const scratch = await mkdtemp(join(tmpdir(), 'portal-quality-provisioning-'));
  const requests = [];
  let onRequest;
  const sockets = new Set();
  const server = createServer((request) => {
    requests.push(request.url);
    onRequest?.(); // Deliberately never respond, until fixture cleanup.
  });
  server.on('connection', socket => {
    sockets.add(socket);
    socket.on('close', () => sockets.delete(socket));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const registry = `http://127.0.0.1:${server.address().port}/`;
  const run = (cwd, specifications, status = 0) => {
    const child = spawn('npx', ['--yes', `--registry=${registry}`, `--cache=${join(scratch, 'cache')}`,
      ...specifications.map(spec => `--package=${spec}`), '--', 'node', '-e', `process.exit(${status})`], {
      cwd, env: { ...process.env, NPM_CONFIG_USERCONFIG: join(scratch, 'npmrc'), NPM_CONFIG_UPDATE_NOTIFIER: 'false' },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let output = '';
    child.stdout.on('data', data => { output += data; });
    child.stderr.on('data', data => { output += data; });
    const timer = setTimeout(() => child.kill('SIGTERM'), 8000);
    const result = new Promise((resolve, reject) => {
      child.on('error', reject);
      child.on('close', (code, signal) => { clearTimeout(timer); resolve({ code, signal, output }); });
    });
    return { child, result };
  };
  try {
    await writeFile(join(scratch, 'package.json'), '{"name":"unprovisioned-checker-control","private":true}');
    await writeFile(join(scratch, 'npmrc'), '');
    let resolveRequested;
    const requested = new Promise(resolve => { resolveRequested = resolve; });
    onRequest = resolveRequested;
    const missing = run(scratch, [`htmlhint@${manifest.devDependencies.htmlhint}`]);
    try {
      await Promise.race([requested, missing.result.then(result => {
        throw new Error(`unprovisioned control did not reach stalled registry: ${JSON.stringify(result)}`);
      })]);
      assert.ok(requests.some(path => path.startsWith('/htmlhint')), JSON.stringify(requests));
    } finally {
      missing.child.kill('SIGTERM');
      await missing.result;
      for (const socket of sockets) socket.destroy();
    }
    onRequest = undefined;
    const before = requests.length;
    for (const name of checkers) {
      const specifications = [`${name}@${manifest.devDependencies[name]}`];
      assert.deepEqual(await run(root, specifications).result, { code: 0, signal: null, output: '' });
      const failure = await run(root, specifications, 17).result;
      assert.equal(failure.code, 17, failure.output);
      assert.equal(failure.signal, null);
    }
    assert.equal(requests.length, before, 'no registry resolution after exact locked provisioning');
  } finally {
    for (const socket of sockets) socket.destroy();
    await new Promise(resolve => server.close(resolve));
    await rm(scratch, { recursive: true, force: true });
  }
});

test('the Lychee installer falls back on download failure and verifies bytes from either route', async t => {
  const installation = workflow.jobs['test-portal-quality'].steps.find(step => step.name === 'Install the pinned Lychee checker');
  assert.equal(installation.if, undefined);
  assert.ok(installation['continue-on-error'] == null || installation['continue-on-error'] === false);
  const pin = installation.run.match(/'[0-9a-f]{64}'/);
  assert.ok(pin, 'the installer must pin the downloaded archive');
  const scratch = await mkdtemp(join(tmpdir(), 'portal-lychee-install-'));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const packageDir = 'lychee-x86_64-unknown-linux-gnu';
  await mkdir(join(scratch, packageDir));
  await writeFile(join(scratch, packageDir, 'lychee'), 'executable fixture\n', { mode: 0o700 });
  const archive = join(scratch, 'fixture.tar.gz');
  const packed = spawnSync('tar', ['-czf', archive, '-C', scratch, packageDir], { encoding: 'utf8' });
  assert.ifError(packed.error);
  assert.equal(packed.status, 0, packed.stderr);
  const digest = createHash('sha256').update(readFileSync(archive)).digest('hex');
  const install = `set -euo pipefail\n${installation.run.replace(pin[0], `'${digest}'`)}`;
  const curl = [
    '#!/bin/bash',
    'set -euo pipefail',
    'test "$1" = --disable',
    'url=${@: -1}',
    'header=',
    'while [[ $# -gt 0 ]]; do',
    '  case "$1" in',
    '    --output) output=$2; shift ;;',
    '    --header) header=$2; shift ;;',
    '  esac',
    '  shift',
    'done',
    'case "$url" in',
    '  https://github.com/lycheeverse/lychee/releases/download/lychee-v0.24.2/lychee-x86_64-unknown-linux-gnu.tar.gz)',
    '    test -z "$header"; route=direct ;;',
    '  https://api.github.com/repos/lycheeverse/lychee/releases/assets/409959156)',
    '    test "$header" = "Accept: application/octet-stream"; route=api ;;',
    '  *) exit 70 ;;',
    'esac',
    'printf "%s\\n" "$route" >> "$DOWNLOAD_TRACE"',
    'case "$route:$SCENARIO" in',
    '  direct:fallback|direct:bad-fallback|*:unavailable) printf "partial bytes" > "$output"; exit 22 ;;',
    '  direct:bad-direct|api:bad-fallback) printf "corrupt data" > "$output" ;;',
    '  *) cp -- "$FIXTURE_ARCHIVE" "$output" ;;',
    'esac',
    '',
  ].join('\n');
  await writeFile(join(scratch, 'curl'), curl, { mode: 0o700 });
  await writeFile(join(scratch, 'sha256sum'), [
    '#!/usr/bin/env node',
    'const assert = require("node:assert/strict");',
    'const fs = require("node:fs");',
    'const { createHash } = require("node:crypto");',
    'assert.deepEqual(process.argv.slice(2), ["--check", "--status"]);',
    'const record = /^([0-9a-f]{64})  (.+)\\n$/.exec(fs.readFileSync(0, "utf8"));',
    'assert.ok(record);',
    'const digest = createHash("sha256").update(fs.readFileSync(record[2])).digest("hex");',
    'process.exitCode = Number(digest !== record[1]);',
    '',
  ].join('\n'), { mode: 0o700 });
  for (const [scenario, routes, success] of [
    ['direct', ['direct'], true],
    ['fallback', ['direct', 'api'], true],
    ['unavailable', ['direct', 'api'], false],
    ['bad-direct', ['direct'], false],
    ['bad-fallback', ['direct', 'api'], false],
  ]) {
    const runner = join(scratch, scenario);
    await mkdir(runner);
    const trace = join(runner, 'trace');
    const githubPath = join(runner, 'path');
    await writeFile(githubPath, '');
    const result = spawnSync('bash', ['-c', install], {
      encoding: 'utf8', timeout: 5000,
      env: {
        ...process.env, PATH: `${scratch}:${process.env.PATH}`,
        RUNNER_TEMP: runner, GITHUB_PATH: githubPath,
        FIXTURE_ARCHIVE: archive, DOWNLOAD_TRACE: trace, SCENARIO: scenario,
      },
    });
    assert.ifError(result.error);
    assert.deepEqual(readFileSync(trace, 'utf8').trim().split('\n'), routes, scenario);
    assert.equal(result.status === 0, success, `${scenario}: ${result.stderr}`);
    const installed = join(runner, 'portal-link-checker');
    assert.equal(readFileSync(githubPath, 'utf8'), success ? `${installed}\n` : '', scenario);
    if (success) assert.equal(readFileSync(join(installed, 'lychee'), 'utf8'), 'executable fixture\n');
  }
});
