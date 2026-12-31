import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { load } from 'js-yaml';

const workflow = load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
const independentStages = ['test-portal-quality', 'test-portal-identity', 'test-portal-flows',
  'test-portal-contact', 'test-combined-runtime', 'test-production-runtime'];

/** Check the real job boundaries, not a simulated runner or elapsed-time promise. */
function assertStages(w) {
  const identity = w.jobs['test-portal-identity'];
  const flows = w.jobs['test-portal-flows'];
  const contact = w.jobs['test-portal-contact'];
  const quality = w.jobs['test-portal-quality'];
  const runtime = w.jobs['test-combined-runtime'];
  const production = w.jobs['test-production-runtime'];
  assert.ok(identity && flows && contact && quality && runtime && production, 'quality, database tests and both packages need separate budgets');
  assert.equal(runtime.needs, 'queue', 'packaging can start alongside portal validation');
  assert.equal(production.needs, 'queue', 'the production package can start alongside the other one');
  assert.equal(runtime.steps.some(s => s.run?.includes('--production-template')), false, 'the production package needs a budget of its own');
  assert.equal(w.jobs.status['runs-on'], 'ubuntu-24.04-arm', 'use the standard Arm runner for the final verdict');
  assert.equal(quality.services, undefined, 'quality observers do not need a database');
  assert.equal(quality.needs, 'queue', 'quality checks run independently of database tests');
  for (const database of [identity, flows, contact]) {
    assert.equal(database.needs, 'queue', 'database tests run independently of quality setup');
    assert.equal(database.steps.some(s => /\bnpm\b|\bnpx\b/.test(s.run ?? '')), false, 'database checks must not reinstall frontend tooling');
    assert.equal(database.steps.some(s => s.run?.includes('scripts/package-runtime.sh')), false);
  }
  for (const database of [flows, contact]) {
    for (const shared of ['runs-on', 'services', 'env', 'defaults'])
      assert.deepEqual(database[shared], identity[shared], 'database stages need the same isolated fixture');
  }
  assert.equal(contact.strategy, undefined, 'run the tagged contact job once');
  assert.deepEqual(w.jobs['portal-coverage'].needs, ['test-portal-identity', 'test-portal-flows']);
  assert.equal(flows.name, 'test-portal-flows (${{ matrix.cohort }})', 'keep the names recorded by the queue evidence');
  assert.deepEqual(flows.strategy, {
    'fail-fast': false,
    matrix: {
      include: [
        'flows', 'billing', 'operator', 'journeys', 'access', 'orders',
        'suggestions', 'additional', 'batch-10', 'batch-11', 'batch-12',
      ].map((cohort, index) => ({ cohort, batch: index + 1 })),
    },
  });
  const install = quality.steps.findIndex(s => s.run === 'npm ci');
  const shardTests = quality.steps.filter(s => s.run === 'node --test scripts/identity-cohorts.test.mjs');
  assert.equal(shardTests.length, 1);
  assert.ok(install >= 0 && quality.steps.indexOf(shardTests[0]) > install);
  assert.equal(shardTests[0]['working-directory'], '.');
  assert.equal(shardTests[0].if, undefined);
  assert.ok(shardTests[0]['continue-on-error'] == null || shardTests[0]['continue-on-error'] === false);
  for (const command of ['go vet ./...', 'govulncheck@']) {
    const checks = quality.steps.filter(s => s.run?.includes(command));
    assert.equal(checks.length, 1, 'the quality runner has the time for the Go source checks');
    assert.equal(checks[0]['working-directory'], 'server');
    assert.equal(checks[0].if, undefined);
    assert.ok(checks[0]['continue-on-error'] == null || checks[0]['continue-on-error'] === false);
  }
  const publisher = w.jobs['publish-container'];
  const status = w.jobs.status;
  const jobResults = status.steps[0].with['job-results'];
  for (const name of independentStages) {
    const job = w.jobs[name];
    assert.equal(job.if, "${{ !cancelled() && needs.queue.outputs.evidence == '' }}");
    assert.ok(job['continue-on-error'] == null || job['continue-on-error'] === false);
    assert.equal(job['timeout-minutes'], 10, 'do not extend the existing job budget');
    assert.deepEqual(job.permissions, { contents: 'read' });
    const result = 'needs.' + name + '.result';
    assert.ok(publisher.needs.includes(name));
    assert.ok(publisher.if.includes(`${result} == 'success'`));
    assert.ok(publisher.if.includes(`${result} == 'skipped'`));
    assert.ok(status.needs.includes(name));
    assert.ok(jobResults.includes('${{ ' + result + ' }}'));
  }
  const [fresh, reuse] = publisher.if.split(/\|\|\s*\(needs\.queue\.outputs\.evidence != '' &&/);
  assert.match(fresh, /needs\.queue\.outputs\.evidence == '' &&.*&&\s+needs\.test-portal-contact\.result == 'success'/s);
  assert.match(reuse ?? '', /&&\s+needs\.test-portal-contact\.result == 'skipped'/);
  assert.match(jobResults, /needs\.queue\.outputs\.evidence != '' \|\|[^}]*&&\s+needs\.test-portal-contact\.result == 'success'/);
  const preparations = runtime.steps.filter(s => s.id === 'tenant-renderer');
  assert.equal(preparations.length, 1, 'renderer CLI startup must be prepared independently of package assertions');
  assert.deepEqual(preparations[0], {
    name: 'Prepare the runner-provided Kubernetes renderer',
    id: 'tenant-renderer',
    'timeout-minutes': 1,
    'working-directory': '.',
    run: 'command -v kubectl\nkubectl version --client --output=json\n',
  });
  const packageAssertions = runtime.steps.findIndex(s => s.run === 'node --test scripts/tenant-package.test.mjs');
  assert.ok(packageAssertions >= 0);
  assert.ok(runtime.steps.indexOf(preparations[0]) < packageAssertions, 'prepare the CLI before the first bounded render');
  for (const [job, command] of [[runtime, 'bash scripts/package-runtime.sh --release'], [production, 'bash scripts/package-runtime.sh --release --production-template']]) {
    assert.equal(job.services, undefined, 'packaging does not provision the identity database again');
    const checkout = job.steps.find(s => s.uses?.startsWith('actions/checkout@'));
    assert.equal(checkout?.with?.['fetch-depth'], 0);
    assert.equal(checkout?.with?.['persist-credentials'], false);
    const node = job.steps.find(s => s.uses?.startsWith('actions/setup-node@'));
    assert.equal(node?.with?.['node-version-file'], '.node-version');
    assert.equal(node?.with?.cache, 'npm');
    assert.deepEqual(node?.with?.['cache-dependency-path']?.trim().split(/\s+/), ['package-lock.json', 'web/package-lock.json']);
    const go = job.steps.find(s => s.uses?.startsWith('actions/setup-go@'));
    assert.equal(go?.with?.['go-version-file'], 'server/go.mod');
    assert.deepEqual(go?.with?.['cache-dependency-path']?.trim().split(/\s+/), ['server/go.sum', 'scripts/package-runtime.sh'], 'the shared cache lacks the release build');
    const build = job.steps.findIndex(s => s.run === command);
    assert.ok(build >= 0);
    for (const install of ['npm ci', 'npm --prefix web ci']) {
      const installs = job.steps.filter(s => s.run === install);
      assert.equal(installs.length, 1);
      assert.ok(job.steps.indexOf(installs[0]) < build);
      assert.equal(installs[0]['working-directory'], '.');
      assert.equal(installs[0].if, undefined);
      assert.ok(installs[0]['continue-on-error'] == null || installs[0]['continue-on-error'] === false);
    }
  }
}

/** The packager keeps its resized pictures in these folders, and npm empties them. */
function assertKeptPictures(w) {
  const { steps } = w.jobs['test-production-runtime'];
  const kept = steps.filter(s => s.uses?.startsWith('actions/cache@'));
  assert.equal(kept.length, 1, 'the production package needs the pictures of earlier runs');
  const folders = readFileSync('scripts/package-runtime.sh', 'utf8').match(/picture_caches=\(([^)]+)\)/)?.[1].split(' ');
  assert.ok(folders?.length, 'the packager names its picture folders');
  assert.deepEqual(kept[0].with.path.trim().split('\n'), folders);
  const at = steps.indexOf(kept[0]);
  assert.ok(at > steps.findIndex(s => s.run === 'npm ci') && at > steps.findIndex(s => s.run === 'npm --prefix web ci'), 'npm would remove the pictures again');
  assert.ok(at < steps.findIndex(s => s.run?.startsWith('bash scripts/package-runtime.sh')));
}

test('the production package keeps its resized pictures between runs', () => {
  assertKeptPictures(workflow);
  for (const mutate of [
    steps => steps.filter(s => !s.uses?.startsWith('actions/cache@')),
    steps => [...steps.filter(s => s.uses?.startsWith('actions/cache@')), ...steps.filter(s => !s.uses?.startsWith('actions/cache@'))],
    steps => steps.map(s => s.uses?.startsWith('actions/cache@') ? { ...s, with: { ...s.with, path: 'node_modules/.cache/content-images' } } : s),
  ]) {
    const changed = structuredClone(workflow);
    changed.jobs['test-production-runtime'].steps = mutate(changed.jobs['test-production-runtime'].steps);
    assert.throws(() => assertKeptPictures(changed));
  }
});

/** Only main can share pictures with every pull request and the queue, and CI on main never packages. */
function assertSavedOnMain(w) {
  assert.deepEqual(w.on.push, { branches: ['main'] });
  assert.equal('pull_request' in w.on, false);
  const { look, keep } = w.jobs;
  const found = look.steps.find(s => s.uses?.startsWith('actions/cache/restore@'));
  assert.equal(found?.with['lookup-only'], true);
  assert.equal(look.outputs.saved, `\${{ steps.${found.id}.outputs.cache-hit }}`);
  assert.equal(keep.needs, 'look');
  assert.equal(keep.if, "${{ needs.look.outputs.saved != 'true' }}", 'build only when nothing is saved');
  const build = keep.steps.findIndex(s => s.run === 'bash scripts/package-runtime.sh --release --production-template');
  const saved = keep.steps.at(-1);
  assert.ok(build >= 0 && build < keep.steps.length - 1 && saved.uses?.startsWith('actions/cache/save@'), 'build, then save');
  const ci = workflow.jobs['test-production-runtime'].steps.find(s => s.uses?.startsWith('actions/cache@')).with;
  for (const { with: { path: folders, key } } of [found, saved]) {
    assert.deepEqual({ folders, key }, { folders: ci.path, key: ci.key }, 'CI looks for these pictures under another name');
  }
}

test('main saves the resized pictures that CI reads', () => {
  const keep = load(readFileSync('.github/workflows/keep-resized-pictures.yaml', 'utf8'));
  assertSavedOnMain(keep);
  for (const mutate of [
    w => { w.on.pull_request = null; },
    w => { w.jobs.look.steps.at(-1).with.key = 'resized-pictures'; },
    w => { delete w.jobs.keep.if; },
    w => { w.jobs.keep.steps.at(-1).with.key = 'resized-pictures'; },
    w => { w.jobs.keep.steps.at(-1).with.path = 'node_modules/.cache/content-images'; },
    w => { w.jobs.keep.steps.pop(); },
  ]) {
    const changed = structuredClone(keep);
    mutate(changed);
    assert.throws(() => assertSavedOnMain(changed));
  }
});

test('CI isolates setup and packaging without weakening the complete publication chain', () => assertStages(workflow));

test('the actual renderer startup command propagates failure even after plausible version output', () => {
  const setup = workflow.jobs['test-combined-runtime'].steps.find(s => s.id === 'tenant-renderer');
  assert.ok(setup, 'the actual inline renderer preparation must exist');
  const scratch = mkdtempSync(path.join(tmpdir(), 'tenant-renderer-control-'));
  try {
    const executable = path.join(scratch, 'kubectl');
    const record = path.join(scratch, 'calls');
    writeFileSync(executable, '#!/bin/sh\nprintf "%s\\n" "$*" >> "$RENDERER_RECORD"\nprintf "%s\\n" \'{"clientVersion":{"gitVersion":"v1.35.0"},"kustomizeVersion":"v5.7.1"}\'\nexit "$RENDERER_EXIT"\n');
    chmodSync(executable, 0o700);
    for (const exit of [0, 23]) {
      writeFileSync(record, '');
      const result = spawnSync('/bin/bash', ['-e', '-o', 'pipefail', '-c', setup.run], {
        env: { PATH: scratch, RENDERER_RECORD: record, RENDERER_EXIT: String(exit) },
        encoding: 'utf8', timeout: 5000,
      });
      assert.equal(result.error, undefined);
      assert.equal(result.status, exit);
      assert.match(result.stdout, /clientVersion/, 'the refusing producer emitted plausible output first');
      assert.equal(readFileSync(record, 'utf8'), 'version --client --output=json\n');
    }
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
});

// A scaled fault model, not a network benchmark or an Actions runner: execute a
// deadline-bound child for each actual job's assigned work. Delayed setup and
// tagged contact checks must exhaust collapsed budgets and fit separate ones.
// Hosted execution is still required to prove the real commands finish in time.
function delayedSetup(w, failingStage = '') {
  const results = {};
  for (const name of independentStages) {
    const job = w.jobs[name];
    if (!job) continue;
    const ordinary = job.steps.some(s => s.name === 'Test and verify the assigned ordinary shards');
    const contact = job.steps.filter(s => s.run?.includes('TestContactTrialHost') || s.run === 'bash scripts/check-go-contact.sh').length;
    const quality = job.steps.some(s => s.run?.includes('portal-quality-provisioning.test.mjs'));
    const compiler = job.steps.some(s => s.run === 'npm --prefix web ci');
    const packageBuild = job.steps.some(s => s.run?.startsWith('bash scripts/package-runtime.sh --release'));
    const milliseconds = Number(ordinary) * 600 + contact * 225 + Number(quality) * 600 + Number(compiler) * 300 + Number(packageBuild) * 300;
    const result = spawnSync(process.execPath, ['-e',
      'setTimeout(() => process.exit(Number(process.argv[2])), Number(process.argv[1]))',
      String(milliseconds), String(Number(name === failingStage)),
    ], { timeout: job['timeout-minutes'] * 100, encoding: 'utf8' });
    if (result.error?.code === 'ETIMEDOUT') {
      results[name] = 'timed-out';
    } else {
      assert.equal(result.error, undefined);
      results[name] = result.status === 0 ? 'success' : 'failure';
    }
  }
  return results;
}

test('delayed setup exhausts a collapsed budget but fits independently bounded stages', () => {
  const collapsed = structuredClone(workflow);
  collapsed.jobs['test-portal-identity'].steps.push(...collapsed.jobs['test-portal-quality'].steps);
  collapsed.jobs['test-portal-identity'].steps.push(...collapsed.jobs['test-combined-runtime'].steps);
  collapsed.jobs['test-portal-flows'].steps.push(...collapsed.jobs['test-portal-contact'].steps);
  delete collapsed.jobs['test-portal-quality'];
  delete collapsed.jobs['test-combined-runtime'];
  delete collapsed.jobs['test-portal-contact'];
  const delayed = delayedSetup(collapsed);
  assert.equal(delayed['test-portal-identity'], 'timed-out');
  assert.equal(delayed['test-portal-flows'], 'timed-out');
  assert.deepEqual(delayedSetup(workflow), {
    'test-portal-quality': 'success',
    'test-portal-identity': 'success',
    'test-portal-flows': 'success',
    'test-portal-contact': 'success',
    'test-combined-runtime': 'success',
    'test-production-runtime': 'success',
  });
});

test('successful packaging does not replace a failed observer result', () => {
  assert.deepEqual(delayedSetup(workflow, 'test-portal-quality'), {
    'test-portal-quality': 'failure',
    'test-portal-identity': 'success',
    'test-portal-flows': 'success',
    'test-portal-contact': 'success',
    'test-combined-runtime': 'success',
    'test-production-runtime': 'success',
  });
});

for (const [name, mutate] of [
  ['missing quality stage', w => { delete w.jobs['test-portal-quality']; }],
  ['conditional quality stage', w => { w.jobs['test-portal-quality'].if = 'false'; }],
  ['ignored quality failure', w => { w.jobs['test-portal-quality']['continue-on-error'] = true; }],
  ['packaging waits for identity tests', w => { w.jobs['test-combined-runtime'].needs = ['test-portal-identity']; }],
  ['missing vulnerability scan', w => { const quality = w.jobs['test-portal-quality']; quality.steps = quality.steps.filter(s => !s.run?.includes('govulncheck@')); }],
  ['ignored Go source check failure', w => { w.jobs['test-portal-quality'].steps.find(s => s.run?.includes('go vet'))['continue-on-error'] = true; }],
  ['extended quality budget', w => { w.jobs['test-portal-quality']['timeout-minutes'] = 15; }],
  ['quality database coupling', w => { w.jobs['test-portal-quality'].services = {postgres: {}}; }],
  ['frontend setup inside database stage', w => { w.jobs['test-portal-identity'].steps.push({run: 'npm ci'}); }],
  ['quality waits for database tests', w => { w.jobs['test-portal-quality'].needs = ['test-portal-identity']; }],
  ['missing package stage', w => { delete w.jobs['test-combined-runtime']; }],
  ['missing production package stage', w => { delete w.jobs['test-production-runtime']; }],
  ['production package waits for the other one', w => { w.jobs['test-production-runtime'].needs = ['test-combined-runtime']; }],
  ['both packages in one stage', w => { w.jobs['test-combined-runtime'].steps.push(...w.jobs['test-production-runtime'].steps.filter(s => s.run?.includes('--production-template'))); }],
  ['ignored production package failure', w => { w.jobs['test-production-runtime']['continue-on-error'] = true; }],
  ['extended production package budget', w => { w.jobs['test-production-runtime']['timeout-minutes'] = 15; }],
  ['shallow production package checkout', w => { w.jobs['test-production-runtime'].steps.find(s => s.uses?.startsWith('actions/checkout@')).with['fetch-depth'] = 1; }],
  ['conditional package stage', w => { w.jobs['test-combined-runtime'].if = 'false'; }],
  ['ignored package stage failure', w => { w.jobs['test-combined-runtime']['continue-on-error'] = true; }],
  ['final verdict uses the x64 runner pool', w => { w.jobs.status['runs-on'] = 'ubuntu-latest'; }],
  ['missing flows stage', w => { delete w.jobs['test-portal-flows']; }],
  ['missing access runner', w => { w.jobs['test-portal-flows'].strategy.matrix.include.splice(4, 1); }],
  ['missing orders runner', w => { w.jobs['test-portal-flows'].strategy.matrix.include.splice(5, 1); }],
  ['missing final runner', w => { w.jobs['test-portal-flows'].strategy.matrix.include.pop(); }],
  ['repeated shard batch', w => { w.jobs['test-portal-flows'].strategy.matrix.include[1].batch = 1; }],
  ['conditional flows stage', w => { w.jobs['test-portal-flows'].if = 'false'; }],
  ['ignored flows failure', w => { w.jobs['test-portal-flows']['continue-on-error'] = true; }],
  ['extended flows budget', w => { w.jobs['test-portal-flows']['timeout-minutes'] = 15; }],
  ['flows waiting for another database stage', w => { w.jobs['test-portal-flows'].needs = ['test-portal-identity']; }],
  ['flows without the isolated database', w => { delete w.jobs['test-portal-flows'].services; }],
  ['flows against a different fixture', w => { w.jobs['test-portal-flows'].env.PORTAL_TEST_DATABASE_URL += '&x=1'; }],
  ['frontend setup inside flows stage', w => { w.jobs['test-portal-flows'].steps.push({run: 'npm ci'}); }],
  ['packaging inside flows stage', w => { w.jobs['test-portal-flows'].steps.push({run: 'bash scripts/package-runtime.sh --release'}); }],
  ['missing tagged contact stage', w => { delete w.jobs['test-portal-contact']; }],
  ['unconditional tagged contact stage during queue reuse', w => { delete w.jobs['test-portal-contact'].if; }],
  ['ignored tagged contact failure', w => { w.jobs['test-portal-contact']['continue-on-error'] = true; }],
  ['extended tagged contact budget', w => { w.jobs['test-portal-contact']['timeout-minutes'] = 15; }],
  ['tagged contact waits for ordinary shards', w => { w.jobs['test-portal-contact'].needs = ['test-portal-flows']; }],
  ['tagged contact without isolated services', w => { delete w.jobs['test-portal-contact'].services; }],
  ['tagged contact matrix repeats the checks', w => { w.jobs['test-portal-contact'].strategy = { matrix: { copy: [1, 2] } }; }],
  ['coverage depends on tagged contact', w => { w.jobs['portal-coverage'].needs.push('test-portal-contact'); }],
  ['required checks allow tagged contact to skip without queue evidence', w => {
    const input = w.jobs.status.steps[0].with;
    input['job-results'] = input['job-results'].replace("needs.test-portal-contact.result == 'success'", 'true');
  }],
  ['packaging waits for quality checks', w => { w.jobs['test-combined-runtime'].needs = ['test-portal-quality']; }],
  ['extended identity budget', w => { w.jobs['test-portal-identity']['timeout-minutes'] = 15; }],
  ['extended package budget', w => { w.jobs['test-combined-runtime']['timeout-minutes'] = 15; }],
  ['package writes permission', w => { w.jobs['test-combined-runtime'].permissions.packages = 'write'; }],
  ['incomplete compiler cache key', w => { w.jobs['test-combined-runtime'].steps.find(s => s.with?.cache === 'npm').with['cache-dependency-path'] = 'package-lock.json'; }],
  ['shallow package checkout', w => { w.jobs['test-combined-runtime'].steps.find(s => s.uses?.startsWith('actions/checkout@')).with['fetch-depth'] = 1; }],
  ['missing renderer startup', w => { w.jobs['test-combined-runtime'].steps = w.jobs['test-combined-runtime'].steps.filter(s => s.id !== 'tenant-renderer'); }],
  ['conditional renderer startup', w => { w.jobs['test-combined-runtime'].steps.find(s => s.id === 'tenant-renderer').if = 'false'; }],
  ['ignored renderer startup failure', w => { w.jobs['test-combined-runtime'].steps.find(s => s.id === 'tenant-renderer')['continue-on-error'] = true; }],
  ['masked renderer startup failure', w => { w.jobs['test-combined-runtime'].steps.find(s => s.id === 'tenant-renderer').run += ' || true'; }],
  ['extended renderer startup budget', w => { w.jobs['test-combined-runtime'].steps.find(s => s.id === 'tenant-renderer')['timeout-minutes'] = 10; }],
  ['renderer startup after package assertions', w => {
    const runtime = w.jobs['test-combined-runtime'];
    const setup = runtime.steps.find(s => s.id === 'tenant-renderer');
    runtime.steps = runtime.steps.filter(s => s.id !== 'tenant-renderer');
    runtime.steps.push(setup);
  }],
  ...independentStages.flatMap(stage => [
    ...['publish-container', 'status'].map(gate => [
      `${gate} omits ${stage}`,
      w => { w.jobs[gate].needs = w.jobs[gate].needs.filter(n => n !== stage); },
    ]),
    ...['success', 'skipped'].map(result => [
      `publish-container ignores ${stage} ${result} result`,
      w => { w.jobs['publish-container'].if = w.jobs['publish-container'].if.replace(`needs.${stage}.result == '${result}'`, 'true'); },
    ]),
    [`status ignores ${stage} result`, w => { w.jobs.status.steps[0].with['job-results'] = w.jobs.status.steps[0].with['job-results'].replace('${{ needs.' + stage + '.result }}', 'success'); }],
  ]),
  ...['npm ci', 'npm --prefix web ci'].flatMap(command => [
    [`conditional ${command}`, w => { w.jobs['test-combined-runtime'].steps.find(s => s.run === command).if = 'false'; }],
    [`ignored ${command} failure`, w => { w.jobs['test-combined-runtime'].steps.find(s => s.run === command)['continue-on-error'] = true; }],
  ]),
]) {
  test(`stage boundary rejects ${name}`, () => {
    const changed = structuredClone(workflow);
    mutate(changed);
    assert.throws(() => assertStages(changed));
  });
}
